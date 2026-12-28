package render

import (
	"fmt"
	"sort"
	"strings"

	"github.com/samanx10/brench/internal/models"
)

// The counts behind some failures and requests, in one line each, for every
// report that shows checks, steps or errors (terminal, Markdown, JUnit,
// HTML; the web report has the same lines in report.js). The findings say
// what to do about them; these say which check, step or count it was.

// CheckNote says why some of a check's failures failed: on a body cut at
// MAX_RESPONSE_BODY_BYTES, or because its template failed. "" when neither.
func CheckNote(c models.CheckStat) string {
	var why []string
	if c.Cut > 0 {
		why = append(why, fmt.Sprintf("%s read a body cut at MAX_RESPONSE_BODY_BYTES", fmtInt(c.Cut)))
	}
	if c.TemplateErrors > 0 {
		why = append(why, fmt.Sprintf("%s failed because the check's template failed", fmtInt(c.TemplateErrors)))
	}
	if len(why) == 0 {
		return ""
	}
	return fmt.Sprintf("%s: of %s %s, %s", checkName(c), fmtInt(c.Fails), plural(c.Fails, "failure", "failures"), strings.Join(why, "; "))
}

// CheckNotes is CheckNote for every check that has one.
func CheckNotes(cs []models.CheckStat) []string {
	var out []string
	for _, c := range cs {
		if n := CheckNote(c); n != "" {
			out = append(out, n)
		}
	}
	return out
}

func checkName(c models.CheckStat) string {
	if c.Step != "" {
		return c.Step + ": " + c.Name
	}
	return c.Name
}

// ExtractNotes says, per step and variable, how many responses an extract
// found nothing in, and what the requests using it sent: "<no value>" in a
// sequence scenario, an earlier response's value in a weighted one.
func ExtractNotes(steps []models.StepStats, mode string) []string {
	sent := `"<no value>"`
	if mode != models.ScenarioSequence {
		sent = `"<no value>" or an earlier response's value`
	}
	var out []string
	for _, st := range steps {
		names := make([]string, 0, len(st.ExtractMisses))
		for k, n := range st.ExtractMisses {
			if n > 0 {
				names = append(names, k)
			}
		}
		sort.Strings(names)
		for _, k := range names {
			n := st.ExtractMisses[k]
			out = append(out, fmt.Sprintf("%s: extract %s found nothing in %s of %s %s; requests using it sent %s",
				st.Name, k, fmtInt(n), fmtInt(st.Requests), plural(st.Requests, "response", "responses"), sent))
		}
	}
	return out
}

// ResentNote says how many requests were sent a second time after a
// kept-alive connection failed under them (FinalResult.Resent), or "".
func ResentNote(r models.FinalResult) string {
	n := r.Resent
	if n <= 0 {
		return ""
	}
	return fmt.Sprintf("%s %s sent twice: a kept-alive connection failed under %s, so brench sent %s again on a new one; only the second answer is counted",
		fmtInt(n), plural(n, "request was", "requests were"), plural(n, "it", "them"), plural(n, "it", "them"))
}

func plural(n int64, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// MarkdownNotes writes notes as a Markdown list, escaped for GitHub
// ("<no value>" would otherwise be read as an HTML tag and vanish).
func MarkdownNotes(ns []string) string {
	var b strings.Builder
	for _, n := range ns {
		b.WriteString("- ⚠️ " + mdCell(n) + "\n")
	}
	return b.String()
}
