package server

import (
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func ptr[T any](v T) *T { return &v }

func sampleBaseline() *models.BaselineComparison {
	return &models.BaselineComparison{
		Source: "baseline.json", Runs: 1, Method: "windows", Confidence: "medium", Alpha: 0.05, FailOn: "p99:10%", Regressed: true,
		Metrics: []models.BaselineMetric{
			{Name: "p99", Unit: "ms", LowerIsBetter: true, Baseline: 4.2, Current: 11.7, Change: 1.786, P: ptr(0.0001), PAdjusted: ptr(0.0005), Significant: true, Threshold: ptr(0.1), Status: "regression"},
			{Name: "rps", Unit: "req/s", Baseline: 400, Current: 404, Change: 0.01, P: ptr(0.6), PAdjusted: ptr(1.0), Status: "unchanged"},
			{Name: "errorRate", Unit: "%", LowerIsBetter: true, Baseline: 0, Current: 0, Status: "untested"},
		},
		Notes: []string{"config differs: workers 10 -> 20"},
	}
}

// The HTML report shows run --baseline as a table, not only as a finding.
func TestHTMLReportBaselineTable(t *testing.T) {
	fr := loadFixture(t)
	fr.Baseline = sampleBaseline()
	html := renderString(t, fr)
	for _, want := range []string{"Compared with the baseline", "Against baseline.json (1 saved run)", "p99", "4.20 ms", "11.7 ms", "+179%", "significant", "+10%", `<span class="pill fail">regression</span>`, "error rate", "config differs: workers 10 -&gt; 20", "Fails on: p99:10%."} {
		if !strings.Contains(html, want) {
			t.Errorf("report lacks %q", want)
		}
	}
	fr.Baseline = nil
	if html := renderString(t, fr); strings.Contains(html, "Compared with the baseline") {
		t.Error("baseline section without a baseline")
	}
}
