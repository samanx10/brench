package loadtest

import (
	"time"

	"github.com/samanx10/brench/internal/clock"
	"github.com/samanx10/brench/internal/models"
)

// LiveView is a read-only picture of a running engine for live dashboards
// (`brench run --live`). It adds what MetricsSnapshot does not carry: the
// service-time percentiles next to the corrected ones, the published
// per-second windows, the latency distribution so far and the backlog.
//
// It never touches the hot path: it locks each recorder shard once, like
// MetricsSnapshot, and reads two atomics. Call it a few times per second at
// most.
type LiveView struct {
	Snapshot models.MetricsSnapshot
	// Service is the service-time distribution (actual send to response).
	// For closed-loop runs it equals the latency in Snapshot.
	Service models.LatencyStats
	// Histogram is the corrected latency distribution so far, as about
	// LiveHistogramBars log-spaced bars (same shape as FinalResult.Histogram).
	Histogram []models.HistogramBucket
	// Intervals are the published 1 s windows, oldest first. A window is
	// published only once nothing can still land in it, so it is final when
	// shown (and lags while a backlog holds requests due in it).
	Intervals []models.IntervalStat
	// Backlog counts constant-rate slots that are due but not yet sent: the
	// requests waiting for a free sender. It is the live coordinated-omission
	// signal; always 0 for closed-loop runs.
	Backlog int64
	// TargetRPS is the configured arrival rate (constant-rate only).
	TargetRPS float64
	// Stream is the gRPC streaming counters so far (streams, messages,
	// messages/s over the measured time, first-message and gap latency);
	// nil for unary gRPC, WebSocket and HTTP runs.
	Stream *models.StreamStats
	Done   bool // the run has finished; the view is the final result
}

// LiveHistogramBars is how many log-spaced bars LiveView.Histogram is cut into.
const LiveHistogramBars = 80

// Live returns the current LiveView. Before Start it is empty; once the run
// has finished it is built from the final result.
func (e *Engine) Live() LiveView {
	e.mu.Lock()
	final, cfg, started := e.final, e.config, e.startedAt != nil
	e.mu.Unlock()
	if final != nil {
		v := LiveView{Snapshot: final.Metrics, Histogram: final.Histogram, Intervals: final.Intervals, TargetRPS: final.TargetRPS, Stream: final.Stream, Done: true}
		if final.ServiceTime != nil {
			v.Service = *final.ServiceTime
		} else {
			v.Service = final.Latency
		}
		return v
	}
	if !started {
		return LiveView{Snapshot: e.MetricsSnapshot()}
	}

	// now is on the measurement clock like runStart and measureStart;
	// the snapshot's Timestamp stays wall time.
	now := clock.Now()
	snap := models.MetricsSnapshot{TestID: e.id, Status: e.Status(), Phase: "measure", Timestamp: time.Now()}
	if now.Before(e.measureStart) {
		snap.Phase = "warmup"
	}
	c := &counts{status: make(map[int]int64), errors: make(map[string]int64)}
	var service Histogram
	for _, sh := range e.rec.shards {
		sh.mu.Lock()
		c.mergeShard(sh)
		service.Merge(&sh.service)
		sh.mu.Unlock()
	}
	elapsed := min(max(now.Sub(e.measureStart), 0), e.measureEnd.Sub(e.measureStart))
	e.fillSnapshot(&snap, c, elapsed)

	v := LiveView{
		Snapshot:  snap,
		Service:   service.Stats(),
		Histogram: c.latency.Buckets(LiveHistogramBars),
		Intervals: e.intervalsCopy(false),
	}
	if st := e.streamTotals(); st != nil {
		v.Stream = st.stats(elapsed.Seconds())
	}
	if cfg.Executor == models.ExecutorConstantRate {
		v.TargetRPS = e.liveTargetRPS(cfg, now)
		due := e.schedule().countBefore(earliest(now, e.measureEnd).Sub(e.runStart))
		if b := due - e.nextSlot.Load(); b > 0 {
			v.Backlog = b
		}
	}
	return v
}
