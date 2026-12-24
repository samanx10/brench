package loadtest

import (
	"math"
	"math/rand/v2"
	"sort"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

func TestHistogramEmptyAndSingle(t *testing.T) {
	var h Histogram
	if h.Mean() != 0 || h.StdDev() != 0 || h.Quantile(0.5) != 0 || (h.Stats() != models.LatencyStats{}) {
		t.Fatal("empty histogram must report zeros")
	}
	h.Record(1234567 * time.Nanosecond)
	for _, q := range []float64{0, 0.001, 0.5, 0.999, 1} {
		if got := h.Quantile(q); got != 1234567*time.Nanosecond {
			t.Fatalf("single value: q%.3f = %v, want the exact value", q, got)
		}
	}
	if h.StdDev() != 0 || h.Mean() != 1234567*time.Nanosecond {
		t.Fatalf("single value mean %v stddev %v", h.Mean(), h.StdDev())
	}
	// Many equal values: stddev must not go negative/NaN from rounding.
	for i := 0; i < 1000; i++ {
		h.Record(1234567 * time.Nanosecond)
	}
	if h.StdDev() != 0 {
		t.Fatalf("equal values stddev %v", h.StdDev())
	}
}

func TestHistogramQuantileBoundAcrossMagnitudes(t *testing.T) {
	// Every quantile of a sample spanning 1 µs .. 100 s must be within the
	// documented resolution of the exact order statistic: max(v/1024, 1 µs).
	rng := rand.New(rand.NewPCG(17, 71))
	const n = 20000
	vals := make([]int64, n)
	var h Histogram
	for i := range vals {
		v := int64(math.Exp(rng.Float64()*math.Log(1e11))) + 1000 // 1 µs .. 100 s in ns
		vals[i] = v
		h.Record(time.Duration(v))
	}
	sort.Slice(vals, func(i, j int) bool { return vals[i] < vals[j] })
	for q := 0.0; q <= 1.0; q += 0.0025 {
		rank := int(math.Ceil(q * n))
		if rank < 1 {
			rank = 1
		}
		exact := float64(vals[rank-1])
		got := float64(h.Quantile(q))
		if bound := math.Max(exact/1024, 1000); math.Abs(got-exact) > bound {
			t.Fatalf("q=%.4f: got %.0f ns, exact %.0f ns, error %.0f > %.0f", q, got, exact, math.Abs(got-exact), bound)
		}
	}
}

func TestHistogramMaxTrackable(t *testing.T) {
	// Values past ~2.4 h share the top bucket; max stays exact and lower
	// quantiles never exceed it.
	var h Histogram
	big := time.Duration(histMaxUs+1) * time.Microsecond * 10
	h.Record(time.Millisecond)
	h.Record(big)
	h.Record(big / 2)
	if h.Max() != big || h.Quantile(1) != big {
		t.Fatalf("max %v q1 %v, want %v", h.Max(), h.Quantile(1), big)
	}
	if q := h.Quantile(0.5); q > big || q < time.Millisecond {
		t.Fatalf("median %v out of range", q)
	}
	d, err := DecodeHistogram(h.Encode())
	if err != nil || d.Stats() != h.Stats() {
		t.Fatalf("round trip of clamped values: %v", err)
	}
}

func TestHistogramMergeAlgebra(t *testing.T) {
	// Merge is commutative and associative and merging an empty histogram is
	// a no-op, compared on the exact serialisation (bucket for bucket).
	rng := rand.New(rand.NewPCG(1, 2))
	fill := func(n int, scale float64) *Histogram {
		h := &Histogram{}
		for i := 0; i < n; i++ {
			h.Record(time.Duration(rng.ExpFloat64() * scale))
		}
		return h
	}
	a, b, c := fill(3000, 1e6), fill(2000, 5e7), fill(1000, 1e3)
	enc := func(hs ...*Histogram) EncodedHistogram {
		var m Histogram
		for _, h := range hs {
			m.Merge(h)
		}
		return m.Encode()
	}
	eq := func(x, y EncodedHistogram) bool {
		if x.Count != y.Count || x.MinNs != y.MinNs || x.MaxNs != y.MaxNs || len(x.Buckets) != len(y.Buckets) {
			return false
		}
		for i := range x.Buckets {
			if x.Buckets[i] != y.Buckets[i] {
				return false
			}
		}
		// Float sums may differ in the last bits depending on order.
		return math.Abs(x.SumNs-y.SumNs) <= 1e-9*math.Abs(x.SumNs)
	}
	if !eq(enc(a, b, c), enc(c, a, b)) || !eq(enc(a, b, c), enc(b, c, a)) {
		t.Fatal("merge is not order independent")
	}
	ab := &Histogram{}
	ab.Merge(a)
	ab.Merge(b)
	if !eq(enc(ab, c), enc(a, b, c)) {
		t.Fatal("merge is not associative")
	}
	before := a.Encode()
	a.Merge(&Histogram{})
	if !eq(before, a.Encode()) {
		t.Fatal("merging an empty histogram changed the result")
	}
	// Merging into an empty histogram copies min exactly (not 0).
	var e Histogram
	e.Merge(c)
	if e.Min() != c.Min() || e.Count() != c.Count() {
		t.Fatalf("merge into empty: min %v count %d", e.Min(), e.Count())
	}
}

func TestDecodeHistogramRejectsCorruptInput(t *testing.T) {
	var h Histogram
	h.Record(time.Millisecond)
	h.Record(2 * time.Millisecond)
	good := h.Encode()
	cases := map[string]func(e *EncodedHistogram){
		"negative count":  func(e *EncodedHistogram) { e.Buckets[0][1] = -1; e.Count = 0 },
		"index too large": func(e *EncodedHistogram) { e.Buckets[0][0] = int64(histSegments * histSubBucketHalf) },
		"min above max":   func(e *EncodedHistogram) { e.MinNs = e.MaxNs + 1 },
		"negative min":    func(e *EncodedHistogram) { e.MinNs = -5 },
		"overflow": func(e *EncodedHistogram) {
			e.Buckets = [][2]int64{{1, math.MaxInt64}, {2, 1}}
		},
		"negative total": func(e *EncodedHistogram) { e.Buckets = nil; e.Count = -1 },
	}
	for name, mutate := range cases {
		e := good
		e.Buckets = append([][2]int64(nil), good.Buckets...)
		mutate(&e)
		if _, err := DecodeHistogram(e); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	empty, err := DecodeHistogram(EncodedHistogram{})
	if err != nil || empty.Count() != 0 {
		t.Fatalf("empty: %v", err)
	}
}

func TestMergePartialsFull(t *testing.T) {
	// Two agents of one constant-rate run with steps, phases, intervals and
	// samples: everything countable adds up, intervals take the worst
	// percentile, samples keep each agent's share.
	mk := func(scale time.Duration, n int, failed int64, ivs []models.IntervalStat, samples int) *Partial {
		var lat, svc, ph Histogram
		for i := 1; i <= n; i++ {
			lat.Record(scale * time.Duration(i))
			svc.Record(scale * time.Duration(i) / 2)
			ph.Record(time.Microsecond * time.Duration(i))
		}
		p := &Partial{
			Status: models.StatusCompleted, DurationSec: 10, WarmupSec: 1,
			OK: int64(n) - failed, Failed: failed,
			StatusCodes: map[int]int64{200: int64(n) - failed, 500: failed},
			Errors:      map[string]int64{"http 500": failed},
			Latency:     lat.Encode(), Service: svc.Encode(),
			Phases:   []EncodedHistogram{ph.Encode(), ph.Encode(), ph.Encode(), ph.Encode(), ph.Encode(), ph.Encode()},
			NewConns: 2, ReusedConns: int64(n) - 2, LateStarts: 3, Backlogged: 1,
			MaxQueueDelayNs: int64(scale), Dropped: 4,
			Steps: []PartialStep{{Name: "get", OK: int64(n) - failed, Failed: failed, Latency: lat.Encode(),
				StatusCodes: map[int]int64{200: int64(n) - failed}, Errors: map[string]int64{"http 500": failed}}},
			Intervals: ivs,
		}
		for i := 0; i < samples; i++ {
			p.Samples = append(p.Samples, models.Sample{T: float64(i) / 10})
		}
		return p
	}
	a := mk(time.Millisecond, 1000, 10, []models.IntervalStat{{T: 1, Requests: 500, RPS: 500, OK: 495, Failed: 5, P99Ms: 9, MaxMs: 10},
		{T: 2, Requests: 500, RPS: 500, OK: 495, Failed: 5, P99Ms: 3}}, 4000)
	b := mk(2*time.Millisecond, 3000, 0, []models.IntervalStat{{T: 1, Requests: 1500, RPS: 1500, OK: 1500, P99Ms: 4, MaxMs: 20}}, 4000)
	test := models.Test{ID: "d", Status: models.StatusCompleted, Config: models.TestConfig{RequestsPerSecond: 400, DurationSeconds: 10}}
	fr, err := MergePartials(test, []*Partial{a, b})
	if err != nil {
		t.Fatal(err)
	}
	if fr.Test.Config.Executor != models.ExecutorConstantRate || fr.ServiceTime == nil || fr.TargetRPS != 400 {
		t.Fatalf("constant-rate defaults: executor %q service %v target %v", fr.Test.Config.Executor, fr.ServiceTime, fr.TargetRPS)
	}
	m := fr.Metrics
	if m.TotalRequests != 4000 || m.FailedRequests != 10 || m.DroppedIterations != 8 || fr.StatusCodes[500] != 10 || fr.Errors["http 500"] != 10 {
		t.Fatalf("counts: %+v codes %v", m, fr.StatusCodes)
	}
	if fr.Throughput != 400 || fr.DurationSec != 10 || fr.WarmupSec != 1 || fr.SuccessRate != 99.75 {
		t.Fatalf("rates: throughput %v duration %v success %v", fr.Throughput, fr.DurationSec, fr.SuccessRate)
	}
	if fr.Latency.Count != 4000 || fr.Latency.Max != 6000 || fr.Latency.Min != 1 {
		t.Fatalf("latency %+v", fr.Latency)
	}
	if len(fr.Steps) != 1 || fr.Steps[0].Name != "get" {
		t.Fatalf("steps %+v", fr.Steps)
	}
	if len(fr.Intervals) != 2 {
		t.Fatalf("intervals %+v", fr.Intervals)
	}
	iv := fr.Intervals[0]
	if iv.Requests != 2000 || iv.RPS != 2000 || iv.Failed != 5 || iv.P99Ms != 9 || iv.MaxMs != 20 {
		t.Fatalf("interval 0 %+v", iv)
	}
	if fr.Metrics.Interval == nil || fr.Metrics.Interval.T != 2 {
		t.Fatalf("last interval %+v", fr.Metrics.Interval)
	}
	// 5000 cap split 1000:3000 -> 1250 from a, 3750 from b, sorted by time.
	if len(fr.Samples) != 5000 {
		t.Fatalf("samples %d, want 5000", len(fr.Samples))
	}
	for i := 1; i < len(fr.Samples); i++ {
		if fr.Samples[i].T < fr.Samples[i-1].T {
			t.Fatal("samples not sorted by time")
		}
	}
	if fr.Omission == nil {
		t.Fatal("omission report missing")
	}
}

func TestMergePartialsErrors(t *testing.T) {
	if _, err := MergePartials(models.Test{}, nil); err == nil {
		t.Fatal("no partials must fail")
	}
	bad := &Partial{Latency: EncodedHistogram{Count: 3}}
	if _, err := MergePartials(models.Test{}, []*Partial{bad}); err == nil {
		t.Fatal("a corrupt histogram must fail the merge, not be ignored")
	}
	badStep := &Partial{Steps: []PartialStep{{Name: "x", Latency: EncodedHistogram{Count: 1}}}}
	if _, err := MergePartials(models.Test{}, []*Partial{badStep}); err == nil {
		t.Fatal("a corrupt step histogram must fail the merge")
	}
	badPhase := &Partial{Phases: []EncodedHistogram{{Count: 2}}}
	if _, err := MergePartials(models.Test{}, []*Partial{badPhase}); err == nil {
		t.Fatal("a corrupt phase histogram must fail the merge")
	}
	// An empty but valid partial gives a closed-loop zero result, no division by zero.
	fr, err := MergePartials(models.Test{}, []*Partial{{}})
	if err != nil || fr.Test.Config.Executor != models.ExecutorClosed || fr.Throughput != 0 || fr.SuccessRate != 0 {
		t.Fatalf("empty partial: %v %+v", err, fr.Metrics)
	}
}
