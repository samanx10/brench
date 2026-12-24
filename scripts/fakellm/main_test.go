package main

import (
	"context"
	"fmt"
	"math"
	"net/http/httptest"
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

func (c *checker) within(name string, got, want, tol float64) {
	c.t.Helper()
	if math.Abs(got-want) > want*tol {
		c.Errorf("%s = %.2f, want %.2f ±%.0f%%", name, got, want, tol*100)
	} else {
		c.t.Logf("%s = %.2f (configured %.2f, error %+.1f%%)", name, got, want, (got-want)/want*100)
	}
}

// TestBrenchRecoversConfiguredLatency is the acceptance check: brench llm must
// measure the TTFT and ITL fakellm was told to produce within 10%.
// A shared CI box can stall a whole level, so up to three attempts are made;
// every attempt is logged.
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
	t.Fatalf("brench did not recover the configured latency: %v", miss)
}

func recoverOnce(c *checker) {
	t := c.t
	cfg := Config{TTFT: 150 * time.Millisecond, ITL: 15 * time.Millisecond, Tokens: 40, Usage: true}
	srv := httptest.NewServer(Handler(cfg))
	defer srv.Close()
	run := llm.Run(context.Background(), models.LLMConfig{
		BaseURL: srv.URL + "/v1", Model: "fake", PromptSet: "short", MaxTokens: 256,
		Concurrency: []int{1, 4, 8}, RequestsPerLevel: 12, TimeoutSeconds: 10,
	}, llm.Options{AllowPrivate: true})
	if run.Status != "completed" {
		t.Fatalf("status %s: %s", run.Status, run.Error)
	}
	for _, l := range run.Levels {
		if l.Failed != 0 || l.Requests != 12 {
			t.Fatalf("c=%d requests %d failed %d %v", l.Concurrency, l.Requests, l.Failed, l.Errors)
		}
		c.within("TTFT p50 ms", l.TTFT.P50, 150, 0.10)
		c.within("ITL p50 ms", l.ITL.P50, 15, 0.10)
		// e2e - TTFT = 39 gaps, so per-stream tok/s ~ 40 / (39 * measured ITL).
		// (OS timers overshoot a little, so compare with the gap the server really made.)
		c.within("per-stream tok/s p50", l.PerStreamTokensPerSec.P50, 40/(39*l.ITL.P50/1000), 0.10)
		if l.TokensEstimated || l.OutputTokens != 12*40 {
			c.Errorf("c=%d tokens %d estimated %v", l.Concurrency, l.OutputTokens, l.TokensEstimated)
		}
	}
	// Aggregate throughput scales with concurrency on a server that does not saturate.
	if r := run.Levels[2].OutputTokensPerSec / run.Levels[0].OutputTokensPerSec; r < 5 {
		c.Errorf("aggregate tok/s scaled only %.1fx from c=1 to c=8", r)
	}
	t.Log(run.Verdict)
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
