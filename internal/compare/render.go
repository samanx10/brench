package compare

import (
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/samanx10/brench/internal/models"
)

// TextOptions control the terminal report.
type TextOptions struct {
	Color       bool
	Interrupted bool
}

const (
	ansiBold  = "\x1b[1m"
	ansiDim   = "\x1b[2m"
	ansiGreen = "\x1b[32m"
	ansiCyan  = "\x1b[36m"
	ansiReset = "\x1b[0m"
)

// RenderText writes the side-by-side terminal report. Plain lines stay within
// 80 columns.
func RenderText(w io.Writer, c models.Comparison, o TextOptions) {
	paint := func(code, s string) string {
		if !o.Color {
			return s
		}
		return code + s + ansiReset
	}
	la, lb := clip(c.A.Label, 12), clip(c.B.Label, 12)
	fmt.Fprintln(w)
	fmt.Fprintf(w, "  %s  %s vs %s\n", paint(ansiBold, "brench vs"), la, lb)
	for _, line := range wrap(Method(c.Config), 74) {
		fmt.Fprintln(w, "  "+paint(ansiDim, line))
	}
	fmt.Fprintf(w, "    A  %-12s  %s\n", la, clip(c.Config.TargetA, 60))
	fmt.Fprintf(w, "    B  %-12s  %s\n", lb, clip(c.Config.TargetB, 60))
	fmt.Fprintln(w)
	status := c.Status
	if o.Interrupted {
		status += " (interrupted: finished rounds only)"
	}
	fmt.Fprintf(w, "  Result   %s\n", status)
	for i, line := range wrap(c.Verdict, 68) {
		head := "  Verdict  "
		if i > 0 {
			head = "           "
		}
		fmt.Fprintln(w, head+paint(ansiBold, line))
	}
	fmt.Fprintln(w)

	// Side-by-side table.
	fmt.Fprintf(w, "  %-10s %11s %11s %7s %15s %9s  %s\n", "metric", la, lb, "B/A", "95% CI", "p", "better")
	for _, m := range c.Metrics {
		better := "-"
		if m.Significant {
			better = paint(ansiGreen, clip(map[string]string{"a": c.A.Label, "b": c.B.Label}[m.Better], 12))
		}
		fmt.Fprintf(w, "  %-10s %11s %11s %7s %15s %9s  %s\n",
			displayName(m.Name), fmtValue(m.A, m.Unit), fmtValue(m.B, m.Unit), fmtX(m.Ratio),
			ciText(m), pText(m.P), better)
	}
	fmt.Fprintln(w, paint(ansiDim, "  B/A is the median of per-round values; better needs p < alpha and a change"))
	fmt.Fprintln(w, paint(ansiDim, fmt.Sprintf("  above %s. Values are all rounds merged.", pct(c.Config.MinChange))))
	fmt.Fprintln(w)

	// Ratio bars: each pair scaled to the larger value.
	fmt.Fprintln(w, "  Side by side                                   longer bar = larger value")
	for _, name := range []string{"p50", "p99", "throughput"} {
		m, ok := metricByName(c.Metrics, name)
		if !ok {
			continue
		}
		top := math.Max(m.A, m.B)
		fmt.Fprintf(w, "    %-10s A %s %s\n", displayName(m.Name), paint(ansiCyan, bar(m.A, top, 30)), fmtValue(m.A, m.Unit))
		fmt.Fprintf(w, "    %-10s B %s %s\n", "", paint(ansiCyan, bar(m.B, top, 30)), fmtValue(m.B, m.Unit))
	}
	fmt.Fprintln(w)

	// Per-round summaries, in run order.
	if len(c.A.Rounds) > 0 || len(c.B.Rounds) > 0 {
		fmt.Fprintf(w, "  Rounds   %-5s %10s %10s %11s %11s\n", "order", "p99 A", "p99 B", "req/s A", "req/s B")
		n := max(len(c.A.Rounds), len(c.B.Rounds))
		for i := 0; i < n; i++ {
			order := "A,B"
			if i%2 == 1 {
				order = "B,A"
			}
			fmt.Fprintf(w, "  %5d    %-5s %10s %10s %11s %11s\n", i+1, order,
				roundVal(c.A.Rounds, i, func(r models.RoundResult) string { return fmtValue(r.Latency.P99, "ms") }),
				roundVal(c.B.Rounds, i, func(r models.RoundResult) string { return fmtValue(r.Latency.P99, "ms") }),
				roundVal(c.A.Rounds, i, func(r models.RoundResult) string { return fmtValue(r.Throughput, "req/s") }),
				roundVal(c.B.Rounds, i, func(r models.RoundResult) string { return fmtValue(r.Throughput, "req/s") }))
		}
		fmt.Fprintln(w)
	}
	reqA, reqB := c.A.Result.Metrics.TotalRequests, c.B.Result.Metrics.TotalRequests
	fmt.Fprintf(w, "  Requests  A %s · B %s", commas(reqA), commas(reqB))
	if d := c.A.Result.Metrics.DroppedIterations + c.B.Result.Metrics.DroppedIterations; d > 0 {
		fmt.Fprintf(w, " · %s dropped", commas(d))
	}
	fmt.Fprintln(w)
	if e := c.Environment; e != nil {
		env := fmt.Sprintf("brench %s · %s · %s/%s · %d CPUs · both sides measured from this machine", e.BrenchVersion, e.GoVersion, e.OS, e.Arch, e.CPUs)
		for _, line := range wrap(env, 76) {
			fmt.Fprintln(w, "  "+paint(ansiDim, line))
		}
	}
	fmt.Fprintf(w, "  vs %s\n", c.ID)
}

// QuietLine is the one-line summary for --quiet.
func QuietLine(c models.Comparison) string {
	return fmt.Sprintf("brench vs: %s [%s]", c.Verdict, c.Status)
}

// Method describes how the comparison ran, in one line.
func Method(cfg models.VsConfig) string {
	b := cfg.Base
	var load string
	switch {
	case b.Executor == models.ExecutorConstantRate || (b.Executor == "" && b.RequestsPerSecond > 0):
		load = fmt.Sprintf("fixed rate %s req/s", commas(int64(b.RequestsPerSecond)))
	case b.RequestsPerSecond > 0:
		load = fmt.Sprintf("%d connections, throttled to %s req/s", b.Workers, commas(int64(b.RequestsPerSecond)))
	default:
		load = fmt.Sprintf("%d connections (closed loop)", b.Workers)
	}
	s := fmt.Sprintf("%s · %d rounds x %ds per side, interleaved A,B,B,A", load, cfg.Rounds, cfg.RoundSeconds)
	if b.WarmupSeconds > 0 {
		s += fmt.Sprintf(" · %ds warmup per side", b.WarmupSeconds)
	}
	return s
}

// WriteMarkdown writes a GitHub-flavoured summary for a PR comment.
func WriteMarkdown(w io.Writer, c models.Comparison) error {
	var b strings.Builder
	fmt.Fprintf(&b, "### brench vs: %s vs %s\n\n", mdEscape(c.A.Label), mdEscape(c.B.Label))
	fmt.Fprintf(&b, "**%s**\n\n", mdEscape(c.Verdict))
	fmt.Fprintf(&b, "A: `%s` · B: `%s`  \n", mdCode(c.Config.TargetA), mdCode(c.Config.TargetB))
	fmt.Fprintf(&b, "%s\n\n", mdEscape(Method(c.Config)))
	fmt.Fprintf(&b, "| Metric | %s | %s | B/A | 95%% CI | p | Better |\n", mdEscape(c.A.Label), mdEscape(c.B.Label))
	b.WriteString("|---|---:|---:|---:|---:|---:|---|\n")
	labels := map[string]string{"a": c.A.Label, "b": c.B.Label}
	for _, m := range c.Metrics {
		better := "no significant difference"
		if m.Significant {
			better = "**" + mdEscape(labels[m.Better]) + "**"
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s |\n", displayName(m.Name),
			fmtValue(m.A, m.Unit), fmtValue(m.B, m.Unit), fmtX(m.Ratio), ciText(m), pText(m.P), better)
	}
	b.WriteString("\nB/A is the median of per-round values with a bootstrap 95% CI; p is a two-sided Mann–Whitney U test over rounds. ")
	fmt.Fprintf(&b, "A difference counts when p < %g and the change is above %s.\n\n", c.Config.Alpha, pct(c.Config.MinChange))
	b.WriteString("<details><summary>Per-round results</summary>\n\n")
	b.WriteString("| Round | Order | p99 A | p99 B | req/s A | req/s B |\n|---:|---|---:|---:|---:|---:|\n")
	n := max(len(c.A.Rounds), len(c.B.Rounds))
	for i := 0; i < n; i++ {
		order := "A, B"
		if i%2 == 1 {
			order = "B, A"
		}
		fmt.Fprintf(&b, "| %d | %s | %s | %s | %s | %s |\n", i+1, order,
			roundVal(c.A.Rounds, i, func(r models.RoundResult) string { return fmtValue(r.Latency.P99, "ms") }),
			roundVal(c.B.Rounds, i, func(r models.RoundResult) string { return fmtValue(r.Latency.P99, "ms") }),
			roundVal(c.A.Rounds, i, func(r models.RoundResult) string { return fmtValue(r.Throughput, "req/s") }),
			roundVal(c.B.Rounds, i, func(r models.RoundResult) string { return fmtValue(r.Throughput, "req/s") }))
	}
	b.WriteString("\n</details>\n\n")
	sub := "status " + c.Status
	if e := c.Environment; e != nil {
		sub += fmt.Sprintf(" · brench %s · %s · %s/%s · %d CPUs", e.BrenchVersion, e.GoVersion, e.OS, e.Arch, e.CPUs)
	}
	fmt.Fprintf(&b, "<sub>%s</sub>\n", mdEscape(sub))
	_, err := io.WriteString(w, b.String())
	return err
}

func ciText(m models.VsMetric) string {
	if m.Ratio == 0 {
		return "n/a"
	}
	return fmtX(m.CILow) + "–" + fmtX(m.CIHigh)
}

func pText(p float64) string {
	if p < 0.001 {
		return "<0.001"
	}
	return fmt.Sprintf("%.3f", p)
}

func pct(f float64) string {
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.2f", f*100), "0"), ".") + "%"
}

// fmtValue formats a metric value with its unit.
func fmtValue(v float64, unit string) string {
	switch unit {
	case "ms":
		switch {
		case v >= 100:
			return fmt.Sprintf("%.0f ms", v)
		case v >= 10:
			return fmt.Sprintf("%.1f ms", v)
		case v >= 1:
			return fmt.Sprintf("%.2f ms", v)
		default:
			return fmt.Sprintf("%.3f ms", v)
		}
	case "req/s":
		if v >= 1000 {
			return commas(int64(math.Round(v))) + "/s"
		}
		return fmt.Sprintf("%.1f/s", v)
	case "%":
		return fmt.Sprintf("%.2f%%", v)
	}
	return fmt.Sprintf("%g %s", v, unit)
}

func roundVal(rs []models.RoundResult, i int, f func(models.RoundResult) string) string {
	if i >= len(rs) {
		return "-"
	}
	return f(rs[i])
}

func bar(v, top float64, width int) string {
	n := 0
	if top > 0 {
		n = int(math.Round(v / top * float64(width)))
	}
	if v > 0 && n == 0 {
		n = 1
	}
	return strings.Repeat("█", n) + strings.Repeat("░", width-n)
}

func commas(n int64) string {
	s := fmt.Sprintf("%d", n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var out []byte
	for i := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, s[i])
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func wrap(s string, width int) []string {
	var lines []string
	line := ""
	for _, word := range strings.Fields(s) {
		if line != "" && len([]rune(line))+1+len([]rune(word)) > width {
			lines = append(lines, line)
			line = word
			continue
		}
		if line != "" {
			line += " "
		}
		line += word
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}

var mdReplacer = strings.NewReplacer("|", "\\|", "<", "&lt;", ">", "&gt;", "*", "\\*", "_", "\\_", "`", "\\`", "[", "\\[", "]", "\\]")

func mdEscape(s string) string { return mdReplacer.Replace(s) }

func mdCode(s string) string { return strings.ReplaceAll(s, "`", "'") }
