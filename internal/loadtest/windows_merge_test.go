package loadtest

import (
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// windowOf builds one agent window the way publishWindows does.
func windowOf(h *Histogram, t float64) (models.IntervalStat, EncodedHistogram) {
	st := models.IntervalStat{T: t, Requests: h.Count(), OK: h.Count(), RPS: float64(h.Count())}
	var q [3]time.Duration
	h.quantiles([]float64{0.50, 0.95, 0.99}, q[:])
	st.P50Ms, st.P95Ms, st.P99Ms = durMs(q[0]), durMs(q[1]), durMs(q[2])
	st.MaxMs = durMs(h.Max())
	return st, h.Encode()
}

// Two agents with very different latency, one of them starting a second
// late: every merged second equals a single histogram of both agents'
// requests in that second, and differs from the worst agent's value.
func TestMergeWindowsEqualsOneHistogramOfAllSamples(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	const secs = 5
	fast := AgentWindows{}
	slow := AgentWindows{Offset: 1}
	all := make([]Histogram, secs)
	for g := 0; g < secs; g++ {
		var hf Histogram
		for i := 0; i < 900; i++ { // fast agent: ~1 ms, 900/s
			d := time.Duration(800_000 + rng.IntN(400_000))
			hf.Record(d)
			all[g].Record(d)
		}
		st, enc := windowOf(&hf, float64(g+1))
		fast.Intervals, fast.Latency = append(fast.Intervals, st), append(fast.Latency, enc)
		if g == 0 {
			continue // the slow agent started a second late
		}
		var hs Histogram
		for i := 0; i < 100; i++ { // slow agent: ~20 ms, 100/s
			d := time.Duration(15_000_000 + rng.IntN(10_000_000))
			hs.Record(d)
			all[g].Record(d)
		}
		st, enc = windowOf(&hs, float64(g)) // its own window g-1 ends at g s
		slow.Intervals, slow.Latency = append(slow.Intervals, st), append(slow.Latency, enc)
	}
	got := MergeWindows([]AgentWindows{fast, slow}, -1)
	if len(got) != secs {
		t.Fatalf("%d merged windows, want %d", len(got), secs)
	}
	for g := range got {
		want, _ := windowOf(&all[g], float64(g+1))
		o := got[g]
		if o.Requests != want.Requests || o.P50Ms != want.P50Ms || o.P95Ms != want.P95Ms || o.P99Ms != want.P99Ms || o.MaxMs != want.MaxMs || o.T != want.T {
			t.Fatalf("second %d: merged %+v, one histogram of all samples %+v", g, o, want)
		}
		// the heatmap counts are the merged histogram's: every request of both agents
		wb0, wh := all[g].HeatBands()
		if o.HeatBand0 != wb0 || len(o.Heat) != len(wh) {
			t.Fatalf("second %d heat: band0 %d %v, want %d %v", g, o.HeatBand0, o.Heat, wb0, wh)
		}
		var sum int64
		for i := range wh {
			sum += o.Heat[i]
			if o.Heat[i] != wh[i] {
				t.Fatalf("second %d heat %v, want %v", g, o.Heat, wh)
			}
		}
		if sum != o.Requests {
			t.Fatalf("second %d: heat sums to %d, %d requests", g, sum, o.Requests)
		}
		if g > 0 {
			// 10% of the requests are slow: p50 is a fast request, p99 a
			// slow one. The worst-agent rule would say p50 = 20 ms.
			if o.P50Ms > 2 || o.P99Ms < 15 {
				t.Fatalf("second %d: p50 %v p99 %v", g, o.P50Ms, o.P99Ms)
			}
		}
	}

	// An agent without window histograms: those seconds fall back to the
	// worst agent's percentiles, and say no more than that.
	slow.Latency = nil
	got = MergeWindows([]AgentWindows{fast, slow}, -1)
	if got[0].P50Ms != fast.Intervals[0].P50Ms {
		t.Fatalf("second 0 has only the fast agent, which sent histograms: p50 %v want %v", got[0].P50Ms, fast.Intervals[0].P50Ms)
	}
	if got[1].Heat != nil {
		t.Fatalf("a second merged from the worst agent's numbers has no exact heat: %v", got[1].Heat)
	}
	if got[1].P50Ms != slow.Intervals[0].P50Ms {
		t.Fatalf("fallback p50 %v, want the worst agent's %v", got[1].P50Ms, slow.Intervals[0].P50Ms)
	}
	if got := MergeWindows([]AgentWindows{fast, slow}, 3); len(got) != 3 {
		t.Fatalf("limit 3: %d windows", len(got))
	}
}

// A real engine keeps one histogram per published window, and they add up
// to the run's windows.
func TestEngineKeepsWindowHistograms(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }))
	defer srv.Close()
	cfg := models.TestConfig{URL: srv.URL, Method: "GET", DurationSeconds: 2, Workers: 2, TimeoutSeconds: 5}
	e := NewEngine("win", cfg, testLimits())
	e.KeepWindowHistograms()
	if err := e.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitDone(t, e, 10*time.Second)
	p := e.Partial()
	if len(p.WindowLatency) != len(p.Intervals) || len(p.Intervals) == 0 {
		t.Fatalf("%d window histograms for %d windows", len(p.WindowLatency), len(p.Intervals))
	}
	for i, iv := range p.Intervals {
		if p.WindowLatency[i].Count != iv.Requests {
			t.Fatalf("window %d: histogram holds %d, window %d requests", i, p.WindowLatency[i].Count, iv.Requests)
		}
	}
	got := MergeWindows([]AgentWindows{{Intervals: p.Intervals, Latency: p.WindowLatency}}, -1)
	for i := range got {
		if got[i].P99Ms != p.Intervals[i].P99Ms || got[i].P50Ms != p.Intervals[i].P50Ms {
			t.Fatalf("window %d: merged one agent %+v, engine %+v", i, got[i], p.Intervals[i])
		}
	}
}
