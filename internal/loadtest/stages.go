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
func (s rateSchedule) stagedAt(k int64) time.Duration {
	fk := float64(k)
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
// run the scheduled arrivals of the measured window over its length (the
// average the schedule asked for), so "fell behind the schedule" compares
// like with like.
func (e *Engine) targetRPS(cfg models.TestConfig) float64 {
	if len(cfg.Stages) == 0 || len(e.sched.segs) == 0 {
		return float64(cfg.RequestsPerSecond)
	}
	off := e.measureStart.Sub(e.runStart)
	m := e.measured()
	if m <= 0 {
		return 0
	}
	n := e.sched.countBefore(off+m) - e.sched.countBefore(off)
	return float64(n) / m.Seconds()
}

// liveTargetRPS is the rate the schedule asks for at now.
func (e *Engine) liveTargetRPS(cfg models.TestConfig, now time.Time) float64 {
	if len(cfg.Stages) == 0 || len(e.sched.segs) == 0 {
		return float64(cfg.RequestsPerSecond)
	}
	t := now.Sub(e.runStart)
	for _, g := range e.sched.segs {
		if t < g.start+g.dur {
			x := math.Max((t - g.start).Seconds(), 0)
			return g.r0 + (g.r1-g.r0)*x/g.dur.Seconds()
		}
	}
	return 0
}

// maxStages bounds a staged schedule.
const maxStages = 50

// validateStages checks TestConfig.Stages against the rest of the config.
func validateStages(c models.TestConfig) error {
	if len(c.Stages) == 0 {
		return nil
	}
	if len(c.Stages) > maxStages {
		return fmt.Errorf("%d stages: at most %d", len(c.Stages), maxStages)
	}
	if c.Executor == models.ExecutorClosed {
		return errors.New("stages shape a constant-rate schedule: drop --executor closed (stages in a config file)")
	}
	if c.Protocol == models.ProtocolWebSocket && c.WebSocket != nil && c.WebSocket.Mode == models.WSModeSubscribe {
		return errors.New("stages do not apply to --mode subscribe (no requests are scheduled)")
	}
	if c.RampUpSeconds > 0 || c.WarmupSeconds > 0 {
		return errors.New("stages already shape the rate: drop --ramp and --warmup (rampUpSeconds, warmupSeconds); start with a low stage instead")
	}
	sum, peak := 0, 0
	for i, st := range c.Stages {
		if st.DurationSeconds < 1 {
			return fmt.Errorf("stage %d lasts %ds: each stage needs at least 1 second", i+1, st.DurationSeconds)
		}
		if st.Rate < 0 {
			return fmt.Errorf("stage %d has rate %d: rates must be 0 or more", i+1, st.Rate)
		}
		sum += st.DurationSeconds
		peak = max(peak, st.Rate)
	}
	if peak == 0 {
		return errors.New("every stage has rate 0: nothing would be sent")
	}
	if c.DurationSeconds != sum {
		return fmt.Errorf("durationSeconds is %d but the stages add up to %ds: leave the duration out or make them match", c.DurationSeconds, sum)
	}
	if c.RequestsPerSecond != peak {
		return fmt.Errorf("requestsPerSecond is %d but the highest stage rate is %d: leave the rate out or make them match", c.RequestsPerSecond, peak)
	}
	return nil
}
