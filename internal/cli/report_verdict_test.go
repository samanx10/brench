package cli

import (
	"fmt"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/insights"
	"github.com/samanx10/brench/internal/models"
)

func TestRunVerdict(t *testing.T) {
	queued := fixtureConstantRate()

	kept := fixtureConstantRate()
	kept.Latency.P99, kept.Omission.MaxQueueDelayMs, kept.Metrics.DroppedIterations, kept.Omission.DroppedIterations = 3.5, 0.4, 0, 0

	jitter := fixtureConstantRate()
	jitter.Latency.P99, jitter.ServiceTime.P99, jitter.Omission.MaxQueueDelayMs = 1.6, 0.5, 0.3
	jitter.Metrics.DroppedIterations, jitter.Omission.DroppedIterations = 0, 0

	stalled := fixtureConstantRate()
	stalled.Latency.P99, stalled.ServiceTime.P50, stalled.ServiceTime.P99 = 486, 1.2, 480
	stalled.Omission.MaxQueueDelayMs, stalled.Metrics.DroppedIterations, stalled.Omission.DroppedIterations = 0.5, 0, 0
	stalled.Phases = &models.PhaseStats{TTFB: models.LatencyStats{Count: 10000, P50: 1, P99: 478}}

	clientSlow := fixtureConstantRate()
	clientSlow.Latency.P99, clientSlow.ServiceTime.P50, clientSlow.ServiceTime.P99 = 60, 1.2, 58
	clientSlow.Omission.MaxQueueDelayMs, clientSlow.Metrics.DroppedIterations, clientSlow.Omission.DroppedIterations = 0.5, 0, 0
	clientSlow.Phases = &models.PhaseStats{TTFB: models.LatencyStats{Count: 10000, P50: 1, P99: 2}}

	behind := fixtureConstantRate()
	behind.Throughput = 700

	failing := fixtureConstantRate()
	failing.Metrics.FailedRequests = 900

	none := fixtureConstantRate()
	none.Metrics.TotalRequests = 0

	small := fixtureClosedScenario()
	small.Latency.Count = 50

	slowClosed := fixtureClosedScenario()
	slowClosed.Throughput = 1.5

	// A 3-step sequence at --rate 1,000: the target counts iterations, so
	// 1,500 req/s is 500 iterations/s and behind; drops are iterations.
	seqRate := fixtureConstantRate()
	seqRate.Test.Config.Scenario = &models.Scenario{Mode: models.ScenarioSequence, Steps: []models.Step{{Name: "a"}, {Name: "b"}, {Name: "c"}}}
	seqRate.Steps = []models.StepStats{{Name: "a", Requests: 3334}, {Name: "b", Requests: 3333}, {Name: "c", Requests: 3333}}
	seqRate.Throughput, seqRate.TargetRPS = 1500, 1000

	one := fixtureClosedScenario()
	one.Test.Config.Scenario, one.Steps = nil, nil
	one.Metrics.TotalRequests, one.Latency.Count, one.Throughput, one.Test.Config.Workers = 1, 1, 569.1, 10

	cases := []struct {
		name string
		r    models.FinalResult
		want []string
		not  []string
	}{
		{"queued", queued, []string{"p99 is 471 ms because requests queued", "service time p99 is 3.20 ms", "4 scheduled requests never went out"}, nil},
		{"kept up", kept, []string{"p99 is 3.50 ms and service time p99 is 3.20 ms", "kept up"}, []string{"queued"}},
		{"stalled", stalled, []string{"p99 is 486 ms because the target stalled", "400x its p50"}, []string{"kept up", "little queueing"}},
		{"client slow", clientSlow, []string{"load generator"}, []string{"kept up", "target stalled"}},
		{"jitter", jitter, []string{"started late", "load generator"}, []string{"because requests queued"}},
		{"behind", behind, []string{"fell behind the schedule (700.0 of 1,000 req/s)"}, nil},
		{"failing", failing, []string{"9.0% of requests failed (mostly HTTP 503: check the target's logs)", "before reading the latency"}, []string{"p99 is"}},
		// a 2-step sequence: --rate counts iterations, half the requests
		{"closed", fixtureClosedScenario(), []string{"with 20 connections", "closed loop hides queueing, --rate " + fmt.Sprint(insights.NiceRate(fixtureClosedScenario().Throughput/2*0.7)) + " shows it"}, []string{"--rate N"}},
		{"sequence at a rate", seqRate, []string{"fell behind the schedule (500.1 of 1,000 iterations/s)", "4 scheduled iterations never went out"}, []string{"scheduled requests"}},
		{"one request", one, []string{"p99 is 40.0 ms from 1 request; too few to read a rate from"}, []string{"--rate", "req/s", "10 connections"}},
		{"closed, too slow for a rate", slowClosed, []string{"--rate 1 shows it"}, []string{"--rate N"}},
		{"small", small, []string{"under 100 requests, so p99 is the max"}, nil},
	}
	for _, c := range cases {
		got := runVerdict(c.r)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: verdict %q missing %q", c.name, got, w)
			}
		}
		for _, w := range c.not {
			if strings.Contains(got, w) {
				t.Errorf("%s: verdict %q must not say %q", c.name, got, w)
			}
		}
	}
	if v := runVerdict(none); v != "" {
		t.Errorf("no requests: verdict %q, want none", v)
	}
	out := render(queued, ReportOptions{})
	assertPlain(t, out)
	assertContains(t, out, "Verdict   p99 is 471 ms because requests queued; service time p99 is 3.20 ms;")
}

// In a sequence scenario --rate (and a closed-loop cap) counts iterations:
// the report header, live header and dry-run plan say iterations/s, not
// req/s (100 iterations/s of 3 steps is 300 req/s).
func TestSequenceRateNamedIterations(t *testing.T) {
	cfg := models.TestConfig{Workers: 4, DurationSeconds: 3, RequestsPerSecond: 100, MaxInFlight: 4, Executor: models.ExecutorConstantRate,
		Scenario: &models.Scenario{Mode: models.ScenarioSequence, Steps: []models.Step{{Name: "a"}, {Name: "b"}, {Name: "c"}}}}
	if got := loadDescription(models.FinalResult{Test: models.Test{Config: cfg}}); !strings.Contains(got, "fixed rate 100 iterations/s") {
		t.Errorf("header %q", got)
	}
	if got := loadSummary(runOptions{set: map[string]bool{}}, cfg); !strings.Contains(got, "constant rate, 100 iterations/s for 3s") {
		t.Errorf("plan %q", got)
	}
	cfg.Executor = models.ExecutorClosed
	if got := loadSummary(runOptions{set: map[string]bool{}}, cfg); !strings.Contains(got, "at most 100 iterations/s in total") {
		t.Errorf("closed plan %q", got)
	}
	cfg.Scenario = nil
	cfg.Executor = models.ExecutorConstantRate
	if got := loadDescription(models.FinalResult{Test: models.Test{Config: cfg}}); !strings.Contains(got, "fixed rate 100 req/s") {
		t.Errorf("plain header %q", got)
	}
}
