package compare

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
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
	// On a busy machine the tail of the fast side can be noisy enough that p99
	// alone is not significant; the verdict then falls back to p50, which must be.
	if c.Winner != "a" || !strings.HasPrefix(c.Verdict, "fast is ") || !strings.Contains(c.Verdict, "faster than slow at p") {
		t.Fatalf("winner %q verdict %q", c.Winner, c.Verdict)
	}
	p50, _ := metricByName(c.Metrics, "p50")
	if p50.Ratio < 2 || !p50.Significant || p50.Better != "a" || p50.P > 0.01 {
		t.Fatalf("p50 %+v", p50)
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
		if s.Result.Metrics.TotalRequests < 270 {
			t.Fatalf("%s: %d requests, %.1f req/s", s.Label, s.Result.Metrics.TotalRequests, s.Result.Throughput)
		}
	}
	if c.B.Result.Latency.P50 < 50 {
		t.Fatalf("slow p50 %.2f ms < 50 ms sleep", c.B.Result.Latency.P50)
	}
}

// Two identical servers: no significant difference.
func TestVsRealIdenticalTargetsNoDifference(t *testing.T) {
	if testing.Short() {
		t.Skip("real 8 s comparison")
	}
	one, two := sleepServer(t, 5*time.Millisecond), sleepServer(t, 5*time.Millisecond)
	cfg := vsConfig(one.URL, two.URL)
	cfg.LabelA, cfg.LabelB = "one", "two"
	c := runVs(t, cfg)
	if c.Winner != "" || !strings.HasPrefix(c.Verdict, "No significant difference between one and two") {
		t.Fatalf("winner %q verdict %q", c.Winner, c.Verdict)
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
