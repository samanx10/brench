package loadtest

import (
	"testing"
	"time"
)

func TestRateScheduleFlat(t *testing.T) {
	s := newRateSchedule(2000, 0)
	if s.at(0) != 0 || s.at(1) != 500*time.Microsecond || s.at(2000) != time.Second {
		t.Fatalf("at: %v %v %v", s.at(0), s.at(1), s.at(2000))
	}
	// Absolute slots: slot 7_200_000 of a 2000 rps hour is exactly at 1 h.
	if got := s.at(7_200_000); got != time.Hour {
		t.Fatalf("slot drifted: %v", got)
	}
	for _, sec := range []int64{1, 10, 3600} {
		if n := s.countBefore(time.Duration(sec) * time.Second); n != 2000*sec {
			t.Fatalf("countBefore(%ds) = %d want %d", sec, n, 2000*sec)
		}
	}
}

func TestRateScheduleConsistency(t *testing.T) {
	for _, s := range []rateSchedule{newRateSchedule(7, 0), newRateSchedule(1000, 3*time.Second), newRateSchedule(333, 10*time.Second)} {
		for k := int64(0); k < 20_000; k += 13 {
			at := s.at(k)
			if at < 0 || (k > 0 && s.at(k-1) > at) {
				t.Fatalf("schedule not monotonic at %d", k)
			}
			if got := s.countBefore(at); got > k {
				t.Fatalf("countBefore(at(%d)) = %d, want <= %d", k, got, k)
			}
			if got := s.countBefore(at + 1); got < k+1 {
				t.Fatalf("countBefore(at(%d)+1) = %d, want >= %d", k, got, k+1)
			}
		}
	}
}

func TestRateScheduleRamp(t *testing.T) {
	// 1000 rps with a 4 s ramp: N(t) = 1000*t^2/8, so 2000 slots in the ramp
	// (the triangle's area) and 125, 375, 625, 875 in its four seconds.
	s := newRateSchedule(1000, 4*time.Second)
	if n := s.countBefore(4 * time.Second); n != 2000 {
		t.Fatalf("slots during ramp %d want 2000", n)
	}
	perSec := func(i int) int64 {
		return s.countBefore(time.Duration(i+1)*time.Second) - s.countBefore(time.Duration(i)*time.Second)
	}
	want := []int64{125, 375, 625, 875, 1000, 1000}
	for i, w := range want {
		if got := perSec(i); got < w-1 || got > w+1 {
			t.Fatalf("second %d: %d slots want ~%d", i, got, w)
		}
	}
}
