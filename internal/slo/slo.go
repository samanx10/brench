// Package slo parses and evaluates service-level checks such as
// "p99<200ms,error-rate<1%,rps>1000" against a finished run.
//
// Latency checks use the run's headline latency: from the intended send time
// for constant-rate runs (coordinated-omission corrected), service time for
// closed runs. Rates are percentages of all measured requests and rps is the
// measured-window throughput, the same numbers the report prints. A check on a
// run that measured no requests fails: nothing was shown to be within the
// objective.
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
func Parse(spec string) ([]Check, error) {
	var out []Check
	for _, part := range strings.FieldsFunc(spec, func(r rune) bool { return r == ',' || r == ';' }) {
		part = strings.Join(strings.Fields(part), "")
		if part == "" {
			continue
		}
		c, err := parseOne(part)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

func parseOne(s string) (Check, error) {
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

// String writes c back in canonical form, for example p99<200ms.
func (c Check) String() string {
	m := metrics[c.Metric]
	return c.Metric + c.Op + strconv.FormatFloat(c.Threshold, 'f', -1, 64) + m.unit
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
		actual, measured := value(c.Metric, fr)
		// A run with no requests fails every check but a requests count:
		// "failed<1" or "dropped<10" must not pass a run that sent nothing.
		if c.Metric != "requests" && total == 0 {
			measured = false
		}
		pass := measured && compare(actual, c.Op, c.Threshold)
		if !measured {
			actual = 0
		}
		res.Checks = append(res.Checks, models.SLOCheck{
			Metric: c.Metric, Op: c.Op, Threshold: c.Threshold, Unit: m.unit,
			Actual: actual, Measured: measured, Pass: pass,
		})
		if !pass {
			res.Pass = false
		}
	}
	return res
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
	if !c.Measured && c.Metric == "checks" {
		return fmt.Sprintf("%s %s %s%s: not measured (the run has no check: add check: to the config or --check)", c.Metric, c.Op, strconv.FormatFloat(c.Threshold, 'f', -1, 64), c.Unit)
	}
	if !c.Measured {
		return fmt.Sprintf("%s %s %s%s: not measured (no requests)", c.Metric, c.Op, strconv.FormatFloat(c.Threshold, 'f', -1, 64), c.Unit)
	}
	return fmt.Sprintf("%s %s%s (want %s %s%s)", c.Metric, format(c.Actual), c.Unit, c.Op, strconv.FormatFloat(c.Threshold, 'f', -1, 64), c.Unit)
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
