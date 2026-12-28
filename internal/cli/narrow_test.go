package cli

import (
	"io"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/tui"
)

// At 40 columns plain lines (warnings, the dist header) are broken by hand
// so the terminal never wraps them; unknown width leaves them alone.
func TestPrintWrappedFitsNarrowTerminals(t *testing.T) {
	a, _, errb, _ := testApp(t)
	a.isTTY = func(io.Writer) bool { return true }
	a.getenv = func(k string) string {
		if k == "COLUMNS" {
			return "40"
		}
		return ""
	}
	msg := "warning: --agent-insecure: TCP agents are reached in plaintext; the token and the run config travel in clear text."
	a.printWrapped(a.stderr, msg)
	lines := strings.Split(strings.TrimRight(errb.String(), "\n"), "\n")
	if len(lines) < 3 {
		t.Fatalf("not wrapped: %q", errb.String())
	}
	for _, l := range lines {
		if tui.VisibleWidth(l) >= 40 {
			t.Fatalf("line %q is %d wide at 40 columns", l, tui.VisibleWidth(l))
		}
	}
	if got := strings.Join(strings.Fields(errb.String()), " "); got != msg {
		t.Fatalf("text changed: %q", got)
	}

	b, _, errb2, _ := testApp(t)
	b.printWrapped(b.stderr, msg)
	if errb2.String() != msg+"\n" {
		t.Fatalf("not a terminal: %q", errb2.String())
	}
}

// The Verdict and the Distribution rows were written 2 columns (verdict) or
// up to 30 columns (bars) wider than a narrow terminal, so reflow broke each
// line again: "service\n time\n p99 is 223x ..." and a bar alone on a line.
func TestVerdictAndBarsFitNarrowTerminals(t *testing.T) {
	r := models.FinalResult{
		Test: models.Test{ID: "cli-1", Status: models.StatusCompleted, Config: models.TestConfig{
			URL: "http://127.0.0.1:1/", Method: "GET", Workers: 4, DurationSeconds: 3, RequestsPerSecond: 300, Executor: models.ExecutorConstantRate}},
		Metrics:     models.MetricsSnapshot{TotalRequests: 900, SuccessfulRequests: 900},
		Throughput:  300,
		Latency:     models.LatencyStats{Count: 900, P50: 0.886, P90: 110, P95: 158, P99: 200, P999: 217, Max: 217},
		ServiceTime: &models.LatencyStats{Count: 900, P50: 0.886, P99: 198, Max: 217},
		Histogram:   []models.HistogramBucket{{LeMs: 1, Count: 400}, {LeMs: 10, Count: 300}, {LeMs: 100, Count: 150}, {LeMs: 217, Count: 50}},
	}
	for _, width := range []int{40, 52, 60, 78} {
		var b strings.Builder
		renderReport(&b, r, ReportOptions{Width: width}, min(textWidth, max(width-len(reportIndent)-2, 36)))
		out := b.String()
		if !strings.Contains(out, "Verdict") || !strings.Contains(out, "█") {
			t.Fatalf("width %d: no verdict or bars:\n%s", width, out)
		}
		inVerdict := false
		for _, l := range strings.Split(out, "\n") {
			if strings.Contains(l, "Verdict") {
				inVerdict = true
			} else if strings.TrimSpace(l) == "" {
				inVerdict = false
			}
			if (inVerdict || strings.Contains(l, "█")) && tui.VisibleWidth(l) > width {
				t.Errorf("width %d: %q is %d wide", width, l, tui.VisibleWidth(l))
			}
		}
	}
}
