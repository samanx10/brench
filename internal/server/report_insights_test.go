package server

import (
	"bytes"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestRenderReportInsights(t *testing.T) {
	fr := loadFixture(t)
	var buf bytes.Buffer
	if err := RenderReport(&buf, fr); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{`class="headline t-`, "What this means", "trust: ", "<h2>Findings</h2>", `class="findings"`, `class="sev"`} {
		if !strings.Contains(out, want) {
			t.Errorf("report missing %q", want)
		}
	}
	// the card comes before the readouts, the findings before the charts
	if a, b := strings.Index(out, `class="headline`), strings.Index(out, `class="readouts"`); a < 0 || a > b {
		t.Errorf("headline card must come before the readouts")
	}
	if a, b := strings.Index(out, "<h2>Findings</h2>"), strings.Index(out, "<h2>Second by second</h2>"); a < 0 || a > b {
		t.Errorf("findings must come before the charts")
	}
	// hover tooltips with units on the per-second charts
	if !strings.Contains(out, `<rect class="hov"`) || !strings.Contains(out, "<title>second 1: p50 ") || !strings.Contains(out, " ms · p95 ") {
		t.Errorf("per-second charts have no tooltips with units")
	}
}

func TestRenderReportInsightsEscapeAndCode(t *testing.T) {
	fr := loadFixture(t)
	fr.Test.Status, fr.Test.Error = models.StatusFailed, `<img src=x onerror=alert(1)>`
	var buf bytes.Buffer
	if err := RenderReport(&buf, fr); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if strings.Contains(out, "<img src=x") {
		t.Fatal("finding text not escaped")
	}
	if !strings.Contains(out, "trust: low") || !strings.Contains(out, "<code>brench doctor") {
		t.Errorf("failed run: want low trust and a coded doctor command")
	}
	if got := string(rptCode("raise --max-in-flight 75, or -d 30s.")); !strings.Contains(got, `<code class="f">--max-in-flight 75</code>`) || !strings.Contains(got, `<code class="f">-d 30s</code>.`) {
		t.Errorf("flags not coded: %s", got)
	}
	if got := string(rptCode("a `b<c` d")); got != "a <code>b&lt;c</code> d" {
		t.Errorf("code span: %s", got)
	}
}

func TestRenderReportSLO(t *testing.T) {
	fr := loadFixture(t)
	var buf bytes.Buffer
	if err := RenderReport(&buf, fr); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "SLO m") {
		t.Fatal("a run without --slo shows an SLO block")
	}
	fr.SLO = &models.SLOResult{Pass: false, Spec: "p99<1ms,error-rate<1%", Checks: []models.SLOCheck{
		{Metric: "p99", Op: "<", Threshold: 1, Unit: "ms", Actual: 2.5, Measured: true},
		{Metric: "error-rate", Op: "<", Threshold: 1, Unit: "%", Actual: 0, Measured: true, Pass: true},
	}}
	buf.Reset()
	if err := RenderReport(&buf, fr); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{`<span class="pill fail">SLO missed</span>`, "<code>p99&lt;1ms,error-rate&lt;1%</code>", "miss</span> p99 2.50ms (want &lt; 1ms)", "ok</span> error-rate 0% (want &lt; 1%)", "SLO missed: p99 2.50ms"} {
		if !strings.Contains(out, want) {
			t.Errorf("report missing %q", want)
		}
	}
}
