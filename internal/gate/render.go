package gate

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// CommentMarker is a hidden HTML comment at the top of the Markdown report.
// The GitHub Action finds its previous PR comment by this marker and edits it
// in place instead of posting a new one on every push.
const CommentMarker = "<!-- brench-gate -->"

// WriteJSON writes the report as indented JSON.
func WriteJSON(w io.Writer, r Report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}

func statusWord(s string) string {
	switch s {
	case StatusRegression:
		return "REGRESSION"
	case StatusImprovement:
		return "improved"
	case StatusTooFewRuns:
		return "few runs"
	}
	return "unchanged"
}

func value(m Metric, v float64) string {
	switch m.Unit {
	case "ms":
		return fmt.Sprintf("%.3g ms", v)
	case "req/s":
		return fmt.Sprintf("%.1f req/s", v)
	case "%":
		return fmt.Sprintf("%.2f%%", v)
	}
	return fmt.Sprintf("%g", v)
}

func ratioCell(m Metric) string {
	if m.Name == "errorRate" {
		return fmt.Sprintf("%+.2f pp", m.Delta)
	}
	if m.Ratio == 0 {
		return "-"
	}
	return fmt.Sprintf("%.2fx", m.Ratio)
}

func ciCell(m Metric) string {
	if m.CILow == 0 && m.CIHigh == 0 {
		return "-"
	}
	return fmt.Sprintf("%.2fx-%.2fx", m.CILow, m.CIHigh)
}

// WriteText writes a plain terminal report (no colour, <= 80 columns).
func WriteText(w io.Writer, r Report) error {
	var b strings.Builder
	fmt.Fprintf(&b, "brench gate  %s\n", resultWord(r))
	if r.Mode == ModeInterleaved {
		if r.BaselineTarget != "" {
			fmt.Fprintf(&b, "  baseline %s\n", r.BaselineTarget)
		}
		if r.Target != "" {
			fmt.Fprintf(&b, "  current  %s\n", r.Target)
		}
		fmt.Fprintf(&b, "  interleaved · %d paired rounds · max regression %s · alpha %.2g\n\n",
			r.BaselineRuns, pct(r.Options.MaxRegression), r.Options.Alpha)
	} else {
		if r.Target != "" {
			fmt.Fprintf(&b, "  %s\n", r.Target)
		}
		fmt.Fprintf(&b, "  sequential · %d baseline vs %d current runs · max regression %s\n  alpha %.2g\n\n",
			r.BaselineRuns, r.CurrentRuns, pct(r.Options.MaxRegression), r.Options.Alpha)
	}
	fmt.Fprintf(&b, "  %-10s %12s %12s %8s %12s %6s  %s\n", "metric", "baseline", "current", "ratio", "95% CI", "p", "result")
	for _, m := range r.Metrics {
		fmt.Fprintf(&b, "  %-10s %12s %12s %8s %12s %6s  %s\n",
			m.Name, value(m, m.Baseline), value(m, m.Current), ratioCell(m), ciCell(m), FormatP(m.P), statusWord(m.Status))
	}
	fmt.Fprintf(&b, "\n  %s\n", r.Verdict)
	for _, wn := range r.Warnings {
		fmt.Fprintf(&b, "  warning: %s\n", wn)
	}
	fmt.Fprintf(&b, "  noise: p50 varies %s (limit %s)\n", pct(r.Noise), pct(r.Options.MaxNoise))
	if r.Mode == ModeInterleaved {
		b.WriteString("\n  baseline/current are medians of per-round values; ratio = median of the\n")
		b.WriteString("  per-round ratios current/baseline. A metric regresses only if the paired\n")
		b.WriteString("  Wilcoxon signed-rank p < alpha and the change exceeds the threshold\n  (error rate: percentage points).\n")
	} else {
		b.WriteString("\n  baseline/current are medians of per-run values; ratio = current/baseline.\n")
		b.WriteString("  A metric regresses only if Mann-Whitney p < alpha and the change exceeds\n  the threshold (error rate: percentage points).\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func mdCell(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	return strings.ReplaceAll(s, "\n", " ")
}

// WriteMarkdown writes a GitHub-flavoured PR comment, starting with CommentMarker.
func WriteMarkdown(w io.Writer, r Report) error {
	var b strings.Builder
	b.WriteString(CommentMarker + "\n")
	switch {
	case r.Regressed:
		b.WriteString("## brench gate: FAIL (performance regression)\n\n")
	case r.Noisy:
		b.WriteString("## brench gate: TOO NOISY TO JUDGE\n\n")
	default:
		b.WriteString("## brench gate: PASS\n\n")
	}
	fmt.Fprintf(&b, "**%s**\n\n", mdCell(r.Verdict))
	rule := fmt.Sprintf("fails on a significant change worse than %s (error rate: +%g pp) at alpha %.2g", pct(r.Options.MaxRegression), r.Options.MaxErrorIncrease, r.Options.Alpha)
	if r.Mode == ModeInterleaved {
		fmt.Fprintf(&b, "Interleaved: baseline `%s` and current `%s` measured side by side in %d paired rounds · %s.\n\n",
			tick(r.BaselineTarget), tick(r.Target), r.BaselineRuns, rule)
	} else if r.Target != "" {
		fmt.Fprintf(&b, "Sequential: target `%s` · %d baseline runs vs %d current runs · %s.\n\n",
			tick(r.Target), r.BaselineRuns, r.CurrentRuns, rule)
	}
	b.WriteString("| Metric | Baseline | Current | Ratio | 95% CI | p | Result |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---|\n")
	for _, m := range r.Metrics {
		res := statusWord(m.Status)
		if m.Status == StatusRegression {
			res = "**REGRESSION**"
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s |\n",
			m.Name, value(m, m.Baseline), value(m, m.Current), ratioCell(m), ciCell(m), FormatP(m.P), res)
	}
	b.WriteString("\n")
	for _, wn := range r.Warnings {
		fmt.Fprintf(&b, "> [!WARNING]\n> %s\n\n", mdCell(wn))
	}
	fmt.Fprintf(&b, "Noise: p50 varies %s (limit %s).\n\n", pct(r.Noise), pct(r.Options.MaxNoise))
	b.WriteString("<details><summary>How to read this</summary>\n\n")
	if r.Mode == ModeInterleaved {
		b.WriteString("Both builds ran in the same job, in alternating rounds (baseline, current, then current, baseline), so drift on the runner slows both sides of a round. Baseline and current are medians of per-round values. Ratio is the median of the per-round ratios current / baseline with a bootstrap 95% confidence interval. ")
		b.WriteString("p is a two-sided exact Wilcoxon signed-rank test on the paired rounds. A metric fails the gate only when the difference is significant and bigger than the threshold. If nothing regressed but the per-round ratios scatter more than the noise limit, the result is \"too noisy to judge\" instead of a pass.\n\n")
		b.WriteString("Per-round values:\n\n")
	} else {
		b.WriteString("Baseline and current are medians of per-run values. Ratio is current / baseline with a bootstrap 95% confidence interval. ")
		b.WriteString("p is a two-sided Mann-Whitney U test on the per-run values. A metric fails the gate only when the difference is significant and bigger than the threshold, so a single noisy run does not fail a pull request. ")
		b.WriteString("The two sides were measured at different times, so machine drift between them is indistinguishable from a code change; an interleaved gate cancels it.\n\n")
		b.WriteString("Per-run values:\n\n")
	}
	for _, m := range r.Metrics {
		fmt.Fprintf(&b, "- %s: baseline %s · current %s\n", m.Name, list(m.BaselineRuns), list(m.CurrentRuns))
	}
	b.WriteString("\n</details>\n")
	_, err := io.WriteString(w, b.String())
	return err
}

func list(v []float64) string {
	parts := make([]string, len(v))
	for i, x := range v {
		parts[i] = fmt.Sprintf("%.4g", x)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func tick(s string) string { return strings.ReplaceAll(s, "`", "") }

func resultWord(r Report) string {
	switch {
	case r.Regressed:
		return "FAIL"
	case r.Noisy:
		return "TOO NOISY TO JUDGE"
	}
	return "PASS"
}
