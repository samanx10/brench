package loadtest

import (
	"fmt"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/clock"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/slo"
)

// measured returns how much of the measured window the run covered: all of
// it once completed, up to the stop when cancelled, up to now while running.
func (e *Engine) measured() time.Duration {
	e.mu.Lock()
	end := e.windowEnd
	e.mu.Unlock()
	if end.IsZero() {
		end = earliest(clock.Now(), e.measureEnd)
	}
	return min(max(end.Sub(e.measureStart), 0), e.measureEnd.Sub(e.measureStart))
}

// windowCount is the number of 1 s windows the measured part of the run touched.
func (e *Engine) windowCount() int {
	m := e.measured()
	n := int(m / time.Second)
	if m%time.Second != 0 {
		n++
	}
	return n
}

// warmedUp returns how much warmup actually ran.
func (e *Engine) warmedUp() time.Duration {
	e.mu.Lock()
	end := e.windowEnd
	e.mu.Unlock()
	if end.IsZero() {
		end = clock.Now()
	}
	return min(max(end.Sub(e.runStart), 0), e.measureStart.Sub(e.runStart))
}

// histogramBars is how many log-spaced bars the report histogram has.
const histogramBars = 80

// buildResult assembles the report from the recorder.
func (e *Engine) buildResult() models.FinalResult {
	e.mu.Lock()
	test := models.Test{
		ID:        e.id,
		Config:    e.config,
		Status:    e.status,
		CreatedAt: e.createdAt,
		StartedAt: e.startedAt,
		EndedAt:   e.endedAt,
		Error:     e.errMsg,
	}
	finished := !e.windowEnd.IsZero()
	clientCPU := e.clientCPU
	aborted := e.aborted
	e.mu.Unlock()

	fr := models.FinalResult{
		SchemaVersion: models.SchemaVersion,
		Environment:   environment(),
		Test:          test,
		StatusCodes:   map[int]int64{},
		Errors:        map[string]int64{},
		Aborted:       aborted,
	}
	fr.Metrics = models.MetricsSnapshot{
		TestID: e.id, Status: test.Status, StatusCodes: fr.StatusCodes, Errors: fr.Errors, Timestamp: time.Now(),
	}
	if e.seeded {
		env := *fr.Environment
		seed := e.seed
		env.Seed = &seed
		fr.Environment = &env
	}
	if e.insecureTLS(test.Config) {
		// Certificate checks were off (-k, tls.insecure) on a TLS run: true
		// for run, vs, gate, serve and agents alike, wherever it was set.
		env := *fr.Environment
		env.InsecureTLS = true
		fr.Environment = &env
	}
	if e.rec == nil { // failed before starting
		return fr
	}
	if clientCPU > 0 {
		env := *fr.Environment
		env.ClientCPUPct = clientCPU
		fr.Environment = &env
	}

	measured := e.measured()
	t := e.rec.totals()
	e.fillSnapshot(&fr.Metrics, &t.counts, measured)
	fr.Metrics.Phase = "measure"

	fr.DurationSec = roundTo(measured.Seconds(), 3)
	fr.WarmupSec = roundTo(e.warmedUp().Seconds(), 3)
	if total := t.total(); total > 0 {
		fr.SuccessRate = roundTo(float64(t.ok)/float64(total)*100, 3)
		if measured > 0 {
			fr.Throughput = roundTo(float64(total)/measured.Seconds(), 2)
		}
	}
	fr.Latency = t.latency.Stats()
	fr.Histogram = t.latency.Buckets(histogramBars)
	fr.Samples = t.samples
	if test.Config.Executor == models.ExecutorConstantRate {
		svc := t.service.Stats()
		fr.ServiceTime = &svc
		fr.TargetRPS = e.targetRPS(test.Config)
		if finished {
			fr.Metrics.DroppedIterations, _ = e.droppedBySlot(e.windowCount())
		}
	}
	fr.Omission = buildOmission(test.Config.Executor, t, fr.Metrics.DroppedIterations)
	slotWording(fr.Omission, test.Config)
	fr.StatusCodes = t.status
	fr.Errors = t.errors
	fr.Phases = t.phases.stats()
	if p := protocolName(test.Config); p != "" {
		fr.Phases = nil // httptrace phases are HTTP only
		if e.proto != nil {
			p = e.proto.describe()
		}
		env := *fr.Environment
		env.Protocol = p
		fr.Environment = &env
	}
	if st := e.streamTotals(); st != nil {
		fr.Stream = st.stats(measured.Seconds())
	}
	fr.Steps = t.stepStats(e.rec.stepNames)
	fr.Exemplars = t.exemplars.exemplars(e.rec.stepNames)
	fr.ServerTiming = t.serverTiming.report()
	fr.Resent = t.resent
	fr.Checks = t.checkStats(e.plan.checks)
	fr.Data = e.dataReports(measured)
	fr.Intervals = e.intervalsCopy(finished)
	fr.Controls, fr.Segments = e.controlReport(test.Config, fr.Intervals)
	if n := len(fr.Intervals); n > 0 {
		last := fr.Intervals[n-1]
		fr.Metrics.Interval = &last
	}
	if t.lateWindow > 0 {
		e.log().Warn("requests recorded after their window was published", "id", e.id, "count", t.lateWindow)
	}
	fr.Assertions = EvaluateAssertions(test.Config.Assertions, fr.Metrics, fr.Latency, fr.SuccessRate)
	if finished {
		fr.SLO = EvaluateSLO(test.Config.SLO, fr)
	}
	return fr
}

// EvaluateSLO checks a finished result against spec (TestConfig.SLO). It
// returns nil when spec is empty or does not parse (ValidateConfig refuses
// those before a run). Every run path (CLI, serve, MCP, agents) reads the
// same outcome from here.
func EvaluateSLO(spec string, fr models.FinalResult) *models.SLOResult {
	if strings.TrimSpace(spec) == "" {
		return nil
	}
	checks, err := slo.Parse(spec)
	if err != nil {
		return nil
	}
	return slo.Evaluate(checks, fr)
}

// EvaluateAssertions checks SLO gates; it returns nil when there are none.
// RPS gates use snap.RequestsPerSecond, which is the measured-window
// throughput in a final snapshot.
func EvaluateAssertions(a *models.Assertions, snap models.MetricsSnapshot, lat models.LatencyStats, successRate float64) *models.AssertionResult {
	if a == nil {
		return nil
	}
	var failures []string
	if a.MaxP95Ms > 0 && lat.P95 > a.MaxP95Ms {
		failures = append(failures, fmt.Sprintf("p95 %.1fms > max %.1fms", lat.P95, a.MaxP95Ms))
	}
	if a.MaxP99Ms > 0 && lat.P99 > a.MaxP99Ms {
		failures = append(failures, fmt.Sprintf("p99 %.1fms > max %.1fms", lat.P99, a.MaxP99Ms))
	}
	if a.MaxP999Ms > 0 && lat.P999 > a.MaxP999Ms {
		failures = append(failures, fmt.Sprintf("p99.9 %.1fms > max %.1fms", lat.P999, a.MaxP999Ms))
	}
	if a.MaxAvgMs > 0 && lat.Avg > a.MaxAvgMs {
		failures = append(failures, fmt.Sprintf("avg %.1fms > max %.1fms", lat.Avg, a.MaxAvgMs))
	}
	if a.MaxErrorRate > 0 {
		errRate := 0.0
		if snap.TotalRequests > 0 {
			errRate = float64(snap.FailedRequests) / float64(snap.TotalRequests) * 100
		}
		if errRate > a.MaxErrorRate {
			failures = append(failures, fmt.Sprintf("errorRate %.2f%% > max %.2f%%", errRate, a.MaxErrorRate))
		}
	}
	if a.MinSuccessRate > 0 && successRate < a.MinSuccessRate {
		failures = append(failures, fmt.Sprintf("successRate %.2f%% < min %.2f%%", successRate, a.MinSuccessRate))
	}
	if a.MinRPS > 0 && snap.RequestsPerSecond < a.MinRPS {
		failures = append(failures, fmt.Sprintf("throughput %.1f rps < min %.1f rps", snap.RequestsPerSecond, a.MinRPS))
	}
	if len(a.RequireStatus) > 0 {
		for code := range snap.StatusCodes {
			if code != 0 && !a.RequireStatus[code] {
				failures = append(failures, fmt.Sprintf("status %d not in required set", code))
				break
			}
		}
		if snap.StatusCodes[0] > 0 {
			failures = append(failures, "network errors present but requireStatus set")
		}
	}
	if len(failures) == 0 {
		return &models.AssertionResult{Passed: true}
	}
	return &models.AssertionResult{Passed: false, Failures: failures}
}

// dataReports describes the plan's data sources; a source that ended the
// run says when.
func (e *Engine) dataReports(measured time.Duration) []models.DataReport {
	if e.plan == nil || len(e.plan.sources) == 0 {
		return nil
	}
	e.mu.Lock()
	outAt := e.dataOutAt
	e.mu.Unlock()
	out := make([]models.DataReport, 0, len(e.plan.sources))
	for _, d := range e.plan.sources {
		r := d.report()
		if r.Exhausted && !outAt.IsZero() {
			r.Note = dataNote(r, outAt.Before(e.measureStart), measured)
		}
		out = append(out, r)
	}
	return out
}

// dataNote is the sentence a report shows for a source that ran out.
func dataNote(r models.DataReport, inWarmup bool, measured time.Duration) string {
	what := fmt.Sprintf("all %d rows of %s were used", r.Rows, r.Source)
	if r.Mode == models.DataUnique {
		what = fmt.Sprintf("all %d rows of %s were used once each (unique)", r.Rows, r.Source)
	}
	if inWarmup {
		return what + " during warmup: the run ended before the measured window; add rows or shorten --warmup"
	}
	return fmt.Sprintf("%s: the run ended %s (not a failure; add rows, use onEnd: wrap, or shorten -d)", what, measuredFor(measured))
}

// measuredFor says how long the measured window lasted before the rows ran
// out: whole milliseconds under a second ("0.0 s" read like nothing ran),
// one decimal of seconds above.
func measuredFor(d time.Duration) string {
	switch {
	case d < time.Millisecond:
		return "as the measured window started"
	case d < time.Second:
		return fmt.Sprintf("after %d ms of the measured window", d.Milliseconds())
	}
	return fmt.Sprintf("after %.1f s of the measured window", d.Seconds())
}
