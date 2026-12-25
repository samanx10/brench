package insights

import (
	"fmt"
	"strings"

	"github.com/samanx10/brench/internal/baseline"
)

// ruleBaseline reads the baseline block (brench run --baseline FILE). A
// regression past --fail-on-regression is critical (the run exits 1 on it);
// a significant worsening within the limits is a warning; anything else is
// info, so the comparison is always listed when one was asked for.
func ruleBaseline(c *ctx) []Finding {
	b := c.r.Baseline
	if b == nil || len(b.Metrics) == 0 {
		return nil
	}
	conf := "medium confidence: the runs were measured at different times"
	if b.Confidence == baseline.ConfidenceLow {
		conf = "low confidence: too few per-second windows to test significance"
	}
	if regs := baseline.Regressions(*b); len(regs) > 0 {
		t := "Regression vs baseline: " + regs[0]
		if len(regs) > 1 {
			t = fmt.Sprintf("Regression vs baseline (%d metrics): %s", len(regs), regs[0])
		}
		return one(Finding{ID: "baseline", Severity: Critical, score: float64(len(regs)), Title: t,
			Detail: strings.Join(regs, "; ") + " (" + conf + "). brench run exits 1 on it, so CI fails.",
			Next:   "Find the change that slowed it down, or confirm it with brench gate --baseline-target (interleaved rounds) before raising --fail-on-regression."})
	}
	var worse, better []string
	for _, m := range b.Metrics {
		switch m.Status {
		case baseline.StatusWorse:
			worse = append(worse, baseline.Line(m))
		case baseline.StatusBetter:
			better = append(better, baseline.Line(m))
		}
	}
	if len(worse) > 0 {
		return one(Finding{ID: "baseline", Severity: Warning, score: float64(len(worse)), Title: "Slower than baseline: " + worse[0],
			Detail: strings.Join(worse, "; ") + " (" + conf + "). Within the --fail-on-regression limits, or no limit set.",
			Next:   "Set --fail-on-regression (for example p99:10%) to fail CI on it."})
	}
	t := "No significant change vs baseline: " + baseline.Headline(*b)
	switch {
	case len(better) > 0:
		t = "Better than baseline: " + better[0]
	case b.Confidence == baseline.ConfidenceLow:
		t = "Compared with baseline (" + conf + "): " + baseline.Headline(*b)
	}
	return one(Finding{ID: "baseline", Severity: Info, Title: t, Detail: strings.Join(b.Notes, " ")})
}
