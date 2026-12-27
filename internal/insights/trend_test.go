package insights

import (
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// histRun is a completed closed-loop run on day d with p99 = 2p and 10
// windows scattered +-2% (none when n is 0).
func histRun(id string, d int, p float64, n int) models.FinalResult {
	r := models.FinalResult{SchemaVersion: 2, Latency: models.LatencyStats{P50: p, P95: 1.5 * p, P99: 2 * p, Count: 10000},
		Throughput: 1000, SuccessRate: 100, Metrics: models.MetricsSnapshot{TotalRequests: 10000}}
	r.Test.ID, r.Test.Status = id, models.StatusCompleted
	r.Test.CreatedAt = time.Date(2026, 12, 10+d, 9, 0, 0, 0, time.UTC)
	r.Test.Config = models.TestConfig{Method: "GET", URL: "http://127.0.0.1:1/api", Workers: 10, DurationSeconds: 10}
	for i := 0; i < n; i++ {
		j := 1 + float64(i%5-2)*0.01
		r.Intervals = append(r.Intervals, models.IntervalStat{T: float64(i + 1), Requests: 1000, RPS: 1000 * j,
			P50Ms: p * j, P95Ms: 1.5 * p * j, P99Ms: 2 * p * j})
	}
	return r
}

func findingOf(rep Report, id string) *Finding {
	for i := range rep.Findings {
		if rep.Findings[i].ID == id {
			return &rep.Findings[i]
		}
	}
	return nil
}

// A run that continues a worsening streak, its own step significant, gets
// a warning; without windows the same streak is info and says it may be noise.
func TestTrendFindingOnAWorseningStreak(t *testing.T) {
	hist := []models.FinalResult{histRun("a", 0, 10, 10), histRun("b", 1, 11, 10), histRun("c", 2, 12, 10)}
	cur := histRun("d", 3, 15, 10)
	f := findingOf(AnalyzeWith(cur, Extra{History: hist}), "trend")
	if f == nil || f.Severity != Warning || !strings.HasPrefix(f.Title, "p99 has risen 3 runs in a row, +50% since 10 Dec") {
		t.Fatalf("finding %+v", f)
	}
	if !strings.Contains(f.Detail, "real slowdown") || !strings.Contains(f.Next, "brench history trend http://127.0.0.1:1/api --metric p99") {
		t.Fatalf("detail %q next %q", f.Detail, f.Next)
	}

	var bare []models.FinalResult
	for _, h := range hist {
		h.Intervals = nil
		bare = append(bare, h)
	}
	cur.Intervals = nil
	f = findingOf(AnalyzeWith(cur, Extra{History: bare}), "trend")
	if f == nil || f.Severity != Info || strings.Contains(f.Detail, "real") || !strings.Contains(f.Detail, "may be noise") {
		t.Fatalf("untested finding %+v", f)
	}
}

// No finding without history, with one earlier run, on a flat or better
// run, against another target or another load shape, or from later runs.
func TestNoTrendFindingWithoutAStreak(t *testing.T) {
	cases := map[string]struct {
		hist []models.FinalResult
		cur  models.FinalResult
	}{
		"no history":  {nil, histRun("d", 3, 15, 10)},
		"one earlier": {[]models.FinalResult{histRun("c", 2, 12, 10)}, histRun("d", 3, 15, 10)},
		"better":      {[]models.FinalResult{histRun("a", 0, 10, 10), histRun("b", 1, 11, 10)}, histRun("d", 3, 9, 10)},
		"later runs":  {[]models.FinalResult{histRun("a", 5, 10, 10), histRun("b", 6, 11, 10)}, histRun("d", 3, 15, 10)},
	}
	other := histRun("d", 3, 15, 10)
	other.Test.Config.URL = "http://127.0.0.1:2/"
	cases["other target"] = struct {
		hist []models.FinalResult
		cur  models.FinalResult
	}{[]models.FinalResult{histRun("a", 0, 10, 10), histRun("b", 1, 11, 10)}, other}
	shape := histRun("d", 3, 15, 10)
	shape.Test.Config.Workers = 50
	cases["other shape"] = struct {
		hist []models.FinalResult
		cur  models.FinalResult
	}{[]models.FinalResult{histRun("a", 0, 10, 10), histRun("b", 1, 11, 10)}, shape}
	for name, tc := range cases {
		if f := findingOf(AnalyzeWith(tc.cur, Extra{History: tc.hist}), "trend"); f != nil {
			t.Errorf("%s: unexpected finding %+v", name, f)
		}
	}
}

// p99 is named before p50 when both continue a streak with significant steps,
// even when the p50 streak is longer.
func TestTrendFindingPrefersP99(t *testing.T) {
	// p50 rises every run; p99 only in the last two
	mk := func(id string, d int, p50, p99 float64) models.FinalResult {
		r := histRun(id, d, p50, 10)
		r.Latency.P99 = p99
		for i := range r.Intervals {
			j := 1 + float64(i%5-2)*0.01
			r.Intervals[i].P99Ms = p99 * j
		}
		return r
	}
	hist := []models.FinalResult{mk("a", 0, 10, 30), mk("b", 1, 11, 31), mk("c", 2, 12, 30), mk("d", 3, 13, 33)}
	f := findingOf(AnalyzeWith(mk("e", 4, 14, 40), Extra{History: hist}), "trend")
	if f == nil || !strings.HasPrefix(f.Title, "p99 has risen 2 runs in a row") {
		t.Fatalf("finding %+v", f)
	}
}
