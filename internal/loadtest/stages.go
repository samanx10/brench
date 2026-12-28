package loadtest

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// Staged arrival rates (TestConfig.Stages). Stage i moves the rate linearly
// from r0 (the previous stage's rate, 0 before the first) to r1 over d, so
// the slots due t into the stage are n(t) = r0*t + (r1-r0)*t²/(2d), and at()
// inverts that. Every slot keeps an absolute due time from the run start, as
// with a constant rate.

type rateSeg struct {
	start  time.Duration // from the run start
	dur    time.Duration
	r0, r1 float64 // rate at the start and the end of the stage
	before float64 // slots due before the stage
	slots  float64 // slots due during the stage
}

func newStagedSchedule(stages []models.Stage) rateSchedule {
	var s rateSchedule
	var t time.Duration
	var prev, total float64
	for _, st := range stages {
		d := time.Duration(st.DurationSeconds) * time.Second
		r1 := float64(st.Rate)
		seg := rateSeg{start: t, dur: d, r0: prev, r1: r1, before: total, slots: (prev + r1) / 2 * d.Seconds()}
		s.segs = append(s.segs, seg)
		total += seg.slots
		t += d
		prev = r1
		s.rate = math.Max(s.rate, r1)
	}
	if s.rate <= 0 {
		s.rate = math.SmallestNonzeroFloat64 // countBefore's guard; no slot is ever due
	}
	return s
}

// stagedAt is when slot k is due (math.MaxInt64 after the last stage).
func (s rateSchedule) stagedAt(fk float64) time.Duration {
	for _, g := range s.segs {
		if fk >= g.before+g.slots || g.slots <= 0 {
			continue
		}
		m := fk - g.before
		d := g.dur.Seconds()
		var x float64
		if g.r1 == g.r0 {
			x = m / g.r0
		} else {
			a := (g.r1 - g.r0) / (2 * d)
			disc := math.Max(g.r0*g.r0+4*a*m, 0)
			x = (-g.r0 + math.Sqrt(disc)) / (2 * a)
		}
		x = math.Min(math.Max(x, 0), d)
		return g.start + time.Duration(x*1e9)
	}
	return math.MaxInt64
}

// stagedCount is the (fractional) number of slots due by t.
func (s rateSchedule) stagedCount(t time.Duration) float64 {
	var n float64
	for _, g := range s.segs {
		if t <= g.start {
			break
		}
		x := math.Min((t - g.start).Seconds(), g.dur.Seconds())
		d := g.dur.Seconds()
		n = g.before + g.r0*x + (g.r1-g.r0)*x*x/(2*d)
	}
	return n
}

// targetRPS is the report's target rate: the configured rate, or for a staged
// run or a ramp that reaches into the measured window the scheduled arrivals
// of the window over its length (the average the schedule asked for), so
// "fell behind the schedule" compares like with like.
func (e *Engine) targetRPS(cfg models.TestConfig) float64 {
	rampInWindow := cfg.RampUpSeconds > cfg.WarmupSeconds
	sched := e.schedule()
	// A counted schedule (-n) is also read from its slots: with burst
	// arrivals its window runs to the next group, past the last counted
	// slot, so the configured rate would read as falling behind.
	if (len(cfg.Stages) == 0 || len(sched.segs) == 0) && !rampInWindow && len(sched.tails) == 0 && sched.limit == 0 {
		return float64(cfg.RequestsPerSecond) * sched.share()
	}
	off := e.measureStart.Sub(e.runStart)
	m := e.measured()
	if m <= 0 {
		return 0
	}
	n := sched.countBefore(off+m) - sched.countBefore(off)
	return float64(n) / m.Seconds()
}

// liveTargetRPS is the rate the schedule asks for at now (this engine's
// share of it when it runs a share, see SetShare).
func (e *Engine) liveTargetRPS(cfg models.TestConfig, now time.Time) float64 {
	if r, ok := e.schedule().rateAt(now.Sub(e.runStart)); ok {
		return r // a live change (control.go), already this engine's share
	}
	t := now.Sub(e.runStart)
	if len(cfg.Stages) == 0 || len(e.sched.segs) == 0 {
		rate := float64(cfg.RequestsPerSecond)
		if ramp := e.sched.ramp; ramp > 0 && t < ramp {
			rate *= max(t, 0).Seconds() / ramp.Seconds() // --ramp: linear from 0
		}
		return rate * e.sched.share()
	}
	for _, g := range e.sched.segs {
		if t < g.start+g.dur {
			x := math.Max((t - g.start).Seconds(), 0)
			return (g.r0 + (g.r1-g.r0)*x/g.dur.Seconds()) * e.sched.share()
		}
	}
	return 0
}

// maxStages bounds a staged schedule.
const maxStages = 50

// workerStaged reports whether c's stages are worker stages (closed loop).
// With worker stages requestsPerSecond, when set, caps the closed loop
// (--max-rate) across all the workers that run at the time.
func workerStaged(c models.TestConfig) bool {
	rates := false
	for _, st := range c.Stages {
		if st.Workers > 0 {
			return true
		}
		rates = rates || st.Rate > 0
	}
	return len(c.Stages) > 0 && c.Executor == models.ExecutorClosed && !rates
}

// validateStages checks TestConfig.Stages against the rest of the config.
func validateStages(c models.TestConfig) error {
	if len(c.Stages) == 0 {
		return nil
	}
	if len(c.Stages) > maxStages {
		return fmt.Errorf("%d stages: at most %d", len(c.Stages), maxStages)
	}
	if c.Protocol == models.ProtocolWebSocket && c.WebSocket != nil && c.WebSocket.Mode == models.WSModeSubscribe {
		return errors.New("stages do not apply to --mode subscribe (no requests are scheduled)")
	}
	if c.RampUpSeconds > 0 || c.WarmupSeconds > 0 {
		return errors.New("stages already shape the load: drop --ramp and --warmup (rampUpSeconds, warmupSeconds); start with a low stage instead")
	}
	rates, workers := false, false
	sum, peak, peakW := 0, 0, 0
	for i, st := range c.Stages {
		if st.DurationSeconds < 1 {
			return fmt.Errorf("stage %d lasts %ds: each stage needs at least 1 second", i+1, st.DurationSeconds)
		}
		if st.Rate < 0 || st.Workers < 0 {
			return fmt.Errorf("stage %d has rate %d, workers %d: they must be 0 or more", i+1, st.Rate, st.Workers)
		}
		rates = rates || st.Rate > 0
		workers = workers || st.Workers > 0
		sum += st.DurationSeconds
		peak = max(peak, st.Rate)
		peakW = max(peakW, st.Workers)
	}
	if rates && workers {
		return errors.New("stages mix rates and workers: give every stage in one unit (30s:100,1m:100 for a rate, 30s:10w,1m:50w for workers)")
	}
	if c.DurationSeconds != sum {
		return fmt.Errorf("durationSeconds is %d but the stages add up to %ds: leave the duration out or make them match", c.DurationSeconds, sum)
	}
	if workerStaged(c) {
		if c.Executor != models.ExecutorClosed {
			return errors.New("worker stages shape a closed loop: drop --executor constant-rate (or give the stages as rates)")
		}
		if c.RequestsPerSecond < 0 {
			return fmt.Errorf("requestsPerSecond is %d: with worker stages it caps the closed loop (--max-rate), so it must be 0 (no cap) or more", c.RequestsPerSecond)
		}
		if peakW == 0 {
			return errors.New("every stage has 0 workers: nothing would be sent")
		}
		if c.Workers != peakW {
			return fmt.Errorf("workers is %d but the highest stage has %d workers: leave workers out or make them match", c.Workers, peakW)
		}
		return nil
	}
	if c.Executor == models.ExecutorClosed {
		return errors.New("rate stages shape a constant-rate schedule: drop --executor closed (or give the stages as workers, 30s:10w)")
	}
	if peak == 0 {
		return errors.New("every stage has rate 0: nothing would be sent")
	}
	if c.RequestsPerSecond != peak {
		return fmt.Errorf("requestsPerSecond is %d but the highest stage rate is %d: leave the rate out or make them match", c.RequestsPerSecond, peak)
	}
	return nil
}

// Worker stages. The staged worker count w(t) moves linearly within each
// stage from the previous stage's workers (0 before the first) to the
// stage's own. Worker g (0-based) runs while w(t) > g, so ceil(w(t))
// workers run at t: on a ramp from 0 to 10 over 10 s worker g starts at g
// seconds (like --ramp), and on a ramp down from 10 to 0 worker g stops at
// 10-g seconds. A worker that stops finishes the request it has in flight
// and sends no other; that request is counted in the window it was sent in.

// workSpan is one stretch of time a worker runs, from the run start.
type workSpan struct{ start, end time.Duration }

// workerSpans returns when global worker g runs under stages.
func workerSpans(stages []models.Stage, g int) []workSpan {
	var out []workSpan
	var t time.Duration
	prev := 0.0
	fg := float64(g)
	add := func(a, b time.Duration) {
		if b <= a {
			return
		}
		if n := len(out); n > 0 && out[n-1].end == a {
			out[n-1].end = b
			return
		}
		out = append(out, workSpan{a, b})
	}
	for _, st := range stages {
		d := time.Duration(st.DurationSeconds) * time.Second
		w0, w1 := prev, float64(st.Workers)
		at := func(w float64) time.Duration { // when w(t) = w within the stage
			x := (w - w0) / (w1 - w0)
			return t + time.Duration(math.Min(math.Max(x, 0), 1)*float64(d))
		}
		switch {
		case w0 == w1:
			if w0 > fg {
				add(t, t+d)
			}
		case w1 > w0:
			if w1 > fg {
				add(at(fg), t+d)
			}
		default:
			if w0 > fg {
				add(t, at(fg))
			}
		}
		t += d
		prev = w1
	}
	return out
}

// globalWorker is which of the stages' workers this engine's worker j is
// (j*of + idx when it runs a share, see SetShare).
func (e *Engine) globalWorker(j int) int {
	if e.shareOf > 1 {
		return j*e.shareOf + e.shareIdx
	}
	return j
}

// localWorkers is how many of peak global workers this engine runs.
func (e *Engine) localWorkers(peak int) int {
	if e.shareOf > 1 {
		if peak <= e.shareIdx {
			return 0
		}
		return (peak - e.shareIdx + e.shareOf - 1) / e.shareOf
	}
	return peak
}

// windowWorkers is the average number of this engine's workers scheduled to
// run in measured window w (worker stages), over the window's length.
func (e *Engine) windowWorkers(w int64, length time.Duration) float64 {
	if len(e.workerSpans) == 0 || length <= 0 {
		return 0
	}
	off := e.measureStart.Sub(e.runStart)
	lo := off + time.Duration(w)*time.Second
	hi := lo + length
	var sum time.Duration
	for _, spans := range e.workerSpans {
		for _, sp := range spans {
			if a, b := max(sp.start, lo), min(sp.end, hi); b > a {
				sum += b - a
			}
		}
	}
	return roundTo(float64(sum)/float64(length), 2)
}

// StagedSlots is how many requests rate stages schedule in all.
func StagedSlots(stages []models.Stage) int64 {
	if len(stages) == 0 {
		return 0
	}
	return newStagedSchedule(stages).fullCountBefore(math.MaxInt64 - 1)
}
