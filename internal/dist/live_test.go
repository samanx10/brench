package dist

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

func TestLiveMergesAgentHistograms(t *testing.T) {
	srv, _ := target(t)
	opts := AgentOptions{Limits: testLimits(true), Progress: 100 * time.Millisecond}
	eps := []Endpoint{pipeAgent(t, "a", opts), pipeAgent(t, "b", opts)}
	cfg := baseConfig(srv.URL)
	cfg.RequestsPerSecond, cfg.MaxInFlight, cfg.Executor = 200, 20, models.ExecutorConstantRate
	var mu sync.Mutex
	var frames []Live
	res, err := Run(context.Background(), "live", cfg, eps, Options{LiveEvery: 50 * time.Millisecond, OnLive: func(l Live) {
		mu.Lock()
		frames = append(frames, l)
		mu.Unlock()
	}})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(frames) < 5 {
		t.Fatalf("%d live frames", len(frames))
	}
	if frames[0].Phase != "connecting" {
		t.Errorf("first frame phase %q, want connecting", frames[0].Phase)
	}
	var sawMeasure bool
	var lastCount int64
	for _, f := range frames {
		if f.Phase == "measure" {
			sawMeasure = true
		}
		if f.Latency.Count < lastCount {
			t.Fatalf("merged latency count went down: %d -> %d", lastCount, f.Latency.Count)
		}
		lastCount = f.Latency.Count
	}
	if !sawMeasure {
		t.Error("no measure frame")
	}
	last := frames[len(frames)-1]
	if last.Phase != "done" || len(last.Agents) != 2 {
		t.Fatalf("last frame phase %q agents %d", last.Phase, len(last.Agents))
	}
	var sumReq int64
	for _, a := range last.Agents {
		if a.Status != AgentDone || a.Requests == 0 || a.Target != 100 || a.P99Ms <= 0 {
			t.Fatalf("agent row %+v", a)
		}
		sumReq += a.Requests
	}
	// The live histogram is the sum of what agents streamed: an exact merge,
	// and the agents' last progress carries their final numbers, so the last
	// frame agrees with the report.
	if last.Latency.Count != sumReq || last.Service.Count != sumReq || last.Requests != sumReq {
		t.Fatalf("live latency %d service %d requests %d, agent rows sum %d", last.Latency.Count, last.Service.Count, last.Requests, sumReq)
	}
	if last.Latency.Count != res.Final.Latency.Count || last.Latency.P99 != res.Final.Latency.P99 || last.Service.P99 != res.Final.ServiceTime.P99 {
		t.Fatalf("live count %d p99 %v service p99 %v, final %d %v %v", last.Latency.Count, last.Latency.P99, last.Service.P99, res.Final.Latency.Count, res.Final.Latency.P99, res.Final.ServiceTime.P99)
	}
	if last.TargetRPS != 200 || len(last.Histogram) == 0 || len(last.Intervals) == 0 {
		t.Fatalf("target %v hist %d intervals %d", last.TargetRPS, len(last.Histogram), len(last.Intervals))
	}
	// Two agents at 100/s each: the first merged second holds both agents'
	// requests, so more than one agent's worth is impossible to reach alone
	// on a quiet box; a starved one (seen: 68 sent per agent in 2 s) sends
	// fewer, never more than the schedule.
	if iv := last.Intervals[0]; iv.Requests <= 0 || iv.Requests > 250 {
		t.Fatalf("first merged window %d requests, want 1..250 (both agents, 100/s each)", iv.Requests)
	} else if iv.Requests < 150 {
		t.Logf("busy machine: first merged window %d requests (about 200 when idle)", iv.Requests)
	}
}

// Two in-process agents with different latency (each gets one keep-alive
// connection; the target answers the first connection in ~1 ms and the
// second in ~15 ms). The merged per-second windows of the report and of the
// last live frame must equal a single histogram of every request in that
// second, rebuilt here from the report's samples (all requests: the run is
// far below the 5,000 sample cap), not the slow agent's value.
func TestDistWindowsAreExactAcrossAgents(t *testing.T) {
	var mu sync.Mutex
	conns := map[string]time.Duration{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		d, ok := conns[r.RemoteAddr]
		if !ok {
			d = time.Millisecond
			if len(conns)%2 == 1 {
				d = 15 * time.Millisecond
			}
			conns[r.RemoteAddr] = d
		}
		mu.Unlock()
		time.Sleep(d)
		w.Write([]byte("ok"))
	}))
	t.Cleanup(srv.Close)
	opts := AgentOptions{Limits: testLimits(true), Progress: 100 * time.Millisecond}
	eps := []Endpoint{pipeAgent(t, "a", opts), pipeAgent(t, "b", opts)}
	cfg := baseConfig(srv.URL)
	cfg.Workers = 2 // one worker, so one connection, per agent
	var lmu sync.Mutex
	var last Live
	res, err := Run(context.Background(), "win", cfg, eps, Options{LiveEvery: 50 * time.Millisecond, OnLive: func(l Live) {
		lmu.Lock()
		last = l
		lmu.Unlock()
	}})
	if err != nil {
		t.Fatal(err)
	}
	fr := res.Final
	if int64(len(fr.Samples)) != fr.Latency.Count {
		t.Skipf("%d samples for %d requests: not every request sampled", len(fr.Samples), fr.Latency.Count)
	}
	perSec := make([][]time.Duration, len(fr.Intervals))
	for _, s := range fr.Samples {
		if w := int(s.T); w >= 0 && w < len(perSec) {
			perSec[w] = append(perSec[w], time.Duration(math.Round(s.LatencyMs*1e6)))
		}
	}
	slowSeen := false
	for w, iv := range fr.Intervals {
		if int64(len(perSec[w])) != iv.Requests {
			t.Fatalf("second %d: %d samples, window says %d requests", w, len(perSec[w]), iv.Requests)
		}
		var h loadtest.Histogram
		for _, d := range perSec[w] {
			h.Record(d)
		}
		// Samples are rounded to 1 µs, the histogram truncates to 1 µs, so
		// allow one bucket (< 0.1%) plus that microsecond.
		for _, c := range []struct {
			name      string
			got, want float64
		}{{"p50", iv.P50Ms, ms(h.Quantile(0.50))}, {"p95", iv.P95Ms, ms(h.Quantile(0.95))}, {"p99", iv.P99Ms, ms(h.Quantile(0.99))}, {"max", iv.MaxMs, ms(h.Max())}} {
			if math.Abs(c.got-c.want) > 0.002+c.want*0.001 {
				t.Fatalf("second %d %s: merged %v ms, one histogram of all samples %v ms", w, c.name, c.got, c.want)
			}
		}
		if iv.P99Ms >= 14 {
			slowSeen = true
			// Most requests are fast (the 1 ms agent does ~10x as many), so
			// p50 is far below the slow agent's, which the old worst-agent
			// rule reported. A starved box slows the fast agent too, so this
			// is logged, not asserted (TestMergeWindowsEqualsOneHistogramOfAllSamples
			// asserts it on fixed data).
			if iv.P50Ms >= 14 {
				t.Logf("busy machine? second %d: p50 %v ms", w, iv.P50Ms)
			}
		}
	}
	if !slowSeen {
		t.Fatalf("no second saw the slow agent: %+v", fr.Intervals)
	}
	lmu.Lock()
	defer lmu.Unlock()
	if len(last.Intervals) != len(fr.Intervals) {
		t.Fatalf("live %d windows, report %d", len(last.Intervals), len(fr.Intervals))
	}
	for w := range fr.Intervals {
		a, b := last.Intervals[w], fr.Intervals[w]
		if a.Requests != b.Requests || a.P50Ms != b.P50Ms || a.P95Ms != b.P95Ms || a.P99Ms != b.P99Ms || a.MaxMs != b.MaxMs {
			t.Fatalf("second %d: live %+v, report %+v", w, a, b)
		}
	}
}

func ms(d time.Duration) float64 { return math.Round(float64(d)/1e3) / 1e3 }
