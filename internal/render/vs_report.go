package render

import (
	"encoding/csv"
	"io"
	"math"
	"strconv"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// VsReport is a comparison in display words, for reports drawn outside
// this package (the HTML report in internal/server). It makes the same
// choices as the poster, the card and the Markdown: the same headline
// metric, factors and wording.
type VsReport struct {
	Title, LabelA, LabelB, TargetA, TargetB string
	// Verdict is the headline sentence ("B is 2.9× faster at p99"),
	// StatLine its statistics ("95% CI 2.7×–3.1× · p < 0.001") and
	// RoundsLine how consistent it was across paired rounds.
	Verdict, StatLine, RoundsLine string
	Method, Env                   string
	Status                        string // "" (completed), "failed", "cancelled", ...
	// Headline is the index in Metrics of the metric the verdict reads (-1: none).
	Headline int
	Metrics  []VsMetricRow
}

// VsMetricRow is one compared metric in words.
type VsMetricRow struct {
	Name, Label, Unit string
	A, B              string // the merged values, formatted with their unit
	Ratio, CI, P      string // "1.42×", "1.30×–1.55×" (or "–"), "p = 0.002"
	// Result is "B 1.4× faster", "A 2.0× the throughput" or "no significant difference".
	Result        string
	Winner        string // "a", "b" or ""
	LowerIsBetter bool
	RoundsA       []float64
	RoundsB       []float64
}

// ReadVs reads a comparison for a report.
func ReadVs(c models.Comparison) VsReport {
	v := buildVsView(c)
	r := VsReport{Title: v.title, LabelA: v.labelA, LabelB: v.labelB, TargetA: v.targetA, TargetB: v.targetB,
		Verdict: v.verdictSentence, StatLine: v.statLine, RoundsLine: v.roundsLine, Method: v.method, Env: v.env,
		Status: v.statusLabel, Headline: -1}
	for i, m := range v.c.Metrics {
		mr := readMetric(m)
		res := "no significant difference"
		if mr.winner != "" {
			res = v.side(mr.winner) + " " + fmtFactor(mr.factor) + " " + mr.word
		}
		ci := "–"
		if m.CILow > 0 && m.CIHigh > 0 {
			ci = fmtFactor(m.CILow) + "–" + fmtFactor(m.CIHigh)
		}
		r.Metrics = append(r.Metrics, VsMetricRow{Name: m.Name, Label: mr.label, Unit: m.Unit,
			A: fmtMetric(m.A, m.Unit), B: fmtMetric(m.B, m.Unit), Ratio: fmtFactor(m.Ratio), CI: ci, P: fmtP(m.P),
			Result: res, Winner: mr.winner, LowerIsBetter: m.LowerIsBetter, RoundsA: m.RoundsA, RoundsB: m.RoundsB})
		if v.head != nil && m.Name == v.head.m.Name && r.Headline < 0 {
			r.Headline = i
		}
	}
	return r
}

// CSV tables a comparison can be exported as.
const (
	CSVMetrics = "metrics" // one row per compared metric (Comparison.metrics)
	CSVRounds  = "rounds"  // one row per round of each side (VsSide.rounds)
)

// VsCSVTables lists the accepted comparison table names, the default first.
var VsCSVTables = []string{CSVMetrics, CSVRounds}

// VsMetricsCSVHeader is the header row of the metrics table: a and b are the
// merged values in the metric's unit (all rounds' histograms merged),
// merged_ratio_b_over_a is b / a, median_round_ratio_b_over_a the median of
// the per-round ratios that the verdict uses, with its bootstrap 95% CI, p
// the Mann–Whitney U p-value, better "a", "b" or empty (no significant
// difference). The two ratios differ: a tail percentile of merged rounds is
// pulled by the slowest round, the median of rounds is not.
var VsMetricsCSVHeader = []string{"metric", "unit", "lower_is_better", "a", "b", "merged_ratio_b_over_a",
	"median_round_ratio_b_over_a", "ci_low", "ci_high", "p", "significant", "better"}

// VsRoundsCSVHeader is the header row of the rounds table: one row per round
// of each side, in the order the rounds ran per side. Times are
// milliseconds, error_rate_pct a percentage of the round's requests.
var VsRoundsCSVHeader = []string{"side", "label", "round", "started_at", "throughput_per_s", "error_rate_pct", "p50_ms", "p90_ms", "p95_ms", "p99_ms", "p999_ms", "max_ms"}

// mergedRatio is b / a rounded like the median ratio (4 decimals), empty
// when a is zero (no ratio).
func mergedRatio(a, b float64) string {
	if a == 0 || math.IsNaN(a) || math.IsNaN(b) {
		return ""
	}
	return csvFloat(math.Round(b/a*10000) / 10000)
}

// VsCSV writes a comparison table (CSVMetrics or CSVRounds) as CSV.
func VsCSV(w io.Writer, c models.Comparison, table string) error {
	cw := csv.NewWriter(w)
	switch table {
	case CSVMetrics, "":
		if len(c.Metrics) == 0 {
			return ErrNoCSVData
		}
		_ = cw.Write(VsMetricsCSVHeader)
		for _, m := range c.Metrics {
			_ = cw.Write([]string{csvText(m.Name), csvText(m.Unit), strconv.FormatBool(m.LowerIsBetter), csvFloat(m.A), csvFloat(m.B),
				mergedRatio(m.A, m.B), csvFloat(m.Ratio), csvFloat(m.CILow), csvFloat(m.CIHigh), csvFloat(m.P), strconv.FormatBool(m.Significant), csvText(m.Better)})
		}
	case CSVRounds:
		if len(c.A.Rounds)+len(c.B.Rounds) == 0 {
			return ErrNoCSVData
		}
		v := buildVsView(c)
		_ = cw.Write(VsRoundsCSVHeader)
		for _, s := range []struct {
			side, label string
			rounds      []models.RoundResult
		}{{"a", v.labelA, c.A.Rounds}, {"b", v.labelB, c.B.Rounds}} {
			for _, r := range s.rounds {
				at := ""
				if !r.StartedAt.IsZero() {
					at = r.StartedAt.UTC().Format(time.RFC3339)
				}
				l := r.Latency
				_ = cw.Write([]string{s.side, csvText(s.label), strconv.Itoa(r.Index), at, csvFloat(r.Throughput), csvFloat(r.ErrorRate),
					csvFloat(l.P50), csvFloat(l.P90), csvFloat(l.P95), csvFloat(l.P99), csvFloat(l.P999), csvFloat(l.Max)})
			}
		}
	default:
		return ErrNoCSVData
	}
	cw.Flush()
	return cw.Error()
}
