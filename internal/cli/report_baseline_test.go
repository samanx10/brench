package cli

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/tui"
)

var updateGolden = flag.Bool("update", false, "rewrite golden files in testdata/")

func fixtureBaseline() *models.BaselineComparison {
	p := func(v float64) *float64 { return &v }
	lim := 0.10
	return &models.BaselineComparison{
		Source: "base.json", Runs: 1, Method: "windows", Confidence: "medium", Alpha: 0.05, FailOn: "p99:10%",
		Metrics: []models.BaselineMetric{
			{Name: "p50", Unit: "ms", LowerIsBetter: true, Baseline: 0.26, Current: 0.66, Change: 1.53, P: p(0.001), PAdjusted: p(0.004), Significant: true, Status: "worse"},
			{Name: "p99", Unit: "ms", LowerIsBetter: true, Baseline: 7.31, Current: 40.3, Change: 4.52, P: p(0.001), PAdjusted: p(0.004), Significant: true, Threshold: &lim, Status: "regression"},
			{Name: "rps", Unit: "req/s", Baseline: 2052.7, Current: 438.6, Change: -0.79, P: p(0.001), PAdjusted: p(0.004), Significant: true, Status: "worse"},
			{Name: "errorRate", Unit: "%", LowerIsBetter: true, Change: 0, P: p(1), PAdjusted: p(1), Status: "unchanged"},
		},
		Regressed: true,
		Notes:     []string{"Significance is tested over the per-second windows of runs measured at different times: drift of the machine between the runs, and the correlation of neighbouring seconds, are not excluded."},
	}
}

// The Baseline section sits before the footer, laid out like the other
// sections, and fits 60 columns without the terminal breaking a line.
func TestReportBaselineSectionGolden(t *testing.T) {
	r := fixtureConstantRate()
	r.Baseline = fixtureBaseline()
	for _, w := range []int{0, 59} {
		out := render(r, ReportOptions{Width: w})
		i := strings.Index(out, "\n  Baseline")
		j := strings.Index(out, "\n  What this means")
		if i < 0 || j < i {
			t.Fatalf("width %d: no Baseline section before What this means:\n%s", w, out)
		}
		if w > 0 {
			for _, l := range strings.Split(out, "\n") {
				// a single long word (a URL) cannot break; the terminal wraps it
				if tui.VisibleWidth(l) > w && strings.Contains(strings.TrimSpace(l), " ") {
					t.Errorf("width %d: line of %d columns: %q", w, tui.VisibleWidth(l), l)
				}
			}
		}
		got := out[i+1 : j+1]
		name := filepath.Join("testdata", "report-baseline-80.txt")
		if w > 0 {
			name = filepath.Join("testdata", "report-baseline-60.txt")
		}
		if *updateGolden {
			os.MkdirAll("testdata", 0o755)
			os.WriteFile(name, []byte(got), 0o644)
			continue
		}
		want, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("%v (run with -update)", err)
		}
		if got != string(want) {
			t.Errorf("width %d: Baseline section changed:\n%s\nwant:\n%s", w, got, want)
		}
	}
}
