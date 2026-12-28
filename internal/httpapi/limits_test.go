package httpapi

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/eclipse-iofog/ai-inference-onnx/internal/batch"
)

func limitedServer(t *testing.T, runner Runner, ceiling int, budget *batch.Budget) *Server {
	t.Helper()
	srv := New(disabledChecker(t), func() bool { return true })
	catalog := directoryCatalog{directories: []batch.Directory{addDirectory()}}
	srv.RegisterReads(catalog)
	srv.RegisterInfer(InferConfig{Catalog: catalog, Runner: runner, MaxPayloadBytes: ceiling, Budget: budget})
	return srv
}

func wantReleased(t *testing.T, budget *batch.Budget, after string) {
	t.Helper()
	if used := budget.Used(); used != 0 {
		t.Fatalf("%d bytes are still held after %s", used, after)
	}
}

// untouchedBody fails the test when it is read.
type untouchedBody struct{ t *testing.T }

func (b untouchedBody) Read([]byte) (int, error) {
	b.t.Error("the body of a refused request was read")
	return 0, io.EOF
}

func TestInferRefusedWhenBusy(t *testing.T) {
	t.Parallel()
	runner := &spyRunner{reply: threesReply()}
	budget := batch.NewBudget(1 << 20)
	srv := limitedServer(t, runner, 1<<20, budget)
	other, err := budget.Reserve(1 << 20)
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v2/models/add/infer", untouchedBody{t})
	req.ContentLength = 100
	req.Header.Set("Expect", "100-continue")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	assertErrorText(t, rec, http.StatusServiceUnavailable, batch.Status(batch.ErrBusy).Message)
	if rec.Header().Get("Retry-After") != "1" {
		t.Fatalf("Retry-After %q", rec.Header().Get("Retry-After"))
	}
	assertEmpty(t, call(t, srv, http.MethodGet, "/v2/health/live", ""), http.StatusOK)
	metadataAt(t, srv, "/v2/models/add")
	indexAt(t, srv, `{}`)

	other.Release()
	assertThreesJSON(t, "/v2/models/add/infer", postInfer(t, srv, "/v2/models/add/infer", []byte(addJSON("free")), nil), "free")
	wantReleased(t, budget, "a finished call")
}

func TestInferGivesBytesBack(t *testing.T) {
	t.Parallel()
	const path = "/v2/models/add/infer"
	good := []byte(addJSON("x"))
	cases := []struct {
		name   string
		runner *spyRunner
		body   io.Reader
		header string
		status int
	}{
		{name: "invalid JSON", runner: &spyRunner{reply: threesReply()}, body: bytes.NewReader([]byte("{")), status: http.StatusBadRequest},
		{name: "invalid header", runner: &spyRunner{reply: threesReply()}, body: bytes.NewReader(good), header: "x", status: http.StatusBadRequest},
		{name: "failed run", runner: &spyRunner{err: errors.New("run failed")}, body: bytes.NewReader(good), status: http.StatusInternalServerError},
		{name: "full queue", runner: &spyRunner{err: batch.ErrQueueFull}, body: bytes.NewReader(good), status: http.StatusServiceUnavailable},
		{name: "no outputs", runner: &spyRunner{}, body: bytes.NewReader(good), status: http.StatusInternalServerError},
		{name: "broken body", runner: &spyRunner{reply: threesReply()}, body: &failingBody{first: good[:5], err: io.ErrUnexpectedEOF}, status: http.StatusInternalServerError},
		{name: "slow body", runner: &spyRunner{reply: threesReply()}, body: &failingBody{first: good[:5], err: os.ErrDeadlineExceeded}, status: http.StatusRequestTimeout},
		{name: "too large without a length", runner: &spyRunner{reply: threesReply()}, body: io.MultiReader(bytes.NewReader(make([]byte, 5<<20))), status: http.StatusBadRequest},
		{name: "without a length", runner: &spyRunner{reply: threesReply()}, body: io.MultiReader(bytes.NewReader(good)), status: http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			budget := batch.NewBudget(16 << 20)
			srv := limitedServer(t, tc.runner, 4<<20, budget)
			req := httptest.NewRequest(http.MethodPost, path, tc.body)
			if tc.header != "" {
				req.Header.Set(headerContentLength, tc.header)
			}
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("status %d body %s, want %d", rec.Code, rec.Body.String(), tc.status)
			}
			wantReleased(t, budget, tc.name)
		})
	}
}

// failingBody returns first and then err.
type failingBody struct {
	first []byte
	err   error
}

func (b *failingBody) Read(p []byte) (int, error) {
	if len(b.first) == 0 {
		return 0, b.err
	}
	n := copy(p, b.first)
	b.first = b.first[n:]
	return n, nil
}

func TestReadPayloadWithoutALengthReservesInSteps(t *testing.T) {
	t.Parallel()
	const size = 3<<20 + 17
	want := bytes.Repeat([]byte("abc"), size/3+1)[:size]
	budget := batch.NewBudget(size * 2)
	hold := budget.Hold()
	req := httptest.NewRequest(http.MethodPost, "/", io.MultiReader(bytes.NewReader(want)))
	got, err := readPayload(httptest.NewRecorder(), req, size, hold)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("read %d bytes that differ from the %d sent", len(got), len(want))
	}
	if used := budget.Used(); used < size || used > size+1 {
		t.Fatalf("%d bytes are held for %d", used, size)
	}
	hold.Release()

	small := batch.NewBudget(2 << 20)
	other, err := small.Reserve(1)
	if err != nil {
		t.Fatal(err)
	}
	hold = small.Hold()
	req = httptest.NewRequest(http.MethodPost, "/", io.MultiReader(bytes.NewReader(want)))
	if _, err := readPayload(httptest.NewRecorder(), req, size, hold); !errors.Is(err, batch.ErrBusy) {
		t.Fatalf("a body that outgrows the limit: %v", err)
	}
	hold.Release()
	other.Release()
	wantReleased(t, small, "a refused body")
}

// deadlineWriter records the read deadlines a handler sets.
type deadlineWriter struct {
	*httptest.ResponseRecorder
	reads []time.Time
}

func (w *deadlineWriter) SetReadDeadline(at time.Time) error {
	w.reads = append(w.reads, at)
	return nil
}

func TestReadPayloadMovesTheDeadline(t *testing.T) {
	t.Parallel()
	const step = 1 << 20
	w := &deadlineWriter{ResponseRecorder: httptest.NewRecorder()}
	req := httptest.NewRequest(http.MethodPost, "/", io.MultiReader(bytes.NewReader(make([]byte, step)), bytes.NewReader(make([]byte, step))))
	req.ContentLength = 2 * step
	if _, err := readPayload(w, req, 2*step, nil); err != nil {
		t.Fatal(err)
	}
	if len(w.reads) != 3 {
		t.Fatalf("%d deadlines", len(w.reads))
	}
	if w.reads[1].Before(w.reads[0]) {
		t.Fatalf("the deadline moved from %s to %s", w.reads[0], w.reads[1])
	}
	if !w.reads[2].IsZero() {
		t.Fatal("the deadline stays after the body has arrived")
	}

	w = &deadlineWriter{ResponseRecorder: httptest.NewRecorder()}
	req = httptest.NewRequest(http.MethodPost, "/", &failingBody{err: os.ErrDeadlineExceeded})
	if _, err := readPayload(w, req, step, nil); !errors.Is(err, batch.ErrSlowBody) {
		t.Fatalf("a late body: %v", err)
	}
	if last := w.reads[len(w.reads)-1]; last.IsZero() {
		t.Fatal("the deadline was removed after a late body")
	}
}

func TestBodyDeadline(t *testing.T) {
	t.Parallel()
	start := time.Now()
	cases := []struct {
		received int64
		at, want time.Duration
	}{
		{received: 0, at: 0, want: 10 * time.Second},
		{received: 0, at: 4 * time.Second, want: 10 * time.Second},
		{received: 1 << 20, at: 4 * time.Second, want: 14 * time.Second},
		{received: 1 << 20, at: 20 * time.Second, want: 26 * time.Second},
	}
	for _, tc := range cases {
		body := timedBody{started: start, received: tc.received}
		if got := body.deadline(start.Add(tc.at)).Sub(start); got != tc.want {
			t.Errorf("%d bytes after %s: deadline %s, want %s", tc.received, tc.at, got, tc.want)
		}
	}
}

func TestBusyAnswerReachesAClientThatSendsFirst(t *testing.T) {
	t.Parallel()
	const size = 8 << 20
	budget := batch.NewBudget(size)
	other, err := budget.Reserve(1)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Release()
	ts := httptest.NewServer(limitedServer(t, &spyRunner{}, size, budget))
	t.Cleanup(ts.Close)
	conn, err := net.Dial("tcp", ts.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	head := "POST /v2/models/add/infer HTTP/1.1\r\nHost: x\r\nContent-Length: " + strconv.Itoa(size) + "\r\n\r\n"
	if _, err := conn.Write(append([]byte(head), make([]byte, size)...)); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") != "1" {
		t.Fatalf("status %d Retry-After %q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
}

func TestInferKeepsTheConnection(t *testing.T) {
	t.Parallel()
	budget := batch.NewBudget(1 << 20)
	ts := httptest.NewUnstartedServer(limitedServer(t, &spyRunner{reply: threesReply()}, 1<<20, budget))
	ts.Config.ReadTimeout = 200 * time.Millisecond
	ts.Start()
	t.Cleanup(ts.Close)
	body := []byte(addJSON("again"))
	for range 3 {
		resp, err := ts.Client().Post(ts.URL+"/v2/models/add/infer", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if err := resp.Body.Close(); err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Length") != strconv.Itoa(len(got)) {
			t.Fatalf("status %d length %q body %s", resp.StatusCode, resp.Header.Get("Content-Length"), got)
		}
	}
}

func TestIndexBodyIsBounded(t *testing.T) {
	t.Parallel()
	srv := limitedServer(t, &spyRunner{}, 1<<20, nil)
	large := `{"ready":true` + string(bytes.Repeat([]byte(" "), maxIndexBody)) + `}`
	assertIndexError(t, srv, large)
}
