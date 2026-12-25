package render

import (
	"fmt"
	"io"
	"strings"

	"github.com/samanx10/brench/internal/insights"
	"github.com/samanx10/brench/internal/models"
)

// severityMark is the Markdown/HTML marker for a finding's severity.
func severityMark(s insights.Severity) string {
	switch s {
	case insights.Critical:
		return "❌"
	case insights.Warning:
		return "⚠️"
	}
	return "ℹ️"
}

// FindingsMarkdown writes the insights of a run as a Markdown section: the
// verdict and trust, then one bullet per finding with its detail and next
// step. It writes nothing when there are no findings.
func FindingsMarkdown(w io.Writer, rep insights.Report) error {
	if len(rep.Findings) == 0 {
		return nil
	}
	var b strings.Builder
	trust := "**Trust: " + string(rep.Trust) + "**"
	if rep.TrustWhy != "" {
		trust += " (" + mdCell(rep.TrustWhy) + ")"
	}
	b.WriteString("#### What this means\n\n")
	if !verdictIsTopTitle(rep) {
		fmt.Fprintf(&b, "%s · ", mdCell(rep.Verdict))
	}
	fmt.Fprintf(&b, "%s\n\n", trust)
	for _, f := range rep.Findings {
		fmt.Fprintf(&b, "- %s **%s**", severityMark(f.Severity), mdCell(f.Title))
		if f.Detail != "" {
			fmt.Fprintf(&b, " %s", mdCell(f.Detail))
		}
		if f.Next != "" {
			fmt.Fprintf(&b, "<br>**Next:** %s", mdCell(f.Next))
		}
		b.WriteString("\n")
	}
	b.WriteString("\n")
	_, err := io.WriteString(w, b.String())
	return err
}

// RunFindingsMarkdown is FindingsMarkdown over insights.Analyze(r).
func RunFindingsMarkdown(w io.Writer, r models.FinalResult) error {
	return FindingsMarkdown(w, insights.Analyze(r))
}

// verdictIsTopTitle reports whether the verdict only repeats the first
// finding's title (it does when that finding is a warning or worse).
func verdictIsTopTitle(rep insights.Report) bool {
	if len(rep.Findings) == 0 {
		return false
	}
	return strings.TrimSuffix(rep.Verdict, ".") == strings.TrimSuffix(rep.Findings[0].Title, ".")
}
