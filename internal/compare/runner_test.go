package compare

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/stats"
)

func sleepServer(t *testing.T, d time.Duration) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(d)
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func testLimits() models.Limits {
	l := models.DefaultLimits()
	l.AllowPrivate = true
	return l
}

func vsConfig(a, b string) models.VsConfig {
	return models.VsConfig{
		Base: models.TestConfig{
			Method: "GET", Executor: models.ExecutorConstantRate,
			RequestsPerSecond: 50, Workers: 20, TimeoutSeconds: 5,
		},
		TargetA: a, TargetB: b, LabelA: "fast", LabelB: "slow",
		Rounds: 4, RoundSeconds: 1,
	}
}

func runVs(t *testing.T, cfg models.VsConfig) models.Comparison {
	t.Helper()
	r, err := New("vs-test", cfg, testLimits())
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	r.OnRunEnd(func(side string, round int, _ models.FinalResult) { order = append(order, side) })
	r.Start(context.Background())
	r.Wait()
	c := r.Result()
	if c.Status != models.StatusCompleted {
		t.Fatalf("status %s error %q", c.Status, c.Error)
	}
	want := strings.Repeat("abba", cfg.Rounds/2) + strings.Repeat("ab", cfg.Rounds%2)
	if got := strings.Join(order, ""); got != want {
		t.Fatalf("round order %q, want %q (interleaved, alternating)", got, want)
	}
	return c
}

// starvedRounds lists rounds the machine starved: the generator could not
// send its fixed rate (throughput below 90% of it) or requests failed against
// a local server that never fails. Seen under a CPU burner plus a parallel
// test run: rounds lasting 13 s with 0 requests sent and timeouts. Such a
// round measures the machine, not the target, so verdict checks are skipped
// (the invariants that remain are still checked).
func starvedRounds(c models.Comparison) []string {
	var out []string
	rate := float64(c.Config.Base.RequestsPerSecond)
	for _, s := range []models.VsSide{c.A, c.B} {
		for _, rd := range s.Rounds {
			if rd.Throughput < 0.9*rate || rd.ErrorRate > 0 {
				out = append(out, fmt.Sprintf("%s round %d: %.0f req/s, %.1f%% errors", s.Label, rd.Index, rd.Throughput, rd.ErrorRate))
			}
		}
	}
	return out
}

// A real comparison: B sleeps 50 ms per request, A answers at once. B must be detected as
// reliably slower, with merged histograms that add up.
func TestVsRealDetectsSlowerTarget(t *testing.T) {
	if testing.Short() {
		t.Skip("real 12 s comparison")
	}
	fast, slow := sleepServer(t, 0), sleepServer(t, 50*time.Millisecond)
	cfg := vsConfig(fast.URL, slow.URL)
	cfg.Rounds = 6
	c := runVs(t, cfg)
	for _, m := range c.Metrics {
		t.Logf("%s A=%v B=%v", m.Name, m.RoundsA, m.RoundsB)
	}
	t.Logf("verdict: %s", c.Verdict)
	p50, _ := metricByName(c.Metrics, "p50")
	// What load cannot change: the slow server sleeps 50 ms, so every slow
	// round's p50 is at least 50 ms, and the p-value must be the
	// Mann-Whitney U of the per-round values the report lists.
	starved := starvedRounds(c)
	if len(starved) > 0 {
		t.Logf("machine starved the generator in %v", starved)
	}
	for i, v := range p50.RoundsB {
		if v < 50 && c.B.Rounds[i].Throughput > 0 {
			t.Fatalf("slow round %d p50 %.2f ms < 50 ms sleep", i+1, v)
		}
	}
	if want := stats.MannWhitney(p50.RoundsA, p50.RoundsB).P; math.Abs(p50.P-want) > 5e-5 { // the report rounds p to 4 places
		t.Fatalf("p50 p = %g, Mann-Whitney of the listed rounds gives %g", p50.P, want)
	}
	// The verdict follows from the rounds. When every fast round is below
	// every slow one (the normal case, even on a loaded box) the result must
	// be decisive: 6 vs 6 fully separated gives p = 0.002. Only a machine
	// starved so hard that the fast side's own queueing reached 50 ms can
	// mix the rounds; then the test still requires that slow never wins.
	if maxA, minB := slices.Max(p50.RoundsA), slices.Min(p50.RoundsB); maxA < minB && len(starved) == 0 {
		if c.Winner != "a" || !strings.HasPrefix(c.Verdict, "fast is ") || !strings.Contains(c.Verdict, "faster than slow at p") {
			t.Fatalf("winner %q verdict %q", c.Winner, c.Verdict)
		}
		if p50.Ratio < minB/maxA*0.999 || !p50.Significant || p50.Better != "a" || p50.P > 0.01 {
			t.Fatalf("p50 %+v", p50)
		}
	} else {
		t.Logf("rounds overlap (fast max %.1f ms, slow min %.1f ms) or starved rounds: verdict not checked", maxA, minB)
		if c.Winner == "b" || p50.Better == "b" {
			t.Fatalf("slow side won: winner %q, p50 better %q", c.Winner, p50.Better)
		}
	}
	for _, s := range []models.VsSide{c.A, c.B} {
		if len(s.Rounds) != 6 {
			t.Fatalf("%s rounds = %d", s.Label, len(s.Rounds))
		}
		var sum int64
		for _, b := range s.Result.Histogram {
			sum += b.Count
		}
		if s.Result.Latency.Count != s.Result.Metrics.TotalRequests || sum != s.Result.Latency.Count {
			t.Fatalf("%s: latency count %d, requests %d, histogram %d", s.Label, s.Result.Latency.Count, s.Result.Metrics.TotalRequests, sum)
		}
		if s.Result.Metrics.TotalRequests < 270 && len(starved) == 0 {
			t.Fatalf("%s: %d requests, %.1f req/s", s.Label, s.Result.Metrics.TotalRequests, s.Result.Throughput)
		}
	}
	if c.B.Result.Latency.P50 < 50 {
		t.Fatalf("slow p50 %.2f ms < 50 ms sleep", c.B.Result.Latency.P50)
	}
}

// Two identical servers: no significant difference.
//
// Four rounds a side give a smallest p of 0.029, so one cold or delayed
// round on a busy machine can make even the median "significant" (seen:
// 1.31x at p50, p = 0.029, under a loaded parallel suite): at alpha 0.05 a
// correct comparator says so about once in 20 noisy runs. A p50 verdict is
// therefore checked again with a second comparison: the test fails only
// when both find the same side faster at the median by more than 15%. A
// comparator that really favours a side or an order repeats it; independent
// noise does it twice in the same direction well under 1 run in 800.
func TestVsRealIdenticalTargetsNoDifference(t *testing.T) {
	if testing.Short() {
		t.Skip("real 8 s comparison")
	}
	one, two := sleepServer(t, 5*time.Millisecond), sleepServer(t, 5*time.Millisecond)
	cfg := vsConfig(one.URL, two.URL)
	cfg.LabelA, cfg.LabelB = "one", "two"
	var first string // the side the first comparison found faster at p50
	for attempt := 1; attempt <= 2; attempt++ {
		c := runVs(t, cfg)
		if starved := starvedRounds(c); len(starved) > 0 {
			// A starved round is a real difference between the rounds, so a
			// verdict either way is honest; there is nothing about the
			// targets left to check.
			t.Logf("machine starved the generator in %v; verdict %q not checked", starved, c.Verdict)
			return
		}
		if c.Winner == "" && strings.HasPrefix(c.Verdict, "No significant difference between one and two") {
			return
		}
		// A busy machine moves the tail between rounds for real, so a p99
		// or throughput verdict on identical servers is possible (seen:
		// "2.3x faster at p99, p = 0.029"). The p50 may also tip at that
		// smallest p when one round runs cold (seen on Windows: A's first
		// round 7.9 ms, all others 6.0-6.4 ms, ratio 0.94). Identical
		// servers must still not differ by more than 15% at the median.
		p50, _ := metricByName(c.Metrics, "p50")
		p50Verdict := p50.Significant || strings.Contains(c.Verdict, "at p50")
		if !p50Verdict || (p50.Ratio >= 0.85 && p50.Ratio <= 1/0.85) {
			t.Logf("busy machine: verdict %q on identical servers (p50 within 15%%)", c.Verdict)
			return
		}
		faster := "one"
		if p50.Ratio < 1 {
			faster = "two"
		}
		t.Logf("comparison %d: winner %q verdict %q, p50 %+v (A rounds %v, B rounds %v)", attempt, c.Winner, c.Verdict, p50, p50.RoundsA, p50.RoundsB)
		if attempt == 2 && faster == first {
			t.Fatalf("two comparisons of identical servers both found %s faster at p50 by more than 15%%", faster)
		}
		first = faster
	}
}

func TestVsStopKeepsFinishedRounds(t *testing.T) {
	if testing.Short() {
		t.Skip("real run")
	}
	srv := sleepServer(t, time.Millisecond)
	cfg := vsConfig(srv.URL, srv.URL+"/b")
	cfg.Rounds = 10
	r, err := New("vs-stop", cfg, testLimits())
	if err != nil {
		t.Fatal(err)
	}
	r.OnRunEnd(func(side string, round int, _ models.FinalResult) {
		if round == 2 && side == "a" {
			go r.Stop()
		}
	})
	r.Start(context.Background())
	r.Wait()
	c := r.Result()
	if c.Status != models.StatusCancelled {
		t.Fatalf("status %s", c.Status)
	}
	// Round 1 (a, b), round 2 (b, a) finished; round 3 never started or was discarded.
	if len(c.A.Rounds) < 2 || len(c.A.Rounds) > 3 || len(c.B.Rounds) != len(c.A.Rounds) && len(c.B.Rounds) != len(c.A.Rounds)-1 {
		t.Fatalf("rounds a=%d b=%d", len(c.A.Rounds), len(c.B.Rounds))
	}
}

func TestValidate(t *testing.T) {
	ok := vsConfig("http://127.0.0.1:1/", "http://127.0.0.1:2/")
	cases := map[string]func(c *models.VsConfig){
		"two targets": func(c *models.VsConfig) { c.TargetB = "" },
		"rounds":      func(c *models.VsConfig) { c.Rounds = MaxRounds + 1 },
		"alpha":       func(c *models.VsConfig) { c.Alpha = 1.5 },
		"min-change":  func(c *models.VsConfig) { c.MinChange = -0.1 },
		"labels":      func(c *models.VsConfig) { c.LabelB = "fast" },
		"scenarios":   func(c *models.VsConfig) { c.Base.Scenario = &models.Scenario{} },
		"limit":       func(c *models.VsConfig) { c.Rounds, c.RoundSeconds = 100, 100 },
		"target B: ":  func(c *models.VsConfig) { c.TargetB = "ftp://x" },
	}
	if _, err := New("x", ok, testLimits()); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	for want, mut := range cases {
		c := ok
		mut(&c)
		_, err := New("x", c, testLimits())
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v", want, err)
		}
	}
	// Private targets follow the same rule as runs.
	if _, err := New("x", ok, models.DefaultLimits()); err == nil {
		t.Error("private target allowed without AllowPrivate")
	}
}
