// Package gate decides whether a set of benchmark runs regressed against a
// baseline set of runs. It is what `brench gate` and the GitHub Action use.
//
// The decision is per metric: the per-run values of the baseline and of the
// current build are compared with a Mann–Whitney U test and a bootstrap CI of
// the median ratio (internal/stats). A metric regresses only when the
// difference is statistically significant AND bigger than MaxRegression, so
// one noisy run cannot fail a pull request and a tiny but "significant"
// change on a quiet machine does not either.
package gate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"time"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/stats"
	"github.com/samanx10/brench/internal/textenc"
)

// BaselineSchemaVersion is the version of the baseline file format.
const BaselineSchemaVersion = 1

// Baseline is the file written by `brench gate --save-baseline` and read by
// `--baseline` / `--current`: several complete runs of the same benchmark.
type Baseline struct {
	SchemaVersion int                  `json:"schemaVersion"`
	CreatedAt     time.Time            `json:"createdAt"`
	Ref           string               `json:"ref,omitempty"` // git ref or free label, informational
	Runs          []models.FinalResult `json:"runs"`
}

// Decode reads either a baseline file ({schemaVersion, runs: [...]}) or a
// single FinalResult as written by `brench run --json` (one run).
func Decode(r io.Reader) (Baseline, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return Baseline{}, err
	}
	data = textenc.Decode(data)
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(data, &probe); err != nil {
		return Baseline{}, fmt.Errorf("not a JSON object: %w", err)
	}
	if _, ok := probe["runs"]; ok {
		var b Baseline
		if err := json.Unmarshal(data, &b); err != nil {
			return Baseline{}, err
		}
		if b.SchemaVersion > BaselineSchemaVersion {
			return Baseline{}, fmt.Errorf("baseline schemaVersion %d is newer than this brench understands (%d)", b.SchemaVersion, BaselineSchemaVersion)
		}
		return b, nil
	}
	if _, ok := probe["latency"]; ok {
		var fr models.FinalResult
		if err := json.Unmarshal(data, &fr); err != nil {
			return Baseline{}, err
		}
		return Baseline{SchemaVersion: BaselineSchemaVersion, Runs: []models.FinalResult{fr}}, nil
	}
	return Baseline{}, errors.New("neither a baseline file (no \"runs\") nor a brench run result (no \"latency\")")
}

// Encode writes b as indented JSON.
func Encode(w io.Writer, b Baseline) error {
	if b.SchemaVersion == 0 {
		b.SchemaVersion = BaselineSchemaVersion
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(b)
}

// Options tune the decision.
type Options struct {
	Alpha            float64 `json:"alpha"`            // significance level (default 0.05)
	MaxRegression    float64 `json:"maxRegression"`    // relative change that counts as a regression (default 0.10 = 10%)
	MaxErrorIncrease float64 `json:"maxErrorIncrease"` // error rate: percentage points that count as a regression (default 1)
	MaxNoise         float64 `json:"maxNoise"`         // noise limit (coefficient of variation of p50) above which a pass is "too noisy to judge" (default 0.20)
	// GatedMetrics are the metrics that can fail the gate (default p50,
	// throughput, errorRate). Their p-values are Holm-adjusted together so
	// an unchanged build fails with probability at most Alpha.
	GatedMetrics []string `json:"gatedMetrics"`
}

// DefaultOptions returns the documented defaults.
func DefaultOptions() Options {
	return Options{Alpha: 0.05, MaxRegression: 0.10, MaxErrorIncrease: 1, MaxNoise: DefaultMaxNoise,
		GatedMetrics: append([]string(nil), DefaultGatedMetrics...)}
}

// Status of one metric.
const (
	StatusRegression  = "regression"
	StatusImprovement = "improvement"
	StatusUnchanged   = "unchanged"
	StatusTooFewRuns  = "too-few-runs"
)

// Metric is the comparison of one metric between baseline and current.
type Metric struct {
	Name          string  `json:"name"` // p50, p95, p99, throughput, errorRate
	Unit          string  `json:"unit"`
	LowerIsBetter bool    `json:"lowerIsBetter"`
	Baseline      float64 `json:"baseline"` // median of baseline runs
	Current       float64 `json:"current"`  // median of current runs
	Ratio         float64 `json:"ratio"`    // current / baseline (NaN-free: 0 when undefined)
	CILow         float64 `json:"ciLow"`
	CIHigh        float64 `json:"ciHigh"`
	Delta         float64 `json:"delta"`       // current - baseline (used for errorRate)
	P             float64 `json:"p"`           // raw p-value of this metric's test
	AdjustedP     float64 `json:"adjustedP"`   // Holm-adjusted across the gated metrics (= p when not gated)
	Gated         bool    `json:"gated"`       // can this metric fail the gate (Options.GatedMetrics)
	Significant   bool    `json:"significant"` // adjustedP < alpha

	Status       string    `json:"status"`
	BaselineRuns []float64 `json:"baselineRuns"`
	CurrentRuns  []float64 `json:"currentRuns"`

	hasRatio bool // a ratio test ran (both sides measured > 0)
}

// Report is the outcome of a gate.
type Report struct {
	Options        Options  `json:"options"`
	Mode           string   `json:"mode"` // interleaved or sequential
	BaselineRuns   int      `json:"baselineRuns"`
	CurrentRuns    int      `json:"currentRuns"`
	Target         string   `json:"target,omitempty"`
	BaselineTarget string   `json:"baselineTarget,omitempty"` // interleaved mode only
	Metrics        []Metric `json:"metrics"`
	Regressed      bool     `json:"regressed"`
	// Noise is the coefficient of variation of p50: of the per-round ratios
	// current/baseline in interleaved mode, the larger of the two sides'
	// per-run values in sequential mode.
	Noise    float64  `json:"noise"`
	Noisy    bool     `json:"noisy"`  // no regression, but Noise > Options.MaxNoise
	Status   string   `json:"status"` // pass, fail or noisy
	Verdict  string   `json:"verdict"`
	Warnings []string `json:"warnings,omitempty"`
}

type extractor struct {
	name, unit    string
	lowerIsBetter bool
	get           func(models.FinalResult) float64
}

var extractors = []extractor{
	{"p50", "ms", true, func(r models.FinalResult) float64 { return r.Latency.P50 }},
	{"p95", "ms", true, func(r models.FinalResult) float64 { return r.Latency.P95 }},
	{"p99", "ms", true, func(r models.FinalResult) float64 { return r.Latency.P99 }},
	{"throughput", "req/s", false, func(r models.FinalResult) float64 { return r.Throughput }},
	{"errorRate", "%", true, errorRate},
}

// errorRate is the failed share in percent. A run that sent load and
// completed no request at all failed completely (100), as brench vs counts
// it: a dead build must not read as 0% errors. An empty result (no config,
// nothing was run) has no error rate.
func errorRate(r models.FinalResult) float64 {
	if r.Metrics.TotalRequests == 0 {
		if r.Test.Config.URL == "" && r.Test.Config.Scenario == nil {
			return 0
		}
		return 100
	}
	return math.Max(0, 100-r.SuccessRate)
}

// MinRunsForSignificance is the smallest number of runs per side for which a
// two-sided Mann–Whitney test can reach p < alpha at all.
func MinRunsForSignificance(alpha float64) int {
	for n := 3; n < 50; n++ {
		if stats.MannWhitney(seq(0, n), seq(n, n)).P < alpha {
			return n
		}
	}
	return 50
}

func seq(start, n int) []float64 {
	s := make([]float64, n)
	for i := range s {
		s[i] = float64(start + i)
	}
	return s
}

// Evaluate compares current runs against baseline runs measured at another
// time (sequential mode). The runs are independent samples, so drift between
// the two measurement times cannot be told apart from a code change: the
// report always carries SequentialDriftWarning. Use EvaluatePaired for
// rounds measured side by side.
func Evaluate(base, cur []models.FinalResult, o Options) Report {
	o = withDefaults(o)
	rep := Report{Options: o, Mode: ModeSequential, BaselineRuns: len(base), CurrentRuns: len(cur)}
	if len(cur) > 0 {
		rep.Target = cur[0].Test.Config.URL
	}
	rep.Warnings = append(rep.Warnings, configWarnings(base, cur)...)
	if need := MinRunsFor(o); len(base) < need || len(cur) < need {
		rep.Warnings = append(rep.Warnings, fmt.Sprintf(
			"with %d baseline and %d current runs no difference can be significant at alpha %.2g over %d gated metrics; use at least %d runs on each side",
			len(base), len(cur), o.Alpha, o.FamilySize(), need))
	}

	for _, ex := range extractors {
		m := Metric{Name: ex.name, Unit: ex.unit, LowerIsBetter: ex.lowerIsBetter}
		for _, r := range base {
			m.BaselineRuns = append(m.BaselineRuns, ex.get(r))
		}
		for _, r := range cur {
			m.CurrentRuns = append(m.CurrentRuns, ex.get(r))
		}
		evalMetric(&m)
		rep.Metrics = append(rep.Metrics, m)
	}
	regressed, improved, notes := decide(rep.Metrics, o)
	rep.Warnings = append(rep.Warnings, notes...)
	p50 := metricByName(rep.Metrics, "p50")
	rep.Noise = sanitize(math.Max(cv(p50.BaselineRuns), cv(p50.CurrentRuns)))
	rep.Warnings = append(rep.Warnings, SequentialDriftWarning)
	finish(&rep, regressed, improved, "runs")
	return rep
}

// evalMetric computes the medians, the raw Mann–Whitney p and the ratio
// with its CI. decide sets the status once every metric's p is known.
func evalMetric(m *Metric) {
	m.Baseline = stats.Median(m.BaselineRuns)
	m.Current = stats.Median(m.CurrentRuns)
	m.Delta = m.Current - m.Baseline
	m.P = 1
	if len(m.BaselineRuns) < 3 || len(m.CurrentRuns) < 3 {
		m.Status = StatusTooFewRuns
		if m.Baseline != 0 {
			m.Ratio = m.Current / m.Baseline
		}
		return
	}
	m.P = stats.MannWhitney(m.BaselineRuns, m.CurrentRuns).P
	m.Status = StatusUnchanged
	if m.Name == "errorRate" {
		// Error rates are often 0 on both sides, where a ratio means nothing:
		// they are judged by the change in percentage points instead.
		if m.Baseline > 0 {
			m.Ratio = m.Current / m.Baseline
		}
		return
	}
	if m.Baseline <= 0 {
		return
	}
	ci := stats.BootstrapMedianRatio(m.BaselineRuns, m.CurrentRuns, 0.95, 2000, 1)
	m.Ratio, m.CILow, m.CIHigh = sanitize(ci.Ratio), sanitize(ci.Low), sanitize(ci.High)
	m.hasRatio = true
}

// thresholdEps absorbs float rounding at the threshold: 11/10 - 1 is
// 0.10000000000000009 in float64, and a change of exactly the allowed 10%
// must not count as "more than 10%".
const thresholdEps = 1e-9

func sanitize(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

func describe(m Metric) string {
	p := "p=" + FormatP(m.P)
	if m.Gated {
		p = "adjusted p=" + FormatP(m.AdjustedP)
	}
	if m.Name == "errorRate" {
		return fmt.Sprintf("error rate %.2f%% -> %.2f%% (%s)", m.Baseline, m.Current, p)
	}
	if m.Ratio >= 2 {
		// "+2152.3%" reads worse than it helps: say "22x"
		return fmt.Sprintf("%s %s (95%% CI %s-%s, %s)", m.Name, RatioText(m.Ratio), RatioText(m.CILow), RatioText(m.CIHigh), p)
	}
	return fmt.Sprintf("%s %s (%.2fx, 95%% CI %.2fx-%.2fx, %s)", m.Name, change(m.Ratio), m.Ratio, m.CILow, m.CIHigh, p)
}

func change(ratio float64) string {
	if ratio >= 1 {
		return fmt.Sprintf("+%.1f%%", (ratio-1)*100)
	}
	return fmt.Sprintf("-%.1f%%", (1-ratio)*100)
}

// FormatP renders a p-value compactly.
func FormatP(p float64) string {
	if p < 0.001 {
		return "<0.001"
	}
	return fmt.Sprintf("%.3f", p)
}

func pct(f float64) string { return fmt.Sprintf("%g%%", math.Round(f*1000)/10) }

func join(s []string) string {
	out := ""
	for i, v := range s {
		if i > 0 {
			out += "; "
		}
		out += v
	}
	return out
}

// LoadText names a config's load model in words: "constant rate 100/s,
// 10 workers", "closed loop, 4 workers" or, with --max-rate, "closed loop,
// 4 workers capped at 50/s" (never "rate=0" for a closed loop).
func LoadText(c models.TestConfig) string {
	fixed := c.Executor == models.ExecutorConstantRate || (c.Executor == "" && c.RequestsPerSecond > 0)
	switch {
	case fixed:
		return fmt.Sprintf("constant rate %d/s, %s", c.RequestsPerSecond, workersText(c.Workers))
	case c.RequestsPerSecond > 0:
		return fmt.Sprintf("closed loop, %s capped at %d/s", workersText(c.Workers), c.RequestsPerSecond)
	}
	return "closed loop, " + workersText(c.Workers)
}

// LengthText is how long a run's load lasted: "30s", or "500 requests"
// for a -n run, whose duration was only a cap.
func LengthText(c models.TestConfig) string {
	if c.Requests > 0 {
		if c.Requests == 1 {
			return "1 request"
		}
		return fmt.Sprintf("%d requests", c.Requests)
	}
	return fmt.Sprintf("%ds", c.DurationSeconds)
}

// workersText is "1 worker" or "10 workers".
func workersText(n int) string {
	if n == 1 {
		return "1 worker"
	}
	return fmt.Sprintf("%d workers", n)
}

// configWarnings flags baseline/current runs that did not measure the same thing.
func configWarnings(base, cur []models.FinalResult) []string {
	if len(base) == 0 || len(cur) == 0 {
		return nil
	}
	key := func(r models.FinalResult) string {
		c := r.Test.Config
		return fmt.Sprintf("%s %s, %s, %s", c.Method, c.URL, LoadText(c), LengthText(c))
	}
	b, c := key(base[0]), key(cur[0])
	if b != c {
		return []string{fmt.Sprintf("baseline and current runs use different load: baseline %q, current %q", b, c)}
	}
	return nil
}
