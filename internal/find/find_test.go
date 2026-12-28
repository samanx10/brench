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
	busyOnce         int // the first step at this rate has brench at 97% CPU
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
	if rate == f.busyOnce {
		f.busyOnce = 0
		fr.Environment.ClientCPUPct = 97
		fr.Latency.P99, fr.Latency.Avg = 400, 200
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
		{"client limited", &fakeTarget{capacity: 100, cpu: 97}, 50, 10000, "p99<200ms", StatusClientLimited, 100, []int{50, 100, 200, 200}, "brench itself was the limit"},
		{"client limited once", &fakeTarget{capacity: 1 << 30, busyOnce: 100}, 50, 400, "p99<200ms", StatusAtMax, 400, []int{50, 100, 100, 200, 400}, "every rate up to --max 400 passed"},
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

// With no passing rate there is nothing to confirm: the caveat used to
// suggest brench run URL --rate 1.
func TestCaveatsWithoutAPassingRate(t *testing.T) {
	r := Result{SLO: "p99<50ms", StepSeconds: 2, WarmupSec: 1, Steps: []Step{{Rate: 400}}}
	c := Caveats(r)
	if len(c) != 1 || strings.Contains(c[0], "--rate") || !strings.Contains(c[0], "may still fail over hours") {
		t.Errorf("caveats %q", c)
	}
	r.Sustains = 300
	if c = Caveats(r); len(c) != 1 || !strings.Contains(c[0], "brench run URL --rate 300 -d 5m") {
		t.Errorf("caveats %q", c)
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

// With agents the search never goes below one req/s per agent, and the
// caveats speak of the agents, not of one client machine.
func TestSearchWithAgents(t *testing.T) {
	o := opts(t, 20, 400, "p99<100ms")
	o.MinRate = 3
	if err := o.Validate(); err != nil {
		t.Fatal(err)
	}
	f := &fakeTarget{capacity: 1 << 30}
	r := Search(context.Background(), o, f.probe, nil)
	if want := []int{20, 10, 5, 3}; r.Status != StatusNone || !equal(f.calls, want) {
		t.Fatalf("status %s calls %v, want none after %v", r.Status, f.calls, want)
	}
	if !strings.Contains(r.Verdict, "down to 3 req/s") {
		t.Errorf("verdict %q", r.Verdict)
	}
	o = Options{Start: 2, Max: 100, MinRate: 3, SLO: o.SLO}
	if err := o.Validate(); err == nil || !strings.Contains(err.Error(), "--start 2 is below 3 req/s") {
		t.Errorf("start below the agents: %v", err)
	}

	f = &fakeTarget{capacity: 840}
	r = Search(context.Background(), opts(t, 50, 10000, "p99<200ms"), f.probe, nil)
	r.StepSeconds, r.WarmupSec, r.Agents = 10, 2, 3
	r.Steps[2].ClientCPUPct = 95
	c := Caveats(r)
	if len(c) != 2 || !strings.Contains(c[0], "near that rate the busiest agent, not the target") ||
		!strings.HasPrefix(c[1], "3 agents, 10 s per step") || !strings.HasSuffix(c[1], "--slo 'p99<200ms' with the same --agents.") {
		t.Errorf("caveats %q", c)
	}
	var b bytes.Buffer
	WriteText(&b, r, 80, false)
	if !strings.Contains(b.String(), "10 s per step after 2 s warmup · from 3 agents") {
		t.Errorf("text:\n%s", b.String())
	}
}

// A distributed step reports each agent's CPU; the busiest one is the
// step's brench CPU.
func TestStepCPUFromAgents(t *testing.T) {
	f := &fakeTarget{capacity: 1000}
	fr, _ := f.probe(context.Background(), 100)
	fr.Environment = &models.Environment{Agents: []models.AgentEnv{{Label: "agent 1", ClientCPUPct: 30}, {Label: "agent 2", ClientCPUPct: 88}}}
	if st := readStep(1, 100, fr, opts(t, 50, 100, "p99<200ms").SLO); st.ClientCPUPct != 88 {
		t.Fatalf("step cpu %v, want 88 (the busiest agent)", st.ClientCPUPct)
	}
}

// A step brench limited once is kept, marked repeated, and judges nothing.
func TestRepeatedStep(t *testing.T) {
	f := &fakeTarget{capacity: 1 << 30, busyOnce: 100}
	r := Search(context.Background(), opts(t, 50, 400, "p99<200ms"), f.probe, nil)
	if len(r.Steps) != 5 || !r.Steps[1].Repeated || !r.Steps[1].ClientLimited || r.Steps[2].Repeated || !r.Steps[2].Pass {
		t.Fatalf("steps %+v", r.Steps)
	}
	if l := StepLine(r.Steps[1]); !strings.Contains(l, "brench-limited, run again: brench itself was busy: 97% CPU") {
		t.Errorf("step line %q", l)
	}
	// limited twice: the search stops on brench, and that row says so
	// rather than "FAIL p99 was ..." under a verdict that blames brench
	last := r.Steps[1]
	last.Repeated = false
	var b bytes.Buffer
	WriteMarkdown(&b, Result{SLO: "p99<200ms", Steps: []Step{last}})
	if l := StepLine(last); !strings.Contains(l, "FAIL, brench-limited: brench itself was busy") || !strings.Contains(b.String(), "**fail**, brench-limited: brench itself was busy") {
		t.Errorf("step line %q\n%s", l, b.String())
	}
}

// A missed rps check reads "rps was 50 req/s (want > 40 req/s)", not 50rps.
func TestWhyMissedRateUnit(t *testing.T) {
	got := whyMissed(models.SLOCheck{Metric: "rps", Op: ">", Threshold: 40, Actual: 50, Unit: "rps", Measured: true})
	if got != "rps was 50 req/s (want > 40 req/s)" {
		t.Fatalf("whyMissed = %q", got)
	}
}

// In a sequence scenario --rate counts iterations: a 3-step sequence at 20
// iterations/s sends 60 req/s. find reads "reached" in iterations, so an
// iteration rate the target cannot keep is a fail (it passed on 3x the
// requests), and the verdict names iterations/s.
func TestSearchSequenceCountsIterations(t *testing.T) {
	probe := func(_ context.Context, rate int) (models.FinalResult, error) {
		its := float64(rate)
		if rate > 40 {
			its = 40 // the target keeps 40 iterations/s: 120 req/s
		}
		total := int64(its * 3 * 10)
		fr := models.FinalResult{
			Test: models.Test{Status: models.StatusCompleted, Config: models.TestConfig{Executor: models.ExecutorConstantRate, RequestsPerSecond: rate, MaxInFlight: 1000,
				Scenario: &models.Scenario{Mode: models.ScenarioSequence, Steps: []models.Step{{Name: "a"}, {Name: "b"}, {Name: "c"}}}}},
			Metrics:     models.MetricsSnapshot{TotalRequests: total, SuccessfulRequests: total},
			Steps:       []models.StepStats{{Name: "a", Requests: total / 3}, {Name: "b", Requests: total / 3}, {Name: "c", Requests: total / 3}},
			DurationSec: 10, Throughput: its * 3, TargetRPS: float64(rate),
			Latency: models.LatencyStats{Count: total, P50: 20, P99: 50, Avg: 25},
		}
		return fr, nil
	}
	r := Search(context.Background(), opts(t, 20, 80, "p99<200ms"), probe, nil)
	if r.RateUnit != "iterations/s" || r.Steps[0].Achieved != 20 {
		t.Fatalf("unit %q, first step reached %v (want 20 iterations/s)", r.RateUnit, r.Steps[0].Achieved)
	}
	// 40 a second kept: 42 passes (95% reached), 43 does not
	if r.Sustains != 42 || r.Fail == nil || r.Fail.Why != "reached 40.0 of 43 iterations/s" {
		t.Fatalf("sustains %d, fail %+v", r.Sustains, r.Fail)
	}
	if !strings.Contains(r.Verdict, "Sustains 42 iterations/s at p99") || strings.Contains(r.Verdict, "req/s") {
		t.Fatalf("verdict %q", r.Verdict)
	}
}
