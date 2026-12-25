package cli

import (
	"fmt"
	"strings"

	"github.com/samanx10/brench/internal/models"
)

// checkLabel is "step: check" (or the check alone for a single-URL run).
func checkLabel(c models.CheckStat) string {
	if c.Step == "" {
		return c.Name
	}
	return c.Step + ": " + c.Name
}

// checkPct is the share of c's evaluations that passed, in percent.
func checkPct(c models.CheckStat) float64 {
	if n := c.Passes + c.Fails; n > 0 {
		return float64(c.Passes) / float64(n) * 100
	}
	return 0
}

// fmtCheckPct prints a pass share without rounding a miss up to 100%.
func fmtCheckPct(pct float64, fails int64) string {
	if fails > 0 && pct > 99.99 {
		return ">99.99%"
	}
	return fmt.Sprintf("%.2f%%", pct)
}

// checks prints one line per response check.
func (p *printer) checks(cs []models.CheckStat) {
	if len(cs) == 0 {
		return
	}
	p.section("Checks", "response checks; a failed check is not a failed request")
	nameW := 10
	for _, c := range cs {
		nameW = max(nameW, width(checkLabel(c)))
	}
	nameW = min(nameW, 44)
	p.line("  %s %s %s %s", p.s.dim(padRight("check", nameW)), p.s.dim(padLeft("passed", 10)), p.s.dim(padLeft("failed", 8)), p.s.dim(padLeft("pass", 9)))
	var fails int64
	for _, c := range cs {
		name := checkLabel(c)
		if width(name) > nameW {
			name = string([]rune(name)[:nameW-1]) + "…"
		}
		failed := padLeft(fmtInt(c.Fails), 8)
		mark := p.s.green("✓")
		if c.Fails > 0 {
			failed, mark = p.s.red(failed), p.s.red("✗")
		}
		fails += c.Fails
		p.line("%s %s %s %s %s", mark, padRight(name, nameW), padLeft(fmtInt(c.Passes), 10), failed, padLeft(fmtCheckPct(checkPct(c), c.Fails), 9))
	}
	if fails > 0 {
		p.line("  %s", p.s.dim("gate a run on its checks with --slo checks>99% (the share of all checks that passed)"))
	}
}

// data prints what the run's test data was and whether it ran out.
func (p *printer) data(ds []models.DataReport) {
	if len(ds) == 0 {
		return
	}
	p.section("Test data", "rows fed to {{.Data}}; values are never stored")
	for _, d := range ds {
		where := ""
		if d.Step != "" {
			where = " (step " + d.Step + ")"
		}
		used := ""
		if d.Used > 0 {
			used = fmt.Sprintf(", %s used", fmtInt(d.Used))
		}
		p.line("  %s%s: %s rows, %s%s", d.Source, where, fmtInt(int64(d.Rows)), d.Mode, used)
		if len(d.Columns) > 0 {
			p.line("  %s", p.s.dim("columns: "+strings.Join(d.Columns, ", ")))
		}
		if d.Note != "" {
			p.prose(d.Note, p.s.yellow)
		}
	}
}
