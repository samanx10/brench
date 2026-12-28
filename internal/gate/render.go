package gate

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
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
	case StatusNotGated:
		return "not gated"
	}
	return "unchanged"
}

func value(m Metric, v float64) string {
	switch m.Unit {
	case "ms":
		return fmtMs(v)
	case "req/s":
		return thousands(v, 0) + " req/s"
	case "%":
		return fmt.Sprintf("%.2f%%", v)
	}
	return fmt.Sprintf("%g", v)
}

// fmtMs prints a latency with three significant digits, the way brench's
// run and vs reports do: 0.258 ms, 5.70 ms, 42.1 ms, 1,234 ms.
func fmtMs(v float64) string {
	switch {
	case v >= 1000:
		return thousands(v, 0) + " ms"
	case v >= 100:
		return fmt.Sprintf("%.0f ms", v)
	case v >= 10:
		return fmt.Sprintf("%.1f ms", v)
	case v >= 1:
		return fmt.Sprintf("%.2f ms", v)
	}
	return fmt.Sprintf("%.3f ms", v)
}

// thousands prints v with comma thousands separators and prec decimals.
func thousands(v float64, prec int) string {
	s := strconv.FormatFloat(math.Abs(v), 'f', prec, 64)
	intPart, frac, _ := strings.Cut(s, ".")
	var b strings.Builder
	if v < 0 {
		b.WriteByte('-')
	}
	for i, c := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if frac != "" {
		b.WriteString("." + frac)
	}
	return b.String()
}

// RatioText is a ratio as people say it: "22x" for a big change, "1.15x"
// near 1.
func RatioText(r float64) string {
	switch {
	case r >= 10:
		return fmt.Sprintf("%.0fx", r)
	case r >= 2:
		return fmt.Sprintf("%.1fx", r)
	}
	return fmt.Sprintf("%.2fx", r)
}

func ratioCell(m Metric) string {
	if m.Name == "errorRate" {
		return fmt.Sprintf("%+.2f pp", m.Delta)
	}
	if m.Ratio == 0 {
		return "-"
	}
	return RatioText(m.Ratio)
}

// Headline is the gate's result in one plain sentence, the way brench vs
// says it: "current is 22x slower than baseline at p50".
func Headline(r Report) string {
	pick := func(status string) (Metric, bool) {
		for _, m := range r.Metrics {
			if m.Status == status && m.Gated {
				return m, true
			}
		}
		for _, m := range r.Metrics {
			if m.Status == status {
				return m, true
			}
		}
		return Metric{}, false
	}
	switch {
	case r.Regressed:
		if m, ok := pick(StatusRegression); ok {
			return "current is " + changeWords(m) + " than baseline" + atMetric(m)
		}
		return "current regressed against baseline"
	case r.Noisy:
		return fmt.Sprintf("p50 varies %s between %s (limit %s)", pct(r.Noise), samplesWord(r), pct(r.Options.MaxNoise))
	}
	if m, ok := pick(StatusImprovement); ok {
		return "no regression; current is " + changeWords(m) + " than baseline" + atMetric(m)
	}
	if untested(r) {
		// Nothing could be tested, so "no metric changed by more than 25%"
		// would be false whenever one did.
		return fmt.Sprintf("no regression found, but none could be: %d baseline and %d current %s are too few to test (3 or more a side, 5 or more to reach significance)",
			r.BaselineRuns, r.CurrentRuns, samplesWord(r))
	}
	return fmt.Sprintf("no regression: no gated metric changed by more than %s", pct(r.Options.MaxRegression))
}

// untested reports whether every gated metric had too few runs to test.
func untested(r Report) bool {
	gated := 0
	for _, m := range r.Metrics {
		if !m.Gated {
			continue
		}
		gated++
		if m.Status != StatusTooFewRuns {
			return false
		}
	}
	return gated > 0
}

func samplesWord(r Report) string {
	if r.Mode == ModeInterleaved {
		return "rounds"
	}
	return "runs"
}

// changeWords says how m changed: "22x slower", "15% slower", "2.1x faster",
// "40% less throughput", "1.2 pp more errors".
func changeWords(m Metric) string {
	if m.Name == "errorRate" {
		if m.Delta >= 0 {
			return fmt.Sprintf("failing %.2f pp more often", m.Delta)
		}
		return fmt.Sprintf("failing %.2f pp less often", -m.Delta)
	}
	r := m.Ratio
	if r <= 0 {
		return "different"
	}
	worse := (r > 1) == m.LowerIsBetter
	if m.Unit == "req/s" {
		if r >= 1 {
			return byHowMuch(r) + " more throughput"
		}
		return byHowMuch(1/r) + " less throughput"
	}
	word := "faster"
	if worse {
		word = "slower"
	}
	if r < 1 {
		r = 1 / r
	}
	return byHowMuch(r) + " " + word
}

// byHowMuch is a ratio over 1 as "22x" (2 or more) or "15%".
func byHowMuch(r float64) string {
	if r >= 2 {
		return RatioText(r)
	}
	return fmt.Sprintf("%.0f%%", (r-1)*100)
}

func atMetric(m Metric) string {
	if m.Unit == "req/s" || m.Name == "errorRate" {
		return ""
	}
	return " at " + m.Name
}

func ciCell(m Metric) string {
	if m.CILow == 0 && m.CIHigh == 0 {
		return "-"
	}
	return RatioText(m.CILow) + "-" + RatioText(m.CIHigh)
}

// WriteText writes a plain terminal report (no colour, <= 80 columns).
func WriteText(w io.Writer, r Report) error {
	var b strings.Builder
	fmt.Fprintf(&b, "brench gate  %s: %s\n", resultWord(r), Headline(r))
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
	rows := [][]string{{"metric", "baseline", "current", "ratio", "95% CI", "p*", "result"}}
	for _, m := range r.Metrics {
		rows = append(rows, []string{m.Name, value(m, m.Baseline), value(m, m.Current), ratioCell(m), ciCell(m), FormatP(decisionP(m)), statusWord(m.Status)})
	}
	widths := make([]int, len(rows[0]))
	for _, row := range rows {
		for i, c := range row {
			widths[i] = max(widths[i], len([]rune(c)))
		}
	}
	for _, row := range rows {
		var line strings.Builder
		line.WriteString(" ")
		for i, c := range row {
			pad := strings.Repeat(" ", widths[i]-len([]rune(c)))
			switch {
			case i == 0 || i == len(row)-1:
				line.WriteString(" " + c + pad) // names and words: left
			default:
				line.WriteString("  " + pad + c) // numbers: right
			}
			if i == len(row)-2 {
				line.WriteString(" ")
			}
		}
		b.WriteString(strings.TrimRight(line.String(), " ") + "\n")
	}
	fmt.Fprintf(&b, "  * p is Holm-adjusted across the %d gated metrics\n    (%s); not-gated rows show their own p\n    and cannot fail the gate (gate on them with --metrics).\n",
		len(r.Options.GatedMetrics), strings.Join(r.Options.GatedMetrics, ", "))
	fmt.Fprintf(&b, "\n  %s\n", r.Verdict)
	for _, wn := range r.Warnings {
		fmt.Fprintf(&b, "  warning: %s\n", wn)
	}
	fmt.Fprintf(&b, "  noise: p50 varies %s (limit %s)\n", pct(r.Noise), pct(r.Options.MaxNoise))
	if r.Mode == ModeInterleaved {
		b.WriteString("\n  baseline/current are medians of per-round values; ratio = median of the\n")
		b.WriteString("  per-round ratios current/baseline. A gated metric regresses only if its\n")
		b.WriteString("  adjusted paired Wilcoxon signed-rank p < alpha and the change exceeds the\n  threshold (error rate: percentage points).\n")
	} else {
		b.WriteString("\n  baseline/current are medians of per-run values; ratio = current/baseline.\n")
		b.WriteString("  A gated metric regresses only if its adjusted Mann-Whitney p < alpha and\n  the change exceeds the threshold (error rate: percentage points).\n")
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
	b.WriteString("| Metric | Baseline | Current | Ratio | 95% CI | p | Adjusted p | Result |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---|\n")
	for _, m := range r.Metrics {
		res := statusWord(m.Status)
		if m.Status == StatusRegression {
			res = "**REGRESSION**"
		}
		adj := "-"
		if m.Gated {
			adj = FormatP(m.AdjustedP)
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s | %s |\n",
			m.Name, value(m, m.Baseline), value(m, m.Current), ratioCell(m), ciCell(m), FormatP(m.P), adj, res)
	}
	fmt.Fprintf(&b, "\nGated metrics: %s. Their p-values are Holm-adjusted together, so an unchanged build fails at most %.2g of the time; the other metrics are reported only (gate on them with `--metrics`).\n\n",
		strings.Join(r.Options.GatedMetrics, ", "), r.Options.Alpha)
	for _, wn := range r.Warnings {
		fmt.Fprintf(&b, "> [!WARNING]\n> %s\n\n", mdCell(wn))
	}
	fmt.Fprintf(&b, "Noise: p50 varies %s (limit %s).\n\n", pct(r.Noise), pct(r.Options.MaxNoise))
	b.WriteString("<details><summary>How to read this</summary>\n\n")
	if r.Mode == ModeInterleaved {
		b.WriteString("Both builds ran in the same job, in alternating rounds (baseline, current, then current, baseline), so drift on the runner slows both sides of a round. Baseline and current are medians of per-round values. Ratio is the median of the per-round ratios current / baseline with a bootstrap 95% confidence interval. ")
		b.WriteString("p is a two-sided exact Wilcoxon signed-rank test on the paired rounds; adjusted p applies the Holm–Bonferroni correction across the gated metrics. A metric fails the gate only when the difference is significant and bigger than the threshold. If nothing regressed but the per-round ratios scatter more than the noise limit, the result is \"too noisy to judge\" instead of a pass.\n\n")
		b.WriteString("Per-round values:\n\n")
	} else {
		b.WriteString("Baseline and current are medians of per-run values. Ratio is current / baseline with a bootstrap 95% confidence interval. ")
		b.WriteString("p is a two-sided Mann-Whitney U test on the per-run values; adjusted p applies the Holm–Bonferroni correction across the gated metrics. A metric fails the gate only when the difference is significant and bigger than the threshold, so a single noisy run does not fail a pull request. ")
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

// decisionP is the p the gate decided on: Holm-adjusted for a gated metric,
// the metric's own p otherwise.
func decisionP(m Metric) float64 {
	if m.Gated {
		return m.AdjustedP
	}
	return m.P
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
