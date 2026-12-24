package mcp

import (
	"fmt"
	"sort"

	"github.com/samanx10/brench/internal/models"
)

// Explanation is a plain-English reading of one report, written so an agent
// can repeat it to a human without misquoting the numbers.
type Explanation struct {
	ID       string   `json:"id"`
	Headline string   `json:"headline"`
	Omission string   `json:"omissionVerdict"`
	Trust    string   `json:"trust"` // "good", "limited" or "poor": how far the numbers can be relied on
	Findings []string `json:"findings"`
	Warnings []string `json:"warnings,omitempty"`
	Next     []string `json:"suggestedNextSteps,omitempty"`
}

// Explain reads a FinalResult the way the methodology skill does: honesty
// first (open vs closed load, omission, sample size), then the numbers.
func Explain(r models.FinalResult) Explanation {
	c := r.Test.Config
	ex := Explanation{ID: r.Test.ID, Trust: "good"}
	lat := r.Latency
	exec := executorOf(c)
	limited := func() {
		if ex.Trust == "good" {
			ex.Trust = "limited"
		}
	}

	ex.Headline = fmt.Sprintf("%s %s: %.1f req/s, p50 %s, p99 %s, %.2f%% success over %.0fs",
		c.Method, safeTarget(c.URL), r.Throughput, ms(lat.P50), ms(lat.P99), r.SuccessRate, r.DurationSec)

	switch r.Test.Status {
	case models.StatusFailed:
		ex.Trust = "poor"
		ex.Warnings = append(ex.Warnings, "The run failed: "+orDefault(r.Test.Error, "no error text recorded")+". Numbers below are partial at best.")
	case models.StatusCancelled:
		limited()
		ex.Warnings = append(ex.Warnings, "The run was stopped early; the numbers cover only the part that ran.")
	}

	// Load model and coordinated omission.
	if o := r.Omission; o != nil && o.Verdict != "" {
		ex.Omission = o.Verdict
	}
	if exec == models.ExecutorClosed {
		ex.Findings = append(ex.Findings, fmt.Sprintf("Closed load (%d workers, each waits for its previous response): latency is service time only. If the server stalls, the workers slow down with it, so queueing users would feel is hidden (coordinated omission).", c.Workers))
		if ex.Omission == "" {
			ex.Omission = "Not corrected: closed-loop runs cannot see queueing delay. Rerun with requestsPerSecond to measure it."
		}
		ex.Next = append(ex.Next, fmt.Sprintf("Rerun at a fixed rate (requestsPerSecond ≈ %.0f, about 70%% of the measured throughput) to see latency real users would get.", r.Throughput*0.7))
	} else {
		ex.Findings = append(ex.Findings, fmt.Sprintf("Open load at %.0f req/s target: latency is measured from each request's scheduled send time, so queueing delay is included.", r.TargetRPS))
		if o := r.Omission; o != nil && o.ServiceP99Ms > 0 {
			ratio := o.CorrectedP99Ms / o.ServiceP99Ms
			if ratio >= 1.5 {
				ex.Findings = append(ex.Findings, fmt.Sprintf("Queueing matters: users waited p99 %s, but service time p99 (send to response) was %s (%.1fx). A closed-loop tool would not have seen this: it sends less while the server is slow, so it samples the slow stretch less often and typically reports a p99 lower than both.", ms(o.CorrectedP99Ms), ms(o.ServiceP99Ms), ratio))
			} else {
				ex.Findings = append(ex.Findings, fmt.Sprintf("Little queueing: corrected p99 %s vs service p99 %s; the target kept up with the schedule.", ms(o.CorrectedP99Ms), ms(o.ServiceP99Ms)))
			}
			if o.DroppedIterations > 0 {
				limited()
				ex.Warnings = append(ex.Warnings, fmt.Sprintf("%d scheduled requests were dropped because maxInFlight was reached: the target could not keep up at this rate (or maxInFlight is too low). Dropped requests are not in the latency numbers.", o.DroppedIterations))
			}
			if o.LateStartsPct > 5 {
				limited()
				ex.Warnings = append(ex.Warnings, fmt.Sprintf("%.1f%% of requests started late. If the target was not queueing, the load generator itself may be saturated (CPU); check the machine.", o.LateStartsPct))
			}
		}
		if r.TargetRPS > 0 && r.Throughput < 0.95*r.TargetRPS {
			ex.Findings = append(ex.Findings, fmt.Sprintf("Achieved %.1f req/s of the %.0f req/s target (%.0f%%): the target is past its capacity at this rate.", r.Throughput, r.TargetRPS, 100*r.Throughput/r.TargetRPS))
		}
	}

	// Errors.
	if total := r.Metrics.TotalRequests; total == 0 {
		ex.Trust = "poor"
		ex.Warnings = append(ex.Warnings, "No requests completed, so there are no latency numbers to trust.")
	} else if r.SuccessRate < 99 {
		limited()
		ex.Findings = append(ex.Findings, fmt.Sprintf("%.2f%% of requests failed (%d of %d). %s", 100-r.SuccessRate, r.Metrics.FailedRequests, total, topErrorLine(r)))
		ex.Next = append(ex.Next, "Fix or explain the failures before comparing latency: fast errors make latency look better than it is.")
	}

	// Sample size for tail percentiles.
	switch {
	case lat.Count > 0 && lat.Count < 100:
		limited()
		ex.Warnings = append(ex.Warnings, fmt.Sprintf("Only %d requests measured: p99 is not meaningful below ~100 requests (and p99.9 below ~1000). Run longer.", lat.Count))
	case lat.Count > 0 && lat.Count < 1000:
		ex.Warnings = append(ex.Warnings, fmt.Sprintf("%d requests measured: p99 is usable, p99.9 rests on fewer than one request in the tail.", lat.Count))
	}
	if r.DurationSec > 0 && r.DurationSec < 10 {
		limited()
		ex.Warnings = append(ex.Warnings, fmt.Sprintf("The measured window was %.0fs. Short runs miss GC pauses, cache expiry and connection churn; prefer 30s or more for numbers you will quote.", r.DurationSec))
	}
	if r.WarmupSec == 0 && c.WarmupSeconds == 0 {
		ex.Next = append(ex.Next, "Add warmupSeconds (e.g. 5) so connection setup and cold caches are not counted.")
	}

	// Shape of the distribution.
	if lat.P50 > 0 && lat.P99/lat.P50 >= 10 {
		ex.Findings = append(ex.Findings, fmt.Sprintf("Long tail: p99 is %.0fx the median (%s vs %s). Look for stalls (GC, locks, cold paths) rather than general slowness.", lat.P99/lat.P50, ms(lat.P99), ms(lat.P50)))
	} else if lat.P50 > 0 {
		ex.Findings = append(ex.Findings, fmt.Sprintf("Tight distribution: p99 is %.1fx the median.", lat.P99/lat.P50))
	}
	if lat.Max > 0 && lat.P999 > 0 && lat.Max > 10*lat.P999 {
		ex.Findings = append(ex.Findings, fmt.Sprintf("The slowest request (%s) is far beyond p99.9 (%s): a one-off stall, worth checking in the per-second intervals.", ms(lat.Max), ms(lat.P999)))
	}

	// Connections.
	if ph := r.Phases; ph != nil && r.Metrics.TotalRequests > 100 && ph.ConnReusePct < 50 {
		ex.Findings = append(ex.Findings, fmt.Sprintf("Only %.0f%% of requests reused a connection (%d new connections): connection setup (DNS/TCP/TLS) is a large part of latency here.", ph.ConnReusePct, ph.NewConns))
	}

	// Assertions.
	if a := r.Assertions; a != nil {
		if a.Passed {
			ex.Findings = append(ex.Findings, "All assertions (SLO gates) passed.")
		} else {
			for _, f := range a.Failures {
				ex.Findings = append(ex.Findings, "Assertion failed: "+f)
			}
		}
	}
	return ex
}

func topErrorLine(r models.FinalResult) string {
	type kv struct {
		k string
		n int64
	}
	var list []kv
	for k, n := range r.Errors {
		list = append(list, kv{k, n})
	}
	for code, n := range r.StatusCodes {
		if code == 0 || code >= 400 {
			list = append(list, kv{fmt.Sprintf("HTTP %d", code), n})
		}
	}
	if len(list) == 0 {
		return ""
	}
	sort.Slice(list, func(i, j int) bool { return list[i].n > list[j].n })
	return fmt.Sprintf("Most common: %s (%d).", list[0].k, list[0].n)
}

func ms(v float64) string {
	switch {
	case v >= 1000:
		return fmt.Sprintf("%.2f s", v/1000)
	case v >= 10:
		return fmt.Sprintf("%.0f ms", v)
	default:
		return fmt.Sprintf("%.2f ms", v)
	}
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}
