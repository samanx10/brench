package render

import (
	"fmt"
	"math"
	"strings"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/protowords"
)

// Badge colours. Green only when an assertion passed (methodology §7).
const (
	BadgeNeutral = "#3651c9"
	BadgeMuted   = "#6b6f78"
	BadgePass    = "#2e7d4f"
	BadgeFail    = "#b8322a"
	badgeLabelBg = "#3a3d45"
)

// Badge renders a shields.io "flat" style badge. textLength pins each text to
// the estimated width, so the badge looks the same whatever font is present.
func Badge(label, message, color string) string {
	label, message = esc(label), esc(message)
	lw := math.Round(verdanaWidth(label)) + 12
	mw := math.Round(verdanaWidth(message)) + 12
	w := lw + mw
	var b strings.Builder
	aria := label + ": " + message
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%g" height="20" role="img" aria-label="%s">`, w, aria)
	fmt.Fprintf(&b, `<title>%s</title>`, aria)
	b.WriteString(`<linearGradient id="s" x2="0" y2="100%"><stop offset="0" stop-color="#bbb" stop-opacity=".1"/><stop offset="1" stop-opacity=".1"/></linearGradient>`)
	fmt.Fprintf(&b, `<clipPath id="r"><rect width="%g" height="20" rx="3" fill="#fff"/></clipPath>`, w)
	fmt.Fprintf(&b, `<g clip-path="url(#r)"><rect width="%g" height="20" fill="%s"/><rect x="%g" width="%g" height="20" fill="%s"/><rect width="%g" height="20" fill="url(#s)"/></g>`, lw, badgeLabelBg, lw, mw, safeColor(color), w)
	b.WriteString(`<g fill="#fff" text-anchor="middle" font-family="Verdana,Geneva,'DejaVu Sans',sans-serif" text-rendering="geometricPrecision" font-size="110">`)
	for _, t := range []struct {
		x, w float64
		s    string
	}{{lw / 2, lw - 12, label}, {lw + mw/2, mw - 12, message}} {
		fmt.Fprintf(&b, `<text aria-hidden="true" x="%g" y="150" fill="#010101" fill-opacity=".3" transform="scale(.1)" textLength="%g">%s</text>`, t.x*10, t.w*10, t.s)
		fmt.Fprintf(&b, `<text x="%g" y="140" transform="scale(.1)" fill="#fff" textLength="%g">%s</text>`, t.x*10, t.w*10, t.s)
	}
	b.WriteString("</g></svg>\n")
	return b.String()
}

// safeColor accepts #rgb/#rrggbb only, so a colour can never break out of its attribute.
func safeColor(c string) string {
	if (len(c) == 4 || len(c) == 7) && c[0] == '#' {
		for _, r := range c[1:] {
			if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
				return BadgeNeutral
			}
		}
		return c
	}
	return BadgeNeutral
}

// verdanaWidth estimates the width of s in Verdana 11px (what shields uses).
func verdanaWidth(s string) float64 {
	// entities from esc count as one character
	for _, e := range []string{"&amp;", "&lt;", "&gt;", "&quot;", "&#39;"} {
		s = strings.ReplaceAll(s, e, "&")
	}
	w := 0.0
	for _, r := range s {
		switch {
		case r == ' ' || r == '.' || r == ',' || r == ':' || r == 'i' || r == 'l' || r == '!' || r == '|' || r == '\'':
			w += 3.9
		case r == 'f' || r == 'j' || r == 'r' || r == 't' || r == '(' || r == ')' || r == '/' || r == '-' || r == 'I':
			w += 4.9
		case r == 'm' || r == 'w' || r == 'M' || r == 'W' || r == '%' || r == '@':
			w += 10.7
		case r >= 'A' && r <= 'Z':
			w += 7.6
		case r >= '0' && r <= '9':
			w += 7.0
		case r == '×' || r == '·':
			w += 6.2
		case r > 0x2E80:
			w += 11
		default:
			w += 6.6
		}
	}
	return w
}

// RunBadge: "brench | p99 12.4 ms @ 4.98k rps". Green only when assertions passed.
func RunBadge(r models.FinalResult) string {
	label, msg, color := RunBadgeText(r)
	return Badge(label, msg, color)
}

// RunBadgeText returns the label, message and colour of a run badge.
func RunBadgeText(r models.FinalResult) (string, string, string) {
	// Assertions and an SLO are both pass/fail gates (brench run exits 1 on
	// either): red when one failed, green only when every gate set passed.
	color := BadgeNeutral
	if r.Assertions != nil || r.SLO != nil {
		color = BadgePass
		if (r.Assertions != nil && !r.Assertions.Passed) || (r.SLO != nil && !r.SLO.Pass) || r.Aborted != nil {
			color = BadgeFail
		}
	}
	if r.Test.Status == models.StatusFailed {
		return "brench", "run failed", BadgeFail
	}
	if r.Latency.Count == 0 && r.Metrics.TotalRequests == 0 {
		return "brench", "no requests measured", BadgeMuted
	}
	n, u := msParts(r.Latency.P99)
	msg := fmt.Sprintf("p99 %s%s @ %s %s", n, u, fmtCompact(r.Throughput), protowords.Of(r.Test.Config, r.Environment, r.Stream).Short)
	if r.SuccessRate < 99.95 {
		msg += " · " + fmtPct(100-r.SuccessRate) + " err"
	}
	return "brench", msg, color
}

// VsBadge: "brench vs | Rust 2.9× faster at p99".
func VsBadge(c models.Comparison) string {
	return Badge(VsBadgeText(c))
}

// VsBadgeText returns the label, message and colour of a comparison badge.
func VsBadgeText(c models.Comparison) (string, string, string) {
	v := buildVsView(c)
	if v.head == nil {
		return "brench vs", "no metrics", BadgeMuted
	}
	h := v.head
	if h.winner == "" {
		return "brench vs", v.labelA + " ≈ " + v.labelB + " at " + h.label, BadgeMuted
	}
	return "brench vs", fit(v.side(h.winner), 11, 140, false) + " " + h.headlineText, BadgeNeutral
}

// LLMBadge: "brench llm | TTFT p50 182 ms · 1.2k tok/s".
func LLMBadge(l models.LLMRun) string {
	return Badge(LLMBadgeText(l))
}

// LLMBadgeText returns the label, message and colour of an LLM run badge.
func LLMBadgeText(l models.LLMRun) (string, string, string) {
	v := buildLLMView(l)
	if v.best == nil {
		return "brench llm", "no levels measured", BadgeMuted
	}
	n, u := msParts(v.first.TTFT.P50)
	return "brench llm", fmt.Sprintf("TTFT p50 %s%s · %s tok/s", n, u, fmtCompact(v.best.OutputTokensPerSec)), BadgeNeutral
}
