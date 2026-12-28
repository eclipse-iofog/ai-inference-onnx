//go:build cgo

package main

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/eclipse-iofog/ai-inference-onnx/api/openinference/v2"
	"github.com/eclipse-iofog/ai-inference-onnx/internal/testmodel"
)

func TestRuntimeHalfAndTextTensors(t *testing.T) {
	t.Parallel()
	requireRuntime(t)

	ports := pickPorts(t)
	models := t.TempDir()
	for name, data := range map[string][]byte{
		"half": testmodel.Identity(testmodel.Float16, -1, 2),
		"text": testmodel.Identity(testmodel.String, -1, 2),
	} {
		if err := os.MkdirAll(filepath.Join(models, name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(models, name, "model.onnx"), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	config := "max_batch_size: 8\ndynamic_batching { max_queue_delay_microseconds: 20000 }\n"
	if err := os.WriteFile(filepath.Join(models, "text", "config.pbtxt"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	proc := startCgoProcess(t, runtimeEnv(t, ports, map[string]string{
		"AUTH_MODE":      "disabled",
		"MODELS_PATH":    models,
		"KNOWLEDGE_PATH": t.TempDir(),
		"LOG_LEVEL":      "debug",
		"QUEUE_CAPACITY": "64",
	}))
	t.Cleanup(proc.kill)
	waitStatus(t, ports.http, "/v2/models/half/ready", http.StatusOK, 20*time.Second)
	waitStatus(t, ports.http, "/v2/models/text/ready", http.StatusOK, 20*time.Second)

	half := []byte{0x00, 0x3c, 0x00, 0xc0}
	header := `{"inputs":[{"name":"x","datatype":"FP16","shape":[1,2],"parameters":{"binary_data_size":4}}]}`
	status, hdr, body := postInfer(t, ports.http, "/v2/models/half/infer", append([]byte(header), half...),
		map[string]string{"Inference-Header-Content-Length": strconv.Itoa(len(header))})
	if status != http.StatusOK || hdr.Get("Content-Type") != "application/octet-stream" || !bytes.HasSuffix(body, append([]byte("}"), half...)) {
		t.Fatalf("half %d %q", status, body)
	}

	status, _, body = postInfer(t, ports.http, "/v2/models/text/infer",
		[]byte(`{"inputs":[{"name":"x","datatype":"BYTES","shape":[1,2],"data":["grüße",""]}]}`), nil)
	if status != http.StatusOK || !strings.Contains(string(body), `"data":["grüße",""]`) {
		t.Fatalf("text %d %s", status, body)
	}
	status, _, body = postInfer(t, ports.http, "/v2/models/text/infer",
		[]byte(`{"inputs":[{"name":"x","datatype":"BYTES","shape":[1,2],"data":["a\u0000b",""]}]}`), nil)
	if status != http.StatusBadRequest || !strings.Contains(string(body), "zero byte") {
		t.Fatalf("zero byte %d %s", status, body)
	}

	conn, err := grpc.NewClient(hostPort(ports.grpc), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client := openinference.NewGRPCInferenceServiceClient(conn)
	resp, err := client.ModelInfer(ctx, &openinference.ModelInferRequest{
		ModelName:        "half",
		Inputs:           []*openinference.ModelInferRequest_InferInputTensor{{Name: "x", Datatype: "FP16", Shape: []int64{1, 2}}},
		RawInputContents: [][]byte{half},
	})
	if err != nil || len(resp.GetRawOutputContents()) != 1 || !bytes.Equal(resp.GetRawOutputContents()[0], half) {
		t.Fatalf("half %v %v", resp, err)
	}
	resp, err = client.ModelInfer(ctx, &openinference.ModelInferRequest{
		ModelName: "text",
		Inputs: []*openinference.ModelInferRequest_InferInputTensor{{
			Name: "x", Datatype: "BYTES", Shape: []int64{1, 2},
			Contents: &openinference.InferTensorContents{BytesContents: [][]byte{[]byte("one"), {0xff}}},
		}},
	})
	if err != nil || len(resp.GetOutputs()) != 1 {
		t.Fatalf("text %v %v", resp, err)
	}
	if got := resp.GetOutputs()[0].GetContents().GetBytesContents(); len(got) != 2 || string(got[0]) != "one" || string(got[1]) != "\xff" {
		t.Fatalf("text %q", got)
	}
	assertStackedText(t, ports.http)
	stopProcess(t, proc)
	if !regexp.MustCompile(`"requests":[2-8],`).MatchString(proc.output()) {
		t.Fatal("no run had more than one caller")
	}
}

// assertStackedText sends texts of different lengths at the same time. Each caller must get its own text back.
func assertStackedText(t *testing.T, port int) {
	t.Helper()
	var callers sync.WaitGroup
	for i := range 32 {
		callers.Go(func() {
			text := strings.Repeat(string(rune('a'+i%26)), i)
			status, _, body := postInfer(t, port, "/v2/models/text/infer",
				[]byte(`{"inputs":[{"name":"x","datatype":"BYTES","shape":[1,2],"data":["`+text+`","`+strconv.Itoa(i)+`"]}]}`), nil)
			if status != http.StatusOK || !strings.Contains(string(body), `"data":["`+text+`","`+strconv.Itoa(i)+`"]`) {
				t.Errorf("caller %d: %d %s", i, status, body)
			}
		})
	}
	callers.Wait()
}
