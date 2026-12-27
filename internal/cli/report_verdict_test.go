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
		{"closed", fixtureClosedScenario(), []string{"with 20 connections", "closed loop hides queueing, --rate " + fmt.Sprint(insights.NiceRate(fixtureClosedScenario().Throughput*0.7)) + " shows it"}, []string{"--rate N"}},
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
