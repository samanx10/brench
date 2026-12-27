package insights

import (
	"fmt"
	"math"
	"strings"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/stats"
)

// Comparison thresholds.
const (
	// NoisyCV: per-round values of the headline metric whose coefficient
	// of variation (stddev / mean) is above this on either side are noisy.
	NoisyCV = 0.20
	// VeryConfidentP: a significant difference with p below this (and a
	// 95% CI that stays clear of 1 by more than the minimum change) is
	// "very confident".
	VeryConfidentP = 0.01
	// TinyDiffMs: a significant latency difference smaller than this is
	// real but small in absolute terms, and says so.
	TinyDiffMs = 0.1
)

// VsReading is the practical reading of a comparison: who is better, by how
// much in the metric's own unit and in percent, and how sure brench is.
type VsReading struct {
	// Headline, e.g. "fast is 2.10 ms faster at p99 (6% lower), confident". ""
	// when the comparison's verdict refuses to compare (no rounds, too
	// few rounds, failures).
	Headline string `json:"headline,omitempty"`
	// Confidence is "very confident", "confident" or "not sure".
	Confidence string `json:"confidence,omitempty"`
	// Noisy is true when rounds varied more than NoisyCV; Noise says how.
	Noisy bool   `json:"noisy,omitempty"`
	Noise string `json:"noise,omitempty"`
}

// ReadComparison reads a brench vs comparison.
func ReadComparison(c models.Comparison) VsReading {
	var out VsReading
	la, lb := label(c.A.Label, c.Config.LabelA, "A"), label(c.B.Label, c.Config.LabelB, "B")
	n := min(len(c.A.Rounds), len(c.B.Rounds))
	m, ok := headline(c.Metrics)
	if !ok || n < 3 || failedSide(c) {
		return out
	}
	// The amounts come from the medians of the per-round values, like the
	// ratio and the test behind "better": the merged values can disagree
	// with both when one round had a spike (merged fast p99 132 ms against
	// slow 54 ms, while fast won 5 of 6 rounds).
	if len(m.RoundsA) > 0 && len(m.RoundsB) > 0 {
		m.A, m.B = stats.Median(m.RoundsA), stats.Median(m.RoundsB)
	}
	unit := m.Unit
	if unit == "req/s" || unit == "" {
		unit = protoRate(c)
	}
	name := m.Name
	if name == "p999" {
		name = "p99.9"
	}
	diff := math.Abs(m.A - m.B)
	switch {
	case m.Significant && (m.Better == "a" || m.Better == "b"):
		win, loseVal := la, m.B
		if m.Better == "b" {
			win, loseVal = lb, m.A
		}
		pct := 0.0
		if loseVal > 0 {
			pct = 100 * diff / loseVal
		}
		out.Confidence = "confident"
		lo, hi := m.CILow, m.CIHigh
		minC := c.Config.MinChange
		if minC <= 0 {
			minC = 0.05
		}
		if m.P < VeryConfidentP && lo > 0 && (hi < 1-minC || lo > 1+minC) {
			out.Confidence = "very confident"
		}
		if m.Name == "throughput" {
			// for throughput the winner's value is the larger one
			winVal := math.Max(m.A, m.B)
			pct = 0
			if winVal-diff > 0 {
				pct = 100 * diff / (winVal - diff)
			}
			out.Headline = fmt.Sprintf("%s handles %s %s more (+%s), %s", win, fmtRate(diff), unit, fmtPct(pct), out.Confidence)
		} else {
			out.Headline = fmt.Sprintf("%s is %s faster at %s (%s lower), %s", win, fmtMs(diff), name, fmtPct(pct), out.Confidence)
			if diff < TinyDiffMs {
				out.Headline += "; real, but small in absolute terms"
			}
		}
	default:
		out.Confidence = "not sure"
		ref := math.Max(m.A, m.B)
		pct := 0.0
		if ref > 0 {
			pct = 100 * diff / ref
		}
		amount := fmtMs(diff)
		if m.Name == "throughput" {
			amount = fmtRate(diff) + " " + unit
		}
		out.Headline = fmt.Sprintf("No clear winner at %s: %s and %s are %s (%s) apart, within the noise of %d rounds", name, la, lb, amount, fmtPct(pct), n)
	}
	cvA, cvB := cv(m.RoundsA), cv(m.RoundsB)
	if worst := math.Max(cvA, cvB); worst > NoisyCV {
		side := la
		if cvB > cvA {
			side = lb
		}
		out.Noisy = true
		out.Noise = fmt.Sprintf("Rounds were noisy: %s of %s varied %.0f%% between rounds; quiet the machine (close busy programs) or add --rounds for a firmer answer.",
			name, side, 100*worst)
	}
	return out
}

func label(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// headline picks the metric the verdict leads with: the first significant of
// p99, throughput, p50; p99 when none is.
func headline(ms []models.VsMetric) (models.VsMetric, bool) {
	by := map[string]models.VsMetric{}
	for _, m := range ms {
		by[m.Name] = m
	}
	for _, n := range []string{"p99", "throughput", "p50"} {
		if m, ok := by[n]; ok && m.Significant && (m.Better == "a" || m.Better == "b") {
			return m, true
		}
	}
	for _, n := range []string{"p99", "p50", "throughput"} {
		if m, ok := by[n]; ok {
			return m, true
		}
	}
	return models.VsMetric{}, false
}

// failedSide mirrors the vs verdict's failure rule: a side above 5% errors,
// or a significant error-rate difference, makes latency incomparable.
func failedSide(c models.Comparison) bool {
	for _, m := range c.Metrics {
		if m.Name == "errorRate" {
			return m.A > ErrorPctCritical || m.B > ErrorPctCritical || m.Significant
		}
	}
	return false
}

func protoRate(c models.Comparison) string {
	env := c.Environment
	if env == nil {
		env = c.A.Result.Environment
	}
	w := wordsFor(c.Config.Base, env)
	return w.Rate
}

// cv is the coefficient of variation of xs (0 for fewer than 2 values).
func cv(xs []float64) float64 {
	if len(xs) < 2 {
		return 0
	}
	var sum float64
	for _, x := range xs {
		sum += x
	}
	mean := sum / float64(len(xs))
	if mean <= 0 {
		return 0
	}
	var ss float64
	for _, x := range xs {
		ss += (x - mean) * (x - mean)
	}
	return math.Sqrt(ss/float64(len(xs)-1)) / mean
}
