//go:build cgo

package session

import (
	"bytes"
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/eclipse-iofog/ai-inference-onnx/internal/testmodel"
)

func testDatatypes(t *testing.T) {
	half := []byte{0x00, 0x3c, 0x00, 0x40, 0x00, 0x42, 0x00, 0xc4}
	text := []byte("\x02\x00\x00\x00hi\x00\x00\x00\x00\x06\x00\x00\x00gr\xc3\xbc\xc3\x9f\x01\x00\x00\x00\xff")
	cases := []struct {
		name   string
		model  []byte
		wire   string
		data   []byte
		warmed bool
	}{
		{"fp16", testmodel.Identity(testmodel.Float16, 2, 2), "FP16", half, true},
		{"fp16-batch", testmodel.Identity(testmodel.Float16, -1, 2), "FP16", half, true},
		{"fp16-dynamic", testmodel.Identity(testmodel.Float16, -1, -1), "FP16", half, false},
		{"bf16", testmodel.Identity(testmodel.BFloat16, 2, 2), "BF16", half, true},
		{"text", testmodel.Identity(testmodel.String, 2, 2), "BYTES", text, false},
		{"text-dynamic", testmodel.Identity(testmodel.String, -1, -1), "BYTES", text, false},
	}
	root := t.TempDir()
	for _, tc := range cases {
		writeFile(t, filepath.Join(root, tc.name, "model.onnx"), tc.model)
	}
	repo := loadRoots(t, root, t.TempDir(), "")
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			model := findModel(t, repo, tc.name)
			if model.State != Ready {
				t.Fatalf("state %s reason %q", model.State, model.Reason)
			}
			if got := oneVersion(t, model).Warmed; got != tc.warmed {
				t.Fatalf("warmed %v, want %v", got, tc.warmed)
			}
			// The second copy starts at an odd address, so the run has to copy it.
			odd := append([]byte{0}, tc.data...)[1:]
			for _, data := range [][]byte{tc.data, odd} {
				outputs, err := repo.Run(context.Background(), tc.name, "", []Input{{Name: "x", Shape: []int64{2, 2}, Data: data}})
				if err != nil {
					t.Fatal(err)
				}
				if len(outputs) != 1 || outputs[0].Datatype != tc.wire || !slices.Equal(outputs[0].Shape, []int64{2, 2}) || !bytes.Equal(outputs[0].Buffer.Data, tc.data) {
					t.Fatalf("outputs %+v", outputs)
				}
				repo.Release(outputs[0])
			}
		})
	}
	t.Run("no elements", func(t *testing.T) {
		for _, name := range []string{"fp16-dynamic", "text-dynamic"} {
			outputs, err := repo.Run(context.Background(), name, "", []Input{{Name: "x", Shape: []int64{0, 2}}})
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if len(outputs) != 1 || len(outputs[0].Buffer.Data) != 0 || !slices.Equal(outputs[0].Shape, []int64{0, 2}) {
				t.Fatalf("%s: outputs %+v", name, outputs)
			}
		}
	})
	t.Run("malformed text", func(t *testing.T) {
		for _, data := range []string{"", "\x01\x00", "\x05\x00\x00\x00hi", "\x02\x00\x00\x00hi", string(text) + "\x00\x00\x00\x00"} {
			if _, err := repo.Run(context.Background(), "text", "", []Input{{Name: "x", Shape: []int64{2, 2}, Data: []byte(data)}}); err == nil {
				t.Fatalf("%q was accepted", data)
			}
		}
	})
}

func testUnsupportedDatatypes(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "sequence", "model.onnx"), testmodel.Sequence(testmodel.Float32, -1, -1))
	repo := loadRoots(t, root, t.TempDir(), "")
	assertUnavailable(t, repo, "sequence", `output "y" has an element type that the engine does not support`)
}
