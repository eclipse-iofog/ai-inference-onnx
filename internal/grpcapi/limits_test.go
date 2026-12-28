package grpcapi

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/eclipse-iofog/ai-inference-onnx/api/openinference/v2"
	"github.com/eclipse-iofog/ai-inference-onnx/internal/batch"
	"github.com/eclipse-iofog/ai-inference-onnx/internal/config"
)

const testPayload = 1 << 20

func startLimited(t *testing.T, runner Runner, budget *batch.Budget) openinference.GRPCInferenceServiceClient {
	t.Helper()
	srv := New(disabledChecker(t), func() bool { return true })
	catalog := directoryCatalog{directories: []batch.Directory{addDirectory()}}
	srv.RegisterReads(catalog)
	srv.RegisterInfer(InferConfig{Catalog: catalog, Runner: runner, MaxPayloadBytes: testPayload, Budget: budget})
	return dialServer(t, srv)
}

func wantReleased(t *testing.T, budget *batch.Budget, after string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); budget.Used() != 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d bytes are still held after %s", budget.Used(), after)
		}
	}
}

func TestInferRefusedWhenBusy(t *testing.T) {
	t.Parallel()
	budget := batch.NewBudget(testPayload)
	client := startLimited(t, &spyRunner{reply: threesReply()}, budget)
	other, err := budget.Reserve(1)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.ModelInfer(callCtx(t), addRequest("1", "busy", true))
	assertStatus(t, err, codes.Unavailable, batch.Status(batch.ErrBusy).Message)
	assertLive(t, client, "")
	assertReady(t, client, "", true)
	other.Release()
	assertThrees(t, inferAdd(t, client, "1", "free", true), "free")
	wantReleased(t, budget, "a finished call")
}

func TestManySmallCallsWaitForRoom(t *testing.T) {
	t.Parallel()
	budget := batch.NewBudget(testPayload)
	client := startLimited(t, &spyRunner{reply: threesReply()}, budget)
	const callers = 32
	errs := make(chan error, callers)
	for range callers {
		go func() {
			_, err := client.ModelInfer(callCtx(t), addRequest("1", "many", true))
			errs <- err
		}()
	}
	for range callers {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	wantReleased(t, budget, "all calls")
}

func TestInferGivesBytesBack(t *testing.T) {
	t.Parallel()
	large := addRequest("1", "large", true)
	large.RawInputContents[0] = make([]byte, 2*testPayload)
	unknown := addRequest("1", "unknown", true)
	unknown.ModelName = "missing"
	cases := []struct {
		name   string
		runner *spyRunner
		req    *openinference.ModelInferRequest
		code   codes.Code
	}{
		{name: "too large", runner: &spyRunner{reply: threesReply()}, req: large, code: codes.ResourceExhausted},
		{name: "unknown model", runner: &spyRunner{reply: threesReply()}, req: unknown, code: codes.NotFound},
		{name: "failed run", runner: &spyRunner{err: errors.New("run failed")}, req: addRequest("1", "x", false), code: codes.Internal},
		{name: "full queue", runner: &spyRunner{err: batch.ErrQueueFull}, req: addRequest("1", "x", true), code: codes.Unavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			budget := batch.NewBudget(testPayload)
			_, err := startLimited(t, tc.runner, budget).ModelInfer(callCtx(t), tc.req)
			if status.Code(err) != tc.code {
				t.Fatalf("error %v, want %s", err, tc.code)
			}
			wantReleased(t, budget, tc.name)
		})
	}
}

func TestMessageLimitIsForRequestsOnly(t *testing.T) {
	t.Parallel()
	runner := &spyRunner{reply: &batch.Reply{Outputs: []batch.Tensor{{Name: "y", Shape: []int64{64}, Data: make([]byte, 256)}}}}
	client := startInfer(t, []batch.Directory{wideDirectory()}, runner, 128, nil)
	call := func(bytes int) (*openinference.ModelInferResponse, error) {
		return client.ModelInfer(callCtx(t), &openinference.ModelInferRequest{
			ModelName:        "wide",
			Inputs:           []*openinference.ModelInferRequest_InferInputTensor{{Name: "x", Datatype: "FP32", Shape: []int64{int64(bytes / 4)}}},
			RawInputContents: [][]byte{make([]byte, bytes)},
		})
	}
	resp, err := call(16)
	if err != nil {
		t.Fatalf("reply over the request limit: %v", err)
	}
	if got := len(resp.GetOutputs()[0].GetContents().GetFp32Contents()); got != 64 {
		t.Fatalf("%d values, want 64", got)
	}
	_, err = call(128)
	assertStatus(t, err, codes.ResourceExhausted, "")
	if runner.calls.Load() != 1 {
		t.Fatal("a message over the limit was run")
	}
}

func TestCallerWithoutTokenHoldsNothing(t *testing.T) {
	t.Parallel()
	checker := mustChecker(t, config.Config{AuthMode: config.AuthStatic, AuthStaticToken: "0123456789abcdef0123456789abcdef"}, "")
	budget := batch.NewBudget(testPayload)
	srv := New(checker, func() bool { return true })
	srv.RegisterInfer(InferConfig{MaxPayloadBytes: testPayload, Budget: budget})
	client := dialServer(t, srv)
	// All bytes are taken, so a call that waited for room would answer UNAVAILABLE.
	other, err := budget.Reserve(testPayload)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Release()
	_, err = client.ModelInfer(callCtx(t), addRequest("1", "x", true))
	assertStatus(t, err, codes.Unauthenticated, statusUnauthenticated)
}

func TestLateReadKeepsItsBytesUntilItEnds(t *testing.T) {
	t.Parallel()
	budget := batch.NewBudget(100)
	hold, err := budget.Wait(context.Background(), 100, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	c := &call{hold: hold}
	end := make(chan struct{})
	err = c.within(func() time.Duration { return time.Millisecond }, func() error { <-end; return nil })
	if !errors.Is(err, batch.ErrSlowBody) {
		t.Fatalf("late read: %v", err)
	}
	c.release()
	if budget.Used() != 100 {
		t.Fatalf("%d bytes are held while the read runs", budget.Used())
	}
	close(end)
	wantReleased(t, budget, "the read")
}

func TestShutdownDoesNotWaitForAHandshake(t *testing.T) {
	t.Parallel()
	slot := newHoldSlot()
	t.Cleanup(slot.release)
	srv := New(disabledChecker(t), func() bool { return true })
	catalog := directoryCatalog{directories: []batch.Directory{boxDirectory()}}
	srv.RegisterInfer(InferConfig{Catalog: catalog, Runner: batchRunner{batcher: newBatcher(t, slot, 4, nil)}, MaxPayloadBytes: testPayload})
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(lis) }()
	conn, err := net.Dial("tcp", lis.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	// The server sends its settings first, so a read shows that it took the connection.
	if _, err := conn.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	client, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	running := inferAsync(openinference.NewGRPCInferenceServiceClient(client), boxRequest(0))
	waitEntered(t, slot)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	done := make(chan struct{})
	go func() {
		srv.Shutdown(ctx)
		close(done)
	}()
	// The open call is closed even though the other connection never finished its handshake.
	if err := waitCall(t, running); status.Code(err) != codes.Unavailable {
		t.Fatalf("open call ended with %v", err)
	}
	slot.release()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not return")
	}
}

func TestLateReadGetsMoreTimeWhileBytesArrive(t *testing.T) {
	t.Parallel()
	c := &call{}
	end := make(chan struct{})
	asked := 0
	allowed := func() time.Duration {
		asked++
		if asked == 3 {
			close(end)
			// The read ends now, however late a busy machine sees it.
			return time.Minute
		}
		return time.Duration(asked) * 20 * time.Millisecond
	}
	if err := c.within(allowed, func() error { <-end; return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestDecodedSizeBoundsMessages(t *testing.T) {
	t.Parallel()
	budget := batch.NewBudget(4 * testPayload)
	client := startLimited(t, &spyRunner{reply: threesReply()}, budget)
	manyInputs := &openinference.ModelInferRequest{ModelName: "add", Inputs: make([]*openinference.ModelInferRequest_InferInputTensor, testPayload/4)}
	for i := range manyInputs.Inputs {
		manyInputs.Inputs[i] = &openinference.ModelInferRequest_InferInputTensor{}
	}
	manyValues := addRequest("1", "x", false)
	manyValues.Inputs[0].Contents = &openinference.InferTensorContents{Int64Contents: make([]int64, testPayload/2)}
	for name, req := range map[string]*openinference.ModelInferRequest{"inputs": manyInputs, "values": manyValues} {
		_, err := client.ModelInfer(callCtx(t), req)
		assertStatus(t, err, codes.InvalidArgument, payloadTooLarge)
		wantReleased(t, budget, name)
	}
	// Tensors that fit in the payload limit still run.
	raw := addRequest("1", "raw", true)
	wire, err := proto.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got := decodedSize(wire, raw.ProtoReflect().Descriptor(), 0); got < int64(proto.Size(raw)) || got > int64(proto.Size(raw))+8*messageCost {
		t.Fatalf("a raw message of %d bytes counts %d", proto.Size(raw), got)
	}
	assertThrees(t, inferAdd(t, client, "1", "typed", false), "typed")
}

func TestShutdownClosesOpenCalls(t *testing.T) {
	t.Parallel()
	slot := newHoldSlot()
	t.Cleanup(slot.release)
	srv := New(disabledChecker(t), func() bool { return true })
	catalog := directoryCatalog{directories: []batch.Directory{boxDirectory()}}
	srv.RegisterInfer(InferConfig{Catalog: catalog, Runner: batchRunner{batcher: newBatcher(t, slot, 4, nil)}, MaxPayloadBytes: testPayload})
	running := inferAsync(dialServer(t, srv), boxRequest(0))
	waitEntered(t, slot)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	done := make(chan struct{})
	go func() {
		srv.Shutdown(ctx)
		close(done)
	}()
	if err := waitCall(t, running); status.Code(err) != codes.Unavailable {
		t.Fatalf("open call ended with %v", err)
	}
	slot.release()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("shutdown did not return")
	}
}
