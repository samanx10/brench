package loadtest

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/clock"
	"github.com/samanx10/brench/internal/models"
)

// Benchmarks for the code that runs once per request. Numbers and how to read
// them are in docs/performance.md. Run with:
//
//	go test -run='^$' -bench=. -benchmem -count=5 ./internal/loadtest

// latencies is a fixed spread of realistic latencies (50 µs to ~3 s) so the
// benchmark touches many buckets instead of one hot cache line.
var latencies = func() []time.Duration {
	out := make([]time.Duration, 1024)
	d := 50 * time.Microsecond
	for i := range out {
		out[i] = d
		d = d*107/100 + time.Microsecond
		if d > 3*time.Second {
			d = 50 * time.Microsecond
		}
	}
	return out
}()

// BenchmarkHistogramRecord (single goroutine) is in histogram_test.go and
// BenchmarkRecord (parallel recorder) in engine_test.go.

// BenchmarkHistogramRecordParallel gives each goroutine its own histogram,
// which is how the recorder shards work: there is no shared histogram.
func BenchmarkHistogramRecordParallel(b *testing.B) {
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		var h Histogram
		i := 0
		for pb.Next() {
			h.Record(latencies[i&1023])
			i++
		}
	})
}

func newBenchRecord(base time.Time, i int) requestRecord {
	d := latencies[i&1023]
	return requestRecord{
		intended: base,
		start:    base.Add(time.Microsecond),
		end:      base.Add(d),
		status:   200,
		step:     -1,
		phases:   phaseTimes{d: [numPhases]time.Duration{-1, -1, -1, -1, -1}},
	}
}

// BenchmarkRecorderRecord is the full per-request bookkeeping: two
// histograms, phases, status counts and the per-second window, under the
// shard lock.
func BenchmarkRecorderRecord(b *testing.B) {
	start := time.Now()
	r := newRecorder(1, start, 3600, nil)
	sh := r.shardFor(0)
	rec := newBenchRecord(start.Add(time.Second), 0)
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		rec.end = rec.intended.Add(latencies[i&1023])
		r.record(sh, &rec)
	}
}

func BenchmarkScheduleAt(b *testing.B) {
	s := newRateSchedule(50000, 0)
	b.ReportAllocs()
	var sink time.Duration
	for k := int64(0); b.Loop(); k++ {
		sink += s.at(k)
	}
	_ = sink
}

func BenchmarkScheduleAtRamp(b *testing.B) {
	s := newRateSchedule(50000, 10*time.Second)
	b.ReportAllocs()
	var sink time.Duration
	for k := int64(0); b.Loop(); k++ {
		sink += s.at(k % 250000) // stay inside the ramp
	}
	_ = sink
}

func filledHistogram(n int) *Histogram {
	var h Histogram
	for i := 0; i < n; i++ {
		h.Record(latencies[i&1023])
	}
	return &h
}

func BenchmarkHistogramMerge(b *testing.B) {
	src := filledHistogram(100000)
	var dst Histogram
	b.ReportAllocs()
	for b.Loop() {
		dst.Merge(src)
	}
}

func BenchmarkHistogramEncodeDecode(b *testing.B) {
	src := filledHistogram(100000)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := DecodeHistogram(src.Encode()); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkHistogramStats(b *testing.B) {
	src := filledHistogram(100000)
	b.ReportAllocs()
	for b.Loop() {
		_ = src.Stats()
	}
}

// BenchmarkEngineLoopback runs the whole engine (8 closed-loop workers) for
// one second against an in-process server and reports requests per second.
// Client and server share the CPU, so this is a floor for the engine, not a
// property of any target.
func BenchmarkEngineLoopback(b *testing.B) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	var reqs int64
	var secs float64
	for b.Loop() {
		e := NewEngine("bench", models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 8, TimeoutSeconds: 5}, testLimits())
		if err := e.Start(context.Background()); err != nil {
			b.Fatal(err)
		}
		e.Wait()
		fr := e.FinalResult()
		reqs += fr.Metrics.TotalRequests
		secs += fr.DurationSec
	}
	b.ReportMetric(float64(reqs)/secs, "req/s")
}

// BenchmarkEngineExternal runs the engine against a target in another
// process, named by BRENCH_BENCH_URL (for example scripts/target on
// 127.0.0.1), so a CPU profile of the benchmark holds the load generator
// only. BRENCH_BENCH_RATE switches to constant-rate at that many requests
// per second. BRENCH_BENCH_METHOD and BRENCH_BENCH_BODY set the request
// (default GET, no body); BRENCH_BENCH_CA names a PEM certificate to trust
// for an https target (scripts/target -tls-cert). Skipped when
// BRENCH_BENCH_URL is unset.
//
//	BRENCH_BENCH_URL=http://127.0.0.1:18800/ go test -run='^$' \
//	  -bench=EngineExternal -cpuprofile cpu.out ./internal/loadtest
func BenchmarkEngineExternal(b *testing.B) {
	url := os.Getenv("BRENCH_BENCH_URL")
	if url == "" {
		b.Skip("BRENCH_BENCH_URL not set")
	}
	cfg := models.TestConfig{URL: url, DurationSeconds: 3, Workers: 50, TimeoutSeconds: 5,
		Method: os.Getenv("BRENCH_BENCH_METHOD"), Body: os.Getenv("BRENCH_BENCH_BODY")}
	if d, _ := strconv.Atoi(os.Getenv("BRENCH_BENCH_SECONDS")); d > 0 {
		cfg.DurationSeconds = d
	}
	var tlsCfg *tls.Config
	if ca := os.Getenv("BRENCH_BENCH_CA"); ca != "" {
		pem, err := os.ReadFile(ca)
		if err != nil {
			b.Fatal(err)
		}
		pool := x509.NewCertPool()
		pool.AppendCertsFromPEM(pem)
		tlsCfg = &tls.Config{RootCAs: pool}
	}
	if r, _ := strconv.Atoi(os.Getenv("BRENCH_BENCH_RATE")); r > 0 {
		cfg.Executor = models.ExecutorConstantRate
		cfg.RequestsPerSecond = r
	}
	var reqs int64
	var secs float64
	for b.Loop() {
		e := NewEngine("bench", cfg, testLimits())
		e.tlsConfig = tlsCfg
		if err := e.Start(context.Background()); err != nil {
			b.Fatal(err)
		}
		e.Wait()
		fr := e.FinalResult()
		if fr.Metrics.FailedRequests > 0 {
			b.Logf("%d failed: %v", fr.Metrics.FailedRequests, fr.Errors)
		}
		b.Logf("requests %d failed %d p50 %.3f ms p99 %.3f ms new conns %d", fr.Metrics.TotalRequests, fr.Metrics.FailedRequests,
			fr.Metrics.P50LatencyMs, fr.Metrics.P99LatencyMs, newConns(fr))
		reqs += fr.Metrics.TotalRequests
		secs += fr.DurationSec
	}
	b.ReportMetric(float64(reqs)/secs, "req/s")
}

// BenchmarkNewRequest is the request a sender builds per iteration of a
// step with nothing templated: "static" copies a prepared request,
// "parse" is what every request cost before (parse the URL, fill a new
// Request).
func BenchmarkNewRequest(b *testing.B) {
	p, err := newPlan(models.TestConfig{URL: "http://127.0.0.1:18800/items?page=2", Method: "POST", Body: `{"a":1}`})
	if err != nil {
		b.Fatal(err)
	}
	e := &Engine{plan: p}
	s := &sender{e: e, ctx: context.Background()}
	st := &p.steps[0]
	b.Run("static", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := s.newRequest(0, st); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("parse", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			req, err := http.NewRequestWithContext(s.ctx, st.method, st.url, bytes.NewReader(st.body))
			if err != nil {
				b.Fatal(err)
			}
			req.Header = st.header
		}
	})
}

// BenchmarkRenderURL renders a URL template with two test-data values per
// request, one in the path and one in the query (escaped since Sprint 14).
func BenchmarkRenderURL(b *testing.B) {
	p, err := newPlanSteps(models.TestConfig{URL: "http://127.0.0.1:18800/items/{{.Data.id}}?q={{.Data.q}}"})
	if err != nil {
		b.Fatal(err)
	}
	st := &p.steps[0]
	s := &sender{e: &Engine{plan: p}, ctx: context.Background()}
	s.data = map[string]any{"Data": map[string]string{"id": "42", "q": "shoes"}}
	b.ReportAllocs()
	for b.Loop() {
		_ = s.render(st.urlTmpl, st.url)
	}
}

// BenchmarkSendLateness measures how late senders wake for their slots:
// 2000 slots/s for one second, claimed by 100 senders the way openLoop
// claims them (shared counter, sleepUntil the slot), with no request sent.
// Lateness is clock.Since(slot) right after the wake-up; it is the part of
// corrected latency the load generator adds by itself. Reports p50, p99 and
// max in microseconds. The CPU the waiting costs is not measured here:
// compare process CPU on a real constant-rate run.
func BenchmarkSendLateness(b *testing.B) {
	const rate, senders = 2000, 100
	sched := newRateSchedule(rate, 0)
	var h Histogram
	for b.Loop() {
		var next atomic.Int64
		var mu sync.Mutex
		var wg sync.WaitGroup
		start := clock.Now().Add(10 * time.Millisecond)
		for range senders {
			wg.Add(1)
			go func() {
				defer wg.Done()
				var local Histogram
				for {
					k := next.Add(1) - 1
					due := sched.at(k)
					if due >= time.Second {
						break
					}
					t := start.Add(due)
					sleepUntil(context.Background(), t)
					local.Record(clock.Since(t))
				}
				mu.Lock()
				h.Merge(&local)
				mu.Unlock()
			}()
		}
		wg.Wait()
	}
	us := func(q float64) float64 { return float64(h.Quantile(q)) / 1e3 }
	b.ReportMetric(us(0.5), "p50-µs")
	b.ReportMetric(us(0.99), "p99-µs")
	b.ReportMetric(float64(h.Max())/1e3, "max-µs")
}

func newConns(fr models.FinalResult) int64 {
	if fr.Phases == nil {
		return 0
	}
	return fr.Phases.NewConns
}
