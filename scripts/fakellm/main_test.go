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
	// The server records a stream after its last write, which can be after
	// the client has read it and the run has ended: Close waits for every
	// handler to return, so all streams are counted.
	srv.Close()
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
		var gapSum float64
		for _, s := range seen[li*perLevel : (li+1)*perLevel] {
			ttft = append(ttft, ms(s.TTFT))
			for _, g := range s.Gaps {
				gaps = append(gaps, ms(g))
				gapSum += ms(g)
			}
			speed = append(speed, float64(s.Tokens)/s.Gen.Seconds())
		}
		meanGap := gapSum / float64(max(1, len(gaps)))
		t.Logf("c=%d server: TTFT p50 %.2fms (configured 150), ITL p50 %.2fms mean %.2fms (configured 15); brench ITL p50 %.2fms mean %.2fms",
			l.Concurrency, median(ttft), median(gaps), meanGap, l.ITL.P50, l.ITL.Avg)
		// Client TTFT also covers sending the request and the time until the
		// server's handler runs, which the server cannot see; the server's
		// own timestamp is taken after its write returns, which a descheduled
		// server takes late. At c=1 that is loopback delivery (allow 2 ms).
		// With several streams in flight on a busy machine both effects grow
		// (seen: brench +21 ms and -8 ms against the server at c=4..8 under a
		// CPU burner), so there the difference is only logged.
		if l.Concurrency == 1 {
			c.within("TTFT p50 ms", l.TTFT.P50, median(ttft), 0.10, 2)
		} else {
			t.Logf("c=%d TTFT p50 brench %.2fms, server %.2fms (%+.1f%%)", l.Concurrency, l.TTFT.P50, median(ttft), (l.TTFT.P50/median(ttft)-1)*100)
		}
		// ITL: compare means, not medians. A client starved while tokens
		// queue in its socket reads them in bursts, which moves the median
		// gap anywhere (seen: 0.2 ms against the server's 9.7 ms), but the
		// gaps of a stream still add up to its last read minus its first, so
		// the mean only moves by the lag at the stream's two ends.
		c.within("ITL mean ms", l.ITL.Avg, meanGap, 0.10, 1)
		c.within("per-stream tok/s p50", l.PerStreamTokensPerSec.P50, median(speed), 0.10, 0)
		if l.TokensEstimated || l.OutputTokens != perLevel*40 {
			c.Errorf("c=%d tokens %d estimated %v", l.Concurrency, l.OutputTokens, l.TokensEstimated)
		}
	}
	// Aggregate throughput scales with concurrency on a server that does not saturate.
	// Ideal is 8x; a starved client or server gets less (seen: 3.4x under a
	// CPU burner), but it must still clearly scale.
	if r := run.Levels[2].OutputTokensPerSec / run.Levels[0].OutputTokensPerSec; r < 2.5 {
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
//
// It used to assert knee == 4 outright, which a busy machine breaks for a
// real reason: at c=4 a slot sits idle while the client turns a finished
// stream into the next request, but at c=8 a queued request takes the slot
// at once. When the client is starved that idle time is large, c=8 really
// is >10% faster than c=4 and the knee moves. So the test asserts what load
// cannot change: throughput never beats the 4-slot capacity (streams are
// paced on an absolute schedule and never finish early), requests really
// queue at c=8, brench's TTFT includes the queue the server saw, and the
// knee brench reports is the knee the server's own records show.
func TestKneeFromSaturatedServer(t *testing.T) {
	const (
		ttft, itl = 20 * time.Millisecond, 5 * time.Millisecond
		tokens    = 20
		slots     = 4
		perLevel  = 24
	)
	var mu sync.Mutex
	var seen []StreamTiming
	srv := httptest.NewServer(Handler(Config{TTFT: ttft, ITL: itl, Tokens: tokens, Usage: true, Slots: slots,
		Observe: func(s StreamTiming) { mu.Lock(); seen = append(seen, s); mu.Unlock() }}))
	defer srv.Close()
	levels := []int{1, 2, 4, 8}
	run := llm.Run(context.Background(), models.LLMConfig{
		BaseURL: srv.URL + "/v1", Model: "fake", PromptSet: "short", Concurrency: levels, RequestsPerLevel: perLevel, TimeoutSeconds: 10,
	}, llm.Options{AllowPrivate: true})
	if run.Status != "completed" || len(run.Levels) != len(levels) {
		t.Fatalf("status %s, %d levels: %s", run.Status, len(run.Levels), run.Error)
	}
	// The handler records a stream (Observe) after its last write, so the
	// client can finish before the last record lands: Close waits for every
	// handler to return.
	srv.Close()
	mu.Lock()
	sort.Slice(seen, func(i, j int) bool { return seen[i].Arrived.Before(seen[j].Arrived) })
	mu.Unlock()
	if len(seen) != perLevel*len(levels) {
		t.Fatalf("server completed %d streams, want %d", len(seen), perLevel*len(levels))
	}

	// One slot can produce at most tokens per (TTFT + (tokens-1)*ITL).
	perSlot := tokens / (ttft + (tokens-1)*itl).Seconds()
	server := make([]models.LLMLevel, len(levels))
	for i, l := range run.Levels {
		if l.Failed != 0 || l.Requests != perLevel {
			t.Fatalf("c=%d requests %d failed %d %v", l.Concurrency, l.Requests, l.Failed, l.Errors)
		}
		capacity := perSlot * float64(min(l.Concurrency, slots))
		if l.OutputTokensPerSec > capacity*1.02 {
			t.Errorf("c=%d: %.0f tok/s beats the %d-slot capacity %.0f tok/s", l.Concurrency, l.OutputTokensPerSec, min(l.Concurrency, slots), capacity)
		}
		// The server's view of the same level: tokens over its first arrival
		// to its last [DONE].
		ss := seen[i*perLevel : (i+1)*perLevel]
		first, last, n := ss[0].Arrived, time.Time{}, 0
		var queued, srvTTFT []float64
		for _, s := range ss {
			if end := s.Arrived.Add(s.TTFT + s.Gen); end.After(last) {
				last = end
			}
			n += s.Tokens
			queued = append(queued, ms(s.Queued))
			srvTTFT = append(srvTTFT, ms(s.TTFT))
		}
		server[i] = models.LLMLevel{Concurrency: l.Concurrency, Requests: perLevel, OutputTokensPerSec: float64(n) / last.Sub(first).Seconds()}
		t.Logf("c=%d: brench %.0f tok/s, server %.0f tok/s (cap %.0f); TTFT p50 brench %.1fms server %.1fms; queue p50 %.1fms",
			l.Concurrency, l.OutputTokensPerSec, server[i].OutputTokensPerSec, capacity, l.TTFT.P50, median(srvTTFT), median(queued))
		// brench's TTFT starts before the request is sent, so it contains
		// the server's (queue included). 2 ms covers the server's coarser clock.
		if l.TTFT.P50 < median(srvTTFT)*0.95-2 {
			t.Errorf("c=%d: brench TTFT p50 %.1fms is below the server's %.1fms", l.Concurrency, l.TTFT.P50, median(srvTTFT))
		}
		if l.Concurrency == 8 {
			waited := 0
			for _, q := range queued {
				if q > 1 {
					waited++
				}
			}
			// 8 streams in flight and 4 slots: after the first wave, requests
			// wait for a slot. A starved client keeps fewer in flight, so ask
			// for a third, not all.
			if waited < perLevel/3 {
				t.Errorf("c=8: only %d of %d requests waited for a slot", waited, perLevel)
			}
		}
	}
	k, ok := llm.Knee(run.Levels)
	sk, sok := llm.Knee(server)
	t.Logf("knee: brench %d (%v), server records %d (%v); tok/s brench %v", k, ok, sk, sok, tps(run.Levels))
	if clear := unambiguous(server, 0.05); clear && (k != sk || ok != sok) {
		t.Errorf("brench knee %d (%v) but the server's records give %d (%v)", k, ok, sk, sok)
	} else if !clear {
		t.Log("server scaling is within 5% of the knee threshold at some level; knee agreement not checked")
	}
	t.Log(run.Verdict)
}

// unambiguous reports whether every level-to-level throughput ratio is at
// least margin away from the knee threshold (1 + 10%), so two measurements
// a few percent apart cannot disagree about the knee.
func unambiguous(ls []models.LLMLevel, margin float64) bool {
	for i := 1; i < len(ls); i++ {
		r := ls[i].OutputTokensPerSec / ls[i-1].OutputTokensPerSec
		if math.Abs(r-1.10) < margin {
			return false
		}
	}
	return true
}

func tps(ls []models.LLMLevel) []float64 {
	var out []float64
	for _, l := range ls {
		out = append(out, l.OutputTokensPerSec)
	}
	return out
}
