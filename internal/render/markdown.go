package render

import (
	"fmt"
	"io"
	"strings"

	"github.com/samanx10/brench/internal/insights"
	"github.com/samanx10/brench/internal/models"
)

// mdCell escapes a value for a GitHub-flavoured Markdown table cell.
func mdCell(s string) string {
	s = strings.NewReplacer("|", `\|`, "\n", " ", "\r", " ", "<", "&lt;", ">", "&gt;").Replace(s)
	return strings.TrimSpace(s)
}

// VsMarkdown writes a PR-comment friendly summary of a comparison.
func VsMarkdown(w io.Writer, c models.Comparison) error {
	v := buildVsView(c)
	var b strings.Builder
	fmt.Fprintf(&b, "### brench vs: %s\n\n", mdCell(v.title))
	if v.verdictSentence != "" {
		fmt.Fprintf(&b, "**%s**", mdCell(v.verdictSentence))
		if v.statLine != "" {
			fmt.Fprintf(&b, " (%s)", mdCell(v.statLine))
		}
		b.WriteString("\n\n")
	}
	if rd := insights.ReadComparison(c); rd.Headline != "" {
		fmt.Fprintf(&b, "In short: %s.", mdCell(rd.Headline))
		if rd.Noise != "" {
			fmt.Fprintf(&b, "\n\n> [!NOTE]\n> %s", mdCell(rd.Noise))
		}
		b.WriteString("\n\n")
	}
	if v.roundsLine != "" {
		fmt.Fprintf(&b, "%s.\n\n", mdCell(v.roundsLine))
	}
	if c.Error != "" {
		fmt.Fprintf(&b, "> [!WARNING]\n> %s\n\n", mdCell(c.Error))
	}
	fmt.Fprintf(&b, "| Metric | %s | %s | Ratio B/A | 95%% CI | p | Result |\n|---|--:|--:|--:|--:|--:|---|\n", mdCell(v.labelA), mdCell(v.labelB))
	for _, m := range v.c.Metrics {
		r := readMetric(m)
		res := "no significant difference"
		if r.winner != "" {
			res = mdCell(v.side(r.winner)) + " " + fmtFactor(r.factor) + " " + r.word
		}
		ci := "–"
		if m.CILow > 0 && m.CIHigh > 0 {
			ci = fmtFactor(m.CILow) + "–" + fmtFactor(m.CIHigh)
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s |\n", r.label, fmtMetric(m.A, m.Unit), fmtMetric(m.B, m.Unit), fmtFactor(m.Ratio), ci, strings.TrimPrefix(strings.TrimPrefix(fmtP(m.P), "p = "), "p "), res)
	}
	fmt.Fprintf(&b, "\n<sub>%s", mdCell(v.method))
	if v.env != "" {
		fmt.Fprintf(&b, " · %s", mdCell(v.env))
	} else {
		b.WriteString(" · brench")
	}
	b.WriteString("</sub>\n")
	_, err := io.WriteString(w, b.String())
	return err
}

// LLMMarkdown writes a summary table of an LLM run, one row per concurrency level.
func LLMMarkdown(w io.Writer, l models.LLMRun) error {
	v := buildLLMView(l)
	var b strings.Builder
	fmt.Fprintf(&b, "### brench llm: %s\n\n", mdCell(v.title))
	if v.sub != "" {
		fmt.Fprintf(&b, "`%s`\n\n", strings.ReplaceAll(v.sub, "`", "'"))
	}
	if v.verdict != "" {
		fmt.Fprintf(&b, "**%s**\n\n", mdCell(v.verdict))
	}
	if l.Error != "" {
		fmt.Fprintf(&b, "> [!WARNING]\n> %s\n\n", mdCell(l.Error))
	}
	b.WriteString("| Concurrency | Requests | Failed | TTFT p50 | TTFT p99 | ITL p50 | ITL p99 | Output tok/s |\n|--:|--:|--:|--:|--:|--:|--:|--:|\n")
	for _, lv := range v.levels {
		fmt.Fprintf(&b, "| %d | %s | %s | %s | %s | %s | %s | %s |\n", lv.Concurrency, fmtInt(lv.Requests), fmtInt(lv.Failed), fmtMs(lv.TTFT.P50), fmtMs(lv.TTFT.P99), fmtMs(lv.ITL.P50), fmtMs(lv.ITL.P99), fmtRate(lv.OutputTokensPerSec))
	}
	fmt.Fprintf(&b, "\n<sub>%s", mdCell(v.method))
	if v.env != "" {
		fmt.Fprintf(&b, " · %s", mdCell(v.env))
	} else {
		b.WriteString(" · brench")
	}
	b.WriteString("</sub>\n")
	_, err := io.WriteString(w, b.String())
	return err
}
