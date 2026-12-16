package page

import "testing"

func TestSeriesClassSharesOtherAfterTen(t *testing.T) {
	for i, want := range []string{"model-0", "model-1", "model-2", "model-3", "model-4", "model-5", "model-6", "model-7", "model-8", "model-9", "model-other", "model-other"} {
		if got := seriesClass(paletteModel, "m", i); got != want {
			t.Fatalf("series %d class %q want %q", i, got, want)
		}
	}
	if got := seriesClass(paletteRate, "Success", 0); got != "rate-success" {
		t.Fatalf("rate class %q", got)
	}
}
