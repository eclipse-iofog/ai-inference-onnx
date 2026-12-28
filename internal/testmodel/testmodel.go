// Package testmodel builds small ONNX models for tests.
package testmodel

import (
	"strconv"

	"google.golang.org/protobuf/encoding/protowire"
)

// ONNX element types.
const (
	Float32  = 1
	String   = 8
	Float16  = 10
	BFloat16 = 16
)

// Identity is a model that returns its input x as y. A negative dimension is dynamic.
func Identity(element uint64, shape ...int64) []byte {
	return model("Identity", tensorType(element, shape), tensorType(element, shape))
}

// Sequence is a model that returns its input x as a sequence of one tensor.
func Sequence(element uint64, shape ...int64) []byte {
	in := tensorType(element, shape)
	return model("SequenceConstruct", in, message(nil, 4, message(nil, 1, in)))
}

func model(op string, in, out []byte) []byte {
	node := message(nil, 1, []byte("x"))
	node = message(node, 2, []byte("y"))
	node = message(node, 4, []byte(op))
	graph := message(nil, 1, node)
	graph = message(graph, 2, []byte("graph"))
	graph = message(graph, 11, valueInfo("x", in))
	graph = message(graph, 12, valueInfo("y", out))
	b := number(nil, 1, 8)
	b = message(b, 7, graph)
	return message(b, 8, number(nil, 2, 17))
}

func valueInfo(name string, kind []byte) []byte {
	return message(message(nil, 1, []byte(name)), 2, kind)
}

func tensorType(element uint64, shape []int64) []byte {
	var dims []byte
	for i, n := range shape {
		var dim []byte
		if n < 0 {
			dim = message(nil, 2, []byte("d"+strconv.Itoa(i)))
		} else {
			dim = number(nil, 1, uint64(n))
		}
		dims = message(dims, 1, dim)
	}
	return message(nil, 1, message(number(nil, 1, element), 2, dims))
}

func message(b []byte, field protowire.Number, value []byte) []byte {
	return protowire.AppendBytes(protowire.AppendTag(b, field, protowire.BytesType), value)
}

func number(b []byte, field protowire.Number, value uint64) []byte {
	return protowire.AppendVarint(protowire.AppendTag(b, field, protowire.VarintType), value)
}
