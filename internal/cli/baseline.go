package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/baseline"
	"github.com/samanx10/brench/internal/gate"
	"github.com/samanx10/brench/internal/models"
)

// runBaseline is brench run --baseline / --save-baseline / --fail-on-regression.
type runBaseline struct {
	path    string // --baseline
	save    string // --save-baseline
	runs    []models.FinalResult
	ref     string
	missing bool // --baseline names a file that does not exist yet
	failOn  baseline.FailOn
}

// loadRunBaseline checks the baseline flags and reads the baseline before
// the run, so a broken file fails in seconds rather than after the load. A
// file that does not exist yet is not an error: the first CI run on a
// branch has no baseline, and --save-baseline writes it.
func loadRunBaseline(o runOptions) (*runBaseline, error) {
	if o.baselinePath == "" && o.saveBaseline == "" {
		if o.failOnRegression != "" {
			return nil, usagef("--fail-on-regression needs --baseline FILE (a result saved by --save-baseline or --json)")
		}
		return nil, nil
	}
	b := &runBaseline{path: o.baselinePath, save: o.saveBaseline}
	if o.failOnRegression != "" {
		if o.baselinePath == "" {
			return nil, usagef("--fail-on-regression needs --baseline FILE (a result saved by --save-baseline or --json)")
		}
		f, _, err := baseline.ParseFailOn(o.failOnRegression)
		if err != nil {
			return nil, usagef("--fail-on-regression %q: %v", o.failOnRegression, err)
		}
		b.failOn = f
	}
	if o.baselinePath == "" {
		return b, nil
	}
	file, err := readBaselineFile(o.baselinePath)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		b.missing = true
		return b, nil
	case err != nil:
		return nil, usageError{gateFileErr(o.baselinePath, "--baseline", err)}
	case len(file.Runs) == 0:
		return nil, usagef("--baseline %s has no runs", o.baselinePath)
	}
	b.runs, b.ref = file.Runs, file.Ref
	return b, nil
}

// missingNote is printed when --baseline does not exist yet.
func (b *runBaseline) missingNote() string {
	s := fmt.Sprintf("no baseline at %s yet: nothing to compare this run with", b.path)
	if b.save != "" {
		s += fmt.Sprintf(" (--save-baseline writes %s)", b.save)
	} else {
		s += " (save one with --save-baseline FILE or --json FILE)"
	}
	return s
}

// apply compares the finished run with the baseline and stores the result
// in res.Baseline.
func (b *runBaseline) apply(res *models.FinalResult) {
	if b == nil || len(b.runs) == 0 {
		return
	}
	cmp := baseline.Compare(b.runs, redactResult(*res), baseline.Options{
		Source: filepath.Base(b.path), Ref: b.ref, FailOn: b.failOn,
	})
	res.Baseline = &cmp
}

// writeSave writes safe as a one-run baseline file (readable by
// --baseline and by brench gate --baseline). A failed run is not saved:
// it would become the yardstick for the next one.
func (a *App) writeSave(b *runBaseline, safe models.FinalResult) int {
	if b == nil || b.save == "" {
		return ExitOK
	}
	if safe.Test.Status == models.StatusFailed {
		fmt.Fprintf(a.stderr, "note: the run failed, so it was not saved as the baseline (%s is unchanged)\n", b.save)
		return ExitOK
	}
	// The saved copy does not carry the comparison it was judged by.
	safe.Baseline = nil
	file := gate.Baseline{SchemaVersion: gate.BaselineSchemaVersion, CreatedAt: time.Now().UTC(), Runs: []models.FinalResult{safe}}
	if err := a.writeOutput(b.save, func(w io.Writer) error { return gate.Encode(w, file) }); err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", writeErr("--save-baseline", b.save, err))
		return ExitRunFailed
	}
	fmt.Fprintf(a.stderr, "brench: saved this run as the baseline in %s\n", b.save)
	return ExitOK
}

// printBaseline writes the one-line comparison under a --quiet summary; the
// full report has its own Baseline section (printer.baseline).
func (a *App) printBaseline(w io.Writer, r models.FinalResult, quiet bool) {
	if b := r.Baseline; b != nil && quiet {
		a.printWrapped(w, "baseline: "+baseline.Headline(*b))
	}
}

// baseline is the report's Baseline section: what was compared, one line
// per metric, the notes and the result, laid out like the other sections
// (so reflow can re-wrap it on a narrow terminal).
func (p *printer) baseline(b *models.BaselineComparison) {
	if b == nil {
		return
	}
	p.section("Baseline", "this run against a saved result")
	runs := "1 run"
	if b.Runs != 1 {
		runs = fmt.Sprintf("%d runs", b.Runs)
	}
	about := fmt.Sprintf("%s · %s · %s confidence", b.Source, runs, b.Confidence)
	if b.FailOn != "" {
		about += " · fail on " + b.FailOn
	}
	item := func(text, hang string, color func(string) string) {
		for i, l := range wrapText(text, p.tw-2-len(hang)) {
			if i > 0 {
				l = hang + l
			}
			if color != nil {
				l = color(l)
			}
			p.line("  %s", l)
		}
	}
	item(about, "", p.s.dim)
	for _, m := range b.Metrics {
		var c func(string) string
		if m.Status == baseline.StatusRegression {
			c = p.s.red
		}
		item(baseline.Line(m), "  ", c)
	}
	for _, n := range b.Notes {
		item("note: "+n, "      ", nil)
	}
	if b.Regressed {
		item("result: REGRESSION, exit code 1", "", p.s.red)
	}
}

// baseline writes the comparison section of the Markdown summary.
func (m *mdWriter) baseline(b *models.BaselineComparison) {
	if b == nil || len(b.Metrics) == 0 {
		return
	}
	verdict := "✅ no regression"
	if b.Regressed {
		verdict = "❌ regression"
	} else if b.FailOn == "" {
		verdict = "compared (no --fail-on-regression limits)"
	}
	m.p("**Baseline** %s: %s, %s confidence", code(b.Source), verdict, b.Confidence)
	m.p("")
	m.p("| Metric | Baseline | This run | Change | Significance | Result |")
	m.p("|---|---|---|---|---|---|")
	for _, x := range b.Metrics {
		sig := "not tested"
		if x.PAdjusted != nil {
			sig = fmt.Sprintf("p = %s", fmtPValue(*x.PAdjusted))
			if x.Significant {
				sig += " (significant)"
			}
		}
		change := fmt.Sprintf("%+.1f%%", x.Change*100)
		if x.Name == baseline.ErrorRate {
			change = fmt.Sprintf("%+.2f pp", x.Change)
		}
		res := x.Status
		if x.Status == baseline.StatusRegression {
			res = "❌ regression"
		}
		m.p("| %s | %s | %s | %s | %s | %s |", x.Name, mdValue(x, x.Baseline), mdValue(x, x.Current), change, sig, res)
	}
	m.p("")
	for _, n := range b.Notes {
		m.p("> %s", cell(n))
	}
	m.p("")
}

func mdValue(m models.BaselineMetric, v float64) string {
	switch m.Name {
	case baseline.RPS:
		return fmt.Sprintf("%.1f req/s", v)
	case baseline.ErrorRate:
		return fmt.Sprintf("%.2f%%", v)
	}
	return fmt.Sprintf("%.3f ms", v)
}

func fmtPValue(p float64) string {
	if p < 0.001 {
		return "< 0.001"
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.3f", p), "0"), ".")
}
