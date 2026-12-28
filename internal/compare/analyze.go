package compare

import (
	"fmt"
	"math"
	"strings"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/stats"
)

// metricDef describes one compared metric and how to read it from a round and
// from the merged result.
type metricDef struct {
	name, unit    string
	lowerIsBetter bool
	round         func(models.RoundResult) float64
	merged        func(models.FinalResult) float64
}

var metricDefs = []metricDef{
	{"p50", "ms", true, func(r models.RoundResult) float64 { return r.Latency.P50 }, func(f models.FinalResult) float64 { return f.Latency.P50 }},
	{"p95", "ms", true, func(r models.RoundResult) float64 { return r.Latency.P95 }, func(f models.FinalResult) float64 { return f.Latency.P95 }},
	{"p99", "ms", true, func(r models.RoundResult) float64 { return r.Latency.P99 }, func(f models.FinalResult) float64 { return f.Latency.P99 }},
	{"p999", "ms", true, func(r models.RoundResult) float64 { return r.Latency.P999 }, func(f models.FinalResult) float64 { return f.Latency.P999 }},
	{"throughput", "req/s", false, func(r models.RoundResult) float64 { return r.Throughput }, func(f models.FinalResult) float64 { return f.Throughput }},
	{"errorRate", "%", true, func(r models.RoundResult) float64 { return r.ErrorRate }, func(f models.FinalResult) float64 {
		return errorRate(f.SuccessRate, f.Metrics.TotalRequests)
	}},
}

// Analyze compares every metric across rounds. Each round is one independent
// observation per side (never individual requests: those are autocorrelated).
// Ratio is median(B rounds) / median(A rounds) with a bootstrap 95% CI; P is a
// two-sided Mann–Whitney U test. A metric is significant only when p < alpha
// AND the ratio moves by more than minChange.
//
// When A's median is zero (typically errorRate with no errors on A) the ratio
// is undefined: Ratio and the CI are reported as 0 and significance rests on
// p < alpha alone.
func Analyze(a, b models.VsSide, alpha, minChange float64) []models.VsMetric {
	out := make([]models.VsMetric, 0, len(metricDefs))
	for _, d := range metricDefs {
		ra := make([]float64, len(a.Rounds))
		for i, r := range a.Rounds {
			ra[i] = d.round(r)
		}
		rb := make([]float64, len(b.Rounds))
		for i, r := range b.Rounds {
			rb[i] = d.round(r)
		}
		m := models.VsMetric{
			Name: d.name, Unit: d.unit, LowerIsBetter: d.lowerIsBetter,
			A: d.merged(a.Result), B: d.merged(b.Result),
			RoundsA: ra, RoundsB: rb, P: 1,
		}
		if len(ra) == 0 || len(rb) == 0 {
			out = append(out, m)
			continue
		}
		medA, medB := stats.Median(ra), stats.Median(rb)
		verdict, mw, ci := stats.Compare(ra, rb, alpha, minChange)
		m.P = round4(mw.P)
		switch {
		case medA == 0 && medB == 0:
			m.Ratio, m.CILow, m.CIHigh = 1, 1, 1
		case medA == 0:
			// Undefined ratio; enough rounds and a clear rank difference still count.
			m.Significant = len(ra) >= 3 && len(rb) >= 3 && mw.P < alpha
		default:
			m.Ratio, m.CILow, m.CIHigh = round4(ci.Ratio), round4(ci.Low), round4(ci.High)
			m.Significant = (verdict == stats.VerdictBSlower && ci.Low > 1) || (verdict == stats.VerdictBFaster && ci.High < 1)
		}
		if m.Significant {
			bHigher := medB > medA
			if bHigher == d.lowerIsBetter {
				m.Better = "a"
			} else {
				m.Better = "b"
			}
		}
		out = append(out, m)
	}
	return out
}

// MinP is the smallest two-sided p-value Mann–Whitney U can produce with n
// rounds per side: 2 / C(2n, n). With 3 rounds it is 0.1, so nothing can be
// significant at alpha 0.05.
func MinP(n int) float64 {
	if n < 1 {
		return 1
	}
	c := 1.0
	for i := 1; i <= n; i++ {
		c = c * float64(n+i) / float64(i)
	}
	return math.Min(1, 2/c)
}

func metricByName(ms []models.VsMetric, name string) (models.VsMetric, bool) {
	for _, m := range ms {
		if m.Name == name {
			return m, true
		}
	}
	return models.VsMetric{}, false
}

// Verdict picks the winner and writes one plain sentence. The headline metric
// is p99; if it shows no significant difference, throughput and then p50
// decide. If two significant headline metrics disagree there is no winner.
func Verdict(a, b models.VsSide, ms []models.VsMetric, alpha float64) (winner, sentence string) {
	n := min(len(a.Rounds), len(b.Rounds))
	if n == 0 {
		switch {
		case len(a.Rounds) > 0:
			return "", fmt.Sprintf("No round finished on both sides yet: %s finished %d, %s none, so nothing is compared.", sideName(a.Label, "A"), len(a.Rounds), sideName(b.Label, "B"))
		case len(b.Rounds) > 0:
			return "", fmt.Sprintf("No round finished on both sides yet: %s finished %d, %s none, so nothing is compared.", sideName(b.Label, "B"), len(b.Rounds), sideName(a.Label, "A"))
		}
		return "", "No finished rounds yet."
	}
	if s := failureVerdict(a, b, ms); s != "" {
		return "", s
	}
	if n < MinCompareRounds {
		return "", fmt.Sprintf("Not enough rounds to compare: %d per side, at least 3 are needed (6 is the default).", n)
	}
	label := map[string]string{"a": a.Label, "b": b.Label}
	var sig []models.VsMetric
	for _, name := range []string{"p99", "throughput", "p50"} {
		if m, ok := metricByName(ms, name); ok && m.Significant {
			sig = append(sig, m)
		}
	}
	if len(sig) == 0 {
		m, _ := metricByName(ms, "p99")
		s := fmt.Sprintf("No significant difference between %s and %s at p99 (%s/%s %s, 95%% CI %s–%s, %s).",
			a.Label, b.Label, b.Label, a.Label, fmtX(m.Ratio), fmtX(m.CILow), fmtX(m.CIHigh), fmtP(m.P))
		if mp := MinP(n); mp >= alpha {
			s += fmt.Sprintf(" With %d rounds per side no difference can reach p < %g; use more rounds.", n, alpha)
		}
		return "", s + errorNote(ms, label)
	}
	for _, m := range sig[1:] {
		if m.Better != sig[0].Better {
			return "", fmt.Sprintf("Mixed result: %s, but %s.", phrase(sig[0], label), phrase(m, label)) + errorNote(ms, label)
		}
	}
	w := sig[0]
	return w.Better, phrase(w, label) + "." + errorNote(ms, label)
}

// MaxErrorRateForWinner is the merged error rate (percent) above which a side's
// latency is not comparable: failed requests are often fast (refused) or slow
// (timeouts), so their latency says nothing about the server.
const MaxErrorRateForWinner = 5.0

// MinErrorRateGap is the error-rate difference (percentage points) a
// significant difference must exceed to refuse a winner: 1 failure in 100k
// on one side is "significant" against a clean side, but says nothing
// about the latency of the other 99,999 (the gate uses the same 1 pp).
const MinErrorRateGap = 1.0

// failureVerdict refuses a winner when either side failed many requests or the
// error rates differ significantly, and says why in one sentence. "" = no objection.
func failureVerdict(a, b models.VsSide, ms []models.VsMetric) string {
	m, ok := metricByName(ms, "errorRate")
	if !ok || (m.A <= MaxErrorRateForWinner && m.B <= MaxErrorRateForWinner && (!m.Significant || math.Abs(m.A-m.B) <= MinErrorRateGap)) {
		return ""
	}
	worse, worseVal, otherLabel, otherVal := b.Label, m.B, a.Label, m.A
	if m.A > m.B {
		worse, worseVal, otherLabel, otherVal = a.Label, m.A, b.Label, m.B
	}
	return fmt.Sprintf("No winner: %s failed %s%% of requests (%s %s%%); latency of failed requests is not comparable.",
		worse, fmt.Sprintf("%g", round2(worseVal)), otherLabel, fmt.Sprintf("%g", round2(otherVal)))
}

// phrase says "fast is 2.9x faster than slow at p99 (95% CI 2.7x–3.1x, p = 0.002)"
// with the better side as the subject.
func phrase(m models.VsMetric, label map[string]string) string {
	win, lose := label[m.Better], label[other(m.Better)]
	factor, lo, hi := m.Ratio, m.CILow, m.CIHigh // B/A
	if (m.Better == "b") == m.LowerIsBetter {
		// B lower and lower is better, or A higher and higher is better: invert.
		factor, lo, hi = inv(m.Ratio), inv(m.CIHigh), inv(m.CILow)
	}
	ci := fmt.Sprintf("95%% CI %s–%s, %s", fmtX(lo), fmtX(hi), fmtP(m.P))
	if m.Ratio == 0 { // undefined ratio (zero on A)
		ci = fmtP(m.P)
	}
	switch m.Name {
	case "throughput":
		return fmt.Sprintf("%s handles %s the throughput of %s (%s)", win, fmtX(factor), lose, ci)
	case "errorRate":
		return fmt.Sprintf("%s fails fewer requests than %s (%s)", win, lose, ci)
	default:
		return fmt.Sprintf("%s is %s faster than %s at %s (%s)", win, fmtX(factor), lose, displayName(m.Name), ci)
	}
}

// errorNote adds a sentence when one side failed significantly more requests.
func errorNote(ms []models.VsMetric, label map[string]string) string {
	m, ok := metricByName(ms, "errorRate")
	if !ok || !m.Significant {
		return ""
	}
	worse := other(m.Better)
	worseVal, betterVal := m.A, m.B
	if worse == "b" {
		worseVal, betterVal = m.B, m.A
	}
	return fmt.Sprintf(" %s failed more requests (%s%% vs %s%%).", label[worse], trimFloat(worseVal, 2), trimFloat(betterVal, 2))
}

func other(side string) string {
	if side == "a" {
		return "b"
	}
	return "a"
}

func inv(x float64) float64 {
	if x == 0 {
		return 0
	}
	return 1 / x
}

// sideName is "fast (A)", or just "A" when the label is the letter.
func sideName(label, letter string) string {
	if label == "" || label == letter {
		return letter
	}
	return label + " (" + letter + ")"
}

func displayName(name string) string {
	if name == "p999" {
		return "p99.9"
	}
	return name
}

// fmtX formats a ratio: "2.9x", "1.07x", "12x".
func fmtX(x float64) string {
	switch {
	case x == 0 || math.IsNaN(x) || math.IsInf(x, 0):
		return "n/a"
	case x >= 10:
		return fmt.Sprintf("%.0fx", x)
	case x >= 2:
		return fmt.Sprintf("%.1fx", x)
	default:
		return fmt.Sprintf("%.2fx", x)
	}
}

// fmtP formats a p-value: "p < 0.001" or "p = 0.026".
func fmtP(p float64) string {
	f := stats.FormatP(p)
	if strings.HasPrefix(f, "<") {
		return "p " + f
	}
	return "p = " + f
}

func trimFloat(v float64, decimals int) string {
	return fmt.Sprintf("%.*f", decimals, v)
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }
func round4(v float64) float64 { return math.Round(v*10000) / 10000 }
