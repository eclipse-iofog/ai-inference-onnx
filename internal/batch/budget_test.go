package batch

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func reserve(t *testing.T, b *Budget, n int64) *Hold {
	t.Helper()
	h, err := b.Reserve(n)
	if err != nil {
		t.Fatalf("reserve %d with %d used: %v", n, b.Used(), err)
	}
	return h
}

func wantUsed(t *testing.T, b *Budget, want int64) {
	t.Helper()
	if got := b.Used(); got != want {
		t.Fatalf("used %d, want %d", got, want)
	}
}

func TestBudgetReserveGrowShrinkRelease(t *testing.T) {
	t.Parallel()
	b := NewBudget(100)
	first := reserve(t, b, 60)
	if _, err := b.Reserve(41); !errors.Is(err, ErrBusy) {
		t.Fatalf("reserve past the limit: %v", err)
	}
	second := reserve(t, b, 40)
	wantUsed(t, b, 100)
	if err := first.Grow(61); !errors.Is(err, ErrBusy) {
		t.Fatalf("grow past the limit: %v", err)
	}
	wantUsed(t, b, 100)
	second.Shrink(10)
	wantUsed(t, b, 70)
	if err := first.Grow(90); err != nil {
		t.Fatal(err)
	}
	if err := first.Grow(5); err != nil {
		t.Fatal(err)
	}
	wantUsed(t, b, 100)
	first.Release()
	first.Release()
	wantUsed(t, b, 10)
	second.Release()
	wantUsed(t, b, 0)
}

func TestBudgetLargeRequestRunsAlone(t *testing.T) {
	t.Parallel()
	b := NewBudget(100)
	small := reserve(t, b, 1)
	if _, err := b.Reserve(1000); !errors.Is(err, ErrBusy) {
		t.Fatalf("large request beside another: %v", err)
	}
	small.Release()
	large := reserve(t, b, 1000)
	wantUsed(t, b, 100)
	if err := large.Grow(5000); err != nil {
		t.Fatal(err)
	}
	large.Shrink(30)
	wantUsed(t, b, 30)
	large.Release()
	wantUsed(t, b, 0)
}

func TestBudgetNilHasNoLimit(t *testing.T) {
	t.Parallel()
	var b *Budget
	h := reserve(t, b, 1<<60)
	if err := h.Grow(1 << 61); err != nil {
		t.Fatal(err)
	}
	h.Release()
	waited, err := b.Wait(context.Background(), 1<<60, time.Nanosecond)
	if err != nil {
		t.Fatal(err)
	}
	waited.Release()
	var none *Hold
	if err := none.Grow(1); err != nil {
		t.Fatal(err)
	}
	none.Release()
	wantUsed(t, b, 0)
}

// waitQueued returns once n callers wait for bytes.
func waitQueued(t *testing.T, b *Budget, n int) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		b.mu.Lock()
		got := b.waiters.Len()
		b.mu.Unlock()
		if got == n {
			return
		}
	}
	t.Fatalf("%d callers never waited", n)
}

func TestBudgetWaitServesInOrder(t *testing.T) {
	t.Parallel()
	b := NewBudget(100)
	holder := reserve(t, b, 80)
	type result struct {
		name string
		hold *Hold
		err  error
	}
	got := make(chan result, 2)
	wait := func(name string, n int64) {
		h, err := b.Wait(context.Background(), n, time.Minute)
		got <- result{name, h, err}
	}
	go wait("large", 90)
	waitQueued(t, b, 1)
	// The small one would fit now, and does not pass the large one.
	go wait("small", 20)
	waitQueued(t, b, 2)
	holder.Release()
	first := <-got
	if first.err != nil || first.name != "large" {
		t.Fatalf("first %+v", first)
	}
	first.hold.Release()
	second := <-got
	if second.err != nil || second.name != "small" {
		t.Fatalf("second %+v", second)
	}
	second.hold.Release()
	wantUsed(t, b, 0)
}

func TestBudgetWaitEnds(t *testing.T) {
	t.Parallel()
	b := NewBudget(100)
	holder := reserve(t, b, 50)
	if _, err := b.Wait(context.Background(), 60, time.Millisecond); !errors.Is(err, ErrBusy) {
		t.Fatalf("wait past its time: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.Wait(ctx, 60, time.Minute); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled wait: %v", err)
	}
	waitQueued(t, b, 0)
	holder.Release()
	wantUsed(t, b, 0)
}

func TestBudgetCollectsWhatRequestsLeave(t *testing.T) {
	t.Parallel()
	const mib = 1 << 20
	b := NewBudget(128 * mib)
	runs := 0
	b.collect = func() { runs++ }
	want := func(n int, when string) {
		t.Helper()
		if runs != n {
			t.Fatalf("%d collections after %s, want %d", runs, when, n)
		}
	}
	hold := reserve(t, b, 120*mib)
	b.Discard(24 * mib)
	want(0, "24 MiB beside 120 MiB")
	b.Discard(1)
	want(1, "one byte more")
	hold.Release()
	want(1, "a release")
	hold = reserve(t, b, 24*mib)
	want(1, "a small request beside what the large one left")
	if err := hold.Grow(25 * mib); err != nil {
		t.Fatal(err)
	}
	want(2, "a request that does not fit beside it")
	// Lowering a reservation to the real size leaves nothing behind.
	hold.Shrink(1)
	other := reserve(t, b, 127*mib)
	want(2, "a lowered reservation")
	other.Release()
	hold.Release()
}

func TestDecodeHeldCountsJSON(t *testing.T) {
	t.Parallel()
	sig := Signature{Inputs: []TensorSpec{{Name: "x", Datatype: TypeFP64, Shape: []int64{-1}}}}
	body := []byte(`{"inputs":[{"name":"x","datatype":"FP64","shape":[100],"data":[` + strings.Repeat("0,", 99) + `0]}]}`)
	size := int64(len(body))
	need := size*jsonCost + 100*8

	exact := NewBudget(int(need) + 1)
	hold := reserve(t, exact, size)
	if _, err := DecodeHeld(sig, body, NoHeaderLength, hold); err != nil {
		t.Fatal(err)
	}
	wantUsed(t, exact, need)
	hold.Release()
	wantUsed(t, exact, 0)

	// Another caller holds one byte too many, first for the tensor and then for the text.
	for _, limit := range []int64{need, size * 2} {
		b := NewBudget(int(limit))
		other := reserve(t, b, 1)
		hold := reserve(t, b, size)
		if _, err := DecodeHeld(sig, body, NoHeaderLength, hold); !errors.Is(err, ErrBusy) {
			t.Fatalf("limit %d: %v", limit, err)
		}
		hold.Release()
		other.Release()
		wantUsed(t, b, 0)
	}
}

func TestBusyAndSlowBodyStatus(t *testing.T) {
	t.Parallel()
	busy := Status(ErrBusy)
	if busy.HTTP != 503 || busy.GRPC.String() != "Unavailable" || busy.RetryAfter != 1 || busy.ErrorKind != "busy" {
		t.Fatalf("busy %+v", busy)
	}
	slow := Status(ErrSlowBody)
	if slow.HTTP != 408 || slow.GRPC.String() != "DeadlineExceeded" || slow.RetryAfter != 0 || slow.ErrorKind != "slow_body" {
		t.Fatalf("slow body %+v", slow)
	}
	if BodyTime(0) != 10*time.Second || BodyTime(1<<20) != 26*time.Second {
		t.Fatalf("body time %s and %s", BodyTime(0), BodyTime(1<<20))
	}
}

func TestDecodeHeldStopsAtTooManyItems(t *testing.T) {
	sig := Signature{Inputs: []TensorSpec{{Name: "x", Datatype: TypeFP32, Shape: []int64{-1}}}}
	many := strings.Repeat("1,", 1<<20) + "1"
	bodies := map[string]string{
		"shape":      `{"inputs":[{"name":"x","datatype":"FP32","shape":[` + many + `],"data":[1]}]}`,
		"inputs":     `{"inputs":[` + many + `]}`,
		"outputs":    `{"inputs":[{"name":"x","datatype":"FP32","shape":[1],"data":[1]}],"outputs":[` + many + `]}`,
		"parameters": `{"parameters":{"a":[` + many + `]},"inputs":[]}`,
	}
	for name, body := range bodies {
		raw := []byte(body)
		result := testing.Benchmark(func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := DecodeHTTP(sig, raw, NoHeaderLength); err == nil {
					b.Fatal("the body was accepted")
				}
			}
		})
		if got := result.AllocedBytesPerOp(); got > int64(len(raw)) {
			t.Errorf("%s: a refused body of %d bytes used %d", name, len(raw), got)
		}
	}
}

func TestJSONMembers(t *testing.T) {
	t.Parallel()
	sig := Signature{Inputs: []TensorSpec{{Name: "a,]\"b", Datatype: TypeBytes, Shape: []int64{2}}}, Outputs: []TensorSpec{{Name: "y", Datatype: TypeFP32}}}
	body := ` { "x" : {"id":"no","l":[1,{"id":"no"}]}, "id":"first", "\u0069d" : "a\\\"," , "inputs" : [ {"data":["p,]}","q\"["] , "shape":[ 2 ], "datatype":"BYTES", "name":"a,]\"b"} ] , "outputs": null } `
	req, err := DecodeHTTP(sig, []byte(body), NoHeaderLength)
	if err != nil {
		t.Fatal(err)
	}
	if req.ID != `a\",` {
		t.Fatalf("id %q", req.ID)
	}
	if want := "\x04\x00\x00\x00p,]}\x03\x00\x00\x00q\"["; string(req.Inputs[0].Data) != want {
		t.Fatalf("data %q", req.Inputs[0].Data)
	}
	for _, bad := range []string{"", "[]", "{", `{"inputs":[}`, `{"a":1}}`, `{"a" 1}`, "null", `"x"`} {
		if _, err := DecodeHTTP(sig, []byte(bad), NoHeaderLength); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
