// Package baseline compares one finished run with a saved result of the same
// benchmark: brench run --baseline prev.json.
//
// The change of each metric comes from the whole-run numbers (HDR
// percentiles, throughput, error rate), so "p99 +12%" is the p99 the report
// shows against the baseline's p99. Whether the change is more than noise is
// tested, when both sides have enough per-second windows, with a
// Mann-Whitney U test over the windows (and a bootstrap CI of the median
// per-second ratio), Holm-adjusted across the tested metrics. The two sides
// were measured at different times, and neighbouring seconds are correlated,
// so this is at most medium confidence; brench gate --baseline-target
// (interleaved) is the strong form. Without windows only the deltas are
// shown, labelled low confidence.
package baseline

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/samanx10/brench/internal/gate"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/stats"
)

// Metric names, in report order.
const (
	P50       = "p50"
	P95       = "p95"
	P99       = "p99"
	RPS       = "rps"
	ErrorRate = "errorRate"
)

// Metrics are the metrics a baseline comparison reports.
var Metrics = []string{P50, P95, P99, RPS, ErrorRate}

// DefaultAlpha is the significance level of the comparison.
const DefaultAlpha = 0.05

// MinWindows is the fewest per-second windows a side needs for a test:
// with 5 a side the smallest exact Mann-Whitney p is 2/252, which still
// beats alpha 0.05 after the Holm correction over the 5 metrics (4 a side
// could never be significant).
const MinWindows = 5

// Method and confidence values.
const (
	MethodWindows     = "windows"
	MethodPercentiles = "percentiles"
	ConfidenceMedium  = "medium"
	ConfidenceLow     = "low"
)

// Status values of a metric.
const (
	StatusRegression = "regression"
	StatusWorse      = "worse"
	StatusBetter     = "better"
	StatusUnchanged  = "unchanged"
	StatusUntested   = "untested"
)

// FailOn maps a metric to the worsening it tolerates: a fraction (0.1 = 10%)
// for latency and throughput, percentage points for errorRate.
type FailOn map[string]float64

// canonical resolves a metric name or alias.
func canonical(s string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "p50", "median":
		return P50, true
	case "p95":
		return P95, true
	case "p99":
		return P99, true
	case "rps", "throughput", "req/s":
		return RPS, true
	case "errorrate", "error-rate", "error_rate", "errors":
		return ErrorRate, true
	}
	return "", false
}

// ParseFailOn reads a --fail-on-regression value: a bare limit ("10%" or
// "0.1") applies to p50, p95, p99 and rps; a list names metrics
// ("p99:10%,rps:-5%,error-rate:1"). The sign is optional: a limit is always
// the tolerated worsening (higher latency, lower throughput, more errors).
// error-rate takes percentage points ("1", "1pp" or "1%"). It returns the
// limits and their normalised text.
func ParseFailOn(s string) (FailOn, string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, "", errors.New("empty: give a limit such as 10% or a list such as p99:10%,rps:-5%")
	}
	out := FailOn{}
	if !strings.Contains(s, ":") {
		v, err := parseFraction(s)
		if err != nil {
			return nil, "", err
		}
		for _, m := range []string{P50, P95, P99, RPS} {
			out[m] = v
		}
		return out, Format(out), nil
	}
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, val, ok := strings.Cut(part, ":")
		if !ok {
			return nil, "", fmt.Errorf("%q: want METRIC:LIMIT, for example p99:10%%", part)
		}
		m, ok := canonical(name)
		if !ok {
			return nil, "", fmt.Errorf("unknown metric %q: use p50, p95, p99, rps or error-rate", strings.TrimSpace(name))
		}
		var v float64
		var err error
		if m == ErrorRate {
			v, err = parsePoints(val)
		} else {
			v, err = parseFraction(val)
		}
		if err != nil {
			return nil, "", fmt.Errorf("%s: %v", strings.TrimSpace(name), err)
		}
		out[m] = v
	}
	if len(out) == 0 {
		return nil, "", errors.New("no metric limits given")
	}
	return out, Format(out), nil
}

// parseFraction reads "10%", "-5%" or "0.1" as a positive fraction.
func parseFraction(v string) (float64, error) {
	v = strings.TrimSpace(v)
	pct := strings.HasSuffix(v, "%")
	f, err := strconv.ParseFloat(strings.TrimSuffix(v, "%"), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("%q is not a limit such as 10%% or 0.1", v)
	}
	f = math.Abs(f)
	if pct {
		f /= 100
	}
	if f <= 0 || f > 100 {
		return 0, fmt.Errorf("%q must be above 0%% and at most 10000%%", v)
	}
	return f, nil
}

// parsePoints reads an error-rate limit in percentage points: "1", "1pp", "1%".
func parsePoints(v string) (float64, error) {
	v = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(v), "pp"), "%"))
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("%q is not a number of percentage points such as 1", v)
	}
	f = math.Abs(f)
	if f <= 0 || f > 100 {
		return 0, fmt.Errorf("%q must be between 0 and 100 percentage points", v)
	}
	return f, nil
}

// Format writes limits as METRIC:LIMIT in report order ("p99:10%,errorRate:1pp").
func Format(f FailOn) string {
	var parts []string
	for _, m := range Metrics {
		v, ok := f[m]
		if !ok {
			continue
		}
		if m == ErrorRate {
			parts = append(parts, fmt.Sprintf("%s:%spp", m, trim(v)))
		} else {
			sign := ""
			if m == RPS {
				sign = "-" // a drop in throughput
			}
			parts = append(parts, fmt.Sprintf("%s:%s%s%%", m, sign, trim(v*100)))
		}
	}
	return strings.Join(parts, ",")
}

func trim(v float64) string { return strconv.FormatFloat(math.Round(v*1000)/1000, 'f', -1, 64) }

// Options tune Compare.
type Options struct {
	Source string  // the baseline file's name, for the report
	Ref    string  // the baseline's ref label
	Alpha  float64 // default DefaultAlpha
	FailOn FailOn  // nil: report only, never regress
}

// Compare compares cur with the baseline runs base (at least one).
func Compare(base []models.FinalResult, cur models.FinalResult, o Options) models.BaselineComparison {
	if o.Alpha <= 0 || o.Alpha >= 1 {
		o.Alpha = DefaultAlpha
	}
	out := models.BaselineComparison{Source: o.Source, Ref: o.Ref, Runs: len(base), Alpha: o.Alpha, FailOn: Format(o.FailOn)}
	if len(base) == 0 {
		out.Method, out.Confidence = MethodPercentiles, ConfidenceLow
		out.Notes = append(out.Notes, "The baseline has no runs: nothing to compare.")
		return out
	}

	ms := make([]models.BaselineMetric, len(Metrics))
	var tested []int
	var ps []float64
	for i, name := range Metrics {
		m := models.BaselineMetric{Name: name, Unit: unit(name), LowerIsBetter: name != RPS}
		var bv []float64
		for _, r := range base {
			bv = append(bv, whole(name, r))
		}
		m.Baseline = sanitize(stats.Median(bv))
		m.Current = sanitize(whole(name, cur))
		m.Change = change(name, m.Baseline, m.Current)

		bw, cw := windows(name, base...), windows(name, cur)
		if len(bw) >= MinWindows && len(cw) >= MinWindows {
			mw := stats.MannWhitney(bw, cw)
			p := sanitize(mw.P)
			m.P = &p
			if name != ErrorRate {
				ci := stats.BootstrapMedianRatio(bw, cw, 0.95, 2000, 1)
				m.CILow, m.CIHigh = sanitize(ci.Low), sanitize(ci.High)
			}
			tested = append(tested, i)
			ps = append(ps, p)
		}
		if t, ok := o.FailOn[name]; ok {
			t := t
			m.Threshold = &t
		}
		ms[i] = m
	}
	adj := gate.Holm(ps)
	for k, i := range tested {
		a := sanitize(adj[k])
		ms[i].PAdjusted = &a
		ms[i].Significant = a < o.Alpha
	}
	for i := range ms {
		ms[i].Status = status(ms[i])
		if ms[i].Status == StatusRegression {
			out.Regressed = true
		}
	}
	out.Metrics = ms

	if len(tested) == len(Metrics) {
		out.Method, out.Confidence = MethodWindows, ConfidenceMedium
		out.Notes = append(out.Notes, "Significance is tested over the per-second windows of runs measured at different times: drift of the machine between the runs, and the correlation of neighbouring seconds, are not excluded. Read it as medium confidence; brench gate --baseline-target measures both builds in alternating rounds for a decision that holds up on shared CI runners.")
	} else {
		out.Method, out.Confidence = MethodPercentiles, ConfidenceLow
		out.Notes = append(out.Notes, fmt.Sprintf("Low confidence: the baseline or this run has fewer than %d per-second windows with requests, so the changes are shown without a significance test, and a limit in --fail-on-regression fails on the change alone. Runs of 10s or more give enough windows to test.", MinWindows))
	}
	if w := configDiff(base[0], cur); w != "" {
		out.Notes = append(out.Notes, w)
	}
	if len(base) > 1 {
		out.Notes = append(out.Notes, fmt.Sprintf("The baseline holds %d runs: its values are their medians and their per-second windows are pooled.", len(base)))
	}
	return out
}

// status classifies a metric (see models.BaselineMetric.Status).
func status(m models.BaselineMetric) string {
	worse := worsening(m)
	if m.Threshold != nil && worse > *m.Threshold+1e-9 && (m.Significant || m.P == nil) {
		return StatusRegression
	}
	switch {
	case m.P == nil:
		return StatusUntested
	case m.Significant && worse > 0:
		return StatusWorse
	case m.Significant && worse < 0:
		return StatusBetter
	}
	return StatusUnchanged
}

// worsening is the change in the bad direction (positive = worse).
func worsening(m models.BaselineMetric) float64 {
	if m.LowerIsBetter {
		return m.Change
	}
	return -m.Change
}

func unit(name string) string {
	switch name {
	case RPS:
		return "req/s"
	case ErrorRate:
		return "%"
	}
	return "ms"
}

// whole is the whole-run value of a metric.
func whole(name string, r models.FinalResult) float64 {
	switch name {
	case P50:
		return r.Latency.P50
	case P95:
		return r.Latency.P95
	case P99:
		return r.Latency.P99
	case RPS:
		return r.Throughput
	case ErrorRate:
		if r.Metrics.TotalRequests == 0 {
			return 0
		}
		return 100 * float64(r.Metrics.FailedRequests) / float64(r.Metrics.TotalRequests)
	}
	return 0
}

// windows are the per-second values of a metric, pooled over runs; seconds
// without requests are skipped.
func windows(name string, runs ...models.FinalResult) []float64 {
	var out []float64
	for _, r := range runs {
		for _, iv := range r.Intervals {
			if iv.Requests <= 0 {
				continue
			}
			var v float64
			switch name {
			case P50:
				v = iv.P50Ms
			case P95:
				v = iv.P95Ms
			case P99:
				v = iv.P99Ms
			case RPS:
				v = iv.RPS
			case ErrorRate:
				v = 100 * float64(iv.Failed) / float64(iv.Requests)
			}
			if math.IsNaN(v) || math.IsInf(v, 0) {
				continue
			}
			out = append(out, v)
		}
	}
	return out
}

// change is current/baseline - 1, or the difference in points for errorRate.
func change(name string, base, cur float64) float64 {
	if name == ErrorRate {
		return sanitize(cur - base)
	}
	if base == 0 {
		return 0
	}
	return sanitize(cur/base - 1)
}

func sanitize(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

// configDiff names a load difference between the baseline and this run.
func configDiff(base, cur models.FinalResult) string {
	key := func(r models.FinalResult) string {
		c := r.Test.Config
		return fmt.Sprintf("%s %s, %s, %ds", c.Method, c.URL, loadText(c), c.DurationSeconds)
	}
	if b, c := key(base), key(cur); b != c {
		return fmt.Sprintf("The baseline used different load (%s) from this run (%s): the comparison may not be like for like.", b, c)
	}
	return ""
}

// loadText names a config's load model in words (gate.LoadText).
func loadText(c models.TestConfig) string { return gate.LoadText(c) }

// Line is one metric in words: "p99 +12% vs baseline (significant): 312 ms, was 279 ms".
func Line(m models.BaselineMetric) string {
	s := fmt.Sprintf("%s %s vs baseline (%s): %s, was %s", display(m.Name), deltaText(m), testText(m), value(m, m.Current), value(m, m.Baseline))
	if m.Status == StatusRegression {
		s += fmt.Sprintf(", REGRESSION (limit %s)", limitText(m))
	}
	return s
}

func deltaText(m models.BaselineMetric) string {
	if m.Name == ErrorRate {
		return fmt.Sprintf("%+.2f pp", m.Change)
	}
	if math.Abs(m.Change) < 0.01 && m.Change != 0 {
		return fmt.Sprintf("%+.1f%%", m.Change*100)
	}
	return fmt.Sprintf("%+.0f%%", m.Change*100)
}

func testText(m models.BaselineMetric) string {
	switch {
	case m.P == nil:
		return "not tested, low confidence"
	case m.Significant:
		return "significant"
	}
	return "not significant, p = " + stats.FormatP(*m.PAdjusted)
}

// Row is one metric of a comparison as display texts, for report tables.
type Row struct {
	Metric, Baseline, Current, Change, Test, Limit, Status string
}

// Rows are the comparison's metrics as display texts, in order.
func Rows(b models.BaselineComparison) []Row {
	out := make([]Row, 0, len(b.Metrics))
	for _, m := range b.Metrics {
		out = append(out, Row{
			Metric: display(m.Name), Baseline: value(m, m.Baseline), Current: value(m, m.Current),
			Change: deltaText(m), Test: testText(m), Limit: limitText(m), Status: m.Status,
		})
	}
	return out
}

// Headline is the most important metric line: a regression, else the
// largest significant worsening, else p99.
func Headline(b models.BaselineComparison) string {
	ms := append([]models.BaselineMetric(nil), b.Metrics...)
	rank := func(m models.BaselineMetric) int {
		switch m.Status {
		case StatusRegression:
			return 0
		case StatusWorse:
			return 1
		}
		if m.Name == P99 {
			return 2
		}
		return 3
	}
	sort.SliceStable(ms, func(i, j int) bool { return rank(ms[i]) < rank(ms[j]) })
	if len(ms) == 0 {
		return ""
	}
	return Line(ms[0])
}

// Regressions lists the lines of the regressed metrics.
func Regressions(b models.BaselineComparison) []string {
	var out []string
	for _, m := range b.Metrics {
		if m.Status == StatusRegression {
			out = append(out, Line(m))
		}
	}
	return out
}

func display(name string) string {
	if name == ErrorRate {
		return "error rate"
	}
	return name
}

func value(m models.BaselineMetric, v float64) string {
	switch m.Name {
	case RPS:
		return fmt.Sprintf("%.1f req/s", v)
	case ErrorRate:
		return fmt.Sprintf("%.2f%%", v)
	}
	switch {
	case v >= 100:
		return fmt.Sprintf("%.0f ms", v)
	case v >= 10:
		return fmt.Sprintf("%.1f ms", v)
	}
	return fmt.Sprintf("%.2f ms", v)
}

func limitText(m models.BaselineMetric) string {
	if m.Threshold == nil {
		return ""
	}
	switch m.Name {
	case ErrorRate:
		return fmt.Sprintf("+%s pp", trim(*m.Threshold))
	case RPS:
		return fmt.Sprintf("-%s%%", trim(*m.Threshold*100))
	}
	return fmt.Sprintf("+%s%%", trim(*m.Threshold*100))
}
