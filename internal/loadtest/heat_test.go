package loadtest

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"
)

// HeatBands counts every value (the counts add up to Count) into the band of
// its latency, 4 bands per decade, and trims empty ends.
func TestHistogramHeatBands(t *testing.T) {
	var h Histogram
	if b0, c := h.HeatBands(); b0 != 0 || c != nil {
		t.Fatalf("empty: %d %v", b0, c)
	}
	// 1.0 ms and 1.5 ms are band 0 ([1, 1.78) ms), 2 ms band 1, 12 ms band
	// 4 ([10, 17.8) ms), 0 µs counts as 1 µs (band -12).
	for _, d := range []time.Duration{time.Millisecond, 1500 * time.Microsecond, 2 * time.Millisecond, 12 * time.Millisecond, 12 * time.Millisecond} {
		h.Record(d)
	}
	b0, c := h.HeatBands()
	want := []int64{2, 1, 0, 0, 2}
	if b0 != 0 || len(c) != len(want) {
		t.Fatalf("band0 %d counts %v, want 0 %v", b0, c, want)
	}
	for i := range want {
		if c[i] != want[i] {
			t.Fatalf("counts %v, want %v", c, want)
		}
	}
	h.Record(0)
	if b0, c = h.HeatBands(); b0 != -12 || c[0] != 1 {
		t.Errorf("zero latency: band0 %d counts %v", b0, c)
	}

	// Random latencies: the sum is exact and each value's band matches,
	// except within the histogram's resolution of a band edge.
	var r Histogram
	rng := rand.New(rand.NewPCG(1, 2))
	want2 := map[int]int64{}
	edge := 0
	for range 20000 {
		ms := math.Pow(10, rng.Float64()*5-1) // 0.1 ms .. 10 s
		d := time.Duration(ms * 1e6)
		r.Record(d)
		b := heatBand(float64(d) / 1e6)
		lo, hi := math.Pow(10, float64(b)/HeatBandsPerDecade), math.Pow(10, float64(b+1)/HeatBandsPerDecade)
		if ms < lo*1.002 || ms > hi/1.002 {
			edge++ // may be counted in the neighbour
		}
		want2[b]++
	}
	b0, c = r.HeatBands()
	var sum, off int64
	for i, n := range c {
		sum += n
		d := n - want2[b0+i]
		off += max(d, -d)
	}
	if sum != r.Count() {
		t.Fatalf("sum %d, count %d", sum, r.Count())
	}
	if off > int64(2*edge) {
		t.Errorf("%d values off band, %d near an edge", off, edge)
	}
}
