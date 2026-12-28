package loadtest

import (
	"context"
	"errors"
	"fmt"
	"math"
	"runtime"
	"sync"
	"time"

	"github.com/samanx10/brench/internal/clock"
	"github.com/samanx10/brench/internal/models"
)

// Live controls: change a running test's load without restarting it.
//
// A constant-rate run gets a new schedule at every change (copy-on-write,
// published through Engine.schedP): the rate from the moment of the change
// on, with every slot due before it left where it was (rateSchedule.tails).
// Pausing is a rate of 0. Senders read the schedule again when it changes
// (controller.changed), so a slot a sender has already claimed moves with it,
// and a paused sender waits instead of leaving.
//
// A closed-loop run changes how many of its -c workers may send (workerCap);
// the others park between iterations. Pausing parks them all.
//
// Every change is recorded (FinalResult.Controls) and the report splits the
// measured window at them (FinalResult.Segments): numbers taken over the
// whole run mix loads, so each load gets its own.

// Control actions.
const (
	ControlRate    = "rate"
	ControlWorkers = "workers"
	ControlPause   = "pause"
	ControlResume  = "resume"
	ControlStop    = "stop"
)

// Control states.
const (
	ControlRunning  = "running"
	ControlPaused   = "paused"
	ControlStopping = "stopping"
)

// ControlState is a running test's load as the controls see it.
type ControlState struct {
	State      string `json:"state"`             // running, paused or stopping
	Rate       int    `json:"rate"`              // constant-rate: arrivals per second (the rate a resume returns to while paused)
	Workers    int    `json:"workers,omitempty"` // closed loop: workers allowed to send
	MaxWorkers int    `json:"maxWorkers,omitempty"`
	OpenModel  bool   `json:"openModel"`
	Segment    int    `json:"segment"` // 0 before the first change, +1 per change of load
}

// Errors from Control. ErrControlUnavailable wraps a reason.
var (
	ErrControlUnavailable = errors.New("live controls are not available for this run")
	ErrControlNotOpen     = errors.New("this run is closed-loop: change its workers, not its rate")
	ErrControlNotClosed   = errors.New("this run is constant-rate: change its rate, not its workers")
	ErrControlFinished    = errors.New("the run has finished")
	ErrControlWarmup      = errors.New("the run is still warming up: change the load once the measured window starts")
	ErrControlBadValue    = errors.New("bad control value")
)

// valueError is a control value the run cannot take; errors.Is matches
// ErrControlBadValue.
type valueError string

func (e valueError) Error() string        { return string(e) }
func (e valueError) Is(target error) bool { return target == ErrControlBadValue }

// controller is the live-control state of an engine (EnableControls).
type controller struct {
	mu        sync.Mutex
	refused   string // set by Start when this run cannot take controls
	open      bool
	rate      int // current (or, while paused, resumed-to) rate
	workers   int // current (or resumed-to) worker cap
	maxWorker int
	paused    bool
	stopping  bool
	segment   int
	events    []models.ControlEvent
	ch        chan struct{} // closed and replaced at every change
}

// changed returns the channel the next change closes. Read it before the
// schedule or the worker cap, so a change in between is never missed.
func (c *controller) changed() <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ch
}

// notify wakes every sender waiting on a change. Caller holds c.mu.
func (c *controller) notify() {
	close(c.ch)
	c.ch = make(chan struct{})
}

// EnableControls lets Control change this run's load while it runs. It
// also keeps each window's latency histogram, so the report can give each
// load its own percentiles. Call it before Start. Runs without it pay
// nothing for the feature.
func (e *Engine) EnableControls() {
	e.ctl = &controller{ch: make(chan struct{})}
	e.keepWinHist = true
}

// controlRefusal says why cfg's run cannot take live controls ("" = it can).
func (e *Engine) controlRefusal(cfg models.TestConfig) string {
	switch {
	case len(cfg.Stages) > 0:
		return "the run follows --stages"
	case cfg.Protocol == models.ProtocolWebSocket && wsMode(cfg) == models.WSModeSubscribe:
		return "--mode subscribe schedules no requests"
	case e.maxRequests > 0:
		return "the run sends a fixed count (-n)"
	case e.shareOf > 1:
		return "the run is one agent's share of a distributed run"
	case cfg.GRPC != nil && cfg.GRPC.StreamRate > 0:
		return "--stream-rate sets the rate per stream"
	}
	return ""
}

// initControls sets the controller up once the schedule and the workers are
// known (Start). The schedule pointer is set for every controllable
// constant-rate run, before any sender runs.
func (e *Engine) initControls(cfg models.TestConfig, conc int) {
	c := e.ctl
	if c == nil {
		return
	}
	c.refused = e.controlRefusal(cfg)
	c.open = cfg.Executor == models.ExecutorConstantRate
	c.rate = cfg.RequestsPerSecond
	c.workers, c.maxWorker = conc, conc
	e.workerCap.Store(int64(conc))
	if c.refused != "" {
		e.ctl = nil // nothing in the run loops looks at it
		e.refusedCtl = c.refused
		return
	}
	if c.open {
		s := e.sched
		e.schedP.Store(&s)
	}
}

// schedule is the constant-rate schedule now in force.
func (e *Engine) schedule() *rateSchedule {
	if p := e.schedP.Load(); p != nil {
		return p
	}
	return &e.sched
}

// ControlState returns the run's live-control state, or an error when the
// run cannot take controls (not enabled, refused, finished).
func (e *Engine) ControlState() (ControlState, error) {
	if err := e.controlUsable(false); err != nil {
		return ControlState{}, err
	}
	return e.controlState(), nil
}

func (e *Engine) controlState() ControlState {
	c := e.ctl
	c.mu.Lock()
	defer c.mu.Unlock()
	st := ControlState{State: ControlRunning, Rate: c.rate, OpenModel: c.open, Segment: c.segment}
	if !c.open {
		st.Rate = 0
		st.Workers, st.MaxWorkers = c.workers, c.maxWorker
	}
	switch {
	case c.stopping || e.Status() == models.StatusStopping:
		st.State = ControlStopping
	case c.paused:
		st.State = ControlPaused
	}
	return st
}

// controlUsable checks the run can take a change now.
func (e *Engine) controlUsable(change bool) error {
	// Start sets e.ctl up before it marks the run started (under e.mu), so
	// read the status first.
	e.mu.Lock()
	status, started := e.status, e.startedAt != nil
	e.mu.Unlock()
	switch status {
	case models.StatusCompleted, models.StatusCancelled, models.StatusFailed:
		return ErrControlFinished
	}
	if !started {
		return ErrControlWarmup
	}
	if e.ctl == nil {
		if e.refusedCtl != "" {
			return fmt.Errorf("%w: %s", ErrControlUnavailable, e.refusedCtl)
		}
		return ErrControlUnavailable
	}
	switch {
	case change && status != models.StatusRunning:
		return ErrControlFinished
	case change && !clock.Now().Before(e.measureEnd):
		return ErrControlFinished
	case change && clock.Now().Before(e.measureStart):
		return ErrControlWarmup
	}
	return nil
}

// Control changes the load of a running test: action is ControlRate (value
// arrivals per second, constant-rate runs), ControlWorkers (value workers,
// closed-loop runs, 1 to -c), ControlPause, ControlResume or ControlStop
// (end the run now, like Stop; the report is kept). source ("keys", "api")
// is recorded with the change. It returns the state after the change.
func (e *Engine) Control(action string, value int, source string) (ControlState, error) {
	if err := e.controlUsable(true); err != nil {
		return ControlState{}, err
	}
	c := e.ctl
	at := clock.Now()
	c.mu.Lock()
	if c.stopping {
		c.mu.Unlock()
		return ControlState{}, ErrControlFinished
	}
	ev := models.ControlEvent{AtSec: roundTo(at.Sub(e.measureStart).Seconds(), 3), Action: action, Source: source}
	switch action {
	case ControlRate:
		if !c.open {
			c.mu.Unlock()
			return ControlState{}, ErrControlNotOpen
		}
		if value < 1 {
			c.mu.Unlock()
			return ControlState{}, valueError("the rate must be at least 1 request per second (pause to stop sending)")
		}
		if e.limits.MaxRPS > 0 && value > e.limits.MaxRPS {
			c.mu.Unlock()
			return ControlState{}, valueError(fmt.Sprintf("%d requests per second is over the %d/s limit (MAX_REQUESTS_PER_SECOND)", value, e.limits.MaxRPS))
		}
		if value == c.rate {
			c.mu.Unlock()
			return e.controlState(), nil
		}
		c.rate = value
		ev.Rate = value
		if !c.paused { // while paused it is recorded now and applies at resume
			e.setRateLocked(at, float64(value))
		}
	case ControlWorkers:
		if c.open {
			c.mu.Unlock()
			return ControlState{}, ErrControlNotClosed
		}
		if value < 1 || value > c.maxWorker {
			c.mu.Unlock()
			return ControlState{}, valueError(fmt.Sprintf("workers must be between 1 and %d (the run's -c)", c.maxWorker))
		}
		if value == c.workers {
			c.mu.Unlock()
			return e.controlState(), nil
		}
		c.workers = value
		ev.Workers = value
		if !c.paused { // while paused it is recorded now and applies at resume
			e.workerCap.Store(int64(value))
		}
	case ControlPause:
		if c.paused {
			c.mu.Unlock()
			return e.controlState(), nil
		}
		c.paused = true
		if c.open {
			e.setRateLocked(at, 0)
		} else {
			e.workerCap.Store(0)
		}
	case ControlResume:
		if !c.paused {
			c.mu.Unlock()
			return e.controlState(), nil
		}
		c.paused = false
		if c.open {
			ev.Rate = c.rate
			e.setRateLocked(at, float64(c.rate))
		} else {
			ev.Workers = c.workers
			e.workerCap.Store(int64(c.workers))
		}
	case ControlStop:
		c.stopping = true
		c.events = append(c.events, ev)
		c.notify()
		c.mu.Unlock()
		e.Stop()
		return e.controlState(), nil
	default:
		c.mu.Unlock()
		return ControlState{}, valueError(fmt.Sprintf("unknown action %q (rate, workers, pause, resume or stop)", action))
	}
	c.segment++
	c.events = append(c.events, ev)
	c.notify()
	c.mu.Unlock()
	return e.controlState(), nil
}

// setRateLocked publishes a schedule with the new rate from at on. Caller
// holds e.ctl.mu (changes are serialised; senders read the pointer).
func (e *Engine) setRateLocked(at time.Time, rate float64) {
	s := e.schedule().withRate(at.Sub(e.runStart), rate*e.sched.share())
	e.schedP.Store(&s)
}

// controlEvents returns a copy of the recorded changes.
func (e *Engine) controlEvents() []models.ControlEvent {
	if e.ctl == nil {
		return nil
	}
	e.ctl.mu.Lock()
	defer e.ctl.mu.Unlock()
	if len(e.ctl.events) == 0 {
		return nil
	}
	return append([]models.ControlEvent(nil), e.ctl.events...)
}

// waitControl waits for a change, the end of the run (ctx) or until. It
// reports whether a change happened.
func (s *sender) waitControl(ch <-chan struct{}, until time.Time) bool {
	d := clock.Until(until)
	if d <= 0 {
		return false
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ch:
		return true
	case <-s.ctx.Done():
	case <-t.C:
	}
	return false
}

// controlledSlot sends constant-rate slot k under a schedule that may
// change while the sender waits for it. It returns false when the sender
// should stop (run over, stopped, data ran out).
func (s *sender) controlledSlot(k int64, scheduleEnd time.Duration) bool {
	e := s.e
	for {
		ch := e.ctl.changed()
		due := e.schedule().at(k)
		if due >= scheduleEnd {
			// Paused, or slowed down so far that k falls after the end:
			// hold the slot until the next change.
			s.state.sec.Store(idleSec)
			if !s.waitControl(ch, e.measureEnd) {
				return false
			}
			continue
		}
		intended := e.runStart.Add(due)
		s.state.sec.Store(e.windowOf(intended))
		s.backlogged = clock.Since(intended) > lateStartThreshold
		reached, changed := sleepUntilOr(s.ctx, intended, ch)
		if changed {
			continue
		}
		if !reached || e.dataOut.Load() {
			return false
		}
		s.vuBusy()
		s.iteration(intended, !intended.Before(e.measureStart))
		s.vuIdle()
		s.backlogged = false
		return true
	}
}

// closedTurn holds a closed-loop worker while the worker cap is below it.
// It returns false when the worker should stop.
func (s *sender) closedTurn(until time.Time) bool {
	e := s.e
	for {
		ch := e.ctl.changed()
		if int64(s.idx) < e.workerCap.Load() {
			return true
		}
		e.activeWorkers.Add(-1)
		ok := s.waitControl(ch, until)
		e.activeWorkers.Add(1)
		if !ok {
			return false
		}
	}
}

// sleepUntilOr is sleepUntil that also returns when ch is closed (changed).
func sleepUntilOr(ctx context.Context, t time.Time, ch <-chan struct{}) (reached, changed bool) {
	d := clock.Until(t)
	if d <= 0 {
		return ctx.Err() == nil, false
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
		case <-ch:
			return false, true
		case <-ctx.Done():
			return false, false
		}
		for d = clock.Until(t); d > 0 && d <= spinBelow; d = clock.Until(t) {
			if ctx.Err() != nil {
				return false, false
			}
			select {
			case <-ch:
				return false, true
			default:
			}
			runtime.Gosched()
		}
		if d <= 0 {
			return true, false
		}
		timer.Reset(d)
	}
}

// segments splits the measured window at the recorded changes (see
// models.LoadSegment). intervals are the run's windows (index = second);
// hists their latency histograms when kept.
func segments(cfg models.TestConfig, events []models.ControlEvent, intervals []models.IntervalStat, hists []EncodedHistogram) []models.LoadSegment {
	var changes []models.ControlEvent
	for _, ev := range events {
		if ev.Action != ControlStop {
			changes = append(changes, ev)
		}
	}
	if len(changes) == 0 {
		return nil
	}
	open := cfg.Executor == models.ExecutorConstantRate
	label := func(rate, workers int, paused bool) models.LoadSegment {
		seg := models.LoadSegment{Rate: rate, Workers: workers, Paused: paused}
		switch {
		case paused:
			seg.Label = "paused"
			seg.Rate, seg.Workers = 0, 0
		case open:
			seg.Label = fmt.Sprintf("rate %d/s", rate)
			seg.Workers = 0
		default:
			seg.Label = fmt.Sprintf("workers %d", workers)
			seg.Rate = 0
		}
		return seg
	}
	rate, workers, paused := cfg.RequestsPerSecond, cfg.Workers, false
	n := len(intervals)
	var out []models.LoadSegment
	from := 0
	cur := label(rate, workers, paused)
	flush := func(to int) {
		cur.Index = len(out)
		cur.FromSec, cur.ToSec = from, max(to, from)
		fill(&cur, intervals, hists, from, to)
		out = append(out, cur)
	}
	for i := 0; i < len(changes); {
		w := int(math.Floor(changes[i].AtSec))
		if w < 0 {
			w = 0
		}
		// every change in the same window is one transition; a rate or
		// workers change made while paused (and still paused after) is
		// recorded but changes no load until the resume
		wasPaused, onlyLoad := paused, true
		for ; i < len(changes) && int(math.Floor(changes[i].AtSec)) <= w; i++ {
			ev := changes[i]
			if ev.Action == ControlPause || ev.Action == ControlResume {
				onlyLoad = false
			}
			switch ev.Action {
			case ControlPause:
				paused = true
			case ControlResume:
				paused = false
				if open {
					rate = ev.Rate
				} else {
					workers = ev.Workers
				}
			case ControlRate:
				rate = ev.Rate
			case ControlWorkers:
				workers = ev.Workers
			}
		}
		if wasPaused && paused && onlyLoad {
			continue
		}
		if w > n {
			w = n
		}
		flush(w)
		from = w + 1
		cur = label(rate, workers, paused)
	}
	if from <= n {
		flush(n)
	}
	return out
}

// fill sets a segment's numbers from windows [from, to).
func fill(seg *models.LoadSegment, intervals []models.IntervalStat, hists []EncodedHistogram, from, to int) {
	var lat Histogram
	var secs float64
	merged := len(hists) == len(intervals)
	for w := from; w < to && w < len(intervals); w++ {
		iv := intervals[w]
		seg.Windows++
		seg.Requests += iv.Requests
		seg.Failed += iv.Failed
		seg.Dropped += iv.Dropped
		secs += iv.T - float64(w)
		if merged {
			if h, err := DecodeHistogram(hists[w]); err == nil {
				lat.Merge(h)
			}
		}
	}
	if seg.Windows == 0 {
		seg.ToSec = seg.FromSec
		return
	}
	seg.ToSec = from + seg.Windows
	if secs > 0 {
		seg.Throughput = roundTo(float64(seg.Requests)/secs, 2)
	}
	if seg.Requests > 0 {
		seg.ErrorRate = roundTo(float64(seg.Failed)/float64(seg.Requests)*100, 3)
	}
	if merged && lat.Count() > 0 {
		st := lat.Stats()
		seg.Latency = &st
	}
}

// controlReport is the run's recorded changes and its load segments.
func (e *Engine) controlReport(cfg models.TestConfig, intervals []models.IntervalStat) ([]models.ControlEvent, []models.LoadSegment) {
	events := e.controlEvents()
	if events == nil {
		return nil, nil
	}
	e.mu.Lock()
	hists := append([]EncodedHistogram(nil), e.winHists...)
	e.mu.Unlock()
	if len(hists) > len(intervals) {
		hists = hists[:len(intervals)]
	}
	return events, segments(cfg, events, intervals, hists)
}
