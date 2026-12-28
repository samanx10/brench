package loadtest

import (
	"time"

	"github.com/samanx10/brench/internal/models"
)

// Per-second intervals.
//
// Every measured request belongs to the 1 s window of its intended start
// (its slot in constant-rate runs, its send time in closed runs), so a window
// shows what happened to the requests that were due in that second, including
// the ones that only completed later. A window can therefore only be
// published once no request due in it is still running.
//
// Each sender publishes the window of the iteration it is working on
// (senderState.sec). In constant-rate runs, slots not claimed yet are bounded
// by the next unclaimed slot. The collector publishes every window below the
// smallest of those, and never the window that has just ended (a one second
// lag), so a live interval is final when it appears and never changes.

// collect runs for the duration of the measured window: at every second
// boundary it samples the in-flight gauge for the window that just ended and
// publishes the windows that can no longer change.
func (e *Engine) collect() {
	defer close(e.collectorDone)
	if !sleepUntil(e.ctx, e.measureStart) {
		return
	}
	e.cpuStart = takeCPUSample()
	windows := e.rec.windows
	for k := int64(0); k < windows; k++ {
		if !sleepUntil(e.ctx, e.measureStart.Add(time.Duration(k+1)*time.Second)) {
			return
		}
		if k == windows-1 {
			e.cpuEnd = takeCPUSample() // the end of the measured window
		}
		e.inflightAt[k] = e.inFlight()
		e.publishWindows(min(k, e.openWindowBound()))
	}
}

// openWindowBound is the lowest window a request may still be recorded into.
func (e *Engine) openWindowBound() int64 {
	bound := int64(idleSec)
	if e.config.Executor == models.ExecutorConstantRate {
		// Read the slot counter before the senders: a sender publishes its
		// lower bound before claiming, so nothing slips between the two reads.
		bound = e.windowOf(e.runStart.Add(e.schedule().at(e.nextSlot.Load())))
	}
	for _, s := range e.senders {
		bound = min(bound, s.sec.Load())
	}
	return bound
}

// publishWindows turns every window below bound into an IntervalStat.
// Only the collector calls it while the run is live, and finish after the
// collector has stopped, so nextWindow needs no lock.
func (e *Engine) publishWindows(bound int64) {
	bound = min(bound, int64(e.windowCount()))
	if bound <= e.nextWindow {
		return
	}
	accs := e.rec.takeWindows(bound)
	measured := e.measured()
	stats := make([]models.IntervalStat, 0, bound-e.nextWindow)
	var hists []EncodedHistogram
	if e.keepWinHist {
		hists = make([]EncodedHistogram, 0, bound-e.nextWindow)
	}
	for w := e.nextWindow; w < bound; w++ {
		length := min(time.Second, measured-time.Duration(w)*time.Second)
		st := models.IntervalStat{T: roundTo((time.Duration(w)*time.Second + length).Seconds(), 3), InFlight: e.inflightAt[w]}
		st.Workers = e.windowWorkers(w, length)
		if acc := accs[w]; acc != nil {
			st.Requests, st.OK, st.Failed = acc.requests, acc.ok, acc.failed
			if length > 0 {
				st.RPS = roundTo(float64(acc.requests)/length.Seconds(), 2)
			}
			var q [3]time.Duration
			acc.latency.quantiles([]float64{0.50, 0.95, 0.99}, q[:])
			st.P50Ms, st.P95Ms, st.P99Ms = durMs(q[0]), durMs(q[1]), durMs(q[2])
			st.MaxMs = durMs(acc.latency.Max())
			st.HeatBand0, st.Heat = acc.latency.HeatBands()
		}
		if e.keepWinHist {
			var enc EncodedHistogram
			if acc := accs[w]; acc != nil {
				enc = acc.latency.Encode()
			}
			hists = append(hists, enc)
		}
		stats = append(stats, st)
	}
	e.nextWindow = bound
	e.mu.Lock()
	e.intervals = append(e.intervals, stats...)
	e.winHists = append(e.winHists, hists...)
	e.mu.Unlock()
}

// intervalsCopy returns the published intervals; for a finished
// constant-rate run it adds the dropped slots of each window.
func (e *Engine) intervalsCopy(finished bool) []models.IntervalStat {
	e.mu.Lock()
	out := append([]models.IntervalStat(nil), e.intervals...)
	e.mu.Unlock()
	if finished {
		if _, per := e.droppedBySlot(len(out)); per != nil {
			for i := range out {
				out[i].Dropped = per[i]
			}
		}
	}
	return out
}

// lastInterval is the most recent published window, for live snapshots.
func (e *Engine) lastInterval() *models.IntervalStat {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.intervals) == 0 {
		return nil
	}
	last := e.intervals[len(e.intervals)-1]
	return &last
}
