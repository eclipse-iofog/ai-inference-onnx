package grpcapi

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"github.com/eclipse-iofog/ai-inference-onnx/api/openinference/v2"
	"github.com/eclipse-iofog/ai-inference-onnx/internal/batch"
)

// pausedConn is a client connection that stops reading while its gate is held.
type pausedConn struct {
	net.Conn
	gate *sync.RWMutex
}

func (c pausedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.gate.RLock()
	defer c.gate.RUnlock()
	return n, err
}

type replyServer struct {
	conn  *grpc.ClientConn
	gate  sync.RWMutex
	dials atomic.Int32
}

// startReplies serves replies of size bytes on TCP. The client buffers at most 64 KiB of a call.
func startReplies(t *testing.T, size int, replyTime func(int64) time.Duration, wait time.Duration) *replyServer {
	t.Helper()
	srv := New(disabledChecker(t), func() bool { return true })
	catalog := directoryCatalog{directories: []batch.Directory{addDirectory()}}
	reply := &batch.Reply{Outputs: []batch.Tensor{{Name: "C", Shape: []int64{int64(size / 4)}, Data: make([]byte, size)}}}
	srv.RegisterInfer(InferConfig{Catalog: catalog, Runner: &spyRunner{reply: reply}, MaxPayloadBytes: testPayload})
	srv.replyTime, srv.writeWait = replyTime, wait
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	out := &replyServer{}
	out.conn, err = grpc.NewClient("passthrough:///"+lis.Addr().String(),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithStaticStreamWindowSize(64<<10),
		grpc.WithStaticConnWindowSize(64<<20),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(1<<30)),
		grpc.WithContextDialer(func(_ context.Context, addr string) (net.Conn, error) {
			out.dials.Add(1)
			conn, err := net.Dial("tcp", addr)
			if tcp, ok := conn.(*net.TCPConn); ok {
				_ = tcp.SetReadBuffer(64 << 10)
			}
			return pausedConn{Conn: conn, gate: &out.gate}, err
		}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = out.conn.Close() })
	return out
}

// openInfer sends one infer call and does not read its reply.
func (r *replyServer) openInfer(t *testing.T) grpc.ClientStream {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	stream, err := r.conn.NewStream(ctx, &grpc.StreamDesc{}, openinference.GRPCInferenceService_ModelInfer_FullMethodName)
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.SendMsg(addRequest("1", "x", true)); err != nil {
		t.Fatal(err)
	}
	if err := stream.CloseSend(); err != nil {
		t.Fatal(err)
	}
	return stream
}

func fixedTime(d time.Duration) func(int64) time.Duration {
	return func(int64) time.Duration { return d }
}

func TestUnreadReplyClosesTheConnection(t *testing.T) {
	t.Parallel()
	server := startReplies(t, 1<<20, fixedTime(200*time.Millisecond), time.Minute)
	stream := server.openInfer(t)
	if _, err := stream.Header(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	err := stream.RecvMsg(&openinference.ModelInferResponse{})
	if status.Code(err) != codes.Unavailable {
		t.Fatalf("a reply that nobody read for a second ended with %v", err)
	}
}

func TestBlockedConnectionIsClosed(t *testing.T) {
	t.Parallel()
	// The reply is larger than the buffers of the system, so the server cannot write all of it.
	server := startReplies(t, 12<<20, fixedTime(time.Minute), 200*time.Millisecond)
	client := openinference.NewGRPCInferenceServiceClient(server.conn)
	if _, err := client.ServerLive(callCtx(t), &openinference.ServerLiveRequest{}); err != nil {
		t.Fatal(err)
	}
	stream := server.openInfer(t)
	go func() {
		if _, err := stream.Header(); err == nil {
			server.gate.Lock()
			time.Sleep(time.Second)
			server.gate.Unlock()
		}
	}()
	time.Sleep(500 * time.Millisecond)
	err := stream.RecvMsg(&openinference.ModelInferResponse{})
	if status.Code(err) != codes.Unavailable {
		t.Fatalf("a blocked connection ended with %v", err)
	}
}

func TestSlowReaderGetsItsReply(t *testing.T) {
	t.Parallel()
	const size = 4 << 20
	// Each 64 KiB that the caller takes gives it more time, so the limit moves with it.
	server := startReplies(t, size, func(n int64) time.Duration {
		return 500*time.Millisecond + time.Duration(n>>16)*500*time.Millisecond
	}, time.Minute)
	stream := server.openInfer(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 40 {
			server.gate.Lock()
			time.Sleep(20 * time.Millisecond)
			server.gate.Unlock()
			time.Sleep(time.Millisecond)
		}
	}()
	var reply openinference.ModelInferResponse
	if err := stream.RecvMsg(&reply); err != nil {
		t.Fatal(err)
	}
	if len(reply.GetRawOutputContents()) != 0 || len(reply.GetOutputs()) != 1 || len(reply.GetOutputs()[0].GetContents().GetFp32Contents()) != size/4 {
		t.Fatal("the reply is not complete")
	}
	<-done
}

// TestReadRepliesKeepTheConnection fails when the limit of a reply that was read still runs.
func TestReadRepliesKeepTheConnection(t *testing.T) {
	t.Parallel()
	server := startReplies(t, 256<<10, fixedTime(time.Second), time.Minute)
	client := openinference.NewGRPCInferenceServiceClient(server.conn)
	for range 3 {
		if _, err := client.ModelInfer(callCtx(t), addRequest("1", "x", true)); err != nil {
			t.Fatal(err)
		}
		// A small reply has its own way to be noticed.
		if _, err := client.ServerLive(callCtx(t), &openinference.ServerLiveRequest{}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(1100 * time.Millisecond)
	}
	if n := server.dials.Load(); n != 1 {
		t.Fatalf("the client connected %d times", n)
	}
}

// TestUnreadReplyAmongReadOnes has a caller that keeps its connection busy and leaves one reply unread.
func TestUnreadReplyAmongReadOnes(t *testing.T) {
	t.Parallel()
	const size = 128 << 10
	// The limit is far away while the bytes of other replies count without end.
	server := startReplies(t, size, func(n int64) time.Duration {
		return 200*time.Millisecond + time.Duration(n>>20)*20*time.Millisecond
	}, time.Minute)
	stream := server.openInfer(t)
	client := openinference.NewGRPCInferenceServiceClient(server.conn)
	for deadline := time.Now().Add(30 * time.Second); server.dials.Load() == 1; {
		if time.Now().After(deadline) {
			t.Fatal("the connection stayed open")
		}
		_, _ = client.ModelInfer(callCtx(t), addRequest("1", "x", true))
	}
	if err := stream.RecvMsg(&openinference.ModelInferResponse{}); status.Code(err) != codes.Unavailable {
		t.Fatalf("the unread reply ended with %v", err)
	}
}

// TestCancelledCallsKeepTheConnection ends calls while their reply is handed over.
func TestCancelledCallsKeepTheConnection(t *testing.T) {
	t.Parallel()
	server := startReplies(t, 8<<10, fixedTime(time.Second), time.Minute)
	client := openinference.NewGRPCInferenceServiceClient(server.conn)
	var group sync.WaitGroup
	stop := time.Now().Add(3 * time.Second)
	for worker := range 16 {
		group.Go(func() {
			for i := 0; time.Now().Before(stop); i++ {
				ctx, cancel := context.WithTimeout(context.Background(), time.Duration((i*37+worker*101)%4000)*time.Microsecond)
				_, _ = client.ModelInfer(ctx, addRequest("1", "x", true))
				cancel()
			}
		})
	}
	group.Wait()
	time.Sleep(1200 * time.Millisecond)
	if _, err := client.ServerLive(callCtx(t), &openinference.ServerLiveRequest{}); err != nil {
		t.Fatal(err)
	}
	if n := server.dials.Load(); n != 1 {
		t.Fatalf("the client connected %d times", n)
	}
}

// deadlineConn records the write deadline of a connection.
type deadlineConn struct {
	net.Conn
	deadline time.Time
}

func (c *deadlineConn) SetWriteDeadline(t time.Time) error { c.deadline = t; return nil }
func (*deadlineConn) Write(p []byte) (int, error)          { return len(p), nil }

func TestWriteKeepsAnEarlierDeadline(t *testing.T) {
	t.Parallel()
	inner := &deadlineConn{}
	conn := &trackedConn{Conn: inner, owner: trackListener(nil, time.Minute, func() {})}
	early := time.Now().Add(time.Second)
	for _, limit := range []time.Time{early, {}} {
		_ = conn.SetWriteDeadline(limit)
		if _, err := conn.Write([]byte("x")); err != nil {
			t.Fatal(err)
		}
		if got := inner.deadline.Equal(early); got == limit.IsZero() || inner.deadline.IsZero() {
			t.Fatalf("limit %v gave %v", limit, inner.deadline)
		}
	}
}
