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
	result := "PASS"
	if r.Regressed {
		result = "FAIL"
	}
	fmt.Fprintf(&b, "brench gate  %s\n", result)
	if r.Target != "" {
		fmt.Fprintf(&b, "  %s\n", r.Target)
	}
	fmt.Fprintf(&b, "  %d baseline runs vs %d current runs · max regression %s · alpha %.2g\n\n",
		r.BaselineRuns, r.CurrentRuns, pct(r.Options.MaxRegression), r.Options.Alpha)
	fmt.Fprintf(&b, "  %-10s %12s %12s %8s %12s %6s  %s\n", "metric", "baseline", "current", "ratio", "95% CI", "p", "result")
	for _, m := range r.Metrics {
		fmt.Fprintf(&b, "  %-10s %12s %12s %8s %12s %6s  %s\n",
			m.Name, value(m, m.Baseline), value(m, m.Current), ratioCell(m), ciCell(m), FormatP(m.P), statusWord(m.Status))
	}
	fmt.Fprintf(&b, "\n  %s\n", r.Verdict)
	for _, wn := range r.Warnings {
		fmt.Fprintf(&b, "  warning: %s\n", wn)
	}
	b.WriteString("\n  baseline/current are medians of per-run values; ratio = current/baseline.\n")
	b.WriteString("  A metric regresses only if Mann-Whitney p < alpha and the change exceeds\n  the threshold (error rate: percentage points).\n")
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
	if r.Regressed {
		b.WriteString("## brench gate: FAIL (performance regression)\n\n")
	} else {
		b.WriteString("## brench gate: PASS\n\n")
	}
	fmt.Fprintf(&b, "**%s**\n\n", mdCell(r.Verdict))
	if r.Target != "" {
		fmt.Fprintf(&b, "Target `%s` · %d baseline runs vs %d current runs · fails on a significant change worse than %s (error rate: +%g pp) at alpha %.2g.\n\n",
			strings.ReplaceAll(r.Target, "`", ""), r.BaselineRuns, r.CurrentRuns, pct(r.Options.MaxRegression), r.Options.MaxErrorIncrease, r.Options.Alpha)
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
	b.WriteString("<details><summary>How to read this</summary>\n\n")
	b.WriteString("Baseline and current are medians of per-run values. Ratio is current / baseline with a bootstrap 95% confidence interval. ")
	b.WriteString("p is a two-sided Mann-Whitney U test on the per-run values. A metric fails the gate only when the difference is significant and bigger than the threshold, so a single noisy run does not fail a pull request.\n\n")
	b.WriteString("Per-run values:\n\n")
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
