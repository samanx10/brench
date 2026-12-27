package cli

import (
	"regexp"
	"strings"

	"github.com/samanx10/brench/internal/insights"
	"github.com/samanx10/brench/internal/models"
	share "github.com/samanx10/brench/internal/render"
)

// findings writes the "What this means" list into the Markdown summary.
func (m *mdWriter) findings(r models.FinalResult) {
	_ = share.FindingsMarkdown(m.b, insights.AnalyzeWith(r, insights.Extra{History: m.history}))
}

// insightsShown is how many findings the terminal report lists.
const insightsShown = 3

// meaning prints the "What this means" block: the top findings from
// internal/insights, one line each, and the most important next step.
func (p *printer) meaning(r models.FinalResult, history []models.FinalResult) {
	rep := insights.AnalyzeWith(r, insights.Extra{History: history})
	if len(rep.Findings) == 0 {
		return
	}
	trust := "trust: " + string(rep.Trust)
	if rep.TrustWhy != "" {
		trust += " (" + rep.TrustWhy + ")"
	}
	color := p.s.green
	switch rep.Trust {
	case insights.TrustLow:
		color = p.s.red
	case insights.TrustMedium:
		color = p.s.yellow
	}
	p.blank()
	gap := p.tw - width("What this means") - width(trust)
	if gap < 2 {
		gap = 2
	}
	p.line("%s%s%s", p.s.head("What this means"), padRight("", gap), color(trust))
	shown := make([]insights.Finding, 0, len(rep.Findings))
	for _, f := range rep.Findings {
		// the Coordinated omission section just above already says this
		if f.ID != "closed-loop" {
			shown = append(shown, f)
		}
	}
	if len(shown) > insightsShown {
		shown = shown[:insightsShown]
	}
	for _, f := range shown {
		mark, paint := "·", p.s.dim
		switch f.Severity {
		case insights.Critical:
			mark, paint = "✗", p.s.red
		case insights.Warning:
			mark, paint = "!", p.s.yellow
		}
		for i, l := range wrapKeep(f.Title, p.tw-4) {
			if i == 0 {
				p.line("  %s %s", paint(mark), l)
			} else {
				p.line("    %s", l)
			}
		}
	}
	if rep.Next != "" {
		for i, l := range wrapKeep(rep.Next, p.tw-8) {
			if i == 0 {
				p.line("  %s %s", p.s.bold("Next:"), l)
			} else {
				p.line("        %s", l)
			}
		}
	}
}

// numUnit is a number followed by its unit; wrapKeep never splits the two.
var numUnit = regexp.MustCompile(`(\d) (ms|s|req/s|msg/s|calls/s|handshakes/s|round trips/s|x)\b`)

// wrapKeep wraps like wrapText but keeps "486 ms" on one line.
func wrapKeep(s string, n int) []string {
	const glue = "\x00"
	glued := numUnit.ReplaceAllStringFunc(s, func(m string) string { return strings.ReplaceAll(m, " ", glue) })
	lines := wrapText(glued, n)
	for i := range lines {
		lines[i] = strings.ReplaceAll(lines[i], glue, " ")
	}
	return lines
}
