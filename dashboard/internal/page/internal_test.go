package page

import (
	"encoding/xml"
	"errors"
	"io"
	"math"
	"os"
	"strings"
	"testing"
	"time"
)

func TestFormats(t *testing.T) {
	for _, tc := range []struct{ got, want string }{
		{formatRate(0), "0"}, {formatRate(0.02), "<0.1"}, {formatRate(2.24), "2.2"}, {formatRate(99.94), "99.9"}, {formatRate(99.96), "100"}, {formatRate(12345.6), "12,346"},
		{formatMS(0), "0"}, {formatMS(0.004), "<0.01"}, {formatMS(0.126), "0.13"}, {formatMS(0.997), "1.0"}, {formatMS(9.96), "10"}, {formatMS(1234567), "1,234,567"},
		{formatPercent(0, 0), "0"}, {formatPercent(1, 1e6), "<0.1"}, {formatPercent(1, 3), "33.3"}, {formatPercent(9999, 10000), ">99.9"}, {formatPercent(5, 5), "100"},
		{count(1, "node", "nodes"), "1 node"}, {count(1000, "node", "nodes"), "1,000 nodes"},
		{sentence("model was not found"), "Model was not found."}, {sentence("model.onnx: closed."), "model.onnx: closed."}, {sentence(" "), ""},
		{shortID("node-1"), "node-1"}, {shortID("abcdefghijklmnopqrstuvwxyz"), "abcdefghijkl…"},
		{versionText("3"), "v3"}, {versionText("beta"), "beta"},
	} {
		if tc.got != tc.want {
			t.Errorf("got %q, want %q", tc.got, tc.want)
		}
	}
}

func TestNiceStep(t *testing.T) {
	for top, want := range map[float64]float64{0: 1, 4: 1, 4.1: 2, 0.8: 0.2, 90: 25, 100: 25, 101: 50, 1700: 500, math.Inf(1): 1} {
		if got := niceStep(top); math.Abs(got-want) > 1e-9 {
			t.Errorf("niceStep(%g) = %g, want %g", top, got, want)
		}
	}
}

func TestLinesAfterTheTenthShareAColor(t *testing.T) {
	if lineClass(0) != "series-1" || lineClass(9) != "series-10" || lineClass(10) != "series-other" || lineClass(40) != "series-other" {
		t.Fatal("line colors")
	}
}

// TestBucketsKeepTheRate checks that a steady rate stays steady for engines that publish at other moments
// and at other intervals, also in the newest point.
func TestBucketsKeepTheRate(t *testing.T) {
	end := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
	k := key{name: "surface", version: "1"}
	steady := func(interval, age time.Duration, perSecond float64) []step {
		var out []step
		for to := end.Add(-age); to.After(end.Add(-chartWindow)); to = to.Add(-interval) {
			n := perSecond * interval.Seconds()
			out = append([]step{{from: to.Add(-interval), to: to, by: map[key]totals{k: {known: true, success: n, compute: n * 2000}}}}, out...)
		}
		return out
	}
	points := buckets([][]step{steady(10*time.Second, 0, 3), steady(7*time.Second, 6*time.Second, 5), steady(20*time.Second, 19*time.Second, 2)}, nil, end)
	for i, point := range points {
		ms, known := point.perRequest(point.compute)
		if math.Abs(point.rate-10) > 1e-6 || !known || math.Abs(ms-2) > 1e-6 {
			t.Fatalf("point %d: rate %g, %g ms", i, point.rate, ms)
		}
	}
}

// TestExtraSnapshotIsNotASpike has an engine that publishes 5 milliseconds after its last snapshot,
// and another engine that publishes 8 seconds later.
func TestExtraSnapshotIsNotASpike(t *testing.T) {
	end := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
	k := key{name: "surface", version: "1"}
	one := func(from, to time.Time, n float64) step {
		return step{from: from, to: to, by: map[key]totals{k: {known: true, success: n}}}
	}
	last := end.Add(-8 * time.Second)
	points := buckets([][]step{{
		one(last.Add(-20*time.Second), last.Add(-10*time.Second), 10),
		one(last.Add(-10*time.Second), last, 10),
		one(last, last.Add(5*time.Millisecond), 2),
	}}, nil, end)
	if rate := points[bucketCount-1].rate; rate < 1 || rate > 1.3 {
		t.Fatalf("rate %g", rate)
	}
	alone := buckets([][]step{{one(last, last.Add(5*time.Millisecond), 2)}}, nil, end)
	if alone[bucketCount-1].known {
		t.Fatalf("5 milliseconds gave the rate %g", alone[bucketCount-1].rate)
	}
}

// TestGraphIsWellFormed draws gaps, single points, and every kind of graph, and parses the result.
func TestGraphIsWellFormed(t *testing.T) {
	values := make([]float64, bucketCount)
	for i := range values {
		values[i] = float64(i % 7)
		if i%10 == 0 || i == 12 || i == 14 {
			values[i] = math.NaN()
		}
	}
	for _, kind := range []chartKind{lines, areas, bars} {
		c := chart{kind: kind, title: `a<b>"&`, unit: "x", end: time.Now(), format: group, series: []series{
			{label: `<one>`, class: "run", values: values}, {label: "two", class: "wait", values: values},
		}}
		out := c.draw()
		if strings.Contains(out, "NaN") || strings.Contains(out, "Inf") || strings.Contains(out, "<one>") {
			t.Fatalf("graph %d: %s", kind, out)
		}
		decoder := xml.NewDecoder(strings.NewReader(out))
		for {
			_, err := decoder.Token()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatalf("graph %d: %v", kind, err)
			}
		}
	}
}

// TestEveryBrandIsComplete fails when a brand directory misses a file or a build could not use it.
func TestEveryBrandIsComplete(t *testing.T) {
	entries, err := os.ReadDir("assets/brand")
	if err != nil || len(entries) == 0 {
		t.Fatalf("brands %d: %v", len(entries), err)
	}
	for _, entry := range entries {
		got := brandOf(entry.Name())
		if got.Name == "" || !strings.HasPrefix(string(got.Mark), `<svg class="mark"`) || !got.Favicon {
			t.Fatalf("brand %s: %+v", entry.Name(), got)
		}
		if strings.Contains(string(got.Mark), "style") {
			t.Fatalf("brand %s has a style that the content policy refuses", entry.Name())
		}
		if _, ok := staticFiles(entry.Name())["favicon.svg"]; !ok {
			t.Fatalf("brand %s has no icon", entry.Name())
		}
	}
	if none := brandOf(""); none.Name != "" || none.Mark != "" || none.Favicon {
		t.Fatal("a build without a brand has a mark")
	}
	if unknown := brandOf("missing"); unknown.Name != "" || unknown.Mark != "" {
		t.Fatal("an unknown brand has a mark")
	}
}
