package grpcapi

import (
	"errors"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/eclipse-iofog/ai-inference-onnx/api/openinference/v2"
	"github.com/eclipse-iofog/ai-inference-onnx/internal/auth"
	"github.com/eclipse-iofog/ai-inference-onnx/internal/batch"
)

const (
	// receiveWait is how long a call waits for room before its message is read.
	receiveWait = time.Second

	// defaultMessage is the limit gRPC uses when the server sets none.
	defaultMessage = 4 << 20

	// maxStreams is how many calls one connection may have open.
	maxStreams = 100
	// streamWindow is how many bytes of a call are buffered before the call reads its message.
	streamWindow = 64 << 10
	// connWindow is how many bytes one connection may have in flight.
	// Received bytes are bounded by streamWindow and by the budget, so this value sets only the speed.
	connWindow = 16 << 20
	// handshakeTimeout is how long a new connection may take before its first call.
	handshakeTimeout = 10 * time.Second
	// closeWait is how long closed calls may take to return at shutdown.
	closeWait = time.Second
	// idleTimeout is how long a connection without calls stays open.
	idleTimeout = 120 * time.Second
)

// serviceDesc is the generated service with every call started when its headers arrive, before its message is read.
// That lets a call be checked and its bytes be reserved first. The protocol on the wire is the same.
func serviceDesc() *grpc.ServiceDesc {
	desc := openinference.GRPCInferenceService_ServiceDesc
	desc.Streams = make([]grpc.StreamDesc, 0, len(desc.Methods))
	for _, method := range desc.Methods {
		desc.Streams = append(desc.Streams, grpc.StreamDesc{
			StreamName: method.MethodName,
			Handler: func(srv any, stream grpc.ServerStream) error {
				s, ok := srv.(*Server)
				if !ok {
					return status.Error(codes.Internal, "service is not registered")
				}
				return s.serveCall(method, stream)
			},
		})
	}
	desc.Methods = nil
	return &desc
}

// serveCall checks the caller, reads the message, runs the method, and sends the reply.
// The bytes of the message are held until the reply is handed to the connection.
func (s *Server) serveCall(method grpc.MethodDesc, stream grpc.ServerStream) error {
	ctx := stream.Context()
	if conn := connOf(ctx); conn != nil {
		conn.called.Store(true)
	}
	if method.MethodName == "ServerLive" || method.MethodName == "ServerReady" {
		// A health request has no fields. It is answered without reading it, so it needs no room.
		reply, err := method.Handler(s, ctx, func(any) error { return nil }, s.intercept)
		if err != nil {
			return err
		}
		return stream.SendMsg(reply)
	}
	fullMethod, _ := grpc.Method(ctx)
	// The model is not known yet, so only a caller without a valid credential is refused here.
	decision, _ := s.checker.AuthorizeGRPC(fullMethod, "", "", authorizationHeader(ctx), time.Now())
	if decision == auth.Unauthenticated {
		s.logAuth(fullMethod, "", decision)
		return status.Error(codes.Unauthenticated, statusUnauthenticated)
	}
	// The length of a message is not known before it is read, so the largest message is reserved.
	started := time.Now()
	hold, err := s.budget.Wait(ctx, s.messageLimit(), receiveWait)
	if err != nil {
		s.logInfer(ctx, "", "", "", started, err)
		return statusFrom(err)
	}
	c := &call{stream: stream, hold: hold}
	defer c.release()
	reply, err := method.Handler(s, ctx, func(m any) error {
		if err := c.receive(m, s.messageLimit()); err != nil {
			var invalid *batch.InvalidError
			if errors.Is(err, batch.ErrSlowBody) || errors.Is(err, batch.ErrBusy) || errors.As(err, &invalid) {
				s.logInfer(ctx, "", "", "", started, err)
				return statusFrom(err)
			}
			return err
		}
		return nil
	}, s.intercept)
	if err != nil {
		return err
	}
	return stream.SendMsg(reply)
}

// messageLimit returns the largest message the server reads.
func (s *Server) messageLimit() int64 {
	if s.payload > 0 {
		return int64(s.payload)
	}
	return defaultMessage
}

// call is one call that holds bytes of the budget.
type call struct {
	stream grpc.ServerStream
	hold   *batch.Hold
	// pending is set when the read was still running when its time was over. It is closed when the read ends.
	pending <-chan struct{}
}

// receive reads the message and reserves what it needs once it is decoded.
// The caller has batch.BodyTime for the bytes that arrive on its connection while it is read.
func (c *call) receive(m any, limit int64) error {
	message, ok := m.(proto.Message)
	if !ok {
		return c.stream.RecvMsg(m)
	}
	in := &incoming{message: message, hold: c.hold, limit: limit}
	conn := connOf(c.stream.Context())
	before := conn.received()
	allowed := func() time.Duration { return batch.BodyTime(conn.received() - before) }
	if err := c.within(allowed, func() error { return c.stream.RecvMsg(in) }); err != nil {
		return err
	}
	return in.err
}

// within runs f and returns batch.ErrSlowBody when f takes longer than allowed says at that moment.
func (c *call) within(allowed func() time.Duration, f func() error) error {
	started := time.Now()
	done := make(chan error, 1)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		done <- f()
	}()
	timer := time.NewTimer(allowed())
	defer timer.Stop()
	for {
		select {
		case err := <-done:
			return err
		case <-timer.C:
			left := allowed() - time.Since(started)
			if left <= 0 {
				c.pending = ended
				return batch.ErrSlowBody
			}
			timer.Reset(left)
		}
	}
}

// release gives the bytes back. A read that is still running keeps them until it ends.
func (c *call) release() {
	if c.pending == nil {
		c.hold.Release()
		return
	}
	go func() {
		<-c.pending
		c.hold.Release()
	}()
}
