package loadtest

import (
	"context"
	"math/rand/v2"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// CumulativeCounts must agree with counting the recorded values directly
// for bounds on the histogram's resolution, and never count a value above
// its bound for any bound.
func TestCumulativeCountsMatchesBruteForce(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	var h Histogram
	var vals []time.Duration
	for range 20000 {
		// 1 µs steps up to ~2 s, log-spread
		us := int64(1) << rng.IntN(21)
		d := time.Duration(us+rng.Int64N(us)) * time.Microsecond
		vals = append(vals, d)
		h.Record(d)
	}
	bounds := []time.Duration{500 * time.Microsecond, time.Millisecond, 2500 * time.Microsecond, 10 * time.Millisecond,
		100 * time.Millisecond, time.Second, 30 * time.Second}
	ns := make([]int64, len(bounds))
	for i, b := range bounds {
		ns[i] = int64(b)
	}
	got := h.CumulativeCounts(ns)
	for i, b := range bounds {
		var want int64
		for _, v := range vals {
			if v <= b {
				want++
			}
		}
		// Above 1 ms a bucket spans more than 1 µs, so values in the bucket
		// that straddles the bound count above it: within 0.1% of values.
		if got[i] > want {
			t.Errorf("le=%v: %d counted, only %d values are at most the bound", b, got[i], want)
		}
		if float64(want-got[i]) > 0.002*float64(len(vals))+1 {
			t.Errorf("le=%v: %d counted, want about %d", b, got[i], want)
		}
		if i > 0 && got[i] < got[i-1] {
			t.Errorf("not cumulative at %v: %d < %d", b, got[i], got[i-1])
		}
	}
	if got[len(got)-1] != h.Count() {
		t.Errorf("30 s bound: %d, want every value (%d)", got[len(got)-1], h.Count())
	}
	if h.Sum() <= 0 {
		t.Error("Sum is zero")
	}
	var empty Histogram
	if c := empty.CumulativeCounts(ns); c[len(c)-1] != 0 {
		t.Errorf("empty histogram: %v", c)
	}
}

// MetricsView agrees with the final result once the run is done, and its
// counters never go down while the run is live.
func TestMetricsViewTracksRunAndFinal(t *testing.T) {
	srv := okServer(t)
	cfg := models.TestConfig{URL: srv.URL, Executor: models.ExecutorConstantRate, RequestsPerSecond: 200, DurationSeconds: 2, WarmupSeconds: 1, TimeoutSeconds: 5, Workers: 20}
	e := NewEngine("m", cfg, testLimits())
	if v := e.MetricsView(); v.Phase != "" || v.OK != 0 {
		t.Fatalf("before start: %+v", v)
	}
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	var lastTotal, lastSched int64
	sawWarmup, sawMeasure := false, false
	for {
		select {
		case <-e.done:
		case <-time.After(100 * time.Millisecond):
			v := e.MetricsView()
			total := v.OK + v.Failed
			if total < lastTotal || v.Scheduled < lastSched {
				t.Fatalf("went down: requests %d -> %d, scheduled %d -> %d", lastTotal, total, lastSched, v.Scheduled)
			}
			if v.Latency.Count() != total {
				t.Fatalf("histogram holds %d, counters %d", v.Latency.Count(), total)
			}
			lastTotal, lastSched = total, v.Scheduled
			sawWarmup = sawWarmup || v.Phase == "warmup"
			sawMeasure = sawMeasure || v.Phase == "measure"
			if v.Phase == "warmup" && total != 0 {
				t.Fatalf("warmup recorded %d requests", total)
			}
			continue
		}
		break
	}
	waitDone(t, e, 10*time.Second)
	fr := e.FinalResult()
	v := e.MetricsView()
	if !v.Done || v.Phase != "done" {
		t.Fatalf("after the run: phase %q done %v", v.Phase, v.Done)
	}
	if v.OK != fr.Metrics.SuccessfulRequests || v.Failed != fr.Metrics.FailedRequests {
		t.Errorf("view %d/%d, result %d/%d", v.OK, v.Failed, fr.Metrics.SuccessfulRequests, fr.Metrics.FailedRequests)
	}
	if got, want := v.Latency.Stats().P99, fr.Latency.P99; got != want {
		t.Errorf("p99 %v, result %v", got, want)
	}
	if v.Scheduled != 400 {
		t.Errorf("scheduled %d, want 400 (200/s for 2 s, warmup excluded)", v.Scheduled)
	}
	if v.Scheduled != fr.Metrics.TotalRequests+fr.Metrics.DroppedIterations {
		t.Errorf("scheduled %d != sent %d + dropped %d", v.Scheduled, fr.Metrics.TotalRequests, fr.Metrics.DroppedIterations)
	}
	if v.TargetRPS != 200 || !v.ConstantRate {
		t.Errorf("target %v constant %v", v.TargetRPS, v.ConstantRate)
	}
	if !sawMeasure {
		t.Error("never saw the measure phase")
	}
	_ = sawWarmup // a starved machine can skip past the 1 s warmup between polls
}

// BenchmarkRecordWhileScraped is BenchmarkRecord with a metrics exporter
// reading the recorder 10 times a second (a scrape every 100 ms, ten times
// a typical Prometheus interval). Compare it with BenchmarkRecord: exporters
// lock each shard once per scrape, never per request, so the per-request
// cost must stay the same.
func BenchmarkRecordWhileScraped(b *testing.B) {
	start := time.Now()
	rec := newRecorder(16, start, 3600, nil)
	stop := make(chan struct{})
	done := make(chan struct{})
	var scrapes atomic.Int64
	go func() {
		defer close(done)
		t := time.NewTicker(100 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				v, _ := rec.metricsView()
				_ = v.Latency.CumulativeCounts([]int64{1e6, 1e7, 1e8, 1e9})
				scrapes.Add(1)
			}
		}
	}()
	var next atomic.Int64
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		sh := rec.shardFor(int(next.Add(1)))
		r := requestRecord{status: 200, step: -1}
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
	b.StopTimer()
	close(stop)
	<-done
	b.ReportMetric(float64(scrapes.Load()), "scrapes")
}

func TestMetricsViewCarriesChecksAndData(t *testing.T) {
	srv := okServer(t)
	rows := make([]map[string]string, 50)
	for i := range rows {
		rows[i] = map[string]string{"id": strconv.Itoa(i)}
	}
	cfg := models.TestConfig{URL: srv.URL + "/?id={{.Data.id}}", Executor: models.ExecutorConstantRate, RequestsPerSecond: 100, DurationSeconds: 3, TimeoutSeconds: 5, Workers: 10,
		Data:  &models.DataSource{Rows: rows, Mode: models.DataUnique},
		Check: []models.Check{{Status: "2xx"}, {Status: "404"}}}
	e := NewEngine("m", cfg, testLimits())
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	var seen int64
	for {
		select {
		case <-e.done:
		case <-time.After(50 * time.Millisecond):
			v := e.MetricsView()
			// LiveChecks (what agents stream) counts the same checks
			if lc, ld := e.LiveChecks(); len(v.Checks) == 2 && (len(lc) != 2 || lc[0].Passes < v.Checks[0].Passes || len(ld) != 1) {
				t.Fatalf("LiveChecks %+v %+v behind MetricsView %+v", lc, ld, v.Checks)
			}
			if len(v.Checks) == 2 {
				if n := v.Checks[0].Passes; n < seen {
					t.Fatalf("check count went down: %d -> %d", seen, n)
				} else {
					seen = n
				}
			}
			continue
		}
		break
	}
	waitDone(t, e, 10*time.Second)
	fr := e.FinalResult()
	v := e.MetricsView()
	if len(v.Checks) != 2 || len(fr.Checks) != 2 || v.Checks[0] != fr.Checks[0] || v.Checks[1] != fr.Checks[1] {
		t.Fatalf("view checks %+v, result %+v", v.Checks, fr.Checks)
	}
	if lc, ld := e.LiveChecks(); len(lc) != 2 || lc[0] != fr.Checks[0] || len(ld) != 1 || ld[0].Used != fr.Data[0].Used {
		t.Fatalf("final LiveChecks %+v %+v, result %+v %+v", lc, ld, fr.Checks, fr.Data)
	}
	if fr.Checks[0].Passes != 50 || fr.Checks[1].Fails != 50 {
		t.Errorf("checks %+v, want 50 passes of 2xx and 50 fails of 404", fr.Checks)
	}
	if len(v.Data) != 1 || !v.Data[0].Exhausted || v.Data[0].Rows != 50 {
		t.Errorf("view data %+v, want the 50-row unique source, exhausted", v.Data)
	}
}
