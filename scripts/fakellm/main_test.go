package main

import (
	"context"
	"fmt"
	"math"
	"net/http/httptest"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/llm"
	"github.com/samanx10/brench/internal/models"
)

// checker collects misses instead of failing at once, so a run disturbed by
// a busy machine can be retried.
type checker struct {
	t    *testing.T
	miss []string
}

func (c *checker) Errorf(f string, a ...any) { c.miss = append(c.miss, fmt.Sprintf(f, a...)) }

// within checks got against the server-side truth want: within tol, or
// within floor for values so small that a relative bound is meaningless.
func (c *checker) within(name string, got, want, tol, floor float64) {
	c.t.Helper()
	if d := math.Abs(got - want); d > want*tol && d > floor {
		c.Errorf("%s = %.2f, server saw %.2f (±%.0f%%)", name, got, want, tol*100)
	} else {
		c.t.Logf("%s = %.2f (server saw %.2f, error %+.1f%%)", name, got, want, (got-want)/want*100)
	}
}

// TestBrenchRecoversConfiguredLatency is the acceptance check: brench llm must
// measure the TTFT, ITL and per-stream speed fakellm really produced within
// 10%. The reference is the server's own record of when it wrote each token,
// not the configured TTFT/ITL: on a busy machine the server's timers fire
// late and it catches up in bursts, and brench is right to report that.
// A client goroutine starved while tokens queue in its socket can still blur
// gaps, so up to three attempts are made; every attempt is logged.
func TestBrenchRecoversConfiguredLatency(t *testing.T) {
	var miss []string
	for attempt := 1; attempt <= 3; attempt++ {
		c := &checker{t: t}
		recoverOnce(c)
		if len(c.miss) == 0 {
			return
		}
		t.Logf("attempt %d missed: %v", attempt, c.miss)
		miss = c.miss
	}
	t.Fatalf("brench did not recover the latency the server produced: %v", miss)
}

func recoverOnce(c *checker) {
	t := c.t
	const perLevel = 12
	var mu sync.Mutex
	var seen []StreamTiming
	cfg := Config{TTFT: 150 * time.Millisecond, ITL: 15 * time.Millisecond, Tokens: 40, Usage: true,
		Observe: func(s StreamTiming) { mu.Lock(); seen = append(seen, s); mu.Unlock() }}
	srv := httptest.NewServer(Handler(cfg))
	defer srv.Close()
	run := llm.Run(context.Background(), models.LLMConfig{
		BaseURL: srv.URL + "/v1", Model: "fake", PromptSet: "short", MaxTokens: 256,
		Concurrency: []int{1, 4, 8}, RequestsPerLevel: perLevel, TimeoutSeconds: 10,
	}, llm.Options{AllowPrivate: true})
	if run.Status != "completed" {
		t.Fatalf("status %s: %s", run.Status, run.Error)
	}
	// Levels run one after another, so arrival order splits the streams by level.
	mu.Lock()
	sort.Slice(seen, func(i, j int) bool { return seen[i].Arrived.Before(seen[j].Arrived) })
	mu.Unlock()
	if len(seen) != perLevel*len(run.Levels) {
		t.Fatalf("server completed %d streams, want %d", len(seen), perLevel*len(run.Levels))
	}
	for li, l := range run.Levels {
		if l.Failed != 0 || l.Requests != perLevel {
			t.Fatalf("c=%d requests %d failed %d %v", l.Concurrency, l.Requests, l.Failed, l.Errors)
		}
		var ttft, gaps, speed []float64
		for _, s := range seen[li*perLevel : (li+1)*perLevel] {
			ttft = append(ttft, ms(s.TTFT))
			for _, g := range s.Gaps {
				gaps = append(gaps, ms(g))
			}
			speed = append(speed, float64(s.Tokens)/s.Gen.Seconds())
		}
		t.Logf("c=%d server: TTFT p50 %.2fms (configured 150), ITL p50 %.2fms (configured 15)", l.Concurrency, median(ttft), median(gaps))
		// Client TTFT also covers sending the request; allow 2 ms for that on loopback.
		c.within("TTFT p50 ms", l.TTFT.P50, median(ttft), 0.10, 2)
		c.within("ITL p50 ms", l.ITL.P50, median(gaps), 0.10, 1)
		c.within("per-stream tok/s p50", l.PerStreamTokensPerSec.P50, median(speed), 0.10, 0)
		if l.TokensEstimated || l.OutputTokens != perLevel*40 {
			c.Errorf("c=%d tokens %d estimated %v", l.Concurrency, l.OutputTokens, l.TokensEstimated)
		}
	}
	// Aggregate throughput scales with concurrency on a server that does not saturate.
	if r := run.Levels[2].OutputTokensPerSec / run.Levels[0].OutputTokensPerSec; r < 5 {
		c.Errorf("aggregate tok/s scaled only %.1fx from c=1 to c=8", r)
	}
	t.Log(run.Verdict)
}

func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

func median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	if n := len(s); n%2 == 0 {
		return (s[n/2-1] + s[n/2]) / 2
	}
	return s[len(s)/2]
}

func TestInjectedFailuresAreCounted(t *testing.T) {
	srv := httptest.NewServer(Handler(Config{ITL: time.Millisecond, Tokens: 10, ErrorRate: 0.3, CutRate: 0.3}))
	defer srv.Close()
	run := llm.Run(context.Background(), models.LLMConfig{
		BaseURL: srv.URL + "/v1", Model: "fake", PromptSet: "short", Concurrency: []int{4}, RequestsPerLevel: 200, TimeoutSeconds: 5,
	}, llm.Options{AllowPrivate: true})
	l := run.Levels[0]
	if l.Errors["http 500"] < 30 || l.Errors["stream cut"] < 20 || l.Requests-l.Failed < 60 {
		t.Fatalf("errors %v requests %d failed %d", l.Errors, l.Requests, l.Failed)
	}
	if l.StatusCodes[500] != l.Errors["http 500"] {
		t.Fatalf("status codes %v", l.StatusCodes)
	}
}

// TestKneeFromSaturatedServer: with 4 slots, throughput stops scaling after
// concurrency 4 and the queue shows up as TTFT.
func TestKneeFromSaturatedServer(t *testing.T) {
	srv := httptest.NewServer(Handler(Config{TTFT: 20 * time.Millisecond, ITL: 5 * time.Millisecond, Tokens: 20, Usage: true, Slots: 4}))
	defer srv.Close()
	run := llm.Run(context.Background(), models.LLMConfig{
		BaseURL: srv.URL + "/v1", Model: "fake", PromptSet: "short", Concurrency: []int{1, 2, 4, 8}, RequestsPerLevel: 24, TimeoutSeconds: 10,
	}, llm.Options{AllowPrivate: true})
	k, ok := llm.Knee(run.Levels)
	if !ok || k != 4 {
		t.Fatalf("knee %d %v; levels tok/s %v", k, ok, tps(run.Levels))
	}
	if run.Levels[3].TTFT.P50 < 2*run.Levels[2].TTFT.P50 {
		t.Errorf("queueing not visible in TTFT: c=4 %.1fms, c=8 %.1fms", run.Levels[2].TTFT.P50, run.Levels[3].TTFT.P50)
	}
	t.Log(run.Verdict)
}

func tps(ls []models.LLMLevel) []float64 {
	var out []float64
	for _, l := range ls {
		out = append(out, l.OutputTokensPerSec)
	}
	return out
}
