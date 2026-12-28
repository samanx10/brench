package compare

import (
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/samanx10/brench/internal/insights"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/stats"
)

// TextOptions control the terminal report.
type TextOptions struct {
	Color       bool
	Interrupted bool
	Width       int // terminal columns; 0 means 80. Wider terminals get wider label columns.
}

const (
	ansiBold  = "\x1b[1m"
	ansiDim   = "\x1b[2m"
	ansiGreen = "\x1b[32m"
	ansiCyan  = "\x1b[36m"
	ansiReset = "\x1b[0m"
)

// RenderText writes the side-by-side terminal report. Plain table lines stay
// within o.Width columns (80 when unset); padding counts runes, not bytes, so
// "0.32x–0.36x" lines up with the header.
func RenderText(w io.Writer, c models.Comparison, o TextOptions) {
	paint := func(code, s string) string {
		if !o.Color {
			return s
		}
		return code + s + ansiReset
	}
	width := o.Width
	if width <= 0 {
		width = 80
	}
	// The metric table is 50 fixed columns plus two value columns (as wide as
	// the side labels, 11 at least) and the "better" column.
	const tableFixed = 50
	// Below 76 columns (a 60-column terminal) the table drops the 95% CI and
	// p columns (the Markdown and HTML reports keep them) and the round
	// table narrows, so every row still fits.
	narrow := width < 76
	tableW := tableFixed
	if narrow {
		tableW = 26
	}
	vw := max(11, min(max(runeLen(c.A.Label), runeLen(c.B.Label)), (width-tableW)/3))
	bw := max(6, width-tableW-2*vw)
	la, lb := clip(c.A.Label, vw), clip(c.B.Label, vw)
	fmt.Fprintln(w)
	fmt.Fprintf(w, "  %s  %s vs %s\n", paint(ansiBold, "brench vs"), la, lb)
	for _, line := range wrap(Method(c.Config), min(74, width-4)) {
		fmt.Fprintln(w, "  "+paint(ansiDim, line))
	}
	fa, fb := clip(c.A.Label, max(12, width/3)), clip(c.B.Label, max(12, width/3))
	lw := max(12, runeLen(fa), runeLen(fb))
	tw := max(20, width-9-lw)
	fmt.Fprintf(w, "    A  %s  %s\n", padR(fa, lw), clip(c.Config.TargetA, tw))
	fmt.Fprintf(w, "    B  %s  %s\n", padR(fb, lw), clip(c.Config.TargetB, tw))
	fmt.Fprintln(w)
	status := c.Status
	if o.Interrupted {
		status += " (interrupted: finished rounds only)"
	}
	fmt.Fprintf(w, "  Result    %s\n", status)
	prose := min(67, width-13)
	const cont = "            "
	for i, line := range wrap(c.Verdict, prose) {
		head := "  Verdict   "
		if i > 0 {
			head = cont
		}
		fmt.Fprintln(w, head+paint(ansiBold, line))
	}
	// The practical reading: by how much, in the metric's unit, and how sure.
	rd := insights.ReadComparison(c)
	for i, line := range wrap(rd.Headline, prose) {
		head := "  In short: "
		if i > 0 {
			head = cont
		}
		fmt.Fprintln(w, head+line)
	}
	for i, line := range wrap(rd.Noise, prose) {
		head := "  Noise     "
		if i > 0 {
			head = cont
		}
		fmt.Fprintln(w, head+paint(ansiDim, line))
	}
	for i, line := range wrap(LooksLine(c.Sequential, c.Config.Alpha), prose) {
		head := "  Looks    "
		if i > 0 {
			head = "           "
		}
		fmt.Fprintln(w, head+paint(ansiDim, line))
	}
	fmt.Fprintln(w)

	// Side-by-side table. A side that sent no requests has no metrics: n/a.
	emptyA, emptyB := noRequests(c.A), noRequests(c.B)
	row := func(name, a, b, ratio, ci, p, better string) {
		if narrow {
			fmt.Fprintf(w, "  %s %s %s %s  %s\n", padR(name, 10), padL(a, vw), padL(b, vw), padL(ratio, 7), better)
			return
		}
		fmt.Fprintf(w, "  %s %s %s %s %s %s  %s\n", padR(name, 10), padL(a, vw), padL(b, vw), padL(ratio, 7), padL(ci, 15), padL(p, 9), better)
	}
	// The ratio column names the sides when they fit ("pr/main"), so
	// nobody has to map A and B back to labels.
	ratioHead := "B/A"
	if h := c.B.Label + "/" + c.A.Label; runeLen(h) <= 7 && c.A.Label != "" && c.B.Label != "" {
		ratioHead = h
	}
	row("metric", la, lb, ratioHead, "95% CI", "p", "better")
	for _, m := range c.Metrics {
		better := "-"
		if m.Significant {
			better = paint(ansiGreen, clip(map[string]string{"a": c.A.Label, "b": c.B.Label}[m.Better], bw))
		}
		row(displayName(m.Name), sideValue(m.A, m.Unit, emptyA), sideValue(m.B, m.Unit, emptyB), ratioText(m, emptyA || emptyB),
			ciText(m), pTextFor(m.P, emptyA || emptyB), better)
	}
	note := fmt.Sprintf("%s is the median of per-round values; better needs p < alpha and a change above %s. Values are all rounds merged.", ratioHead, pct(c.Config.MinChange))
	if narrow {
		note += " The 95% CI and p columns need 76 columns; --md shows them too."
	}
	for _, line := range wrap(note, min(76, width-2)) {
		fmt.Fprintln(w, paint(ansiDim, "  "+line))
	}
	fmt.Fprintln(w)

	// Ratio bars: each pair scaled to the larger value.
	if narrow {
		fmt.Fprintln(w, "  Side by side (longer bar = larger value)")
	} else {
		fmt.Fprintln(w, "  Side by side                                   longer bar = larger value")
	}
	for _, name := range []string{"p50", "p99", "throughput"} {
		m, ok := metricByName(c.Metrics, name)
		if !ok {
			continue
		}
		va, vb := m.A, m.B
		if emptyA {
			va = 0
		}
		if emptyB {
			vb = 0
		}
		top := math.Max(va, vb)
		fmt.Fprintf(w, "    %-10s A %s %s\n", displayName(m.Name), paint(ansiCyan, bar(va, top, 30)), sideValue(m.A, m.Unit, emptyA))
		fmt.Fprintf(w, "    %-10s B %s %s\n", "", paint(ansiCyan, bar(vb, top, 30)), sideValue(m.B, m.Unit, emptyB))
	}
	fmt.Fprintln(w)

	// Per-round summaries, in run order. A round only one side finished
	// (an interrupted run) is marked partial and is not compared.
	if len(c.A.Rounds) > 0 || len(c.B.Rounds) > 0 {
		rowFmt, headFmt := "  %5d    %-5s %10s %10s %11s %11s%s\n", "  Rounds   %-5s %10s %10s %11s %11s\n"
		if narrow {
			rowFmt, headFmt = "  %5d  %-5s %9s %9s %9s %9s%s\n", "  Round  %-5s %9s %9s %9s %9s\n"
		}
		fmt.Fprintf(w, headFmt, "order", "p99 A", "p99 B", "req/s A", "req/s B")
		n := max(len(c.A.Rounds), len(c.B.Rounds))
		for i := 0; i < n; i++ {
			order := "A,B"
			if i%2 == 1 {
				order = "B,A"
			}
			fmt.Fprintf(w, rowFmt, i+1, order,
				roundVal(c.A.Rounds, i, func(r models.RoundResult) string { return fmtValue(r.Latency.P99, "ms") }),
				roundVal(c.B.Rounds, i, func(r models.RoundResult) string { return fmtValue(r.Latency.P99, "ms") }),
				roundVal(c.A.Rounds, i, func(r models.RoundResult) string { return fmtValue(r.Throughput, "req/s") }),
				roundVal(c.B.Rounds, i, func(r models.RoundResult) string { return fmtValue(r.Throughput, "req/s") }),
				partialNote(c, i))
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
		if e.InsecureTLS {
			env += " · certificate checks were off (-k): trust the CA with --cacert for numbers you will quote"
		}
		for _, line := range wrap(env, min(76, width-2)) {
			fmt.Fprintln(w, "  "+paint(ansiDim, line))
		}
	}
	fmt.Fprintf(w, "  id %s\n", c.ID)
}

// LooksLine describes a sequential comparison's looks in one line, "" for a
// fixed number of rounds: "2 of 5 (12 of up to 30 rounds per side); p99
// tested at alpha 0.011 at this look, ...".
func LooksLine(q *models.VsSequential, alpha float64) string {
	if q == nil {
		return ""
	}
	return fmt.Sprintf("%d of %d (%d of up to %d rounds per side); p99 tested at alpha %s at this look, so peeking keeps the false-positive rate at %g or below (Pocock-type alpha spending)",
		q.Looks, q.LooksPlanned, q.RoundsUsed, q.MaxRounds, fmtAlpha(q.NominalAlpha), alpha)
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
		load = fmt.Sprintf("%s, throttled to %s req/s", connsText(b.Workers), commas(int64(b.RequestsPerSecond)))
	default:
		load = connsText(b.Workers) + " (closed loop)"
	}
	s := fmt.Sprintf("%s · %d rounds x %ds per side, interleaved A,B,B,A", load, cfg.Rounds, cfg.RoundSeconds)
	if cfg.UntilConfident {
		s = fmt.Sprintf("%s · up to %d rounds x %ds per side, interleaved A,B,B,A · a look every %d rounds, stops when p99 is clear", load, PlannedRounds(cfg), cfg.RoundSeconds, cfg.Rounds)
	}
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
	if rd := insights.ReadComparison(c); rd.Headline != "" {
		fmt.Fprintf(&b, "In short: %s.", mdEscape(rd.Headline))
		if rd.Noise != "" {
			fmt.Fprintf(&b, " %s", mdEscape(rd.Noise))
		}
		b.WriteString("\n\n")
	}
	if l := LooksLine(c.Sequential, c.Config.Alpha); l != "" {
		fmt.Fprintf(&b, "Looks: %s\n\n", mdEscape(l))
	}
	fmt.Fprintf(&b, "A: `%s` · B: `%s`  \n", mdCode(c.Config.TargetA), mdCode(c.Config.TargetB))
	fmt.Fprintf(&b, "%s\n\n", mdEscape(Method(c.Config)))
	fmt.Fprintf(&b, "| Metric | %s | %s | B/A | 95%% CI | p | Better |\n", mdEscape(c.A.Label), mdEscape(c.B.Label))
	b.WriteString("|---|---:|---:|---:|---:|---:|---|\n")
	labels := map[string]string{"a": c.A.Label, "b": c.B.Label}
	emptyA, emptyB := noRequests(c.A), noRequests(c.B)
	for _, m := range c.Metrics {
		better := "no significant difference"
		if m.Significant {
			better = "**" + mdEscape(labels[m.Better]) + "**"
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s |\n", displayName(m.Name),
			sideValue(m.A, m.Unit, emptyA), sideValue(m.B, m.Unit, emptyB), ratioText(m, emptyA || emptyB), ciText(m), pTextFor(m.P, emptyA || emptyB), better)
	}
	b.WriteString("\nB/A is the median of per-round values with a bootstrap 95% CI; p is a two-sided Mann–Whitney U test over rounds. ")
	alpha := c.Config.Alpha
	if q := c.Sequential; q != nil {
		alpha = q.NominalAlpha // the last look's share of alpha
	}
	fmt.Fprintf(&b, "A difference counts when p < %g and the change is above %s.\n\n", alpha, pct(c.Config.MinChange))
	b.WriteString("<details><summary>Per-round results</summary>\n\n")
	b.WriteString("| Round | Order | p99 A | p99 B | req/s A | req/s B |\n|---:|---|---:|---:|---:|---:|\n")
	n := max(len(c.A.Rounds), len(c.B.Rounds))
	for i := 0; i < n; i++ {
		order := "A, B"
		if i%2 == 1 {
			order = "B, A"
		}
		if p := partialNote(c, i); p != "" {
			order += " (" + strings.TrimSpace(p) + ")"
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
		if e.InsecureTLS {
			sub += " · certificate checks were off (-k)"
		}
	}
	fmt.Fprintf(&b, "<sub>%s</sub>\n", mdEscape(sub))
	_, err := io.WriteString(w, b.String())
	return err
}

// noRequests reports whether a side sent no requests at all (for example a
// vs interrupted before that side's first round finished). Its merged
// metrics are not measurements, so they are shown as n/a.
func noRequests(s models.VsSide) bool { return s.Result.Metrics.TotalRequests == 0 }

// sideValue is fmtValue, or n/a for a side without requests.
func sideValue(v float64, unit string, empty bool) string {
	if empty {
		return "n/a"
	}
	return fmtValue(v, unit)
}

func ratioText(m models.VsMetric, empty bool) string {
	if empty {
		return "n/a"
	}
	return fmtX(m.Ratio)
}

// partialNote marks round i (0-based) when only one side finished it.
func partialNote(c models.Comparison, i int) string {
	a, b := i < len(c.A.Rounds), i < len(c.B.Rounds)
	switch {
	case a && !b:
		return "  partial: A only"
	case b && !a:
		return "  partial: B only"
	}
	return ""
}

func pTextFor(p float64, empty bool) string {
	if empty {
		return "n/a"
	}
	return pText(p)
}

func ciText(m models.VsMetric) string {
	if m.Ratio == 0 {
		return "n/a"
	}
	return fmtX(m.CILow) + "–" + fmtX(m.CIHigh)
}

func pText(p float64) string {
	return strings.ReplaceAll(stats.FormatP(p), " ", "")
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

func runeLen(s string) int { return len([]rune(s)) }

// padL and padR pad to n runes (fmt's %10s counts bytes, so "–" and "…"
// would come out short).
func padL(s string, n int) string { return strings.Repeat(" ", max(0, n-runeLen(s))) + s }
func padR(s string, n int) string { return s + strings.Repeat(" ", max(0, n-runeLen(s))) }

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

// connsText is "1 connection" or "10 connections".
func connsText(n int) string {
	if n == 1 {
		return "1 connection"
	}
	return fmt.Sprintf("%d connections", n)
}
