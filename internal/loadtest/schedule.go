package loadtest

import (
	"math"
	"time"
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
	if len(s.segs) > 0 {
		return s.stagedAt(k)
	}
	if s.rate <= 0 {
		return math.MaxInt64
	}
	fk := float64(k)
	if s.ramp > 0 && fk < s.rampSlots {
		return time.Duration(math.Sqrt(2*s.ramp.Seconds()*fk/s.rate) * 1e9)
	}
	return s.ramp + time.Duration((fk-s.rampSlots)/s.rate*1e9)
}

// countBefore returns how many slots are due strictly before t, consistent
// with at(): at(k) < t exactly for k < countBefore(t).
func (s rateSchedule) countBefore(t time.Duration) int64 {
	if t <= 0 || s.rate <= 0 {
		return 0
	}
	var n float64
	if len(s.segs) > 0 {
		n = s.stagedCount(t)
	} else if s.ramp > 0 && t < s.ramp {
		sec := t.Seconds()
		n = s.rate * sec * sec / (2 * s.ramp.Seconds())
	} else {
		n = s.rampSlots + (t-s.ramp).Seconds()*s.rate
	}
	// Start from the closed form and correct for float rounding at the edges.
	k := int64(math.Ceil(n))
	for k > 0 && s.at(k-1) >= t {
		k--
	}
	for s.at(k) < t {
		k++
	}
	return k
}
