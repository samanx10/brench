package server

import (
	"bytes"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestRenderReportTailCause(t *testing.T) {
	fr := loadFixture(t)
	if fr.Phases == nil {
		fr.Phases = &models.PhaseStats{TTFB: models.LatencyStats{Count: 1000, P50: 1, P99: 40}}
	}
	ph := *fr.Phases
	ph.Tail = &models.TailCause{FromMs: 30,
		Tail:    models.PhaseShare{Requests: 52, LatencyMs: 41, QueueMs: 10, TTFBMs: 30.8, TransferMs: 0.1, OtherMs: 0.1},
		Typical: models.PhaseShare{Requests: 2000, LatencyMs: 1, TTFBMs: 0.8, TransferMs: 0.1, OtherMs: 0.1}}
	fr.Phases = &ph
	var buf bytes.Buffer
	if err := RenderReport(&buf, fr); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"where the p99 went", `class="tailrow"`, "Slowest 1%", "Typical",
		"Slowest 1%: 41.0 ms vs 1.00 ms typical: server wait &#43;30.0 ms, queued before sending &#43;10.0 ms."} {
		if !strings.Contains(out, want) {
			t.Errorf("report missing %q", want)
		}
	}
	// Close to typical: no bars.
	ph.Tail = &models.TailCause{Tail: models.PhaseShare{Requests: 10, LatencyMs: 1.2, TTFBMs: 1.2}, Typical: models.PhaseShare{Requests: 900, LatencyMs: 1, TTFBMs: 1}}
	buf.Reset()
	if err := RenderReport(&buf, fr); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), `class="tailrow"`) {
		t.Error("tail bars for a tail close to typical")
	}
}
