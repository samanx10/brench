package loadtest

import (
	"time"

	"github.com/samanx10/brench/internal/clock"
	"github.com/samanx10/brench/internal/models"
)

// MetricsView is the picture of a running engine that metric exporters
// (`--prometheus`, `--otlp`, `--influx`) publish. Like LiveView it never
// touches the hot path: it locks each recorder shard once, merges what the
// shards already hold (counters and HDR histograms) and reads the engine's
// atomics. Exporters call it about once per scrape or push interval.
//
// Counters cover the measured window only (warmup is never recorded), the
// same numbers the final report shows, so a scrape at the end of a run
// agrees with the JSON result.
type MetricsView struct {
	Phase string // "", "warmup", "measure" or "done"
	Done  bool
	// Elapsed is the measured time so far (the whole measured window once done).
	Elapsed time.Duration

	OK, Failed  int64
	StatusCodes map[int]int64    // HTTP status codes (WebSocket and gRPC: only the upgrade status, if any)
	Errors      map[string]int64 // error kinds

	// Latency is the corrected latency (from the intended send time);
	// Service is the service time (from the actual send). Both are merged
	// copies the caller owns.
	Latency, Service Histogram

	InFlight      int64
	ActiveWorkers int64
	// TargetRPS is the configured arrival rate right now (constant-rate
	// only; follows stages and ramps). Scheduled counts the slots due in the
	// measured window so far, Backlog the due slots not yet sent. Dropped is
	// known once the run has finished (slots that never got sent).
	TargetRPS          float64
	Scheduled, Backlog int64
	Dropped            int64
	ConstantRate       bool

	// LastWindow is the newest published 1 s window (final when shown).
	LastWindow *models.IntervalStat
	Stream     *models.StreamStats
	Steps      []StepMetrics
	// Checks counts each response check of the plan so far (the same
	// entries as FinalResult.checks); nil without checks.
	Checks []models.CheckStat
	// Data describes the run's test-data sources so far (rows used, ran
	// out); nil without data.
	Data []models.DataReport
}

// StepMetrics is one scenario step in a MetricsView.
type StepMetrics struct {
	Name                string
	OK, Failed, Skipped int64
	Latency             Histogram
	StatusCodes         map[int]int64
}

// MetricsView returns the current MetricsView. Before Start it is empty.
func (e *Engine) MetricsView() MetricsView {
	e.mu.Lock()
	final, cfg, started := e.final, e.config, e.startedAt != nil
	e.mu.Unlock()
	if !started || e.rec == nil {
		return MetricsView{}
	}
	v, checks := e.rec.metricsView()
	v.ConstantRate = cfg.Executor == models.ExecutorConstantRate
	v.InFlight = e.inFlight()
	v.ActiveWorkers = e.activeWorkers.Load()
	v.LastWindow = e.lastInterval()
	if e.plan != nil {
		v.Checks = (&totals{checks: checks}).checkStats(e.plan.checks)
	}

	if final != nil {
		v.Checks = final.Checks
		v.Data = final.Data
		v.Phase, v.Done = "done", true
		v.Elapsed = e.measured()
		v.Dropped = final.Metrics.DroppedIterations
		v.Stream = final.Stream
		v.InFlight = 0
		if v.ConstantRate {
			v.TargetRPS = final.TargetRPS
			v.Scheduled = e.scheduledIn(e.measureEnd)
		}
		return v
	}
	now := clock.Now()
	v.Phase = "measure"
	if now.Before(e.measureStart) {
		v.Phase = "warmup"
	}
	v.Elapsed = min(max(now.Sub(e.measureStart), 0), e.measureEnd.Sub(e.measureStart))
	v.Data = e.dataReports(v.Elapsed)
	if st := e.streamTotals(); st != nil {
		v.Stream = st.stats(v.Elapsed.Seconds())
	}
	if v.ConstantRate {
		v.TargetRPS = e.liveTargetRPS(cfg, now)
		v.Scheduled = e.scheduledIn(now)
		due := e.schedule().countBefore(earliest(now, e.measureEnd).Sub(e.runStart))
		if b := due - e.nextSlot.Load(); b > 0 {
			v.Backlog = b
		}
	}
	return v
}

// metricsView merges the shards' counters and histograms, locking each
// shard once.
func (r *recorder) metricsView() (MetricsView, []checkAcc) {
	v := MetricsView{StatusCodes: map[int]int64{}, Errors: map[string]int64{}}
	var checks []checkAcc
	names := r.stepNames
	if len(names) > 0 {
		v.Steps = make([]StepMetrics, len(names))
		for i := range v.Steps {
			v.Steps[i].Name = names[i]
			v.Steps[i].StatusCodes = map[int]int64{}
		}
	}
	c := counts{status: v.StatusCodes, errors: v.Errors}
	for _, sh := range r.shards {
		sh.mu.Lock()
		c.mergeShard(sh)
		v.Service.Merge(&sh.service)
		if checks == nil && len(sh.checks) > 0 {
			checks = make([]checkAcc, len(sh.checks))
		}
		for i := range sh.checks {
			checks[i].pass += sh.checks[i].pass
			checks[i].fail += sh.checks[i].fail
		}
		for i := range v.Steps {
			st := &sh.steps[i]
			d := &v.Steps[i]
			d.OK += st.ok
			d.Failed += st.failed
			d.Skipped += st.skipped
			d.Latency.Merge(&st.latency)
			for code, n := range st.status {
				if code != noStatus {
					d.StatusCodes[code] += n
				}
			}
		}
		sh.mu.Unlock()
	}
	v.OK, v.Failed = c.ok, c.failed
	v.Latency = c.latency // c is local: hand its histogram over
	return v, checks
}

// scheduledIn counts the constant-rate slots due in the measured window
// before t.
func (e *Engine) scheduledIn(t time.Time) int64 {
	t = earliest(t, e.measureEnd)
	if t.Before(e.measureStart) {
		return 0
	}
	n := e.schedule().countBefore(t.Sub(e.runStart)) - e.schedule().countBefore(e.measureStart.Sub(e.runStart))
	return max(n, 0)
}

// CumulativeCounts returns, for each bound (ascending, in nanoseconds), how
// many recorded values are at most that bound: the cumulative buckets of a
// Prometheus or OTLP histogram. A value counts under a bound when its whole
// HDR bucket lies at or below it, so a count is exact for bounds on the
// histogram's resolution (1 µs below about 1 ms, < 0.1% above) and never
// counts a value above its bound. The +Inf bucket is Count().
func (h *Histogram) CumulativeCounts(boundsNs []int64) []int64 {
	out := make([]int64, len(boundsNs))
	if h.count == 0 || len(boundsNs) == 0 {
		return out
	}
	// Walk the buckets in order and advance the bound pointer: one pass.
	var cum int64
	b := 0
	for s, seg := range h.segs {
		if seg == nil {
			continue
		}
		for j, c := range seg {
			if c == 0 {
				continue
			}
			_, hi := histBounds(s<<histSubBucketHalfMag | j)
			top := (hi + 1) * 1000 // values in the bucket are below this many ns
			for b < len(boundsNs) && boundsNs[b] < top {
				out[b] = cum
				b++
			}
			cum += c
		}
	}
	for ; b < len(boundsNs); b++ {
		out[b] = cum
	}
	return out
}

// Sum is the exact sum of every recorded value.
func (h *Histogram) Sum() time.Duration { return time.Duration(h.sumNs) }
