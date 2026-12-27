package server

import (
	"html/template"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/samanx10/brench/internal/insights"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/protowords"
	"github.com/samanx10/brench/internal/slo"
)

// rvInsight is the headline card and the Findings panel of the HTML report,
// both from internal/insights (the terminal and Markdown reports show the
// same findings).
type rvInsight struct {
	Verdict, Key, Trust, TrustWhy, TrustClass, TrustPill string
	Next                                                 template.HTML
	Findings                                             []rvFinding
}

type rvFinding struct {
	Sev, SevLabel string
	Title         string
	Detail, Next  template.HTML
}

func rptInsight(fr models.FinalResult, history []models.FinalResult) *rvInsight {
	rep := insights.AnalyzeWith(fr, insights.Extra{History: history})
	if len(rep.Findings) == 0 {
		return nil
	}
	w := protowords.Of(fr.Test.Config, fr.Environment, fr.Stream)
	in := &rvInsight{Verdict: rep.Verdict, Trust: string(rep.Trust), TrustWhy: rep.TrustWhy, Next: rptCode(rep.Next)}
	switch rep.Trust {
	case insights.TrustLow:
		in.TrustClass, in.TrustPill = "t-low", "fail"
	case insights.TrustMedium:
		in.TrustClass, in.TrustPill = "t-medium", "warn"
	default:
		in.TrustClass, in.TrustPill = "t-high", "pass"
	}
	if m := fr.Metrics; m.TotalRequests > 0 {
		parts := []string{
			rptFmtRate(fr.Throughput) + rptNN + w.Rate,
			"p50 " + rptFmtMs(fr.Latency.P50) + rptNN + "ms",
			"p99 " + rptFmtMs(fr.Latency.P99) + rptNN + "ms",
			rptFmtPct(fr.SuccessRate) + " ok",
			rptFmtInt(m.TotalRequests) + " " + w.Many,
		}
		in.Key = strings.Join(parts, " · ")
	}
	for _, f := range rep.Findings {
		in.Findings = append(in.Findings, rvFinding{Sev: f.Severity.String(), SevLabel: f.Severity.String(),
			Title: f.Title, Detail: rptCode(f.Detail), Next: rptCode(f.Next)})
	}
	return in
}

// rptCode escapes s and turns `backtick spans` into <code>.
func rptCode(s string) template.HTML {
	parts := strings.Split(s, "`")
	if len(parts)%2 == 0 { // unbalanced: no code spans
		return template.HTML(rptFlags(s)) // #nosec: escaped
	}
	var b strings.Builder
	for i, p := range parts {
		if i%2 == 1 {
			b.WriteString("<code>" + template.HTMLEscapeString(p) + "</code>")
		} else {
			b.WriteString(rptFlags(p))
		}
	}
	return template.HTML(b.String()) // #nosec: every part is escaped
}

// rptFlag is a brench flag with an optional value ("--rate 350", "-d 30s").
var rptFlag = regexp.MustCompile(`(^|[\s(])(--[a-z][a-z-]*(?: [0-9]+(?:\.[0-9]+)?[a-z]*)?|-[cdr] [0-9]+(?:\.[0-9]+)?[a-z]*)`)

// rptFlags is HTMLEscapeString that also sets flags in <code>.
func rptFlags(s string) string {
	return rptFlag.ReplaceAllString(template.HTMLEscapeString(s), "$1<code class=\"f\">$2</code>")
}

// rptTip formats one chart value for a hover tooltip, with its unit.
func rptTip(s rptSvgSeries, v float64) string {
	switch {
	case s.Unit == "ms":
		return rptFmtMs(v) + " ms"
	case s.Unit == "workers":
		return strconv.FormatFloat(math.Round(v*10)/10, 'f', -1, 64)
	case s.Int || s.Unit == "":
		return rptFmtThousands(v)
	}
	return rptFmtRate(v) + " " + s.Unit
}

// rvSLO is the slo block (brench run --slo, TestConfig.slo).
type rvSLO struct {
	Pass   bool
	Spec   string
	Checks []rvSLOCheck
}

type rvSLOCheck struct {
	Pass bool
	Line string
}

func rptSLO(s *models.SLOResult) *rvSLO {
	if s == nil || len(s.Checks) == 0 {
		return nil
	}
	out := &rvSLO{Pass: s.Pass, Spec: s.Spec}
	for _, c := range s.Checks {
		out.Checks = append(out.Checks, rvSLOCheck{Pass: c.Pass, Line: slo.Describe(c)})
	}
	return out
}
