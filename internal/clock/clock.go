// Package clock is the time source for every latency measurement in brench.
//
// Go's time.Now carries a monotonic reading, and differences between two
// time.Now values are what a benchmark wants. On Linux and macOS that reading
// comes from a nanosecond clock. On Windows the runtime reads the kernel's
// interrupt time, which only moves when the system timer ticks: every 0.3 to
// 1 ms on a typical machine, 15.6 ms on an idle one. A 200 µs request then
// measures as 0 or as a whole tick, and percentiles below a millisecond are
// noise.
//
// Now returns a time.Time like time.Now does, so callers keep using Sub,
// Before and Add. On Windows, when the runtime clock is found to be coarse,
// the value is built from QueryPerformanceCounter instead: an anchor taken at
// start-up plus the QPC ticks elapsed since, so the monotonic part of the
// result has the counter's resolution (100 ns on current Windows). Values
// from Now must only be compared with other values from Now: mixing them with
// time.Now differences reintroduces the coarse clock.
//
// Elsewhere Now is time.Now and costs nothing extra.
//
// Wall-clock uses (report timestamps, the distributed start-at time) keep
// using time.Now: they need agreement with other machines, not resolution.
package clock

import "time"

// Since is Now().Sub(t).
func Since(t time.Time) time.Duration { return Now().Sub(t) }

// Until is t.Sub(Now()).
func Until(t time.Time) time.Duration { return t.Sub(Now()) }

// Info describes the clock in use, for diagnostics (brench doctor, tests).
type Info struct {
	// Source is "runtime" (time.Now) or "qpc" (QueryPerformanceCounter).
	Source string
	// RuntimeStep is the smallest step observed in time.Now's monotonic
	// reading at start-up; 0 when it was not probed (non-Windows).
	RuntimeStep time.Duration
	// Reason says why this source was chosen.
	Reason string
}

// Describe returns the clock in use and why.
func Describe() Info { return info }

// ticksToDuration converts counter ticks to a duration without overflowing
// (ticks*1e9 overflows int64 after ~15 minutes at 10 MHz).
func ticksToDuration(ticks, freq int64) time.Duration {
	if freq == 10_000_000 { // every Windows 10+ machine: 100 ns ticks
		return time.Duration(ticks * 100)
	}
	sec, rem := ticks/freq, ticks%freq
	return time.Duration(sec)*time.Second + time.Duration(rem*int64(time.Second)/freq)
}
