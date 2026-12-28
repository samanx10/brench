package trend

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

var day0 = time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)

// run is a completed run on day d whose p50/p99 are p, 2p, with n
// per-second windows scattered +-2% around the same values (no windows:
// n = 0, like a schema-1 run).
func run(id string, d int, p, rps float64, n int) models.FinalResult {
	r := models.FinalResult{
		Latency:    models.LatencyStats{P50: p, P95: 1.5 * p, P99: 2 * p},
		Throughput: rps,
		Metrics:    models.MetricsSnapshot{TotalRequests: 10000},
	}
	r.Test.ID = id
	r.Test.Status = models.StatusCompleted
	r.Test.CreatedAt = day0.AddDate(0, 0, d)
	r.Test.Config = models.TestConfig{Method: "GET", URL: "http://127.0.0.1:1/api", Workers: 10, DurationSeconds: 10}
	for i := 0; i < n; i++ {
		j := 1 + float64(i%5-2)*0.01
		r.Intervals = append(r.Intervals, models.IntervalStat{T: float64(i + 1), Requests: 1000, RPS: rps * j,
			P50Ms: p * j, P95Ms: 1.5 * p * j, P99Ms: 2 * p * j})
	}
	return r
}

func build(t *testing.T, runs []models.FinalResult, metric string) Trend {
	t.Helper()
	tr, err := Build(runs, Selector{Target: "http://127.0.0.1:1/api"}, Options{Metric: metric})
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

// p99 rose three runs in a row, the last step by 20% with clearly separated
// windows: the streak, the change since its start and a tested slowdown.
func TestRisingStreakWithSignificantLastStep(t *testing.T) {
	runs := []models.FinalResult{run("a", 0, 10, 100, 10), run("b", 1, 10, 100, 10), run("c", 2, 10.5, 100, 10), run("d", 3, 11, 100, 10), run("e", 4, 13.2, 100, 10)}
	tr := build(t, runs, "p99")
	if tr.Streak != 3 || tr.StreakDirection != DirWorse {
		t.Fatalf("streak %d %s, want 3 worse", tr.Streak, tr.StreakDirection)
	}
	if tr.SinceID != "b" || tr.SinceChange == nil || *tr.SinceChange < 0.31 || *tr.SinceChange > 0.33 {
		t.Fatalf("since %s %v, want b +32%%", tr.SinceID, tr.SinceChange)
	}
	last := tr.Points[len(tr.Points)-1]
	if last.Status != "worse" || last.P == nil || *last.P >= 0.05 {
		t.Fatalf("last step %s p=%v, want a significant worsening", last.Status, last.P)
	}
	for _, want := range []string{"p99 has risen 3 runs in a row, +32% since 11 Dec", "the last change was a real slowdown (p "} {
		if !strings.Contains(tr.Reading, want) {
			t.Errorf("reading %q lacks %q", tr.Reading, want)
		}
	}
}

// Steps of 5% inside +-2% scatter over 10 windows are still separated, but
// without windows nothing is tested and the reading says it may be noise.
func TestUntestedStepsNeverClaimSignificance(t *testing.T) {
	runs := []models.FinalResult{run("a", 0, 10, 100, 0), run("b", 1, 11, 100, 0), run("c", 2, 12, 100, 0), run("d", 3, 13, 100, 0)}
	tr := build(t, runs, "p99")
	if tr.Streak != 3 {
		t.Fatalf("streak %d, want 3", tr.Streak)
	}
	for _, p := range tr.Points[1:] {
		if p.Status != "untested" || p.P != nil {
			t.Fatalf("step %s: %s %v, want untested", p.ID, p.Status, p.P)
		}
	}
	if strings.Contains(tr.Reading, "real") || !strings.Contains(tr.Reading, "may be noise") || !strings.Contains(tr.Reading, "No single step is significant") {
		t.Fatalf("reading %q", tr.Reading)
	}
}

// A run with another load shape is listed, named and left out of the steps.
func TestOtherShapesAreListedNotCompared(t *testing.T) {
	odd := run("x", 1, 50, 100, 10)
	odd.Test.Config.Workers = 50
	runs := []models.FinalResult{run("a", 0, 10, 100, 10), odd, run("b", 2, 10, 100, 10)}
	tr := build(t, runs, "p99")
	if tr.Comparable != 2 || len(tr.OtherShapes) != 1 || tr.Points[1].Comparable || tr.Points[1].Change != nil {
		t.Fatalf("comparable %d, other %v, point %+v", tr.Comparable, tr.OtherShapes, tr.Points[1])
	}
	if c := tr.Points[2].Change; c == nil || *c != 0 {
		t.Fatalf("b's step should be against a, got %v", c)
	}
	if !strings.Contains(strings.Join(tr.Notes, " "), "closed loop, 50 workers, 10s") {
		t.Fatalf("notes %q do not name the other shape", tr.Notes)
	}
	if !strings.Contains(tr.Reading, "held steady") {
		t.Fatalf("reading %q", tr.Reading)
	}
}

func TestOneRunHasNoTrend(t *testing.T) {
	tr := build(t, []models.FinalResult{run("a", 0, 10, 100, 10)}, "p99")
	if !strings.Contains(tr.Reading, "no trend yet") || tr.Streak != 0 {
		t.Fatalf("reading %q", tr.Reading)
	}
}

// Falling throughput is a worsening; an improving p50 is "fallen".
func TestDirectionsPerMetric(t *testing.T) {
	runs := []models.FinalResult{run("a", 0, 12, 120, 10), run("b", 1, 11, 110, 10), run("c", 2, 10, 100, 10)}
	rps := build(t, runs, "throughput")
	if rps.StreakDirection != DirWorse || rps.Streak != 2 || !strings.HasPrefix(rps.Reading, "Throughput has fallen 2 runs in a row") {
		t.Fatalf("rps: %d %s %q", rps.Streak, rps.StreakDirection, rps.Reading)
	}
	p50 := build(t, runs, "p50")
	if p50.StreakDirection != DirBetter || !strings.HasPrefix(p50.Reading, "p50 has fallen 2 runs in a row") || !strings.Contains(p50.Reading, "real improvement") {
		t.Fatalf("p50: %s %q", p50.StreakDirection, p50.Reading)
	}
	if _, err := ParseMetric("p42"); err == nil {
		t.Fatal("p42 parsed")
	}
}

// Error rate steps are in points; a 0 -> 0 history is flat.
func TestErrorsInPoints(t *testing.T) {
	a, b := run("a", 0, 10, 100, 10), run("b", 1, 10, 100, 10)
	b.Metrics.FailedRequests = 200 // 2%
	tr := build(t, []models.FinalResult{a, b}, "errors")
	if c := tr.Points[1].Change; c == nil || *c != 2 || tr.Unit != "%" || ChangeText(Errors, *c) != "+2.00 pp" {
		t.Fatalf("change %v unit %s", c, tr.Unit)
	}
	if !strings.HasPrefix(tr.Reading, "The error rate rose in the last run, +2.00 pp since 10 Dec") {
		t.Fatalf("reading %q", tr.Reading)
	}
}

// Groups and selection: credentials never reach the key, a bare URL or a
// name selects, failed runs are skipped, --last keeps the newest.
func TestGroupsSelectAndRedact(t *testing.T) {
	sec := run("s", 0, 10, 100, 10)
	sec.Test.Config.URL = "http://user:pw@127.0.0.1:1/x?token=abc"
	named := run("n", 1, 10, 100, 10)
	named.Test.Config.Name = "checkout"
	failed := run("f", 2, 10, 100, 10)
	failed.Test.Status = models.StatusFailed
	runs := []models.FinalResult{sec, named, failed, run("a", 3, 10, 100, 10)}
	gs := Groups(runs)
	if len(gs) != 2 || gs[0].Target != "GET http://127.0.0.1:1/api" || gs[0].Runs != 2 || gs[0].LatestID != "a" {
		t.Fatalf("groups %+v", gs)
	}
	b, _ := json.Marshal(gs)
	if strings.Contains(string(b), "pw") || strings.Contains(string(b), "abc") {
		t.Fatalf("groups leak credentials: %s", b)
	}
	if _, err := Build(runs, Selector{Target: "http://user:pw@127.0.0.1:1/x?token=abc"}, Options{}); err != nil {
		t.Fatalf("select by the raw URL: %v", err)
	}
	tr, err := Build(runs, Selector{Name: "checkout"}, Options{})
	if err != nil || len(tr.Points) != 1 || tr.Name != "checkout" {
		t.Fatalf("by name: %+v %v", tr, err)
	}
	if _, err := Build(runs, Selector{Target: "http://nope/"}, Options{}); err == nil {
		t.Fatal("unknown target selected runs")
	}
	many := []models.FinalResult{}
	for i := 0; i < 30; i++ {
		many = append(many, run(string(rune('A'+i)), i, 10, 100, 0))
	}
	tr = build(t, many, "p99")
	if len(tr.Points) != DefaultLast || tr.Points[len(tr.Points)-1].ID != string(rune('A'+29)) {
		t.Fatalf("last: %d points", len(tr.Points))
	}
}

// CLI run ids share their first digits for days ("cli-" and the start time
// in nanoseconds), so the short id is their end; a server UUID keeps its
// start.
func TestShortIDTellsRunsApart(t *testing.T) {
	for id, want := range map[string]string{
		"cli-1798123456789012345":              "89012345",
		"cli-1798123456700000001":              "00000001",
		"3f2a9c1e-77aa-4b1c-9d2e-0123456789ab": "3f2a9c1e",
		"short":                                "short",
		"cli-1234":                             "cli-1234",
	} {
		if got := ShortID(id); got != want {
			t.Errorf("ShortID(%q) = %q, want %q", id, got, want)
		}
	}
}

// A -n run's duration is only a cap (3600 s): its shape is its count, so
// -n 5 and -n 100000 are not compared, and neither reads "3600s".
func TestShapeOfCountRuns(t *testing.T) {
	five, big, timed := run("a", 0, 1, 100, 0), run("b", 1, 1, 100, 0), run("c", 2, 1, 100, 0)
	five.Test.Config.DurationSeconds, five.Test.Config.Requests = 3600, 5
	big.Test.Config.DurationSeconds, big.Test.Config.Requests = 3600, 100000
	if got := Shape(five); got != "closed loop, 10 workers, 5 requests" {
		t.Fatalf("shape %q", got)
	}
	if Shape(five) == Shape(big) || Shape(big) == Shape(timed) {
		t.Fatalf("shapes %q %q %q must differ", Shape(five), Shape(big), Shape(timed))
	}
	one := five
	one.Test.Config.Requests = 1
	if got := Shape(one); !strings.HasSuffix(got, ", 1 request") {
		t.Fatalf("shape %q", got)
	}
}
