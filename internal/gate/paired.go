package gate

import (
	"fmt"
	"math"
	"math/rand/v2"
	"sort"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/stats"
)

// Modes of a gate.
const (
	// ModeInterleaved: baseline and current were measured side by side in
	// alternating rounds (brench gate --baseline-target). Rounds are paired.
	ModeInterleaved = "interleaved"
	// ModeSequential: baseline and current were measured at different times
	// (a saved baseline file, or --current files). Runs are not paired.
	ModeSequential = "sequential"
)

// Gate outcomes (Report.Status).
const (
	GatePass  = "pass"
	GateFail  = "fail"
	GateNoisy = "noisy" // no regression found, but too noisy to judge
)

// DefaultMaxNoise is the default noise limit: coefficient of variation of the
// per-round p50 ratios (interleaved) or of each side's per-run p50s
// (sequential).
const DefaultMaxNoise = 0.20

// Thresholds the CLI uses by default. Sequential mode needs a larger one
// because drift between the two measurement times adds to the difference;
// thresholds stay a CLI concern so Evaluate keeps its documented defaults.
const (
	DefaultInterleavedMaxRegression = 0.10
	DefaultSequentialMaxRegression  = 0.25
)

// SequentialDriftWarning is added to every sequential report.
const SequentialDriftWarning = "baseline and current were measured at different times; shared CI runners drift, so part of any difference may be the machine, not the code. An interleaved gate (--baseline-target) measures both builds side by side and cancels drift"

// MinPairsForSignificance is the smallest number of paired rounds for which a
// two-sided Wilcoxon signed-rank test can reach p < alpha (6 at 0.05).
func MinPairsForSignificance(alpha float64) int {
	for n := 2; n < 50; n++ {
		if 2/math.Pow(2, float64(n)) < alpha {
			return n
		}
	}
	return 50
}

// EvaluatePaired compares rounds measured side by side: base[i] and cur[i]
// ran in the same round, one right after the other (order alternating). For
// each metric it tests the per-round ratio cur_i/base_i (on a log scale) with
// an exact Wilcoxon signed-rank test, and reports the median ratio with a
// bootstrap 95% CI. Drift that slows a whole round slows both sides of that
// round, so it cancels in the ratio instead of spreading over both samples.
// Error rates are judged on paired percentage-point differences.
func EvaluatePaired(base, cur []models.FinalResult, o Options) Report {
	o = withDefaults(o)
	n := min(len(base), len(cur))
	rep := Report{Options: o, Mode: ModeInterleaved, BaselineRuns: n, CurrentRuns: n}
	if len(base) != len(cur) {
		rep.Warnings = append(rep.Warnings, fmt.Sprintf("%d baseline and %d current rounds; only the first %d pairs are compared", len(base), len(cur), n))
	}
	base, cur = base[:n], cur[:n]
	if n > 0 {
		rep.Target = cur[0].Test.Config.URL
		rep.BaselineTarget = base[0].Test.Config.URL
	}
	if need := MinPairsForSignificance(o.Alpha); n < need {
		rep.Warnings = append(rep.Warnings, fmt.Sprintf(
			"with %d paired rounds no difference can be significant at alpha %.2g; use at least %d rounds", n, o.Alpha, need))
	}

	var regressed, improved []string
	for _, ex := range extractors {
		m := Metric{Name: ex.name, Unit: ex.unit, LowerIsBetter: ex.lowerIsBetter}
		for i := range base {
			m.BaselineRuns = append(m.BaselineRuns, ex.get(base[i]))
			m.CurrentRuns = append(m.CurrentRuns, ex.get(cur[i]))
		}
		evalPaired(&m, o)
		switch m.Status {
		case StatusRegression:
			regressed = append(regressed, describe(m))
		case StatusImprovement:
			improved = append(improved, describe(m))
		}
		rep.Metrics = append(rep.Metrics, m)
	}
	rep.Noise = sanitize(cv(pairedRatios(metricByName(rep.Metrics, "p50"))))
	finish(&rep, regressed, improved, "paired rounds")
	return rep
}

func evalPaired(m *Metric, o Options) {
	m.Baseline = stats.Median(m.BaselineRuns)
	m.Current = stats.Median(m.CurrentRuns)
	m.P = 1
	m.Status = StatusUnchanged
	if len(m.BaselineRuns) < 2 {
		m.Status = StatusTooFewRuns
		m.Delta = m.Current - m.Baseline
		if m.Baseline > 0 {
			m.Ratio = m.Current / m.Baseline
		}
		return
	}
	if m.Name == "errorRate" {
		diffs := make([]float64, len(m.BaselineRuns))
		for i := range diffs {
			diffs[i] = m.CurrentRuns[i] - m.BaselineRuns[i]
		}
		m.Delta = stats.Median(diffs)
		if m.Baseline > 0 {
			m.Ratio = m.Current / m.Baseline
		}
		w := stats.WilcoxonSignedRank(diffs)
		m.P = w.P
		m.Significant = w.P < o.Alpha
		if m.Significant && m.Delta > o.MaxErrorIncrease {
			m.Status = StatusRegression
		} else if m.Significant && m.Delta < -o.MaxErrorIncrease {
			m.Status = StatusImprovement
		}
		return
	}
	m.Delta = m.Current - m.Baseline
	ratios := pairedRatios(*m)
	if len(ratios) < 2 {
		return // a side measured 0 (for example every request failed): no ratio
	}
	logs := make([]float64, len(ratios))
	for i, r := range ratios {
		logs[i] = math.Log(r)
	}
	w := stats.WilcoxonSignedRank(logs)
	m.P = w.P
	m.Significant = w.P < o.Alpha
	m.Ratio = stats.Median(ratios)
	m.CILow, m.CIHigh = bootstrapMedian(ratios, 0.95, 2000, 1)
	if !m.Significant || math.Abs(m.Ratio-1) <= o.MaxRegression {
		return
	}
	worse := m.Ratio > 1
	if !m.LowerIsBetter {
		worse = m.Ratio < 1
	}
	if worse {
		m.Status = StatusRegression
	} else {
		m.Status = StatusImprovement
	}
}

// pairedRatios returns cur_i/base_i for every pair where both are positive.
func pairedRatios(m Metric) []float64 {
	var out []float64
	for i := range m.BaselineRuns {
		if i >= len(m.CurrentRuns) {
			break
		}
		b, c := m.BaselineRuns[i], m.CurrentRuns[i]
		if b > 0 && c > 0 && !math.IsInf(b, 0) && !math.IsInf(c, 0) {
			out = append(out, c/b)
		}
	}
	return out
}

func metricByName(ms []Metric, name string) Metric {
	for _, m := range ms {
		if m.Name == name {
			return m
		}
	}
	return Metric{}
}

// cv is the coefficient of variation (sample stddev / mean); 0 when undefined.
func cv(xs []float64) float64 {
	if len(xs) < 2 {
		return 0
	}
	s := stats.Summarize(xs)
	if s.Mean == 0 {
		return 0
	}
	return s.StdDev / math.Abs(s.Mean)
}

// bootstrapMedian is a percentile bootstrap CI of the median of xs.
func bootstrapMedian(xs []float64, level float64, iters int, seed uint64) (lo, hi float64) {
	if len(xs) == 0 {
		return 0, 0
	}
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	meds := make([]float64, iters)
	buf := make([]float64, len(xs))
	for i := range meds {
		for j := range buf {
			buf[j] = xs[rng.IntN(len(xs))]
		}
		meds[i] = stats.Median(buf)
	}
	sort.Float64s(meds)
	a := (1 - level) / 2
	lo = meds[int(math.Floor(a*float64(iters-1)))]
	hi = meds[int(math.Ceil((1-a)*float64(iters-1)))]
	return sanitize(lo), sanitize(hi)
}

func withDefaults(o Options) Options {
	if o.Alpha <= 0 {
		o.Alpha = 0.05
	}
	if o.MaxRegression <= 0 {
		o.MaxRegression = 0.10
	}
	if o.MaxErrorIncrease <= 0 {
		o.MaxErrorIncrease = 1
	}
	if o.MaxNoise <= 0 {
		o.MaxNoise = DefaultMaxNoise
	}
	return o
}

// finish sets Regressed, Noisy, Status and Verdict. what names the samples
// ("paired rounds" or "runs") in the noise message.
func finish(rep *Report, regressed, improved []string, what string) {
	o := rep.Options
	rep.Regressed = len(regressed) > 0
	rep.Noisy = !rep.Regressed && rep.Noise > o.MaxNoise
	switch {
	case rep.Regressed:
		rep.Status = GateFail
		rep.Verdict = "Regression: " + join(regressed) + "."
	case rep.Noisy:
		rep.Status = GateNoisy
		rep.Verdict = fmt.Sprintf("Too noisy to judge: p50 varies by %s across %s (limit %s), so a real regression could hide in the noise. Use longer rounds, more rounds or a quieter runner.",
			pct(rep.Noise), what, pct(o.MaxNoise))
	case len(improved) > 0:
		rep.Status = GatePass
		rep.Verdict = "No regression. Improved: " + join(improved) + "."
	default:
		rep.Status = GatePass
		rep.Verdict = fmt.Sprintf("No regression: no metric changed by more than %s with p < %.2g.", pct(o.MaxRegression), o.Alpha)
	}
}
