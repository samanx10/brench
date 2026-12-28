package loadtest

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// buildOmission explains coordinated omission for this run in numbers and
// one plain sentence.
func buildOmission(executor string, t *totals, dropped int64) *models.OmissionReport {
	total := t.total()
	corrected := t.latency.Quantile(0.99)
	service := t.service.Quantile(0.99)
	r := &models.OmissionReport{
		Executor:          executor,
		Corrected:         executor == models.ExecutorConstantRate,
		ServiceP99Ms:      durMs(service),
		CorrectedP99Ms:    durMs(corrected),
		DroppedIterations: dropped,
	}
	if r.Corrected {
		r.HiddenP99Ms = durMs(max(corrected-service, 0))
		r.MaxQueueDelayMs = durMs(t.maxQueueDelay)
		if total > 0 {
			r.LateStartsPct = roundTo(float64(t.lateStarts)/float64(total)*100, 2)
		}
	}
	ttfb := time.Duration(-1)
	if h := &t.phases.h[phaseTTFB]; h.Count() > 0 {
		ttfb = h.Quantile(0.99)
	}
	r.Verdict = omissionVerdict(r, corrected, service, t.service.Quantile(0.5), ttfb, total, t.backlogged)
	return r
}

// slotWording names dropped slots as iterations in a sequence scenario,
// where a slot of the schedule is one pass through the steps.
func slotWording(r *models.OmissionReport, cfg models.TestConfig) {
	if r == nil || cfg.Scenario == nil || cfg.Scenario.Mode != models.ScenarioSequence || len(cfg.Scenario.Steps) < 2 {
		return
	}
	r.Verdict = strings.Replace(r.Verdict, " scheduled requests were never sent", " scheduled iterations were never sent", 1)
}

// closedLoopNote is the honest comparison with a closed-loop tool. A
// closed-loop tool does not report brench's service time: while the target
// stalls it sends fewer requests, so the stall is sampled less often and its
// p99 is typically lower than both of brench's numbers.
// NoBacklogPhrase is in the omission verdict exactly when the gap between
// p99 from the schedule and service time is significant but no request had
// to wait for a free sender: the gap is the load generator starting late.
// insights reads it so the findings never call that queueing.
const NoBacklogPhrase = "no request had to wait for a free sender"

const closedLoopNote = "A closed-loop tool sends fewer requests while the target is slow, so it samples the slow stretch less often and would typically report a lower p99 than either number."

// stallRatio: a service-time p99 this many times its p50 means the target
// itself stalled (slow responses, not queueing before send).
const stallRatio = 5

// omissionVerdict explains the gap between p99 from the intended send time
// (corrected) and service-time p99 (send to response). serviceP50 detects a
// stall; ttfbP99 (request written to first byte, -1 if unknown) tells whether
// the stall was at the target or in the load generator itself: service time
// is measured in the client and also holds connection setup and the time the
// client process was not scheduled. backlogged is how many requests had to
// wait for a free sender.
func omissionVerdict(r *models.OmissionReport, corrected, service, serviceP50, ttfbP99 time.Duration, total, backlogged int64) string {
	if total == 0 {
		return "No requests completed in the measured window, so there is nothing to judge."
	}
	if !r.Corrected {
		return fmt.Sprintf("Closed-loop run: p99 %s is service time only. When the target slowed down, the workers "+
			"sent less, so any queueing users would feel is hidden. Set a rate to measure from the intended send time.",
			fmtDur(service))
	}
	var v string
	gap := corrected - service
	significant := gap > time.Millisecond && float64(corrected) > 1.1*float64(service)
	switch {
	case significant && backlogged == 0:
		v = fmt.Sprintf("p99 from the intended send time is %s against %s of service time, but "+NoBacklogPhrase+": the gap is the load generator starting requests late (timer and scheduler jitter), not queueing at the target.",
			fmtDur(corrected), fmtDur(service))
	case significant:
		ratio := float64(corrected) / float64(max(service, time.Microsecond))
		v = fmt.Sprintf("Users waited %s at p99 from the intended send time, %s the service-time p99 (send to response) of %s: "+
			"requests queued before they could be sent while the target was slow. %s",
			fmtDur(corrected), fmtRatio(ratio), fmtDur(service), closedLoopNote)
	case serviceStalledDur(service, serviceP50) &&
		ttfbP99 >= 0 && 2*ttfbP99 < service:
		// Slow requests, but not slow to first byte: the time went before the
		// request was written or after the first byte arrived, on the client.
		v = fmt.Sprintf("p99 from the intended send time (%s) is within 10%% of service time (%s), but time to first byte "+
			"is only %s at p99: most of the slow requests' time was spent in the load generator (connection setup, or the "+
			"process not getting CPU), not at the target. Check the load generator's CPU before trusting the tail.",
			fmtDur(corrected), fmtDur(service), fmtDur(ttfbP99))
	case serviceStalledDur(service, serviceP50):
		// Requests went out on schedule, but the target itself stalled: the
		// stall is in service time. Do not call that "no queueing".
		v = fmt.Sprintf("p99 from the intended send time (%s) is within 10%% of service time (%s): requests went out on schedule, "+
			"so the slow responses are in service time itself. Service p99 is %s its p50 (%s): the target stalled, and requests "+
			"likely queued inside it. %s", fmtDur(corrected), fmtDur(service),
			fmtRatio(float64(service)/float64(serviceP50)), fmtDur(serviceP50), closedLoopNote)
	case backlogged > 0 || r.DroppedIterations > 0:
		v = fmt.Sprintf("p99 from the intended send time (%s) is within 10%% of service time (%s), though some requests had to wait "+
			"for a free sender.", fmtDur(corrected), fmtDur(service))
	default:
		v = fmt.Sprintf("No hidden queueing: p99 from the intended send time (%s) is within 10%% of service time (%s), "+
			"no request waited for a free sender and the target did not stall.", fmtDur(corrected), fmtDur(service))
	}
	if r.DroppedIterations > 0 {
		v += fmt.Sprintf(" %d scheduled requests were never sent because every sender was busy; raise maxInFlight or lower the rate.",
			r.DroppedIterations)
	}
	return v
}

func fmtRatio(x float64) string {
	if x >= 10 {
		return fmt.Sprintf("%.0fx", x)
	}
	return fmt.Sprintf("%.1fx", x)
}

// fmtDur formats a latency for sentences: 0.850 ms, 4.20 ms, 42.0 ms, 489 ms, 1.31 s.
// Sub-millisecond values stay in ms (to 1 µs), so one sentence never mixes
// "1.54 ms" with "629 µs".
func fmtDur(d time.Duration) string {
	switch {
	case d < time.Microsecond:
		return "<0.001 ms"
	case d < time.Millisecond:
		return fmt.Sprintf("%.3f ms", float64(d.Microseconds())/1e3)
	case d < 10*time.Millisecond:
		return fmt.Sprintf("%.2f ms", float64(d)/1e6)
	case d < 100*time.Millisecond:
		return fmt.Sprintf("%.1f ms", float64(d)/1e6)
	case d < time.Second:
		// three digits, as the report prints latencies: 489 ms, not 488.7
		return fmt.Sprintf("%.0f ms", float64(d)/1e6)
	}
	return fmt.Sprintf("%.2f s", d.Seconds())
}

// Version is the brench version recorded in reports. The binary may set it
// from its ldflags; by default it comes from the module build info.
var Version = buildVersion()

// UserAgent is the User-Agent sent when a run sets none, so the owner of a
// target can tell benchmark traffic apart in their logs.
func UserAgent() string { return "brench/" + Version }

func buildVersion() string {
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return "dev"
}

// environment describes the load generator. No hostnames, users or addresses.
func environment() *models.Environment {
	return &models.Environment{
		BrenchVersion: Version,
		GoVersion:     runtime.Version(),
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
		CPUs:          runtime.NumCPU(),
		GOMAXPROCS:    runtime.GOMAXPROCS(0),
	}
}

// ServiceStalled reports a stall tail in service time: p99 more than
// stallRatio (5) times p50 and over a millisecond above it. The engine's
// omission verdict, the CLI verdict line and MCP explain_result all use this
// one test, so the headline and the omission section agree.
func ServiceStalled(st *models.LatencyStats) bool {
	return st != nil && st.P50 > 0 && st.P99 > stallRatio*st.P50 && st.P99-st.P50 > 1
}

func serviceStalledDur(p99, p50 time.Duration) bool {
	return p50 > 0 && p99 > stallRatio*p50 && p99-p50 > time.Millisecond
}
