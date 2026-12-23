package loadtest

import (
	"fmt"
	"runtime"
	"runtime/debug"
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
	r.Verdict = omissionVerdict(r, corrected, service, total, t.backlogged)
	return r
}

// backlogged is how many requests had to wait for a free sender.
func omissionVerdict(r *models.OmissionReport, corrected, service time.Duration, total, backlogged int64) string {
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
		v = fmt.Sprintf("p99 from the intended send time is %s against %s of service time, but no request had to wait for a "+
			"free sender: the gap is the load generator starting requests late (timer and scheduler jitter), not queueing at the target.",
			fmtDur(corrected), fmtDur(service))
	case significant:
		ratio := float64(corrected) / float64(max(service, time.Microsecond))
		v = fmt.Sprintf("Users waited %s at p99, %s the service-time p99 of %s: requests queued while the target was slow. "+
			"A closed-loop tool would have reported about %s.", fmtDur(corrected), fmtRatio(ratio), fmtDur(service), fmtDur(service))
	default:
		v = fmt.Sprintf("No hidden queueing: p99 measured from the intended send time (%s) is within 10%% of service time (%s).",
			fmtDur(corrected), fmtDur(service))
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

// fmtDur formats a latency for sentences: 850 µs, 4.2 ms, 1.31 s.
func fmtDur(d time.Duration) string {
	switch {
	case d < time.Millisecond:
		return fmt.Sprintf("%d µs", d.Microseconds())
	case d < 10*time.Millisecond:
		return fmt.Sprintf("%.2f ms", float64(d)/1e6)
	case d < time.Second:
		return fmt.Sprintf("%.1f ms", float64(d)/1e6)
	}
	return fmt.Sprintf("%.2f s", d.Seconds())
}

// Version is the brench version recorded in reports. The binary may set it
// from its ldflags; by default it comes from the module build info.
var Version = buildVersion()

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
