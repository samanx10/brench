package loadtest

import (
	"sync"
	"sync/atomic"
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
	if e.lazyVUs() {
		e.vu = &vuPool{wg: wg, scheduleEnd: scheduleEnd}
		e.activateVU()
		return
	}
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

// Virtual users with once steps (open model).
//
// A scenario with once steps (Step.Once) sets up each virtual user before
// its other steps: a login, an MCP initialize. In the open model every
// sender is a virtual user, and with all maxInFlight of them started at
// once the first maxInFlight arrivals would each land on a new user and
// be a set-up. So for such a plan senders start lazily, as k6's arrival
// executors grow their VU pool: one at the start, and another only when a
// sender begins a request while no other sender is waiting for a slot and
// none is still setting up (up to maxInFlight). A new sender runs its once
// steps first, outside the schedule: those requests take no arrival slot,
// their latency counts from their actual send, and they are recorded under
// their own steps (and in the run's totals). Then it takes slots like any
// other sender. Against a target that keeps up, a handful of users carry
// the whole rate; when the target slows down the pool grows, as the users
// a real system would see. A set-up that failed is retried at the user's
// next arrival, on that slot (sender.iteration).
type vuPool struct {
	wg          *sync.WaitGroup
	scheduleEnd time.Duration
	next        atomic.Int64 // index of the next sender to start
	waiting     atomic.Int64 // senders holding or about to claim a slot
	settingUp   atomic.Int64 // senders running their once steps
}

// lazyVUs reports whether this run grows its senders on demand: an HTTP
// plan with once steps.
func (e *Engine) lazyVUs() bool {
	return e.plan != nil && len(e.plan.once) > 0 && len(e.workers) > 0 && e.workers[0].ps == nil
}

// activateVU starts the next sender, if any is left: it sets itself up,
// then joins the open loop.
func (e *Engine) activateVU() {
	v := e.vu
	i := v.next.Add(1) - 1
	if i >= int64(len(e.workers)) {
		return
	}
	s := e.workers[i]
	v.settingUp.Add(1)
	v.wg.Add(1)
	go func() {
		defer v.wg.Done()
		e.activeWorkers.Add(1)
		defer e.activeWorkers.Add(-1)
		s.setUp()
		v.settingUp.Add(-1)
		s.openLoop(v.scheduleEnd)
	}()
}

// setUp runs a new virtual user's once steps before its first arrival.
func (s *sender) setUp() {
	e := s.e
	if s.ctx.Err() != nil || !clock.Now().Before(e.measureEnd) || e.dataOut.Load() {
		return
	}
	if p := e.plan; p.data != nil {
		row, ok := p.data.next(s)
		if !ok {
			e.dataExhausted(p.data)
			return
		}
		s.topRow = row
	}
	// hold the window open while the set-up records into it (intervals.go)
	now := clock.Now()
	s.state.sec.Store(e.windowOf(now))
	s.runOnce(time.Time{}, !now.Before(e.measureStart))
	s.state.sec.Store(idleSec)
}

// vuIdle and vuBusy keep the lazy pool's count of senders waiting for a
// slot; vuBusy starts another sender when none is left waiting.
func (s *sender) vuIdle() {
	if v := s.e.vu; v != nil {
		v.waiting.Add(1)
	}
}

func (s *sender) vuBusy() {
	if v := s.e.vu; v != nil && v.waiting.Add(-1) == 0 && v.settingUp.Load() == 0 {
		s.e.activateVU()
	}
}

func (s *sender) openLoop(scheduleEnd time.Duration) {
	e := s.e
	s.vuIdle()
	defer func() {
		if v := e.vu; v != nil {
			v.waiting.Add(-1)
		}
	}()
	for s.ctx.Err() == nil {
		// Once the measured window is over, slots still in the backlog stay
		// unsent and are reported as dropped.
		if !clock.Now().Before(e.measureEnd) || e.dataOut.Load() {
			break
		}
		// Publish a lower bound on the slot about to be claimed before claiming
		// it, so the collector never closes a window this sender may still
		// record into (see Engine.publishWindows).
		s.state.sec.Store(e.windowOf(e.runStart.Add(e.schedule().at(e.nextSlot.Load()))))
		k := e.nextSlot.Add(1) - 1
		if e.ctl != nil { // live controls: the schedule may change (control.go)
			if !s.controlledSlot(k, scheduleEnd) {
				break
			}
			continue
		}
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
		s.vuBusy()
		s.iteration(intended, !intended.Before(e.measureStart))
		s.vuIdle()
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
	sched := e.schedule()
	first := sched.countBefore(measureOff) // first slot of the measured window
	last := sched.countBefore(stopOff)     // first slot after it
	claimed := min(max(e.nextSlot.Load(), first), last)
	if claimed >= last {
		return 0, make([]int64, windows)
	}
	per := make([]int64, windows)
	for w := range per {
		lo := sched.countBefore(measureOff + time.Duration(w)*time.Second)
		hi := sched.countBefore(min(measureOff+time.Duration(w+1)*time.Second, stopOff))
		// unsent slots of this window: [max(lo, claimed), hi)
		if n := hi - max(lo, claimed); n > 0 {
			per[w] = n
		}
	}
	return last - claimed, per
}
