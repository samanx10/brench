package gate

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// Every metric the gate measures, in report order.
var MetricNames = []string{"p50", "p95", "p99", "throughput", "errorRate"}

// DefaultGatedMetrics are the metrics that can fail a gate unless
// --metrics says otherwise. Tail percentiles are measured and reported but
// not gated by default: per run they rest on the slowest 1-5% of requests,
// so they scatter far more than p50 and would make an unchanged build fail
// more often than alpha.
var DefaultGatedMetrics = []string{"p50", "throughput", "errorRate"}

// StatusNotGated marks a metric that was measured and reported but cannot
// fail the gate (not in Options.GatedMetrics).
const StatusNotGated = "not-gated"

// ParseMetrics parses a --metrics value: a comma-separated list of metric
// names (case-insensitive; "error-rate"/"errors" work for errorRate), or
// "all", or "default".
func ParseMetrics(s string) ([]string, error) {
	s = strings.TrimSpace(s)
	switch strings.ToLower(s) {
	case "all":
		return append([]string(nil), MetricNames...), nil
	case "default", "":
		return append([]string(nil), DefaultGatedMetrics...), nil
	}
	seen := map[string]bool{}
	var out []string
	for _, part := range strings.Split(s, ",") {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		name, ok := canonicalMetric(p)
		if !ok {
			return nil, fmt.Errorf("unknown metric %q: choose from %s (or all)", p, strings.Join(MetricNames, ", "))
		}
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no metrics given: choose from %s (or all)", strings.Join(MetricNames, ", "))
	}
	// Keep report order so the JSON is stable whatever order was typed.
	sort.SliceStable(out, func(i, j int) bool { return metricIndex(out[i]) < metricIndex(out[j]) })
	return out, nil
}

func canonicalMetric(s string) (string, bool) {
	l := strings.ToLower(strings.ReplaceAll(s, "_", "-"))
	switch l {
	case "error-rate", "errors", "errorrate", "error":
		return "errorRate", true
	case "rps", "throughput":
		return "throughput", true
	}
	for _, n := range MetricNames {
		if strings.EqualFold(n, l) {
			return n, true
		}
	}
	return "", false
}

func metricIndex(name string) int {
	for i, n := range MetricNames {
		if n == name {
			return i
		}
	}
	return len(MetricNames)
}

func (o Options) gated(name string) bool {
	for _, n := range o.GatedMetrics {
		if n == name {
			return true
		}
	}
	return false
}

// FamilySize is the number of gated metrics, the k of the Holm correction.
func (o Options) FamilySize() int {
	if len(o.GatedMetrics) == 0 {
		return len(DefaultGatedMetrics)
	}
	return len(o.GatedMetrics)
}

// smallestAlpha is the threshold the most significant gated metric must beat
// under Holm: alpha / k.
func (o Options) smallestAlpha() float64 {
	a := o.Alpha
	if a <= 0 {
		a = 0.05
	}
	return a / float64(o.FamilySize())
}

// MinPairsFor is the smallest number of paired rounds with which any gated
// metric can reach significance after the Holm correction.
func MinPairsFor(o Options) int { return MinPairsForSignificance(o.smallestAlpha()) }

// MinRunsFor is MinPairsFor for sequential mode (runs per side).
func MinRunsFor(o Options) int { return MinRunsForSignificance(o.smallestAlpha()) }

// DefaultRounds is the default number of paired rounds: one more than the
// minimum, so a regression is still detected when one round goes the other
// way (7 with one gated metric at alpha 0.05, 8 with the default three).
func DefaultRounds(o Options) int { return MinPairsFor(o) + 1 }

// holm returns Holm–Bonferroni adjusted p-values: sorted ascending, the i-th
// smallest (0-based) is multiplied by k-i, then made monotone. Rejecting
// every hypothesis whose adjusted p is below alpha keeps the chance of any
// false rejection at or below alpha, whatever the dependence between the
// tests (and the gated metrics are strongly dependent).
func holm(ps []float64) []float64 {
	return Holm(ps)
}

// Holm is the Holm–Bonferroni adjustment of holm, for other packages
// (brench run --baseline uses it across its tested metrics).
func Holm(ps []float64) []float64 {
	k := len(ps)
	idx := make([]int, k)
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return ps[idx[a]] < ps[idx[b]] })
	adj := make([]float64, k)
	running := 0.0
	for rank, i := range idx {
		v := math.Min(1, float64(k-rank)*ps[i])
		running = math.Max(running, v)
		adj[i] = running
	}
	return adj
}

// decide adjusts the p-values of the gated metrics with Holm, sets
// Significant, AdjustedP and Status of every metric, and returns the
// regressed and improved descriptions plus warnings for ungated metrics that
// would have failed on their own.
func decide(ms []Metric, o Options) (regressed, improved, warnings []string) {
	var gi []int
	var ps []float64
	for i := range ms {
		ms[i].Gated = o.gated(ms[i].Name)
		if ms[i].Gated {
			gi = append(gi, i)
			ps = append(ps, ms[i].P)
		}
	}
	adj := holm(ps)
	for j, i := range gi {
		ms[i].AdjustedP = adj[j]
	}
	for i := range ms {
		m := &ms[i]
		if m.Status == StatusTooFewRuns {
			continue
		}
		if !m.Gated {
			m.AdjustedP = m.P
			m.Significant = m.P < o.Alpha
			if classify(m, m.Significant, o) == StatusRegression {
				warnings = append(warnings, fmt.Sprintf("%s would fail on its own but is not gated: %s. Tail percentiles scatter more than p50, so they are reported only; gate on it with --metrics %s",
					m.Name, describe(*m), strings.Join(append(append([]string(nil), o.GatedMetrics...), m.Name), ",")))
			}
			m.Status = StatusNotGated
			continue
		}
		m.Significant = m.AdjustedP < o.Alpha
		m.Status = classify(m, m.Significant, o)
		switch m.Status {
		case StatusRegression:
			regressed = append(regressed, describe(*m))
		case StatusImprovement:
			improved = append(improved, describe(*m))
		}
	}
	return regressed, improved, warnings
}

// classify turns a significance decision and the size of the change into a
// status. errorRate is judged by percentage points, the rest by the ratio.
func classify(m *Metric, significant bool, o Options) string {
	if m.Name == "errorRate" {
		switch {
		case significant && m.Delta > o.MaxErrorIncrease+thresholdEps:
			return StatusRegression
		case significant && m.Delta < -o.MaxErrorIncrease-thresholdEps:
			return StatusImprovement
		}
		return StatusUnchanged
	}
	if !m.hasRatio || !significant || math.Abs(m.Ratio-1) <= o.MaxRegression+thresholdEps {
		return StatusUnchanged
	}
	worse := m.Ratio > 1
	if !m.LowerIsBetter {
		worse = m.Ratio < 1
	}
	if worse {
		return StatusRegression
	}
	return StatusImprovement
}
