// Package slo parses and evaluates service-level checks such as
// "p99<200ms,error-rate<1%,rps>1000" against a finished run.
//
// Latency checks use the run's headline latency: from the intended send time
// for constant-rate runs (coordinated-omission corrected), service time for
// closed runs. Rates are percentages of all measured requests and rps is the
// measured-window throughput, the same numbers the report prints. A check on a
// run that measured no requests fails: nothing was shown to be within the
// objective.
//
// A check may be narrowed with filters in braces after the metric:
// p99{step=login}<200ms reads one scenario step's own numbers, and
// error-rate{status=5xx}<0.1% or requests{status=429}<10 count the requests
// that got one status code or class. Latency is never filtered by status:
// brench keeps no histogram per status code, and percentiles cannot be
// rebuilt from other percentiles.
package slo

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/samanx10/brench/internal/models"
)

// Check is one parsed check.
type Check struct {
	Metric    string
	Op        string
	Threshold float64 // in the metric's unit (ms, %, rps or a count)
	Step      string  // {step=NAME}: one scenario step's numbers ("" = the whole run)
	Status    string  // {status=503} or {status=5xx}: requests with that status ("" = all)
}

type kind int

const (
	latency kind = iota
	percent
	perSecond
	count
)

type metric struct {
	kind kind
	unit string
}

// metrics are the names a check may use; aliases map to them.
var metrics = map[string]metric{
	"p50": {latency, "ms"}, "p90": {latency, "ms"}, "p95": {latency, "ms"},
	"p99": {latency, "ms"}, "p999": {latency, "ms"}, "avg": {latency, "ms"},
	"min": {latency, "ms"}, "max": {latency, "ms"},
	"error-rate": {percent, "%"}, "success-rate": {percent, "%"},
	"rps":      {perSecond, "rps"},
	"requests": {count, ""}, "failed": {count, ""}, "dropped": {count, ""},
	"checks": {percent, "%"},
}

var aliases = map[string]string{
	"median": "p50", "p99.9": "p999", "mean": "avg", "latency": "p50",
	"errors": "error-rate", "error_rate": "error-rate", "errorrate": "error-rate", "err": "error-rate",
	"success": "success-rate", "success_rate": "success-rate", "successrate": "success-rate",
	"throughput": "rps", "req/s": "rps", "qps": "rps",
	"total": "requests", "count": "requests", "failures": "failed",
	"check": "checks", "checks-pass": "checks", "check-rate": "checks",
}

// Names lists every metric a check can name, for help and suggestions.
func Names() []string {
	return []string{"p50", "p90", "p95", "p99", "p999", "avg", "min", "max", "error-rate", "success-rate", "rps", "requests", "failed", "dropped", "checks"}
}

// Parse reads a comma-separated list of checks: METRIC OP VALUE[UNIT], for
// example "p99<200ms, error-rate<=1%, rps>=1000". Latency values take ns, us,
// ms (default), s or m; rates take % (default) and rps takes an optional
// "rps" or "/s". Whitespace is ignored. An empty spec gives no checks.
//
// Filters go in braces after the metric, separated by commas:
// p99{step=login}<200ms, error-rate{status=5xx}<0.1%,
// errors{step="GET /items",status=4xx}<1%. A step name with spaces, commas or
// braces is quoted with " or '.
func Parse(spec string) ([]Check, error) {
	parts, err := splitChecks(spec)
	if err != nil {
		return nil, err
	}
	var out []Check
	for _, part := range parts {
		c, err := parseOne(part)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// splitChecks splits spec on commas and semicolons outside braces and quotes
// and drops whitespace outside quotes.
func splitChecks(spec string) ([]string, error) {
	var out []string
	var b strings.Builder
	depth := 0
	var quote rune
	flush := func() {
		if b.Len() > 0 {
			out = append(out, b.String())
		}
		b.Reset()
	}
	for _, r := range spec {
		switch {
		case quote != 0:
			b.WriteRune(r)
			if r == quote {
				quote = 0
			}
			continue
		case depth > 0 && (r == '"' || r == '\''):
			quote = r
		case r == '{':
			depth++
		case r == '}':
			depth--
			if depth < 0 {
				return nil, fmt.Errorf("SLO %q: a } without its {", strings.TrimSpace(spec))
			}
		case depth == 0 && (r == ',' || r == ';'):
			flush()
			continue
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			continue
		}
		b.WriteRune(r)
	}
	if quote != 0 {
		return nil, fmt.Errorf("SLO %q: a quote is not closed", strings.TrimSpace(spec))
	}
	if depth != 0 {
		return nil, fmt.Errorf("SLO %q: a { is not closed with }", strings.TrimSpace(spec))
	}
	flush()
	return out, nil
}

// filterable says which metrics a filter may narrow.
var (
	stepMetrics   = map[string]bool{"p50": true, "p90": true, "p95": true, "p99": true, "p999": true, "avg": true, "min": true, "max": true, "error-rate": true, "success-rate": true, "rps": true, "requests": true, "failed": true}
	statusMetrics = map[string]bool{"error-rate": true, "requests": true, "failed": true}
)

func parseOne(s string) (Check, error) {
	orig := s
	var filters string
	if open := strings.IndexByte(s, '{'); open >= 0 {
		end := strings.IndexByte(s, '}')
		// The closing brace is the last one before the operator (a quoted
		// value may hold a brace).
		if j := lastBraceBeforeOp(s); j > open {
			end = j
		}
		if end < open || strings.ContainsAny(s[:open], "<>=") {
			return Check{}, fmt.Errorf("SLO check %q: filters go right after the metric, for example p99{step=login}<200ms", s)
		}
		filters = s[open+1 : end]
		s = s[:open] + s[end+1:]
	}
	c, err := parseBare(s)
	if err != nil {
		return Check{}, err
	}
	if filters == "" {
		return c, nil
	}
	if err := c.applyFilters(filters); err != nil {
		return Check{}, fmt.Errorf("SLO check %q: %v", orig, err)
	}
	return c, nil
}

// lastBraceBeforeOp is the index of the last } outside quotes, or -1.
func lastBraceBeforeOp(s string) int {
	last := -1
	var quote byte
	for i := 0; i < len(s); i++ {
		switch ch := s[i]; {
		case quote != 0:
			if ch == quote {
				quote = 0
			}
		case ch == '"' || ch == '\'':
			quote = ch
		case ch == '}':
			last = i
		case ch == '<' || ch == '>' || ch == '=':
			if last >= 0 {
				return last
			}
		}
	}
	return last
}

func (c *Check) applyFilters(spec string) error {
	for _, f := range splitFilters(spec) {
		k, v, ok := strings.Cut(f, "=")
		k = strings.ToLower(strings.TrimSpace(k))
		v = unquote(strings.TrimSpace(v))
		if !ok || v == "" {
			return fmt.Errorf("filter %q: want KEY=VALUE, for example step=login or status=5xx", f)
		}
		switch k {
		case "step", "name":
			if c.Step != "" {
				return fmt.Errorf("step is given twice")
			}
			if !stepMetrics[c.Metric] {
				return fmt.Errorf("%s cannot be narrowed to a step (a step has latency, error-rate, success-rate, rps, requests and failed)", c.Metric)
			}
			c.Step = v
		case "status", "code":
			if c.Status != "" {
				return fmt.Errorf("status is given twice")
			}
			st, err := normStatus(v)
			if err != nil {
				return err
			}
			if !statusMetrics[c.Metric] {
				return fmt.Errorf("%s cannot be narrowed to a status: brench keeps no latency per status code; use error-rate{status=%s}, requests{status=%s} or failed{status=%s}", c.Metric, st, st, st)
			}
			c.Status = st
		default:
			return fmt.Errorf("unknown filter %q: use step=NAME or status=CODE (503, 5xx)", k)
		}
	}
	return nil
}

// splitFilters splits "step=a,status=5xx" on commas outside quotes.
func splitFilters(s string) []string {
	var out []string
	start := 0
	var quote byte
	for i := 0; i < len(s); i++ {
		switch ch := s[i]; {
		case quote != 0:
			if ch == quote {
				quote = 0
			}
		case ch == '"' || ch == '\'':
			quote = ch
		case ch == ',':
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

func unquote(v string) string {
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		return v[1 : len(v)-1]
	}
	return v
}

// normStatus accepts a code (100-599) or a class (1xx-5xx).
func normStatus(v string) (string, error) {
	v = strings.ToLower(v)
	if len(v) == 3 && v[1:] == "xx" && v[0] >= '1' && v[0] <= '5' {
		return v, nil
	}
	if n, err := strconv.Atoi(v); err == nil && n >= 100 && n <= 599 {
		return strconv.Itoa(n), nil
	}
	return "", fmt.Errorf("status %q: want a code such as 503 or a class such as 5xx", v)
}

// statusMatch reports whether code is covered by the filter st.
func statusMatch(st string, code int) bool {
	if strings.HasSuffix(st, "xx") {
		return code/100 == int(st[0]-'0')
	}
	n, _ := strconv.Atoi(st)
	return code == n
}

func parseBare(s string) (Check, error) {
	i := strings.IndexAny(s, "<>=")
	if i <= 0 {
		return Check{}, fmt.Errorf("SLO check %q: want METRIC<VALUE, for example p99<200ms or error-rate<1%%", s)
	}
	name := strings.ToLower(s[:i])
	rest := s[i:]
	var op string
	switch {
	case strings.HasPrefix(rest, "<="), strings.HasPrefix(rest, "=<"):
		op = "<="
	case strings.HasPrefix(rest, ">="), strings.HasPrefix(rest, "=>"):
		op = ">="
	case strings.HasPrefix(rest, "<"):
		op = "<"
	case strings.HasPrefix(rest, ">"):
		op = ">"
	default:
		return Check{}, fmt.Errorf("SLO check %q: the operator must be <, <=, > or >=", s)
	}
	if len(rest) > 1 && (rest[1] == '=' || rest[1] == '<' || rest[1] == '>') && len(op) == 1 {
		return Check{}, fmt.Errorf("SLO check %q: the operator must be <, <=, > or >=", s)
	}
	value := rest[len(op):]
	if a, ok := aliases[name]; ok {
		name = a
	}
	m, ok := metrics[name]
	if !ok {
		return Check{}, fmt.Errorf("SLO check %q: unknown metric %q%s (known: %s)", s, s[:i], suggest(name), strings.Join(Names(), ", "))
	}
	v, err := parseValue(m, value)
	if err != nil {
		return Check{}, fmt.Errorf("SLO check %q: %v", s, err)
	}
	return Check{Metric: name, Op: op, Threshold: v}, nil
}

func parseValue(m metric, v string) (float64, error) {
	if v == "" {
		return 0, fmt.Errorf("missing value after the operator")
	}
	num, unit := splitNumber(v)
	f, err := strconv.ParseFloat(num, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("%q is not a number", v)
	}
	if f < 0 {
		return 0, fmt.Errorf("the value must not be negative")
	}
	unit = strings.ToLower(unit)
	switch m.kind {
	case latency:
		mult := map[string]float64{"": 1, "ms": 1, "s": 1000, "m": 60000, "us": 0.001, "µs": 0.001, "ns": 1e-6}
		x, ok := mult[unit]
		if !ok {
			return 0, fmt.Errorf("unit %q: latency takes ns, us, ms (default), s or m", unit)
		}
		return f * x, nil
	case percent:
		if unit != "" && unit != "%" {
			return 0, fmt.Errorf("unit %q: rates are percentages, for example 1%% or 99.9%%", unit)
		}
		if f > 100 {
			return 0, fmt.Errorf("a rate is a percentage between 0 and 100")
		}
		return f, nil
	case perSecond:
		if unit != "" && unit != "rps" && unit != "/s" && unit != "req/s" {
			return 0, fmt.Errorf("unit %q: rps takes a plain number of requests per second", unit)
		}
		return f, nil
	default:
		if unit != "" {
			return 0, fmt.Errorf("unit %q: counts take a plain number", unit)
		}
		return f, nil
	}
}

func splitNumber(v string) (string, string) {
	i := 0
	for i < len(v) && (v[i] >= '0' && v[i] <= '9' || v[i] == '.' || (i == 0 && (v[i] == '+' || v[i] == '-')) || v[i] == 'e' && i > 0 && i+1 < len(v) && (v[i+1] >= '0' && v[i+1] <= '9' || v[i+1] == '-' || v[i+1] == '+')) {
		i++
	}
	return v[:i], v[i:]
}

func suggest(name string) string {
	best, bestD := "", 3
	for _, n := range Names() {
		if d := distance(name, n); d < bestD {
			best, bestD = n, d
		}
	}
	if best == "" {
		return ""
	}
	return fmt.Sprintf(", did you mean %q?", best)
}

func distance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			c := 1
			if a[i-1] == b[j-1] {
				c = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+c)
		}
		prev = cur
	}
	return prev[len(b)]
}

// String writes c back in canonical form, for example p99<200ms or
// p99{step=login}<200ms.
func (c Check) String() string {
	return CheckText(c.Metric, c.Step, c.Status, c.Op, c.Threshold)
}

// CheckText is a check in canonical form: p99<200ms, error-rate<1%,
// rps>1000 (the metric already says per second: not rps>1000rps).
func CheckText(metric, step, status, op string, threshold float64) string {
	unit := metrics[metric].unit
	if metrics[metric].kind == perSecond {
		unit = ""
	}
	return Label(metric, step, status) + op + strconv.FormatFloat(threshold, 'f', -1, 64) + unit
}

// ShowUnit is a result's unit as it follows a number in a sentence:
// " req/s" for rps (50 req/s, not 50rps), else as stored (182ms, 1%).
func ShowUnit(unit string) string {
	if unit == "rps" {
		return " req/s"
	}
	return unit
}

// Label is a metric with its filters: p99, p99{step=login},
// error-rate{status=5xx}.
func Label(metric, step, status string) string {
	var f []string
	if step != "" {
		f = append(f, "step="+quoteName(step))
	}
	if status != "" {
		f = append(f, "status="+status)
	}
	if len(f) == 0 {
		return metric
	}
	return metric + "{" + strings.Join(f, ",") + "}"
}

// quoteName quotes a step name that would not read back unquoted.
func quoteName(n string) string {
	if !strings.ContainsAny(n, " \t,;{}=<>\"'") {
		return n
	}
	if strings.Contains(n, `"`) {
		return "'" + n + "'"
	}
	return `"` + n + `"`
}

// Spec writes checks back as one canonical spec.
func Spec(checks []Check) string {
	parts := make([]string, len(checks))
	for i, c := range checks {
		parts[i] = c.String()
	}
	return strings.Join(parts, ",")
}

// Evaluate checks fr against checks. It returns nil when there are none.
func Evaluate(checks []Check, fr models.FinalResult) *models.SLOResult {
	if len(checks) == 0 {
		return nil
	}
	res := &models.SLOResult{Pass: true, Spec: Spec(checks)}
	total := fr.Metrics.TotalRequests
	for _, c := range checks {
		m := metrics[c.Metric]
		actual, measured, reason := c.valueOf(fr)
		// A run with no requests fails every check but a requests count:
		// "failed<1" or "dropped<10" must not pass a run that sent nothing.
		if c.Metric != "requests" && total == 0 {
			measured, reason = false, ""
		}
		pass := measured && compare(actual, c.Op, c.Threshold)
		if !measured {
			actual = 0
		}
		res.Checks = append(res.Checks, models.SLOCheck{
			Metric: c.Metric, Op: c.Op, Threshold: c.Threshold, Unit: m.unit,
			Actual: actual, Measured: measured, Pass: pass,
			Step: c.Step, Status: c.Status, Reason: reason,
		})
		if !pass {
			res.Pass = false
		}
	}
	return res
}

// valueOf is c's value in fr, whether it was measured and, when a filter is
// why it was not, the reason.
func (c Check) valueOf(fr models.FinalResult) (float64, bool, string) {
	if c.Step == "" && c.Status == "" {
		v, ok := value(c.Metric, fr)
		return v, ok, ""
	}
	sub := fr
	if c.Step != "" {
		st, names := findStep(fr.Steps, c.Step)
		if st == nil {
			if len(names) == 0 {
				return 0, false, "the run has no scenario steps; step= needs a scenario (-f with steps)"
			}
			return 0, false, fmt.Sprintf("no step named %q (steps: %s)", c.Step, strings.Join(names, ", "))
		}
		if st.Requests == 0 {
			return 0, false, fmt.Sprintf("step %q sent no request", c.Step)
		}
		sub = models.FinalResult{
			Metrics: models.MetricsSnapshot{
				TotalRequests: st.Requests, FailedRequests: st.Failed, SuccessfulRequests: st.Requests - st.Failed,
			},
			Latency:     st.Latency,
			StatusCodes: st.StatusCodes,
		}
		if fr.DurationSec > 0 {
			sub.Throughput = float64(st.Requests) / fr.DurationSec
		}
	}
	if c.Status == "" {
		v, ok := value(c.Metric, sub)
		return v, ok, ""
	}
	var n int64
	for code, k := range sub.StatusCodes {
		if statusMatch(c.Status, code) {
			n += k
		}
	}
	switch c.Metric {
	case "requests", "failed":
		return float64(n), true, ""
	default: // error-rate: the share of requests with that status
		total := sub.Metrics.TotalRequests
		if total == 0 {
			return 0, false, ""
		}
		return float64(n) / float64(total) * 100, true, ""
	}
}

// findStep returns the step called name, or nil and every step's name.
func findStep(steps []models.StepStats, name string) (*models.StepStats, []string) {
	names := make([]string, 0, len(steps))
	for i := range steps {
		if steps[i].Name == name {
			return &steps[i], nil
		}
		names = append(names, steps[i].Name)
	}
	// A step name is matched case-insensitively when that is unambiguous.
	var hit *models.StepStats
	for i := range steps {
		if strings.EqualFold(steps[i].Name, name) {
			if hit != nil {
				return nil, names
			}
			hit = &steps[i]
		}
	}
	if hit != nil {
		return hit, nil
	}
	return nil, names
}

func value(name string, fr models.FinalResult) (float64, bool) {
	l := fr.Latency
	total := fr.Metrics.TotalRequests
	switch name {
	case "p50":
		return l.P50, true
	case "p90":
		return l.P90, true
	case "p95":
		return l.P95, true
	case "p99":
		return l.P99, true
	case "p999":
		return l.P999, true
	case "avg":
		return l.Avg, true
	case "min":
		return l.Min, true
	case "max":
		return l.Max, true
	case "error-rate":
		if total == 0 {
			return 0, false
		}
		return float64(fr.Metrics.FailedRequests) / float64(total) * 100, true
	case "success-rate":
		if total == 0 {
			return 0, false
		}
		return float64(fr.Metrics.SuccessfulRequests) / float64(total) * 100, true
	case "rps":
		return fr.Throughput, true
	case "requests":
		return float64(total), true
	case "failed":
		return float64(fr.Metrics.FailedRequests), true
	case "dropped":
		return float64(fr.Metrics.DroppedIterations), true
	case "checks":
		// The share of response checks that passed, over every check of
		// every request (FinalResult.Checks); not measured without checks.
		var pass, all int64
		for _, c := range fr.Checks {
			pass += c.Passes
			all += c.Passes + c.Fails
		}
		if all == 0 {
			return 0, false
		}
		return float64(pass) / float64(all) * 100, true
	}
	return 0, false
}

func compare(a float64, op string, b float64) bool {
	switch op {
	case "<":
		return a < b
	case "<=":
		return a <= b
	case ">":
		return a > b
	case ">=":
		return a >= b
	}
	return false
}

// Describe is one line for a check outcome, for the terminal:
// "p99 182.4ms < 200ms  ok".
func Describe(c models.SLOCheck) string {
	name := Label(c.Metric, c.Step, c.Status)
	unit := ShowUnit(c.Unit)
	if !c.Measured && c.Reason != "" {
		return fmt.Sprintf("%s %s %s%s: not measured (%s)", name, c.Op, strconv.FormatFloat(c.Threshold, 'f', -1, 64), unit, c.Reason)
	}
	if !c.Measured && c.Metric == "checks" {
		return fmt.Sprintf("%s %s %s%s: not measured (the run has no check: add check: to the config or --check)", name, c.Op, strconv.FormatFloat(c.Threshold, 'f', -1, 64), unit)
	}
	if !c.Measured {
		return fmt.Sprintf("%s %s %s%s: not measured (no requests)", name, c.Op, strconv.FormatFloat(c.Threshold, 'f', -1, 64), unit)
	}
	return fmt.Sprintf("%s %s%s (want %s %s%s)", name, format(c.Actual), unit, c.Op, strconv.FormatFloat(c.Threshold, 'f', -1, 64), unit)
}

func format(v float64) string {
	switch {
	case v == math.Trunc(v) && math.Abs(v) < 1e15:
		return strconv.FormatFloat(v, 'f', 0, 64)
	case math.Abs(v) >= 100:
		return strconv.FormatFloat(v, 'f', 1, 64)
	default:
		return strconv.FormatFloat(v, 'f', 2, 64)
	}
}

// Broken returns the first check of checks that fr (a run still in progress)
// has clearly failed, so --abort-on-fail may stop the run. "Clearly" means
// the outcome can no longer change or rests on enough requests:
//
//   - counts that only grow (requests, failed, dropped) under < or <=, max
//     under < or <=, and min under > or >=: as soon as they are over;
//   - a percentile pX: at least max(100, 10/(1-X)) requests in its scope
//     (1,000 for p99, 10,000 for p99.9), so it is not just the slowest few;
//   - avg and the rates (error-rate, success-rate, checks): at least 100.
//
// rps and the other directions (requests>N, min<N, ...) are judged at the
// end only: a run in progress cannot show them failed for good.
func Broken(checks []Check, fr models.FinalResult) (models.SLOCheck, int64, bool) {
	res := Evaluate(checks, fr)
	if res == nil {
		return models.SLOCheck{}, 0, false
	}
	for i, c := range res.Checks {
		if c.Pass || !c.Measured {
			continue
		}
		n := scopeRequests(checks[i], fr)
		if n >= need(c) {
			return c, n, true
		}
	}
	return models.SLOCheck{}, 0, false
}

// MinRequests is how many requests in its scope a failed check needs before
// Broken calls it (math.MaxInt64: judged at the end only).
func MinRequests(c models.SLOCheck) int64 { return need(c) }

const never = math.MaxInt64

func need(c models.SLOCheck) int64 {
	below := c.Op == "<" || c.Op == "<="
	switch c.Metric {
	case "requests", "failed", "dropped", "max":
		if below {
			return 1
		}
		return never
	case "min":
		if !below {
			return 1
		}
		return never
	case "p50", "p90", "p95", "p99", "p999":
		q := map[string]float64{"p50": 0.5, "p90": 0.9, "p95": 0.95, "p99": 0.99, "p999": 0.999}[c.Metric]
		return max(100, int64(math.Ceil(10/(1-q)-1e-9)))
	case "avg", "error-rate", "success-rate", "checks":
		return 100
	}
	return never
}

func scopeRequests(c Check, fr models.FinalResult) int64 {
	if c.Step != "" {
		if st, _ := findStep(fr.Steps, c.Step); st != nil {
			return st.Requests
		}
		return 0
	}
	return fr.Metrics.TotalRequests
}
