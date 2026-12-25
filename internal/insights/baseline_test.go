package insights

import (
	"testing"

	"github.com/samanx10/brench/internal/baseline"
	"github.com/samanx10/brench/internal/models"
)

func withBaseline(base, cur models.FinalResult, failOn string) models.FinalResult {
	var fo baseline.FailOn
	if failOn != "" {
		fo, _, _ = baseline.ParseFailOn(failOn)
	}
	b := baseline.Compare([]models.FinalResult{base}, cur, baseline.Options{FailOn: fo})
	cur.Baseline = &b
	return cur
}

func slower(r models.FinalResult, f float64) models.FinalResult {
	r.Latency.P50 *= f
	r.Latency.P95 *= f
	r.Latency.P99 *= f
	iv := make([]models.IntervalStat, len(r.Intervals))
	for i, w := range r.Intervals {
		w.P50Ms *= f
		w.P95Ms *= f
		w.P99Ms *= f
		w.P50Ms += float64(i%3) * 0.001
		iv[i] = w
	}
	r.Intervals = iv
	return r
}

func TestBaselineRegressionIsCritical(t *testing.T) {
	r := withBaseline(openRun(), slower(openRun(), 1.2), "p99:10%")
	f := mustFind(t, Analyze(r), "baseline", Critical, "Regression vs baseline", "p99 +20%")
	if f.Next == "" {
		t.Fatal("want a next step")
	}
}

func TestBaselineWorseWithoutLimitIsWarning(t *testing.T) {
	r := withBaseline(openRun(), slower(openRun(), 1.2), "")
	mustFind(t, Analyze(r), "baseline", Warning, "Slower than baseline")
}

func TestBaselineUnchangedIsInfo(t *testing.T) {
	r := withBaseline(openRun(), openRun(), "p99:10%")
	mustFind(t, Analyze(r), "baseline", Info, "No significant change vs baseline")
	mustNot(t, Analyze(openRun()), "baseline")
}
