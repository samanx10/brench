package loadtest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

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
