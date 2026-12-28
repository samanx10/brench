package loadtest

import (
	"math"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// rateSchedule is the arrival schedule of a constant-rate run.
//
// Slot k has an absolute due time computed from the run start, never by
// accumulating sleeps, so timer jitter or a slow request can make one send
// late but can never make the schedule drift.
//
// With a ramp of length T the rate grows linearly from 0 to the target, so the
// number of arrivals by time t is N(t) = rate*t²/(2T) during the ramp and
// rate*T/2 + rate*(t-T) after it. at() is the inverse of N.
type rateSchedule struct {
	rate      float64       // slots per second once the ramp is over
	ramp      time.Duration // 0 = full rate from the first slot
	rampSlots float64       // slots due during the ramp: rate*T/2
	segs      []rateSeg     // staged schedule (stages.go); replaces rate and ramp

	// limit, when > 0, ends the schedule after that many slots of the full
	// schedule (-n with --rate, SetMaxRequests): slot limit and later are
	// never due.
	limit int64
	// shareOf > 1 makes this engine one of shareOf agents running the same
	// schedule (SetShare): it runs the full schedule's slots shareIdx,
	// shareIdx+shareOf, shareIdx+2*shareOf, ... so the agents' slots
	// together are exactly the full schedule.
	shareIdx, shareOf int64
	// tails are live rate changes (Engine.Control): from tails[i].start on,
	// slots are due at a constant tails[i].rate (0: paused). Each tail
	// starts at the fractional slot count the schedule had reached at that
	// moment, so no slot due before a change moves.
	tails []rateTail
	// arr spaces the slots (arrival.go): uniform unless TestConfig.Arrival
	// says poisson or burst.
	arr arrival
}

// rateTail is one live rate change.
type rateTail struct {
	start  time.Duration // from the run start
	before float64       // slots due before start (fractional)
	rate   float64       // slots per second from start on; 0 = paused
}

func newRateSchedule(rps int, ramp time.Duration) rateSchedule {
	s := rateSchedule{rate: float64(rps), ramp: ramp}
	if ramp > 0 {
		s.rampSlots = s.rate * ramp.Seconds() / 2
	}
	return s
}

// at returns when slot k is due, relative to the run start.
func (s rateSchedule) at(k int64) time.Duration {
	if s.shareOf > 1 {
		k = k*s.shareOf + s.shareIdx
	}
	if s.limit > 0 && k >= s.limit {
		return math.MaxInt64
	}
	return s.fullAt(k)
}

// countBefore returns how many slots are due strictly before t, consistent
// with at(): at(k) < t exactly for k < countBefore(t).
func (s rateSchedule) countBefore(t time.Duration) int64 {
	n := s.fullCountBefore(t)
	if s.limit > 0 {
		n = min(n, s.limit)
	}
	if s.shareOf > 1 {
		// slots j with j*shareOf + shareIdx < n
		if n <= s.shareIdx {
			return 0
		}
		return (n - s.shareIdx + s.shareOf - 1) / s.shareOf
	}
	return n
}

// share is the fraction of the full schedule this engine runs.
func (s rateSchedule) share() float64 {
	if s.shareOf > 1 {
		return 1 / float64(s.shareOf)
	}
	return 1
}

// fullAt is when slot k of the full schedule (no limit, no share) is due.
func (s rateSchedule) fullAt(k int64) time.Duration {
	return s.atPos(s.arr.pos(k))
}

// atPos is when the arrival at position fk of slot space is due: the
// inverse of the cumulative rate N(t), live changes (tails) included.
func (s rateSchedule) atPos(fk float64) time.Duration {
	if n := len(s.tails); n > 0 && fk >= s.tails[0].before {
		for i := n - 1; i >= 0; i-- {
			t := s.tails[i]
			if fk < t.before {
				continue
			}
			if t.rate <= 0 {
				return math.MaxInt64 // paused: not due until a later change
			}
			return t.start + time.Duration((fk-t.before)/t.rate*1e9)
		}
	}
	if len(s.segs) > 0 {
		return s.stagedAt(fk)
	}
	if s.rate <= 0 {
		return math.MaxInt64
	}
	if s.ramp > 0 && fk < s.rampSlots {
		return time.Duration(math.Sqrt(2*s.ramp.Seconds()*fk/s.rate) * 1e9)
	}
	return s.ramp + time.Duration((fk-s.rampSlots)/s.rate*1e9)
}

// fullCountBefore is countBefore for the full schedule: fullAt(k) < t
// exactly for k < fullCountBefore(t).
func (s rateSchedule) fullCountBefore(t time.Duration) int64 {
	if t <= 0 || s.rate <= 0 {
		return 0
	}
	var n float64
	if len(s.tails) > 0 && t > s.tails[0].start {
		n = s.countF(t)
	} else if len(s.segs) > 0 {
		n = s.stagedCount(t)
	} else if s.ramp > 0 && t < s.ramp {
		sec := t.Seconds()
		n = s.rate * sec * sec / (2 * s.ramp.Seconds())
	} else {
		n = s.rampSlots + (t-s.ramp).Seconds()*s.rate
	}
	// Start from the closed form and correct for float rounding at the edges.
	k := s.arr.countBelow(n)
	for k > 0 && s.fullAt(k-1) >= t {
		k--
	}
	for s.fullAt(k) < t {
		k++
	}
	return k
}

// countF is the fractional number of slots due by t (continuous in t),
// live changes included.
func (s rateSchedule) countF(t time.Duration) float64 {
	if t <= 0 {
		return 0
	}
	for i := len(s.tails) - 1; i >= 0; i-- {
		if tl := s.tails[i]; t >= tl.start {
			return tl.before + (t-tl.start).Seconds()*tl.rate
		}
	}
	switch {
	case s.rate <= 0:
		return 0
	case len(s.segs) > 0:
		return s.stagedCount(t)
	case s.ramp > 0 && t < s.ramp:
		sec := t.Seconds()
		return s.rate * sec * sec / (2 * s.ramp.Seconds())
	}
	return s.rampSlots + (t-s.ramp).Seconds()*s.rate
}

// withRate returns s with the rate set to rate (slots per second, 0 to
// pause) from t on. Slots due before t keep their times.
func (s rateSchedule) withRate(t time.Duration, rate float64) rateSchedule {
	tails := make([]rateTail, len(s.tails), len(s.tails)+1)
	copy(tails, s.tails)
	s.tails = append(tails, rateTail{start: t, before: s.countF(t), rate: rate})
	return s
}

// rateAt is the rate a live change set for t, if any.
func (s rateSchedule) rateAt(t time.Duration) (float64, bool) {
	for i := len(s.tails) - 1; i >= 0; i-- {
		if t >= s.tails[i].start {
			return s.tails[i].rate, true
		}
	}
	return 0, false
}

// countEnd is when the measured window of a schedule cut after limit slots
// (limit >= 1) ends: when the first slot due later than slot limit-1 would
// have been due. With burst arrivals the slots after the limit can share
// the last slot's instant; ending the window there would leave the last
// group's counted slots unsent (and not dropped either). math.MaxInt64 when
// no slot is due later.
func (s rateSchedule) countEnd(limit int64) time.Duration {
	last := s.fullAt(limit - 1)
	for k := limit; ; k++ {
		if t := s.fullAt(k); t > last || t == math.MaxInt64 {
			return t
		}
	}
}

// CountDuration is how long the measured window of a constant-rate run of
// cfg lasts when it sends n measured requests (SetMaxRequests): from the
// end of the warmup until slot n+1 would have been due. Not a whole number
// of seconds when n is not a multiple of the rate. math.MaxInt64 when the
// schedule never gets there (no rate, or stages that end first).
func CountDuration(cfg models.TestConfig, n int64) time.Duration {
	s := newRateSchedule(cfg.RequestsPerSecond, time.Duration(cfg.RampUpSeconds)*time.Second)
	if len(cfg.Stages) > 0 {
		s = newStagedSchedule(cfg.Stages)
	}
	s.arr = newArrival(cfg.Arrival, arrivalSeed(cfg.ArrivalSeed, false, 0))
	warm := time.Duration(cfg.WarmupSeconds) * time.Second
	first := s.fullCountBefore(warm)
	end := s.countEnd(first + n)
	if end == math.MaxInt64 {
		if len(s.segs) > 0 && n > 0 && s.fullAt(first+n-1) != math.MaxInt64 {
			// n is every slot the stages have left: the run is the stages.
			last := s.segs[len(s.segs)-1]
			return last.start + last.dur - warm
		}
		return end
	}
	return end - warm
}
