package find

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/slo"
)

// fakeTarget answers at p99 150 ms up to capacity req/s and at 400 ms
// (queueing) above it; errPct of requests fail above failAt (0: never).
type fakeTarget struct {
	capacity, failAt int
	cpu              float64
	calls            []int
}

func (f *fakeTarget) probe(_ context.Context, rate int) (models.FinalResult, error) {
	f.calls = append(f.calls, rate)
	total := int64(rate * 10)
	fr := models.FinalResult{
		Test:        models.Test{Status: models.StatusCompleted, Config: models.TestConfig{Executor: models.ExecutorConstantRate, RequestsPerSecond: rate, MaxInFlight: 1000, Workers: 10}},
		Metrics:     models.MetricsSnapshot{TotalRequests: total, SuccessfulRequests: total},
		DurationSec: 10, Throughput: float64(rate), TargetRPS: float64(rate),
		Latency:     models.LatencyStats{Count: total, P50: 20, P99: 150, Avg: 30},
		ServiceTime: &models.LatencyStats{Count: total, P50: 20, P99: 150, Avg: 30},
		Environment: &models.Environment{ClientCPUPct: f.cpu},
	}
	if rate > f.capacity {
		fr.Latency.P99, fr.Latency.Avg = 400, 200
		fr.Omission = &models.OmissionReport{Executor: models.ExecutorConstantRate, Corrected: true, MaxQueueDelayMs: 300}
	}
	if f.failAt > 0 && rate >= f.failAt {
		fr.Metrics.FailedRequests = total
		fr.Metrics.SuccessfulRequests = 0
	}
	return fr, nil
}

func opts(t *testing.T, start, max int, spec string) Options {
	t.Helper()
	checks, err := slo.Parse(spec)
	if err != nil {
		t.Fatal(err)
	}
	o := Options{Start: start, Max: max, SLO: checks}
	if err := o.Validate(); err != nil {
		t.Fatal(err)
	}
	return o
}

func TestSearchFindsTheKnee(t *testing.T) {
	f := &fakeTarget{capacity: 840}
	var seen []int
	r := Search(context.Background(), opts(t, 50, 10000, "p99<200ms,error-rate<1%"), f.probe, func(s Step) { seen = append(seen, s.Rate) })
	want := []int{50, 100, 200, 400, 800, 1600, 1200, 1000, 900, 850, 825}
	if !equal(f.calls, want) || !equal(seen, want) {
		t.Fatalf("rates %v (progress %v), want %v", f.calls, seen, want)
	}
	if r.Status != StatusFound || r.Sustains != 825 || r.Fail == nil || r.Fail.Rate != 850 {
		t.Fatalf("status %s sustains %d fail %+v", r.Status, r.Sustains, r.Fail)
	}
	for _, w := range []string{"Sustains 825 req/s at p99 150 ms; at 850 req/s p99 was 400 ms (want < 200 ms)", "requests queued"} {
		if !strings.Contains(r.Verdict, w) {
			t.Errorf("verdict %q missing %q", r.Verdict, w)
		}
	}
	if len(r.Caveats) != 1 || !strings.Contains(r.Caveats[0], "--rate 825 -d 5m --slo 'p99<200ms,error-rate<1%'") {
		t.Errorf("caveats %q", r.Caveats)
	}
}

func TestSearchStops(t *testing.T) {
	cases := []struct {
		name     string
		f        *fakeTarget
		start    int
		max      int
		spec     string
		status   string
		sustains int
		calls    []int
		verdict  string
	}{
		{"at max", &fakeTarget{capacity: 1 << 30}, 50, 400, "p99<200ms", StatusAtMax, 400, []int{50, 100, 200, 400}, "every rate up to --max 400 passed"},
		{"max not a power of two", &fakeTarget{capacity: 1 << 30}, 50, 300, "p99<200ms", StatusAtMax, 300, []int{50, 100, 200, 300}, "Sustains at least 300 req/s"},
		{"none", &fakeTarget{capacity: 1 << 30}, 20, 400, "p99<100ms", StatusNone, 0, []int{20, 10, 5, 2, 1}, "No rate met the SLO, down to 1 req/s"},
		{"below start", &fakeTarget{capacity: 30}, 100, 400, "p99<200ms", StatusFound, 30, []int{100, 50, 25, 37, 31, 28, 29, 30}, "Sustains 30 req/s"},
		{"hard errors stop", &fakeTarget{capacity: 1 << 30, failAt: 400}, 50, 10000, "p99<200ms,error-rate<1%", StatusFound, 200, []int{50, 100, 200, 400}, "at 400 req/s error-rate was 100% (want < 1%)"},
		{"down from the start", &fakeTarget{capacity: 1 << 30, failAt: 1}, 50, 10000, "p99<200ms", StatusFailed, 0, []int{50}, "The search stopped"},
		{"client limited", &fakeTarget{capacity: 100, cpu: 97}, 50, 10000, "p99<200ms", StatusClientLimited, 100, []int{50, 100, 200}, "brench itself was the limit"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := Search(context.Background(), opts(t, tc.start, tc.max, tc.spec), tc.f.probe, nil)
			if r.Status != tc.status || r.Sustains != tc.sustains || !equal(tc.f.calls, tc.calls) {
				t.Fatalf("status %s sustains %d calls %v; want %s %d %v", r.Status, r.Sustains, tc.f.calls, tc.status, tc.sustains, tc.calls)
			}
			if !strings.Contains(r.Verdict, tc.verdict) {
				t.Errorf("verdict %q missing %q", r.Verdict, tc.verdict)
			}
		})
	}
}

func TestSearchProbeErrorAndCancel(t *testing.T) {
	o := opts(t, 50, 1000, "p99<200ms")
	r := Search(context.Background(), o, func(context.Context, int) (models.FinalResult, error) {
		return models.FinalResult{}, errors.New("dial tcp: connection refused")
	}, nil)
	if r.Status != StatusFailed || !strings.Contains(r.Verdict, "connection refused") {
		t.Fatalf("status %s verdict %q", r.Status, r.Verdict)
	}
	ctx, cancel := context.WithCancel(context.Background())
	f := &fakeTarget{capacity: 1 << 30}
	r = Search(ctx, o, func(c context.Context, rate int) (models.FinalResult, error) {
		fr, err := f.probe(c, rate)
		if rate == 100 {
			cancel()
		}
		return fr, err
	}, nil)
	if r.Status != StatusCancelled || r.Sustains != 50 || !strings.Contains(r.Verdict, "Stopped early: 50 req/s") {
		t.Fatalf("status %s sustains %d verdict %q", r.Status, r.Sustains, r.Verdict)
	}
}

func TestSearchStepLimit(t *testing.T) {
	o := opts(t, 1, 1<<20, "p99<200ms")
	o.Max = 1 << 20
	o.MaxSteps = 4
	f := &fakeTarget{capacity: 1 << 30}
	r := Search(context.Background(), o, f.probe, nil)
	if r.Status != StatusStepLimit || len(r.Steps) != 4 || !strings.Contains(r.Verdict, "stopped after 4 steps") {
		t.Fatalf("status %s steps %d verdict %q", r.Status, len(r.Steps), r.Verdict)
	}
}

func TestOptionsValidate(t *testing.T) {
	p := func(s string) []slo.Check { c, _ := slo.Parse(s); return c }
	cases := []struct {
		o    Options
		want string
	}{
		{Options{Max: 100}, "--slo is required"},
		{Options{Start: 200, Max: 100, SLO: p("p99<1s")}, "--max 100 is below --start 200"},
		{Options{Start: -1, Max: 100, SLO: p("p99<1s")}, "--start must be at least 1"},
		{Options{Max: 100, Precision: 0.9, SLO: p("p99<1s")}, "--precision"},
		{Options{Max: 100, MaxSteps: 2, SLO: p("p99<1s")}, "--max-steps"},
		{Options{Max: 100, SLO: p("rps>10")}, "find sets the rate"},
	}
	for _, tc := range cases {
		err := tc.o.Validate()
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: %v, want %q", tc.o, err, tc.want)
		}
	}
	o := Options{Max: 1000, SLO: p("p99<1s")}
	if err := o.Validate(); err != nil || o.Start != DefaultStart || o.Precision != DefaultPrecision || o.MaxSteps != DefaultMaxSteps {
		t.Fatalf("defaults %+v %v", o, err)
	}
}

func TestOutputs(t *testing.T) {
	f := &fakeTarget{capacity: 840}
	r := Search(context.Background(), opts(t, 50, 10000, "p99<200ms"), f.probe, nil)
	r.URL, r.StepSeconds, r.WarmupSec = "http://127.0.0.1:20440/", 10, 2
	r.Steps[4].ClientCPUPct = 96
	r.Caveats = Caveats(r)
	var b bytes.Buffer
	WriteText(&b, r, 80, true)
	out := b.String()
	for _, w := range []string{"brench find  http://127.0.0.1:20440/", "SLO p99<200ms · 10 s per step after 2 s warmup\nstart 50 req/s, max 10,000, stop within 5%", "step", "in flight",
		"  11      825       825   20.0 ms    150 ms      0%      24.8      -  pass", "FAIL p99 was 400 ms (want < 200 ms)", "Verdict: Sustains 825 req/s", "Note: brench used 96% of its CPU"} {
		if !strings.Contains(out, w) {
			t.Errorf("text missing %q\n%s", w, out)
		}
	}
	for _, l := range strings.Split(out, "\n") {
		if len([]rune(l)) > 80 && !strings.HasPrefix(l, "  ") {
			t.Errorf("line over 80 columns: %q", l)
		}
	}
	b.Reset()
	WriteMarkdown(&b, r)
	if !strings.Contains(b.String(), "| 11 | 825 | 825 |") || !strings.Contains(b.String(), "**fail**: p99 was 400 ms") {
		t.Errorf("markdown:\n%s", b.String())
	}
	b.Reset()
	if err := WriteJSON(&b, r); err != nil {
		t.Fatal(err)
	}
	var back Result
	if err := json.Unmarshal(b.Bytes(), &back); err != nil || back.Sustains != 825 || back.Status != StatusFound || len(back.Steps) != 11 {
		t.Fatalf("json round trip %+v %v", back, err)
	}
}

func TestCapacityFromSteps(t *testing.T) {
	// Steps whose throughput flattens as in-flight grows: contention.
	var steps []Step
	for i, n := range []float64{1, 2, 4, 8, 16, 32, 64} {
		x := 1000 * n / (1 + 0.1*(n-1))
		steps = append(steps, Step{N: i + 1, Rate: int(x), Achieved: x, InFlight: n})
	}
	c := capacity(steps)
	if c == nil || !strings.Contains(c.Title, "levels off toward about 10,000 req/s") {
		t.Fatalf("capacity %+v", c)
	}
	if capacity(steps[:5]) != nil {
		t.Fatal("capacity from 5 steps")
	}
}

func equal(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
