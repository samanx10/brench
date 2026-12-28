package cli

import (
	"fmt"
	"sort"
	"strings"

	"github.com/samanx10/brench/internal/insights"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// runVerdict is the one-line reading of a run printed under the summary, for
// example "p99 is 482 ms because requests queued; service time p99 is
// 0.909 ms". It only states what the report's own numbers show, and returns
// "" when there is nothing honest to say in one line.
func runVerdict(r models.FinalResult) string {
	m := r.Metrics
	if r.Test.Status == models.StatusFailed || m.TotalRequests == 0 {
		return ""
	}
	if everyRequestFailed(r) {
		return failVerdict(r)
	}
	errPct := 100 * float64(m.FailedRequests) / float64(m.TotalRequests)
	if errPct >= 5 {
		top := topFailure(r)
		return fmt.Sprintf("%.1f%% of requests failed (mostly %s: %s); fix that before reading the latency", errPct, top, failureHint(r, top))
	}
	if v := failVerdict(r); v != "" {
		// checks failed on every response: say so first, then the latency
		return v + "; " + latencyVerdict(r)
	}
	return latencyVerdict(r)
}

// latencyVerdict is runVerdict's reading of the latency.
func latencyVerdict(r models.FinalResult) string {
	m := r.Metrics
	lat := r.Latency
	var v string
	om, st := r.Omission, r.ServiceTime
	switch {
	case om != nil && om.Corrected && st != nil && st.P99 > 0:
		gap := lat.P99 - st.P99
		switch {
		case gap >= 1 && lat.P99 >= 2*st.P99 && insights.Queued(om, gap, r.TargetRPS):
			v = fmt.Sprintf("p99 is %s because requests queued; service time p99 is %s", fmtMs(lat.P99), fmtMs(st.P99))
		case gap >= 1 && lat.P99 >= 2*st.P99:
			v = fmt.Sprintf("p99 is %s from the scheduled send vs %s service time: requests started late (check the load generator's CPU)", fmtMs(lat.P99), fmtMs(st.P99))
		case serviceStalled(st):
			// Requests went out on schedule but service time itself has a
			// stall tail: name it, as the omission section does.
			if r.Phases != nil && r.Phases.TTFB.Count > 0 && 2*r.Phases.TTFB.P99 < st.P99 {
				v = fmt.Sprintf("p99 is %s, but time to first byte p99 is only %s: the slow time was in the load generator (check its CPU), not the target",
					fmtMs(lat.P99), fmtMs(r.Phases.TTFB.P99))
			} else if st.P99 < insights.StallMinMs {
				v = fmt.Sprintf("p99 is %s with a slow tail: service time p99 is %.0fx its p50 (%s), still quick",
					fmtMs(lat.P99), st.P99/st.P50, fmtMs(st.P50))
			} else {
				v = fmt.Sprintf("p99 is %s because the target stalled: service time p99 is %.0fx its p50 (%s)",
					fmtMs(lat.P99), st.P99/st.P50, fmtMs(st.P50))
			}
		default:
			v = fmt.Sprintf("p99 is %s and service time p99 is %s: the target kept up, little queueing", fmtMs(lat.P99), fmtMs(st.P99))
		}
		// TargetRPS counts --rate slots: iterations in a sequence scenario.
		if rt := insights.RateThroughput(r); r.TargetRPS > 0 && rt > 0 && rt < 0.95*r.TargetRPS {
			v += fmt.Sprintf("; it fell behind the schedule (%s of %s %s)", fmtRate(rt), fmtInt(int64(r.TargetRPS)), insights.RateUnit(r))
		}
		if dropped := max(m.DroppedIterations, om.DroppedIterations); dropped > 0 {
			v += fmt.Sprintf("; %s scheduled %s never went out (raise --max-in-flight)", fmtInt(dropped), insights.SlotNoun(r))
		}
	case effectiveExecutor(r.Test.Config) == models.ExecutorClosed && tooFewForRate(r):
		// A rate read from a handful of requests (one request over a
		// millisecond is "800 req/s") is no basis for a --rate.
		v = fmt.Sprintf("p99 is %s from %s; too few to read a rate from", fmtMs(lat.P99), countOf(m.TotalRequests, "request"))
	case effectiveExecutor(r.Test.Config) == models.ExecutorClosed:
		// The rate to paste is the one the Coordinated omission section
		// suggests: about 70% of what this run reached, in --rate's units
		// (iterations in a sequence scenario).
		rate := fmt.Sprint(insights.NiceRate(max(insights.RateThroughput(r)*0.7, 1)))
		v = fmt.Sprintf("p99 is %s at %s req/s with %s; a closed loop hides queueing, --rate %s shows it",
			fmtMs(lat.P99), fmtRate(r.Throughput), countOf(r.Test.Config.Workers, "connection"), rate)
	default:
		v = fmt.Sprintf("p99 is %s at %s req/s", fmtMs(lat.P99), fmtRate(r.Throughput))
	}
	if lat.Count > 0 && lat.Count < 100 {
		v += "; under 100 requests, so p99 is the max"
	}
	return v
}

// tooFewForRate reports a run too small to suggest a --rate from: under
// minRateSample requests, where the "req/s" is one burst over a few
// milliseconds rather than a rate the target sustained.
func tooFewForRate(r models.FinalResult) bool {
	return r.Metrics.TotalRequests < minRateSample
}

// minRateSample matches the "under 100 requests, so p99 is the max" note.
const minRateSample = 100

// serviceStalled reports a stall tail in service time: p99 more than five
// times p50 and over a millisecond above it. It matches the stall test in
// the engine's omission verdict, so the headline and that section agree.
func serviceStalled(st *models.LatencyStats) bool {
	return loadtest.ServiceStalled(st)
}

// topFailure names the most common error or failing status code.
func topFailure(r models.FinalResult) string {
	type kv struct {
		k string
		n int64
	}
	var all []kv
	for k, n := range r.Errors {
		all = append(all, kv{k, n})
	}
	for code, n := range r.StatusCodes {
		if code != 0 && (code < 200 || code >= 400) {
			all = append(all, kv{fmt.Sprintf("HTTP %d", code), n})
		}
	}
	if len(all) == 0 {
		return "unknown"
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].n != all[j].n {
			return all[i].n > all[j].n
		}
		return all[i].k < all[j].k
	})
	return all[0].k
}

// verdict prints runVerdict under the summary, wrapped to the report width.
func (p *printer) verdict(r models.FinalResult) {
	v := wordsOf(r).Say(runVerdict(r))
	if v == "" {
		return
	}
	// Wrap between clauses first so a number never splits from its unit.
	// The text starts at column 12 (indent and label): on a terminal of
	// known width it must end there too, or reflow breaks each line again.
	tw := p.tw - 6
	if p.width > 0 {
		tw = min(tw, max(p.width-12, 20))
	}
	var lines []string
	chunks := joinWrapped(strings.Split(v, "; "), "; ", tw-1)
	for i, l := range chunks {
		if i < len(chunks)-1 {
			l += ";"
		}
		lines = append(lines, wrapText(l, tw)...)
	}
	for i, l := range lines {
		label := padRight("", 10)
		if i == 0 {
			label = padRight("Verdict", 10)
		}
		p.line("%s%s", label, p.s.bold(l))
	}
}
