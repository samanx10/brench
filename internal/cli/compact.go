package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/samanx10/brench/internal/baseline"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/trend"
)

// previousBaseline compares this run with a.prevRun (brench again, --watch)
// when the user gave no --baseline.
func (a *App) previousBaseline() *runBaseline {
	if a.prevRun == nil {
		return nil
	}
	return &runBaseline{path: "run " + trend.ShortID(a.prevRun.Test.ID), runs: []models.FinalResult{*a.prevRun}}
}

// printCompact is --watch's result: one summary line and the change against
// the previous run as a small table.
func (a *App) printCompact(w io.Writer, r models.FinalResult, color bool) {
	s := style{on: color}
	fmt.Fprintln(w, quietLine(r))
	if r.Baseline == nil {
		return
	}
	fmt.Fprintf(w, "  change vs %s (%s confidence):\n", r.Baseline.Source, r.Baseline.Confidence)
	writeDiffRows(w, s, *r.Baseline, "before", "now")
	// the other notes are the long confidence explanations brench diff
	// prints; a change of load (an edited config between two --watch runs)
	// makes every number above incomparable, so that one is always said
	for _, n := range r.Baseline.Notes {
		if strings.Contains(n, "different load") {
			a.printWrapped(w, "  note: "+n)
		}
	}
}

// writeDiffRows writes a comparison as an aligned table: metric, the two
// values, the change and its test.
func writeDiffRows(w io.Writer, s style, cmp models.BaselineComparison, before, after string) {
	rows := baseline.Rows(cmp)
	wb, wa := max(width(before), 6), max(width(after), 6)
	for _, r := range rows {
		wb, wa = max(wb, width(r.Baseline)), max(wa, width(r.Current))
	}
	fmt.Fprintln(w, s.dim("    "+padRight("metric", 10)+"  "+padLeft(before, wb)+"  "+padLeft(after, wa)+"  "+padLeft("change", 8)+"  test"))
	for i, r := range rows {
		line := "    " + padRight(r.Metric, 10) + "  " + padLeft(r.Baseline, wb) + "  " + padLeft(r.Current, wa) + "  " + padLeft(r.Change, 8) + "  "
		test := r.Test
		m := cmp.Metrics[i]
		switch m.Status {
		case baseline.StatusRegression, baseline.StatusWorse:
			fmt.Fprintln(w, s.red(line+test))
		case baseline.StatusBetter:
			fmt.Fprintln(w, s.green(line+test))
		default:
			fmt.Fprintln(w, line+s.dim(test))
		}
	}
}

// diffMarkdown writes a comparison as a Markdown table.
func diffMarkdown(w io.Writer, cmp models.BaselineComparison, before, after string) {
	var b strings.Builder
	fmt.Fprintf(&b, "| Metric | %s | %s | Change | Test |\n|---|---:|---:|---:|---|\n", mdCell(before), mdCell(after))
	for _, r := range baseline.Rows(cmp) {
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", r.Metric, r.Baseline, r.Current, r.Change, mdCell(r.Test))
	}
	_, _ = io.WriteString(w, b.String())
}
