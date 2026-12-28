package grpcapi

import (
	"google.golang.org/grpc/encoding"
	encodingproto "google.golang.org/grpc/encoding/proto"
	"google.golang.org/grpc/mem"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/eclipse-iofog/ai-inference-onnx/internal/batch"
)

const (
	// messageCost is about how many bytes one decoded message or map entry takes besides its fields.
	messageCost = 256
	// sizeSlack is room for the names and shapes of a message, so a small payload limit does not refuse them.
	sizeSlack = 64 << 10
	// sliceCost is how many bytes one string or bytes value takes besides its content.
	sliceCost = 24
	// smallestBuffer is a size for which gRPC counts the references of a buffer.
	smallestBuffer = 2 << 10
)

// incoming is a message that is measured before it is decoded.
type incoming struct {
	message proto.Message
	hold    *batch.Hold
	// limit is the largest message that is accepted on the wire. A decoded message may need twice as much.
	limit int64
	// err is why the message was not decoded. The codec reports it here, because gRPC would hide its status.
	err error
}

// codec is the default protobuf codec that measures an incoming message first and watches an outgoing one.
type codec struct{ encoding.CodecV2 }

func newCodec() codec {
	return codec{encoding.GetCodecV2(encodingproto.Name)}
}

// outgoing is a reply whose delivery is watched.
type outgoing struct {
	message proto.Message
	// queued is called with the size of the encoded reply when it is handed to gRPC.
	// The function it returns is called when the reply was written to the connection, or was dropped.
	queued func(size int) func()
}

// Marshal encodes v. gRPC gives the buffer of a reply back when the caller took it,
// which is how the delivery of an outgoing value is noticed. That needs replies without compression,
// because gRPC gives the buffer back early when it compresses.
func (c codec) Marshal(v any) (mem.BufferSlice, error) {
	out, ok := v.(*outgoing)
	if !ok {
		return c.CodecV2.Marshal(v)
	}
	// gRPC does not give small buffers back, so a small reply gets a larger one.
	buf := mem.DefaultBufferPool().Get(max(proto.Size(out.message), smallestBuffer))
	data, err := proto.MarshalOptions{UseCachedSize: true}.MarshalAppend((*buf)[:0], out.message)
	if err != nil {
		mem.DefaultBufferPool().Put(buf)
		return nil, err
	}
	*buf = data
	return mem.BufferSlice{mem.NewBuffer(buf, returned{done: out.queued(len(data))})}, nil
}

// returned is the pool of one buffer. It calls done when gRPC gives the buffer back.
type returned struct{ done func() }

func (returned) Get(size int) *[]byte { return mem.DefaultBufferPool().Get(size) }

func (r returned) Put(buf *[]byte) {
	mem.DefaultBufferPool().Put(buf)
	r.done()
}

// Unmarshal decodes data into v. An incoming value reserves the bytes that the decoded message needs.
func (c codec) Unmarshal(data mem.BufferSlice, v any) error {
	in, ok := v.(*incoming)
	if !ok {
		return c.CodecV2.Unmarshal(data, v)
	}
	buf := data.MaterializeToBuffer(mem.DefaultBufferPool())
	defer buf.Free()
	raw := buf.ReadOnlyData()
	need := decodedSize(raw, in.message.ProtoReflect().Descriptor(), 0)
	if need > 2*in.limit+sizeSlack {
		in.err = payloadError()
		return nil
	}
	size := max(need, int64(len(raw)))
	in.hold.Shrink(size)
	if in.err = in.hold.Grow(size); in.err != nil {
		return nil
	}
	return proto.Unmarshal(raw, in.message)
}

// maxDepth is how deep the messages of the protocol nest, with room to spare.
const maxDepth = 8

// decodedSize returns about how many bytes raw needs once it is decoded as desc and used as a model input.
// Typed tensor values count twice, because the model input is a second copy of them.
// Text that is not valid protobuf counts as read so far. Decoding it fails later.
func decodedSize(raw []byte, desc protoreflect.MessageDescriptor, depth int) int64 {
	size := int64(messageCost)
	if depth > maxDepth {
		return size + int64(len(raw))
	}
	for len(raw) > 0 {
		number, kind, n := protowire.ConsumeTag(raw)
		if n < 0 {
			return size
		}
		raw = raw[n:]
		field := desc.Fields().ByNumber(number)
		if kind != protowire.BytesType {
			if n = protowire.ConsumeFieldValue(number, kind, raw); n < 0 {
				return size
			}
			raw = raw[n:]
			size += 2 * 8
			continue
		}
		value, n := protowire.ConsumeBytes(raw)
		if n < 0 {
			return size
		}
		raw = raw[n:]
		switch {
		case field == nil:
			size += int64(len(value))
		case field.Message() != nil:
			size += decodedSize(value, field.Message(), depth+1)
		case field.Kind() == protoreflect.BytesKind || field.Kind() == protoreflect.StringKind:
			size += sliceCost + int64(len(value))
		default:
			size += 2 * packedSize(value, field.Kind())
		}
	}
	return size
}

// packedSize returns how many bytes the packed values of one numeric field take once they are decoded.
func packedSize(value []byte, kind protoreflect.Kind) int64 {
	switch kind {
	case protoreflect.FloatKind, protoreflect.DoubleKind:
		return int64(len(value))
	default:
	}
	var count int64
	for _, b := range value {
		if b < 0x80 {
			count++
		}
	}
	switch kind {
	case protoreflect.BoolKind:
		return count
	case protoreflect.Int32Kind, protoreflect.Uint32Kind:
		return 4 * count
	default:
		return 8 * count
	}
}
