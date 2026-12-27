package loadtest

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

func testLimits() models.Limits {
	l := models.DefaultLimits()
	l.AllowPrivate = true
	return l
}

// runEngine starts cfg against the server and waits for the final result.
func runEngine(t *testing.T, cfg models.TestConfig) models.FinalResult {
	t.Helper()
	e := NewEngine("t", cfg, testLimits())
	if err := e.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitDone(t, e, time.Duration(cfg.WarmupSeconds+cfg.DurationSeconds+cfg.TimeoutSeconds+5)*time.Second)
	return e.FinalResult()
}

// waitDone waits for the run to finish. A run has its own drain deadline
// (end of window + request timeout + 1 s), so not finishing within limit
// means something blocked. Then it dumps every goroutine (the evidence a
// starved machine and a real hang look different in), stops the engine and
// gives it a few seconds, so a failed test does not also block its cleanup.
func waitDone(t *testing.T, e *Engine, limit time.Duration) {
	t.Helper()
	stop := hardDeadline(t, limit+30*time.Second)
	defer stop()
	select {
	case <-e.done:
		return
	case <-time.After(limit):
	}
	t.Logf("run did not finish within %v (status %s); goroutines:\n%s", limit, e.Status(), allStacks())
	e.Stop()
	select {
	case <-e.done:
		t.Fatalf("run did not finish within %v; it stopped once cancelled", limit)
	case <-time.After(5 * time.Second):
		t.Fatalf("run did not finish within %v and ignored Stop for 5 s", limit)
	}
}

// hardDeadline crashes the test binary with every goroutine's stack if the
// test is still running after d. go test's own -timeout (10 min) would
// otherwise be the first thing to notice a hang, long after the fact and
// without saying which test. Call the returned func when the test is past
// the part that can hang.
func hardDeadline(t *testing.T, d time.Duration) func() {
	name := t.Name()
	timer := time.AfterFunc(d, func() {
		fmt.Fprintf(os.Stderr, "%s: hard deadline of %v exceeded; goroutines:\n%s\n", name, d, allStacks())
		panic(name + ": hard deadline exceeded")
	})
	return func() { timer.Stop() }
}

func allStacks() string {
	buf := make([]byte, 1<<20)
	return string(buf[:runtime.Stack(buf, true)])
}

// sleepCtx sleeps in a test handler but returns when the client goes away,
// so closing the test server never waits for a stalled handler.
func sleepCtx(r *http.Request, d time.Duration) {
	select {
	case <-time.After(d):
	case <-r.Context().Done():
	}
}

func okServer(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestEngineCompletesWhenDurationEnds(t *testing.T) {
	srv := okServer(t)
	fr := runEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 4, TimeoutSeconds: 5})
	if fr.Test.Status != models.StatusCompleted {
		t.Fatalf("status %q, want completed", fr.Test.Status)
	}
	// Every request is accounted for under a code; a starved box can see a
	// few network errors (code 0) against a local server (seen: 4 of 773).
	if fr.Metrics.TotalRequests == 0 || fr.StatusCodes[200]+fr.StatusCodes[0] != fr.Metrics.TotalRequests || fr.StatusCodes[200] < fr.Metrics.TotalRequests*9/10 {
		t.Fatalf("requests %d, codes %v", fr.Metrics.TotalRequests, fr.StatusCodes)
	}
	if fr.DurationSec != 1 {
		t.Fatalf("durationSec %v, want the measured window (1)", fr.DurationSec)
	}
	if fr.Latency.Count != fr.Metrics.TotalRequests {
		t.Fatalf("latency count %d != requests %d: percentiles must cover every request", fr.Latency.Count, fr.Metrics.TotalRequests)
	}
	if fr.Latency.Max < fr.Latency.P99 || fr.Latency.P99 < fr.Latency.P50 || fr.Latency.P50 < fr.Latency.Min {
		t.Fatalf("latency not ordered: %+v", fr.Latency)
	}
	if fr.Test.Config.Executor != models.ExecutorClosed || fr.Test.Config.Method != "GET" {
		t.Fatalf("config not normalised: %+v", fr.Test.Config)
	}
}

func TestEngineStopIsCancelled(t *testing.T) {
	srv := okServer(t)
	e := NewEngine("c", models.TestConfig{URL: srv.URL, DurationSeconds: 30, Workers: 4, TimeoutSeconds: 5}, testLimits())
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	e.Stop()
	waitDone(t, e, 3*time.Second)
	fr := e.FinalResult()
	if fr.Test.Status != models.StatusCancelled {
		t.Fatalf("status %q, want cancelled", fr.Test.Status)
	}
	// About 0.3 s ran; the bound shows the window ends at Stop, not at the
	// 30 s duration, with room for a sleep that overshoots on a busy runner.
	if fr.DurationSec <= 0 || fr.DurationSec > 5 {
		t.Fatalf("durationSec %v, want the ~0.3 s that ran", fr.DurationSec)
	}
	if fr.Metrics.TotalRequests == 0 {
		t.Fatalf("a cancelled run keeps its results")
	}
	if fr.Errors["context cancellation"] != 0 || fr.Metrics.FailedRequests != 0 {
		t.Fatalf("requests aborted by the stop must not count as errors: %v", fr.Errors)
	}
}

func TestEngineParentContextCancelIsCancelled(t *testing.T) {
	srv := okServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	e := NewEngine("p", models.TestConfig{URL: srv.URL, DurationSeconds: 30, Workers: 2, TimeoutSeconds: 5}, testLimits())
	if err := e.Start(ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	cancel()
	waitDone(t, e, 3*time.Second)
	if st := e.Status(); st != models.StatusCancelled {
		t.Fatalf("status %q, want cancelled", st)
	}
}

func TestEngineInvalidConfigFails(t *testing.T) {
	e := NewEngine("f", models.TestConfig{URL: "ftp://x", DurationSeconds: 1, Workers: 1}, testLimits())
	if err := e.Start(context.Background()); err == nil {
		t.Fatal("expected an error")
	}
	e.Wait() // must not block
	fr := e.FinalResult()
	if fr.Test.Status != models.StatusFailed || fr.Test.Error == "" {
		t.Fatalf("got %q %q", fr.Test.Status, fr.Test.Error)
	}
	if err := e.Start(context.Background()); err == nil {
		t.Fatal("a finished engine cannot start again")
	}
}

func TestEngineWarmupExcluded(t *testing.T) {
	// The server is cold for its first 400 ms, well inside the 1 s warmup.
	// Cold answers are slow and carry status 299, so a leaked warmup request
	// is identified by its status code rather than by a latency threshold
	// that a busy machine can cross on its own.
	start := time.Now()
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if time.Since(start) < 400*time.Millisecond {
			time.Sleep(100 * time.Millisecond)
			w.WriteHeader(299)
		}
	}))
	defer srv.Close()
	fr := runEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 1, WarmupSeconds: 1, Workers: 2, TimeoutSeconds: 5})
	if fr.Test.Status != models.StatusCompleted {
		t.Fatalf("status %s", fr.Test.Status)
	}
	if fr.WarmupSec != 1 || fr.DurationSec != 1 {
		t.Fatalf("warmupSec %v durationSec %v", fr.WarmupSec, fr.DurationSec)
	}
	if n := fr.StatusCodes[299]; n != 0 {
		t.Fatalf("%d warmup requests leaked into the results (codes %v)", n, fr.StatusCodes)
	}
	// Warmup requests reached the server but not the results. (A machine
	// starved for the whole measured second can record none at all; that is
	// not a leak, so only the upper bound is load-proof.)
	if hits.Load() == 0 || fr.Metrics.TotalRequests >= hits.Load() {
		t.Fatalf("recorded %d of %d requests: warmup requests must not be counted", fr.Metrics.TotalRequests, hits.Load())
	}
	if fr.Metrics.TotalRequests == 0 {
		t.Logf("no request finished in the measured second (%d warmup hits): the machine was starved", hits.Load())
	}
}

func TestEngineHandles500AsFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(503)
	}))
	defer srv.Close()
	fr := runEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 2, TimeoutSeconds: 5})
	if fr.Metrics.FailedRequests == 0 || fr.Metrics.FailedRequests != fr.StatusCodes[503] || fr.SuccessRate != 0 {
		t.Fatalf("failed %d codes %v success %v", fr.Metrics.FailedRequests, fr.StatusCodes, fr.SuccessRate)
	}
}

func TestEngineTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(3 * time.Second):
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	fr := runEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 2, TimeoutSeconds: 1})
	if fr.Errors["timeout"] == 0 || fr.StatusCodes[0] != fr.Errors["timeout"] {
		t.Fatalf("errors %v codes %v", fr.Errors, fr.StatusCodes)
	}
	if fr.Test.Status != models.StatusCompleted {
		t.Fatalf("status %s", fr.Test.Status)
	}
}

func TestEngineConnectionRefused(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	fr := runEngine(t, models.TestConfig{URL: "http://" + addr + "/", DurationSeconds: 1, Workers: 1, TimeoutSeconds: 2})
	// A tight refused-connect loop can also hit local socket errors on macOS
	// (EINVAL); refused must still be what almost every request saw.
	if n := fr.Errors["connection refused"]; n == 0 || float64(n) < 0.9*float64(fr.Metrics.TotalRequests) {
		t.Fatalf("errors %v of %d requests", fr.Errors, fr.Metrics.TotalRequests)
	}
}

func TestEngineBlocksPrivateDial(t *testing.T) {
	// Validation is skipped by setting AllowPrivate for ValidateConfig only:
	// the dialer must still refuse loopback when private targets are off.
	srv := okServer(t)
	cfg := normalizeConfig(models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 1, TimeoutSeconds: 2}, models.DefaultLimits())
	c := newHTTPClient(cfg, models.DefaultLimits(), 1, nil, 0)
	_, err := c.Get(srv.URL)
	if err == nil || categorizeError(err) != "blocked: private address" {
		t.Fatalf("err %v (%s)", err, categorizeError(err))
	}
}

func TestEngineClosedThrottle(t *testing.T) {
	srv := okServer(t)
	fr := runEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 2, Workers: 5, RequestsPerSecond: 50,
		Executor: models.ExecutorClosed, TimeoutSeconds: 5})
	// Invariants, not an exact count: the limiter (50/s, burst 1) caps what
	// is sent, so the total can never exceed rate x duration plus the one
	// token it starts with (a little slack for the window edges). A missed
	// token is not banked, so a busy machine sends fewer: the lower bound
	// only proves the run was throttled rather than stalled (5 unthrottled
	// workers on loopback send thousands).
	n := fr.Metrics.TotalRequests
	if n > 105 {
		t.Fatalf("throttled closed run sent %d requests, more than 50/s x 2 s allows", n)
	}
	if n < 25 {
		t.Fatalf("throttled closed run sent only %d requests, want close to 100", n)
	}
	if fr.Metrics.FailedRequests != 0 || fr.Metrics.SuccessfulRequests != n {
		t.Fatalf("throttled closed run: %d ok, %d failed of %d", fr.Metrics.SuccessfulRequests, fr.Metrics.FailedRequests, n)
	}
	if n < 90 {
		t.Logf("throttled closed run sent %d of ~100 requests (machine under load)", n)
	}
	for _, iv := range fr.Intervals {
		if iv.Requests > 60 {
			t.Errorf("window ending at %gs sent %d requests, the limiter allows about 50", iv.T, iv.Requests)
		}
	}
}

func TestEngineConcurrentReaders(t *testing.T) {
	// Live snapshots and results while workers record: run with -race.
	srv := okServer(t)
	e := NewEngine("r", models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 8, TimeoutSeconds: 5}, testLimits())
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-e.done:
					return
				default:
				}
				_ = e.MetricsSnapshot()
				_ = e.FinalResult()
				time.Sleep(5 * time.Millisecond)
			}
		}()
	}
	waitDone(t, e, 5*time.Second)
	wg.Wait()
}

// BenchmarkRecord measures the per-request cost of recording into a shard,
// in parallel across GOMAXPROCS goroutines as workers do.
func BenchmarkRecord(b *testing.B) {
	start := time.Now()
	rec := newRecorder(16, start, 3600, nil)
	var next atomic.Int64
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		sh := rec.shardFor(int(next.Add(1)))
		r := requestRecord{status: 200, step: -1}
		// A keep-alive request: no dial phases, TTFB and transfer measured.
		r.phases = phaseTimes{conn: connReused, d: [numPhases]time.Duration{-1, -1, -1, 150 * time.Microsecond, 20 * time.Microsecond}}
		i := 0
		for pb.Next() {
			i++
			r.intended = start.Add(time.Duration(i) * time.Microsecond)
			r.start = r.intended
			r.end = r.start.Add(time.Duration(200+i%5000) * time.Microsecond)
			rec.record(sh, &r)
		}
	})
}

// Stop can arrive while Start is still setting up (status "starting"). It
// must not be lost: before the fix Start overwrote the stopping status and
// published its cancel func without the lock (a data race under -race), so
// the run went on for its full duration.
func TestEngineStopWhileStarting(t *testing.T) {
	srv := okServer(t)
	for i := 0; i < 20; i++ {
		e := NewEngine("s", models.TestConfig{URL: srv.URL, DurationSeconds: 30, Workers: 2, TimeoutSeconds: 5}, testLimits())
		stopped := make(chan struct{})
		go func() {
			defer close(stopped)
			for e.Status() == models.StatusIdle {
				runtime.Gosched()
			}
			e.Stop()
		}()
		if err := e.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		<-stopped
		waitDone(t, e, 5*time.Second)
		if st := e.Status(); st != models.StatusCancelled {
			t.Fatalf("run %d: status %q, want cancelled", i, st)
		}
	}
}
