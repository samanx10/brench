package cli

import (
	"fmt"
	"sort"
	"strings"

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
	errPct := 100 * float64(m.FailedRequests) / float64(m.TotalRequests)
	if errPct >= 5 {
		return fmt.Sprintf("%.1f%% of requests failed (mostly %s): fix that before reading the latency", errPct, topFailure(r))
	}
	lat := r.Latency
	var v string
	om, st := r.Omission, r.ServiceTime
	switch {
	case om != nil && om.Corrected && st != nil && st.P99 > 0:
		gap := lat.P99 - st.P99
		switch {
		case gap >= 1 && lat.P99 >= 2*st.P99 && om.MaxQueueDelayMs >= gap/2:
			v = fmt.Sprintf("p99 is %s because requests queued; service time p99 is %s", fmtMs(lat.P99), fmtMs(st.P99))
		case gap >= 1 && lat.P99 >= 2*st.P99:
			v = fmt.Sprintf("p99 is %s from the scheduled send vs %s service time: requests started late (check the load generator's CPU)", fmtMs(lat.P99), fmtMs(st.P99))
		default:
			v = fmt.Sprintf("p99 is %s and service time p99 is %s: the target kept up, little queueing", fmtMs(lat.P99), fmtMs(st.P99))
		}
		if r.TargetRPS > 0 && r.Throughput > 0 && r.Throughput < 0.95*r.TargetRPS {
			v += fmt.Sprintf("; it fell behind the schedule (%s of %s req/s)", fmtRate(r.Throughput), fmtInt(int64(r.TargetRPS)))
		}
		if dropped := max(m.DroppedIterations, om.DroppedIterations); dropped > 0 {
			v += fmt.Sprintf("; %s scheduled requests never went out (raise --max-in-flight)", fmtInt(dropped))
		}
	case effectiveExecutor(r.Test.Config) == models.ExecutorClosed:
		v = fmt.Sprintf("p99 is %s at %s req/s with %s connections; a closed loop hides queueing, --rate N shows it",
			fmtMs(lat.P99), fmtRate(r.Throughput), fmtInt(int64(r.Test.Config.Workers)))
	default:
		v = fmt.Sprintf("p99 is %s at %s req/s", fmtMs(lat.P99), fmtRate(r.Throughput))
	}
	if lat.Count > 0 && lat.Count < 100 {
		v += "; under 100 requests, so p99 is the max"
	}
	return v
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
	v := runVerdict(r)
	if v == "" {
		return
	}
	// Wrap between clauses first so a number never splits from its unit.
	var lines []string
	chunks := joinWrapped(strings.Split(v, "; "), "; ", textWidth-7)
	for i, l := range chunks {
		if i < len(chunks)-1 {
			l += ";"
		}
		lines = append(lines, wrapText(l, textWidth-6)...)
	}
	for i, l := range lines {
		label := padRight("", 10)
		if i == 0 {
			label = padRight("Verdict", 10)
		}
		p.line("%s%s", label, p.s.bold(l))
	}
}
