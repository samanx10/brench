package mcp

import (
	"fmt"
	"strings"

	"github.com/samanx10/brench/internal/insights"
	"github.com/samanx10/brench/internal/models"
)

// Explanation is a plain-English reading of one report, written so an agent
// can repeat it to a human without misquoting the numbers. The reading is
// internal/insights, the same one the terminal, Markdown, HTML and web
// reports show; this only arranges it for an agent.
type Explanation struct {
	ID       string `json:"id"`
	Headline string `json:"headline"` // method, target and the key numbers
	Verdict  string `json:"verdict"`  // one sentence: the most important finding, or the healthy summary
	Omission string `json:"omissionVerdict"`
	// Trust is high, medium or low: how far the numbers can be relied on.
	Trust    string `json:"trust"`
	TrustWhy string `json:"trustWhy,omitempty"`
	// Findings are the insights findings as sentences, most important first
	// ("critical: ...", "warning: ...", "info: ...").
	Findings []string `json:"findings"`
	// Next are the findings' next steps, most important first, without repeats.
	Next []string `json:"suggestedNextSteps,omitempty"`
	// Insights is the structured reading (id, severity, title, detail, next).
	Insights []insights.Finding `json:"insights"`
	// SLO is the run's slo outcome when it had one.
	SLO *models.SLOResult `json:"slo,omitempty"`
}

// Explain reads a FinalResult with internal/insights.
func Explain(r models.FinalResult) Explanation { return ExplainWith(r, nil) }

// ExplainWith reads a FinalResult with earlier runs from the history, so the
// findings can include the trend finding.
func ExplainWith(r models.FinalResult, history []models.FinalResult) Explanation {
	c := r.Test.Config
	rep := insights.AnalyzeWith(r, insights.Extra{History: history})
	ex := Explanation{ID: r.Test.ID, Verdict: rep.Verdict, Trust: string(rep.Trust), TrustWhy: rep.TrustWhy,
		Insights: rep.Findings, SLO: r.SLO}
	lat := r.Latency
	ex.Headline = fmt.Sprintf("%s %s: %.1f req/s, p50 %s, p99 %s, %.2f%% success over %.0fs",
		c.Method, safeTarget(c.URL), r.Throughput, ms(lat.P50), ms(lat.P99), r.SuccessRate, r.DurationSec)
	if o := r.Omission; o != nil && o.Verdict != "" {
		ex.Omission = o.Verdict
	} else if executorOf(c) == models.ExecutorClosed {
		ex.Omission = "Not corrected: closed-loop runs cannot see queueing delay. Rerun with requestsPerSecond to measure it."
	}
	seen := map[string]bool{}
	for _, f := range rep.Findings {
		line := f.Severity.String() + ": " + strings.TrimSuffix(f.Title, ".") + "."
		if f.Detail != "" {
			line += " " + f.Detail
		}
		ex.Findings = append(ex.Findings, line)
		if f.Next != "" && !seen[f.Next] {
			seen[f.Next] = true
			ex.Next = append(ex.Next, f.Next)
		}
	}
	return ex
}

func ms(v float64) string {
	switch {
	case v >= 1000:
		return fmt.Sprintf("%.2f s", v/1000)
	case v >= 10:
		return fmt.Sprintf("%.0f ms", v)
	default:
		return fmt.Sprintf("%.2f ms", v)
	}
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}
