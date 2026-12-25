package loadtest

import (
	"sync"
	"time"

	"github.com/samanx10/brench/internal/clock"
	"github.com/samanx10/brench/internal/models"
)

// The constant-rate (open model) executor.
//
// Arrivals follow e.sched: slot k is due at runStart + sched.at(k), computed
// from the run start so the schedule never drifts. maxInFlight senders pull
// slots in order from one shared counter (e.nextSlot): a sender claims the
// next slot, sleeps until it is due, sends it and comes back for another.
//
// When every sender is busy (the target slowed down), due slots wait in an
// implicit backlog and are sent late, in order, as soon as a sender frees up.
// Their latency is measured from the slot's due time, so the queueing the
// target caused is counted: that is the coordinated-omission correction. The
// time a request spent waiting for a sender is reported separately (service
// time vs corrected latency, late starts, max queue delay).
//
// A slot that is due inside the measured window but never sent before the
// run ends (the backlog could not drain) is a dropped iteration. Nothing is
// skipped silently: every scheduled arrival is either measured with its full
// queue delay or counted as dropped.
//
// Why not drop as soon as no sender is free? Because the requests that find
// every sender busy are exactly the ones that would queue in real life;
// dropping them would remove the slowest experiences from the percentiles,
// which is the bias this executor exists to remove.
func (e *Engine) runConstantRate(wg *sync.WaitGroup) {
	scheduleEnd := e.measureEnd.Sub(e.runStart)
	for _, s := range e.workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e.activeWorkers.Add(1)
			defer e.activeWorkers.Add(-1)
			s.openLoop(scheduleEnd)
		}()
	}
}

func (s *sender) openLoop(scheduleEnd time.Duration) {
	e := s.e
	for s.ctx.Err() == nil {
		// Once the measured window is over, slots still in the backlog stay
		// unsent and are reported as dropped.
		if !clock.Now().Before(e.measureEnd) || e.dataOut.Load() {
			break
		}
		// Publish a lower bound on the slot about to be claimed before claiming
		// it, so the collector never closes a window this sender may still
		// record into (see Engine.publishWindows).
		s.state.sec.Store(e.windowOf(e.runStart.Add(e.sched.at(e.nextSlot.Load()))))
		k := e.nextSlot.Add(1) - 1
		due := e.sched.at(k)
		if due >= scheduleEnd {
			s.state.sec.Store(idleSec)
			return
		}
		intended := e.runStart.Add(due)
		s.state.sec.Store(e.windowOf(intended))
		s.backlogged = clock.Since(intended) > lateStartThreshold
		if !sleepUntil(s.ctx, intended) || e.dataOut.Load() {
			break
		}
		s.iteration(intended, !intended.Before(e.measureStart))
		s.backlogged = false
	}
	s.state.sec.Store(idleSec)
}

// droppedBySlot returns, for a constant-rate run, how many slots due in the
// measured window were never sent, and that number per window second.
func (e *Engine) droppedBySlot(windows int) (int64, []int64) {
	if e.config.Executor != models.ExecutorConstantRate || windows == 0 {
		return 0, nil
	}
	measureOff := e.measureStart.Sub(e.runStart)
	stopOff := measureOff + e.measured()
	first := e.sched.countBefore(measureOff) // first slot of the measured window
	last := e.sched.countBefore(stopOff)     // first slot after it
	claimed := min(max(e.nextSlot.Load(), first), last)
	if claimed >= last {
		return 0, make([]int64, windows)
	}
	per := make([]int64, windows)
	for w := range per {
		lo := e.sched.countBefore(measureOff + time.Duration(w)*time.Second)
		hi := e.sched.countBefore(min(measureOff+time.Duration(w+1)*time.Second, stopOff))
		// unsent slots of this window: [max(lo, claimed), hi)
		if n := hi - max(lo, claimed); n > 0 {
			per[w] = n
		}
	}
	return last - claimed, per
}
