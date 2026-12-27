package cli

import (
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestReportTailLine(t *testing.T) {
	r := fixtureConstantRate()
	ph := *r.Phases
	ph.Tail = &models.TailCause{FromMs: 30,
		Tail:    models.PhaseShare{Requests: 100, LatencyMs: 41, QueueMs: 10, TTFBMs: 30.8, TransferMs: 0.1, OtherMs: 0.1},
		Typical: models.PhaseShare{Requests: 2000, LatencyMs: 1, TTFBMs: 0.8, TransferMs: 0.1, OtherMs: 0.1}}
	r.Phases = &ph
	out := render(r, ReportOptions{})
	assertPlain(t, out)
	assertContains(t, out, "Slowest 1%  41.0 ms vs 1.00 ms typical: server wait +30.0 ms, queued")
	if strings.Count(out, "Slowest 1%") != 1 {
		t.Errorf("want one Slowest 1%% line:\n%s", out)
	}
	if out := render(fixtureConstantRate(), ReportOptions{}); strings.Contains(out, "Slowest 1%") {
		t.Error("a Slowest 1% line without phases.tail")
	}
}
