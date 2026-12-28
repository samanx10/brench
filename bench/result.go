package bench

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/slo"
)

// Run statuses (Result.Status).
const (
	StatusCompleted = models.StatusCompleted // the measured window ran to its end (or the request count was reached)
	StatusCancelled = models.StatusCancelled // the context ended the run early
	StatusFailed    = models.StatusFailed    // the run aborted on an error
)

// Result is what a run measured. Every number covers the measured window
// only (warmup excluded). Latencies come from an HDR histogram over every
// request, accurate to three significant digits.
type Result struct {
	// Status is StatusCompleted, StatusCancelled or StatusFailed.
	Status string
	// Executor is "constant-rate" (open loop, Options.Rate) or "closed".
	Executor string
	// Duration is the measured window.
	Duration time.Duration

	// Requests counts every measured request; Succeeded and Failed split
	// it. A request fails on a network error, a timeout or a 4xx or 5xx
	// status (failed response checks are counted in Checks).
	Requests  int64
	Succeeded int64
	Failed    int64
	// ErrorRate is Failed over Requests in percent (0-100): 0.5 means 0.5%.
	ErrorRate float64
	// Dropped counts open-loop arrivals that were never sent because the
	// in-flight cap was full. They are not in Requests.
	Dropped int64

	// RPS is the measured throughput; TargetRPS the open-loop rate asked
	// for (0 for a closed loop).
	RPS       float64
	TargetRPS float64

	// Latency is the headline distribution: from the intended send time for
	// an open loop (queueing included), service time for a closed loop.
	Latency Latency
	// ServiceTime is actual send to response, open loop only (nil for a
	// closed loop, where it is Latency).
	ServiceTime *Latency
	// CorrectedForCO is true when Latency includes the time requests waited
	// for their slot (coordinated omission corrected). Closed loops cannot
	// see that queueing, so it is false for them.
	CorrectedForCO bool

	// StatusCodes counts responses by HTTP status (0: no response).
	StatusCodes map[int]int64
	// Errors counts failures by category, such as "timeout",
	// "connection refused" or "HTTP 503".
	Errors map[string]int64
	// Checks counts each response check from Options.Checks.
	Checks []CheckResult
	// Steps has each scenario step's numbers, in step order (nil without
	// Options.Steps or a scenario in a loaded file).
	Steps []StepResult
	// SLO is the outcome of Options.SLO; nil without one.
	SLO *SLOResult
	// ClientCPU is how busy the process running the load was during the
	// measured window, 0-100 (0: not measured). Near 100 the load
	// generator, not the target, may have set the pace: this happens when
	// the target is an httptest server in the same process.
	ClientCPU float64

	report models.FinalResult
}

// Latency is one latency distribution.
type Latency struct {
	Min, Mean, P50, P90, P95, P99, P999, Max time.Duration
}

// StepResult is one scenario step's share of a run.
type StepResult struct {
	Name     string
	Requests int64
	Failed   int64
	// Skipped counts the times a weighted pick of this step came before a
	// value it uses was extracted for that virtual user, so a ready step
	// ran instead. Not requests.
	Skipped     int64
	Latency     Latency
	StatusCodes map[int]int64
	Errors      map[string]int64
}

// CheckResult counts one response check.
type CheckResult struct {
	Name   string
	Passes int64
	Fails  int64
}

// SLOResult is the outcome of an SLO spec.
type SLOResult struct {
	Pass   bool
	Spec   string // normalised, such as "p99<50ms,error-rate<1%"
	Checks []SLOCheck
}

// SLOCheck is one check of an SLO.
type SLOCheck struct {
	Metric    string  // p50, p99, error-rate, rps, ...
	Op        string  // <, <=, >, >=
	Threshold float64 // in Unit
	Unit      string  // "ms", "%", "rps" or "" for counts
	Actual    float64 // the run's value in Unit (0 when not Measured)
	Measured  bool    // false when the run had nothing to measure: the check fails
	Pass      bool
	Text      string // one line, such as "p99 61.20ms (want < 50ms)"
}

// Failed returns the checks that did not pass.
func (s *SLOResult) Failed() []SLOCheck {
	if s == nil {
		return nil
	}
	var out []SLOCheck
	for _, c := range s.Checks {
		if !c.Pass {
			out = append(out, c)
		}
	}
	return out
}

func ms(v float64) time.Duration {
	if v <= 0 || math.IsNaN(v) {
		return 0
	}
	return time.Duration(math.Round(v * float64(time.Millisecond)))
}

func newLatency(l models.LatencyStats) Latency {
	return Latency{Min: ms(l.Min), Mean: ms(l.Avg), P50: ms(l.P50), P90: ms(l.P90), P95: ms(l.P95), P99: ms(l.P99), P999: ms(l.P999), Max: ms(l.Max)}
}

func newSLOResult(s *models.SLOResult) *SLOResult {
	if s == nil {
		return nil
	}
	out := &SLOResult{Pass: s.Pass, Spec: s.Spec, Checks: make([]SLOCheck, len(s.Checks))}
	for i, c := range s.Checks {
		out.Checks[i] = SLOCheck{Metric: c.Metric, Op: c.Op, Threshold: c.Threshold, Unit: c.Unit, Actual: c.Actual, Measured: c.Measured, Pass: c.Pass, Text: slo.Describe(c)}
	}
	return out
}

func newResult(fr models.FinalResult) *Result {
	m := fr.Metrics
	r := &Result{
		Status:      fr.Test.Status,
		Executor:    fr.Test.Config.Executor,
		Duration:    time.Duration(math.Round(fr.DurationSec * float64(time.Second))),
		Requests:    m.TotalRequests,
		Succeeded:   m.SuccessfulRequests,
		Failed:      m.FailedRequests,
		Dropped:     m.DroppedIterations,
		RPS:         fr.Throughput,
		TargetRPS:   fr.TargetRPS,
		Latency:     newLatency(fr.Latency),
		StatusCodes: make(map[int]int64, len(fr.StatusCodes)),
		Errors:      make(map[string]int64, len(fr.Errors)),
		SLO:         newSLOResult(fr.SLO),
		report:      fr,
	}
	if m.TotalRequests > 0 {
		r.ErrorRate = float64(m.FailedRequests) / float64(m.TotalRequests) * 100
	}
	if fr.ServiceTime != nil {
		st := newLatency(*fr.ServiceTime)
		r.ServiceTime = &st
	}
	if fr.Omission != nil {
		r.CorrectedForCO = fr.Omission.Corrected
	}
	for k, v := range fr.StatusCodes {
		r.StatusCodes[k] = v
	}
	for k, v := range fr.Errors {
		r.Errors[k] = v
	}
	for _, c := range fr.Checks {
		r.Checks = append(r.Checks, CheckResult{Name: c.Name, Passes: c.Passes, Fails: c.Fails})
	}
	for _, st := range fr.Steps {
		sr := StepResult{Name: st.Name, Requests: st.Requests, Failed: st.Failed, Skipped: st.Skipped, Latency: newLatency(st.Latency),
			StatusCodes: make(map[int]int64, len(st.StatusCodes)), Errors: make(map[string]int64, len(st.Errors))}
		for k, v := range st.StatusCodes {
			sr.StatusCodes[k] = v
		}
		for k, v := range st.Errors {
			sr.Errors[k] = v
		}
		r.Steps = append(r.Steps, sr)
	}
	if fr.Environment != nil {
		r.ClientCPU = fr.Environment.ClientCPUPct
	}
	return r
}

// EvaluateSLO checks the run against an SLO spec such as
// "p99<50ms,errors<1%,rps>=900". It returns an error only when the spec
// does not parse.
func (r *Result) EvaluateSLO(spec string) (*SLOResult, error) {
	checks, err := slo.Parse(spec)
	if err != nil {
		return nil, fmt.Errorf("slo: %w", err)
	}
	if len(checks) == 0 {
		return nil, fmt.Errorf("slo is empty: write checks like p99<50ms,errors<1%%")
	}
	return newSLOResult(slo.Evaluate(checks, r.report)), nil
}

// JSON returns the full report, the same document as brench run -o json
// (docs/report-schema.md): per-second intervals, the histogram, phases,
// samples and the environment. Secret-looking header values, URL
// credentials and request bodies are redacted, as in the binary's output.
func (r *Result) JSON() ([]byte, error) {
	var b bytes.Buffer
	if err := r.WriteJSON(&b); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// WriteJSON writes JSON's document to w.
func (r *Result) WriteJSON(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(redact(r.report))
}

// String is a one-line summary:
// "2000 requests in 10s, 200.0 req/s, p50 4.1ms, p99 12.3ms, 0 errors (0.00%)".
func (r *Result) String() string {
	if r == nil {
		return "<nil>"
	}
	s := fmt.Sprintf("%d requests in %s, %.1f req/s, p50 %s, p99 %s, %d errors (%.2f%%)",
		r.Requests, roundDur(r.Duration), r.RPS, FormatLatency(r.Latency.P50), FormatLatency(r.Latency.P99), r.Failed, r.ErrorRate)
	if r.Dropped > 0 {
		s += fmt.Sprintf(", %d dropped", r.Dropped)
	}
	if r.Status != StatusCompleted {
		s += " [" + r.Status + "]"
	}
	return s
}

// ChecksPassRate is the share of response checks that passed, in percent,
// over every check of every request; ok is false when the run had no
// checks.
func (r *Result) ChecksPassRate() (pct float64, ok bool) {
	var pass, all int64
	for _, c := range r.Checks {
		pass += c.Passes
		all += c.Passes + c.Fails
	}
	if all == 0 {
		return 0, false
	}
	return float64(pass) / float64(all) * 100, true
}

// TopErrors lists error categories, most frequent first, as "N x category".
func (r *Result) TopErrors(n int) []string {
	type kv struct {
		k string
		v int64
	}
	var all []kv
	for k, v := range r.Errors {
		all = append(all, kv{k, v})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].v != all[j].v {
			return all[i].v > all[j].v
		}
		return all[i].k < all[j].k
	})
	var out []string
	for i, e := range all {
		if n > 0 && i >= n {
			break
		}
		out = append(out, fmt.Sprintf("%d x %s", e.v, e.k))
	}
	return out
}

func roundDur(d time.Duration) time.Duration {
	if d >= 10*time.Second {
		return d.Round(time.Second)
	}
	return d.Round(10 * time.Millisecond)
}

// FormatLatency prints a latency the way brench's report does: 850us,
// 4.12ms, 61.2ms, 1.25s.
func FormatLatency(d time.Duration) string {
	v := float64(d) / float64(time.Millisecond)
	switch {
	case d <= 0:
		return "0ms"
	case v < 1:
		return fmt.Sprintf("%dus", int64(math.Round(v*1000)))
	case v < 10:
		return trimZero(fmt.Sprintf("%.2f", v)) + "ms"
	case v < 1000:
		return trimZero(fmt.Sprintf("%.1f", v)) + "ms"
	default:
		return trimZero(fmt.Sprintf("%.2f", v/1000)) + "s"
	}
}

func trimZero(s string) string {
	if strings.Contains(s, ".") {
		s = strings.TrimRight(s, "0")
		s = strings.TrimSuffix(s, ".")
	}
	return s
}

// redact mirrors what brench run does before it writes a report: secret
// headers, URL credentials, bodies and local file paths are hidden.
func redact(fr models.FinalResult) models.FinalResult {
	c := loadtest.RedactCredentials(fr.Test.Config)
	c.Body = redactBody(c.Body)
	if c.Scenario != nil {
		sc := *c.Scenario
		sc.Steps = append([]models.Step(nil), sc.Steps...)
		for i := range sc.Steps {
			sc.Steps[i].Body = redactBody(sc.Steps[i].Body)
		}
		c.Scenario = &sc
	}
	fr.Test.Config = loadtest.RedactProtocol(c)
	return fr
}

func redactBody(b string) string {
	if b == "" || strings.HasPrefix(b, "[redacted: ") {
		return b
	}
	return fmt.Sprintf("[redacted: %d bytes]", len(b))
}
