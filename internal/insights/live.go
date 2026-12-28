package insights

import (
	"fmt"
	"sort"
	"strconv"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/protowords"
)

// Live hint thresholds. The hint reads only closed one-second windows, so it
// changes at most once a second and a live view that redraws twice a
// second does not flicker.
const (
	// LiveErrorPct: the last LiveWindows seconds each failed at least this share.
	LiveErrorPct = 5.0
	// LiveRateShort: a constant-rate run completing under this share of its
	// target in each of the last LiveWindows seconds, without climbing (a
	// ramp climbs).
	LiveRateShort = 0.9
	// LiveLatencyRise: p50 rose in each of the last LiveClimbWindows
	// seconds, to at least this many times where it started (and 1 ms more).
	LiveLatencyRise  = 2.0
	LiveWindows      = 2
	LiveClimbWindows = 3
)

// Live is what the live view knows while a run is going.
type Live struct {
	Intervals   []models.IntervalStat // closed one-second windows, oldest first
	OpenModel   bool                  // constant-rate run
	TargetRPS   float64
	Errors      map[string]int64 // cumulative, to name the main failure
	StatusCodes map[int]int64
	Words       protowords.Words
	// Running totals of the measured window, read by LiveStatus only.
	Total, Failed int64
	P99Ms         float64
	// Completed is completions per second over about the last second (0 =
	// unknown) and Lag how far the newest closed window trails the clock, in
	// seconds. A fixed-rate window counts requests by when they were due, so
	// while a backlog builds the windows still read the target; these two
	// show it. Read by LiveStatus only.
	Completed, Lag float64
	// Paused: the load is paused by a live control (nothing is sent), so
	// there is no target to fall short of. Read by LiveStatus only.
	Paused bool
}

// LiveHint returns one short line when something is clearly wrong in the
// last seconds of a running test, else "". Errors come first, then a missed
// rate, then climbing latency.
func LiveHint(l Live) string {
	_, h := liveProblem(l)
	return h
}

// liveProblem is LiveHint with the rule that fired: "errors", "rate" or
// "latency" (and "" with no hint).
func liveProblem(l Live) (id, hint string) {
	w := l.Words
	if w.Proto == "" {
		w = protowords.HTTP
	}
	iv := l.Intervals
	n := len(iv)
	if n < LiveWindows {
		return "", ""
	}
	last := iv[n-LiveWindows:]

	failing := true
	for _, x := range last {
		if x.Requests == 0 || 100*float64(x.Failed)/float64(x.Requests) < LiveErrorPct {
			failing = false
		}
	}
	if failing {
		x := last[len(last)-1]
		pct := 100 * float64(x.Failed) / float64(x.Requests)
		verb := "failing"
		if prev := last[len(last)-2]; float64(x.Failed)/float64(x.Requests) > float64(prev.Failed)/float64(prev.Requests) {
			verb = "rising"
		}
		s := fmt.Sprintf("errors %s: %s failed in the last second", verb, fmtPct(pct))
		if top := topLiveFailure(l); top != "" {
			s += " (mostly " + top + ")"
		}
		return "errors", s
	}

	if l.OpenModel && l.TargetRPS > 0 {
		short := true
		for i, x := range last {
			if x.RPS >= LiveRateShort*l.TargetRPS || (i > 0 && x.RPS > last[i-1].RPS*1.02) {
				short = false
			}
		}
		if short {
			x := last[len(last)-1]
			return "rate", w.Say(fmt.Sprintf("below target: %s of %s req/s for %d s; target or --max-in-flight too slow",
				fmtRate(x.RPS), fmtRate(l.TargetRPS), LiveWindows))
		}
	}

	if n > LiveClimbWindows {
		seg := iv[n-LiveClimbWindows-1:]
		climbing := true
		for i := 1; i < len(seg); i++ {
			if seg[i].Requests == 0 || seg[i].P50Ms <= seg[i-1].P50Ms {
				climbing = false
			}
		}
		from, to := seg[0].P50Ms, seg[len(seg)-1].P50Ms
		if climbing && from > 0 && to >= LiveLatencyRise*from && to-from >= 1 {
			return "latency", fmt.Sprintf("latency climbing: p50 %s to %s in %d s; target may be saturating",
				fmtMs(from), fmtMs(to), LiveClimbWindows)
		}
	}
	return "", ""
}

func topLiveFailure(l Live) string {
	type kv struct {
		k string
		n int64
	}
	var all []kv
	for k, n := range l.Errors {
		if n > 0 {
			all = append(all, kv{k, n})
		}
	}
	for c, n := range l.StatusCodes {
		if n > 0 && c >= 400 {
			all = append(all, kv{"HTTP " + strconv.Itoa(c), n})
		}
	}
	if len(all) == 0 {
		return ""
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].n != all[j].n {
			return all[i].n > all[j].n
		}
		return all[i].k < all[j].k
	})
	return all[0].k
}
