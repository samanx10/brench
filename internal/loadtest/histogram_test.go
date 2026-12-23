package loadtest

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

func TestHistIndexRoundTrip(t *testing.T) {
	// Every value must land in a bucket whose bounds contain it, and bucket
	// width must stay within 1/1024 of the value (3 significant digits).
	values := []int64{0, 1, 2, 1023, 1024, 1025, 2047, 2048, 2049, 4095, 4096, 65_535, 1_000_000, 59_999_999, histMaxUs}
	for i := 0; i < 2000; i++ {
		values = append(values, rand.Int64N(histMaxUs))
	}
	for _, v := range values {
		idx := histIndex(v)
		lo, hi := histBounds(idx)
		if v < lo || v > hi {
			t.Fatalf("value %d mapped to index %d with bounds [%d,%d]", v, idx, lo, hi)
		}
		if v >= histSubBucketCount && float64(hi-lo+1)/float64(v) > 1.0/1024+1e-12 {
			t.Fatalf("bucket for %d too wide: [%d,%d]", v, lo, hi)
		}
		if idx>>histSubBucketHalfMag >= histSegments {
			t.Fatalf("value %d index %d out of range", v, idx)
		}
	}
}

func TestHistogramExactAggregates(t *testing.T) {
	var h Histogram
	for i := 1; i <= 5; i++ {
		h.Record(time.Duration(i*10) * time.Millisecond)
	}
	h.Record(100 * time.Millisecond)
	if h.Count() != 6 {
		t.Fatalf("count %d", h.Count())
	}
	if h.Min() != 10*time.Millisecond || h.Max() != 100*time.Millisecond {
		t.Fatalf("min/max %v/%v", h.Min(), h.Max())
	}
	meanMs := 250.0 / 6
	wantMean := time.Duration(meanMs * float64(time.Millisecond))
	if d := h.Mean() - wantMean; d < -time.Microsecond || d > time.Microsecond {
		t.Fatalf("mean %v want %v", h.Mean(), wantMean)
	}
	// population stddev of {10,20,30,40,50,100}
	mean := 250.0 / 6
	var ss float64
	for _, v := range []float64{10, 20, 30, 40, 50, 100} {
		ss += (v - mean) * (v - mean)
	}
	wantSD := math.Sqrt(ss / 6)
	if got := float64(h.StdDev()) / 1e6; math.Abs(got-wantSD) > 0.001 {
		t.Fatalf("stddev %f want %f", got, wantSD)
	}
	if h.Quantile(1) != h.Max() {
		t.Fatalf("p100 %v != max %v", h.Quantile(1), h.Max())
	}
	if p50 := h.Quantile(0.5); p50 < 30*time.Millisecond || p50 > 30*time.Millisecond+30*time.Microsecond {
		t.Fatalf("p50 %v want ~30ms", p50)
	}
}

// TestHistogramQuantileAccuracy compares every reported percentile with the
// exact order statistic of the same data, over distributions shaped like real
// latency (log-normal with a heavy tail and a bimodal stall).
func TestHistogramQuantileAccuracy(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	dists := map[string]func() time.Duration{
		"uniform 1-50ms": func() time.Duration { return time.Duration(1e6 + r.Float64()*49e6) },
		"lognormal":      func() time.Duration { return time.Duration(math.Exp(r.NormFloat64()*0.8+math.Log(2e6)) + 1000) },
		"bimodal stall": func() time.Duration {
			if r.IntN(100) < 3 {
				return time.Duration(400e6 + r.Float64()*100e6)
			}
			return time.Duration(200e3 + r.Float64()*300e3)
		},
	}
	for name, gen := range dists {
		t.Run(name, func(t *testing.T) {
			const n = 200_000
			var h Histogram
			vals := make([]int64, n)
			for i := range vals {
				d := gen()
				vals[i] = int64(d)
				h.Record(d)
			}
			slices.Sort(vals)
			for _, q := range []float64{0.5, 0.9, 0.95, 0.99, 0.999, 0.9999} {
				exact := vals[int(math.Ceil(q*n))-1]
				got := int64(h.Quantile(q))
				// Error budget: the bucket width (< 0.1%) plus the 1 µs unit.
				if rel := math.Abs(float64(got-exact)) / float64(exact); rel > 0.001 && math.Abs(float64(got-exact)) > 2000 {
					t.Errorf("q=%v got %v exact %v (%.4f%% off)", q, time.Duration(got), time.Duration(exact), rel*100)
				}
			}
			if h.Max() != time.Duration(vals[n-1]) || h.Min() != time.Duration(vals[0]) {
				t.Errorf("min/max not exact")
			}
		})
	}
}

func TestHistogramMergeEqualsCombined(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	var a, b, all Histogram
	for i := 0; i < 50_000; i++ {
		d := time.Duration(r.Int64N(int64(2 * time.Second)))
		all.Record(d)
		if i%3 == 0 {
			a.Record(d)
		} else {
			b.Record(d)
		}
	}
	var m Histogram
	m.Merge(&a)
	m.Merge(&b)
	if m.Stats() != all.Stats() {
		t.Fatalf("merged %+v\ncombined %+v", m.Stats(), all.Stats())
	}
	m.Reset()
	if m.Count() != 0 || m.Quantile(0.99) != 0 {
		t.Fatalf("reset did not empty histogram")
	}
}

func TestHistogramClampsHugeAndNegative(t *testing.T) {
	var h Histogram
	h.Record(-time.Second)
	h.Record(5 * time.Hour)
	if h.Min() != 0 || h.Max() != 5*time.Hour {
		t.Fatalf("min/max %v %v", h.Min(), h.Max())
	}
	if h.Quantile(1) != 5*time.Hour {
		t.Fatalf("p100 must be the exact max, got %v", h.Quantile(1))
	}
}

func TestHistogramBuckets(t *testing.T) {
	var h Histogram
	r := rand.New(rand.NewPCG(5, 6))
	for i := 0; i < 10_000; i++ {
		h.Record(time.Duration(1e6 + r.Float64()*99e6))
	}
	b := h.Buckets(80)
	if len(b) == 0 || len(b) > 81 {
		t.Fatalf("got %d buckets", len(b))
	}
	var total int64
	for i, x := range b {
		total += x.Count
		if i > 0 && x.LeMs <= b[i-1].LeMs {
			t.Fatalf("bucket edges not increasing at %d: %v <= %v", i, x.LeMs, b[i-1].LeMs)
		}
	}
	if total != h.Count() {
		t.Fatalf("bucket counts sum %d want %d", total, h.Count())
	}
	if b[len(b)-1].LeMs != roundTo(float64(h.Max())/1e6, 4) {
		t.Fatalf("last edge %v want max %v", b[len(b)-1].LeMs, durMs(h.Max()))
	}

	var one Histogram
	one.Record(20 * time.Millisecond)
	if got := one.Buckets(80); len(got) != 1 || got[0].Count != 1 || got[0].LeMs != 20 {
		t.Fatalf("single value buckets %+v", got)
	}
	var empty Histogram
	if empty.Buckets(80) != nil {
		t.Fatalf("empty histogram should have no buckets")
	}
}

func BenchmarkHistogramRecord(b *testing.B) {
	var h Histogram
	d := make([]time.Duration, 1024)
	for i := range d {
		d[i] = time.Duration(100_000 + rand.Int64N(5_000_000))
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.Record(d[i&1023])
	}
}
