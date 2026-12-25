package cli

import (
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestReportWhatThisMeans(t *testing.T) {
	out := render(fixtureConstantRate(), ReportOptions{})
	assertPlain(t, out)
	assertContains(t, out, "What this means", "trust: ", "Next: ")
	i := strings.Index(out, "What this means")
	if j := strings.Index(out, "Coordinated omission"); j < 0 || i < j {
		t.Errorf("the block belongs after the detail sections, before the footer")
	}
	block := out[i:]
	if n := strings.Count(block, "\n    ! ") + strings.Count(block, "\n    ✗ ") + strings.Count(block, "\n    · "); n == 0 || n > insightsShown {
		t.Errorf("want 1-%d findings, got %d\n%s", insightsShown, n, block)
	}
	for _, l := range strings.Split(out, "\n") {
		if width(l) > 80 && !strings.Contains(l, "run cli-") && !strings.Contains(l, "brench ") {
			t.Errorf("line over 80 columns: %q", l)
		}
	}

	failing := fixtureConstantRate()
	failing.Metrics.FailedRequests = 900
	out = render(failing, ReportOptions{})
	assertContains(t, out, "trust: low (many requests failed)", "✗ 9% of requests failed (all HTTP 503)")

	// --quiet is unchanged: one line, no block
	if q := quietLine(failing); strings.Contains(q, "What this means") || strings.Contains(q, "\n") {
		t.Errorf("quiet line changed: %q", q)
	}
}

func TestWrapKeepsNumbersWithUnits(t *testing.T) {
	for _, l := range wrapKeep("The target stalled: service time p99 is 247x its p50 (486 ms vs 1.97 ms) and 3 round trips/s", 66) {
		if strings.HasPrefix(l, "ms") || strings.HasSuffix(l, " 1.97") || strings.HasPrefix(l, "round") {
			t.Errorf("number split from its unit: %q", l)
		}
	}
}

// A closed-loop report says the coordinated-omission point once: the
// section's paragraph (the engine's verdict), not again in What this means.
func TestClosedLoopReportSaysOmissionOnce(t *testing.T) {
	r := models.FinalResult{SchemaVersion: 2, DurationSec: 30, Throughput: 1000, SuccessRate: 100,
		Test:     models.Test{Status: models.StatusCompleted, Config: models.TestConfig{URL: "http://x/", Method: "GET", Executor: models.ExecutorClosed, Workers: 4, DurationSeconds: 30}},
		Metrics:  models.MetricsSnapshot{TotalRequests: 30000, SuccessfulRequests: 30000},
		Latency:  models.LatencyStats{Count: 30000, P50: 1, P99: 2, Max: 3},
		Omission: &models.OmissionReport{Executor: models.ExecutorClosed, Verdict: "Closed-loop run: p99 2.00 ms is service time only. When the target slowed down, the workers sent less, so any queueing users would feel is hidden. Set a rate to measure from the intended send time."}}
	var b strings.Builder
	RenderReport(&b, r, ReportOptions{})
	out := b.String()
	if n := strings.Count(out, "service time only"); n != 1 {
		t.Errorf("service time only said %d times:\n%s", n, out)
	}
	if strings.Contains(out, "This was a closed-loop run") || strings.Contains(out, "Closed loop: queueing") {
		t.Errorf("omission point repeated:\n%s", out)
	}
}
