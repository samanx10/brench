package cli

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/samanx10/brench/internal/models"
	share "github.com/samanx10/brench/internal/render"
	"github.com/samanx10/brench/internal/slo"
)

// WriteMarkdown writes a GitHub-flavoured Markdown summary of a run, sized for
// a pull-request comment or $GITHUB_STEP_SUMMARY: headline numbers in one
// table, the coordinated-omission note, assertions, and details folded away.
func WriteMarkdown(w io.Writer, r models.FinalResult) error {
	return writeMarkdown(w, r, nil)
}

// writeMarkdown is WriteMarkdown with earlier runs for the trend finding.
func writeMarkdown(w io.Writer, r models.FinalResult, history []models.FinalResult) error {
	var b strings.Builder
	md := &mdWriter{b: &b, history: history}
	md.title(r)
	md.summaryTable(r)
	md.findings(r)
	md.omission(r)
	md.assertions(r.Assertions)
	md.slo(r.SLO)
	md.baseline(r.Baseline)
	md.segments(r)
	md.histogram(r.Histogram)
	md.responses(r)
	md.phases(r.Phases)
	md.stream(r.Stream)
	md.steps(r.Steps, scenarioMode(r))
	md.checks(r.Checks)
	md.data(r.Data)
	md.footer(r)
	_, err := io.WriteString(w, b.String())
	return err
}

type mdWriter struct {
	b       *strings.Builder
	history []models.FinalResult // brench run --history: the trend finding
}

func (m *mdWriter) p(format string, args ...any) { fmt.Fprintf(m.b, format+"\n", args...) }

// cell escapes text for a table cell, or a heading or quote line. Names
// come from the config (run, step and check names, error text): < and >
// are escaped so a renderer that allows inline HTML shows them as text.
func cell(s string) string {
	return strings.NewReplacer("|", `\|`, "\n", " ", "<", "&lt;", ">", "&gt;").Replace(s)
}

// code wraps s in a code span that survives backticks inside it.
func code(s string) string {
	if strings.Contains(s, "`") {
		return "`` " + s + " ``"
	}
	return "`" + s + "`"
}

func (m *mdWriter) title(r models.FinalResult) {
	badge := ""
	switch {
	case r.Test.Status == models.StatusFailed:
		badge = " ❌ run failed"
	case r.Aborted != nil:
		badge = " ❌ SLO missed, stopped early"
	case r.Assertions != nil && !r.Assertions.Passed:
		badge = " ❌ assertions failed"
	case r.SLO != nil && !r.SLO.Pass:
		badge = " ❌ SLO missed"
	case r.Baseline != nil && r.Baseline.Regressed:
		badge = " ❌ regression vs baseline"
	case r.Test.Status == models.StatusCancelled:
		badge = " ⚠️ cancelled"
	case r.Assertions != nil && r.Assertions.Passed:
		badge = " ✅ assertions passed"
	}
	name := r.Test.Config.Name
	if name == "" {
		name = runLabel(r)
	}
	m.p("### brench: %s%s", cell(name), badge)
	m.p("")
	cfg := r.Test.Config
	var lead []string
	if cfg.URL != "" && (cfg.Scenario == nil || len(cfg.Scenario.Steps) == 0) {
		lead = append(lead, code(methodURL(cfg)))
	}
	lead = append(lead, loadParts(r)...)
	m.p("%s", strings.Join(lead, " · "))
	if n := protocolNote(r); n != "" {
		m.p("")
		m.p("%s", n)
	}
	if r.Test.Status == models.StatusFailed && r.Test.Error != "" {
		m.p("")
		m.p("**Error:** %s", code(r.Test.Error))
	}
	if a := r.Aborted; a != nil {
		m.p("")
		m.p("> [!CAUTION]")
		m.p("> %s", a.Reason)
	}
	m.p("")
}

func (m *mdWriter) summaryTable(r models.FinalResult) {
	lat := r.Latency
	p999 := "-"
	if lat.P999 > 0 {
		p999 = fmtMs(lat.P999)
	}
	w := wordsOf(r)
	m.p("| %s | Throughput | Success | p50 | p90 | p95 | p99 | p99.9 | max |", w.Title())
	m.p("|---:|---:|---:|---:|---:|---:|---:|---:|---:|")
	m.p("| %s | %s %s | %s | %s | %s | %s | **%s** | %s | %s |", fmtInt(r.Metrics.TotalRequests), fmtRate(r.Throughput), w.Rate,
		fmtPct(r.SuccessRate), fmtMs(lat.P50), fmtMs(lat.P90), fmtMs(lat.P95), fmtMs(lat.P99), p999, fmtMs(lat.Max))
	m.p("")
	var notes []string
	if r.Metrics.FailedRequests > 0 {
		notes = append(notes, fmtInt(r.Metrics.FailedRequests)+" failed "+w.Many)
	}
	if d := r.Metrics.DroppedIterations; d > 0 {
		notes = append(notes, fmtInt(d)+" scheduled "+w.Many+" dropped (max in flight was full)")
	}
	if st := r.ServiceTime; st != nil && st.P99 > 0 {
		notes = append(notes, "service-time p99 "+fmtMs(st.P99))
	}
	if len(notes) > 0 {
		m.p("%s", strings.Join(notes, " · "))
		m.p("")
	}
}

func (m *mdWriter) omission(r models.FinalResult) {
	if r.Metrics.TotalRequests == 0 {
		return
	}
	om, w := r.Omission, wordsOf(r)
	exec := effectiveExecutor(r.Test.Config)
	if om != nil && om.Executor != "" {
		exec = om.Executor
	}
	switch {
	case om != nil && om.Corrected:
		kind := "NOTE"
		if om.HiddenP99Ms > 0 && om.ServiceP99Ms > 0 && om.CorrectedP99Ms >= 2*om.ServiceP99Ms {
			kind = "WARNING"
		}
		m.p("> [!%s]", kind)
		text := fmt.Sprintf(w.Say("**Coordinated omission:** service time p99 (send to response) = %s. Measured from when each request was due, users waited p99 = %s"),
			fmtMs(om.ServiceP99Ms), fmtMs(om.CorrectedP99Ms))
		if om.HiddenP99Ms > 0 {
			text += fmt.Sprintf(" (%s of queueing)", fmtMs(om.HiddenP99Ms))
		}
		text += "."
		if om.Verdict != "" {
			text += " " + w.Say(om.Verdict)
		}
		m.p("> %s", text)
		m.p("")
	case exec == models.ExecutorClosed:
		m.p("> [!NOTE]")
		m.p("> %s", w.Say("Closed-loop run (fixed concurrency): latency is service time and hides queueing. Run with `--rate N` to measure what users would wait at a fixed request rate."))
		m.p("")
	}
}

func (m *mdWriter) slo(r *models.SLOResult) {
	if r == nil {
		return
	}
	if r.Pass {
		m.p("**SLO:** ✅ all %d checks met", len(r.Checks))
	} else {
		m.p("**SLO:** ❌ %d of %d checks missed", len(sloMisses(r)), len(r.Checks))
	}
	m.p("")
	m.p("| Check | Actual | Result |")
	m.p("|---|---|---|")
	for _, c := range r.Checks {
		res, actual := "✅ met", strconv.FormatFloat(c.Actual, 'f', -1, 64)+slo.ShowUnit(c.Unit)
		if !c.Pass {
			res = "❌ missed"
		}
		if !c.Measured {
			actual = "not measured"
		}
		m.p("| `%s %s %s%s` | %s | %s |", slo.Label(c.Metric, c.Step, c.Status), c.Op, strconv.FormatFloat(c.Threshold, 'f', -1, 64), slo.ShowUnit(c.Unit), actual, res)
	}
	m.p("")
}

func (m *mdWriter) assertions(a *models.AssertionResult) {
	if a == nil {
		return
	}
	if a.Passed {
		m.p("**Assertions:** ✅ all passed")
		m.p("")
		return
	}
	m.p("**Assertions:** ❌ %d failed", len(a.Failures))
	m.p("")
	for _, f := range a.Failures {
		m.p("- %s", f)
	}
	m.p("")
}

func (m *mdWriter) histogram(b []models.HistogramBucket) {
	rows := compactHistogram(b, 10)
	if len(rows) == 0 {
		return
	}
	var total, peak int64
	for _, r := range rows {
		total += r.count
		if r.count > peak {
			peak = r.count
		}
	}
	m.p("<details><summary>Latency distribution</summary>")
	m.p("")
	m.p("```text")
	for _, r := range rows {
		n := int(float64(r.count) / float64(peak) * barWidth)
		if n == 0 && r.count > 0 {
			n = 1
		}
		m.p("%s  %s %s  %s", padLeft("≤ "+fmtMs(r.hi), 11), padRight(strings.Repeat("█", n), barWidth),
			padLeft(fmt.Sprintf("%.1f%%", float64(r.count)/float64(total)*100), 6), fmtInt(r.count))
	}
	m.p("```")
	m.p("")
	m.p("</details>")
	m.p("")
}

func (m *mdWriter) responses(r models.FinalResult) {
	codes := r.StatusCodes
	if len(codes) == 0 {
		codes = r.Metrics.StatusCodes
	}
	errs := r.Errors
	if len(errs) == 0 {
		errs = r.Metrics.Errors
	}
	if len(codes) == 0 && len(errs) == 0 {
		return
	}
	m.p("<details><summary>Status codes and errors</summary>")
	m.p("")
	if len(codes) > 0 {
		keys := make([]int, 0, len(codes))
		var total int64
		for k, v := range codes {
			keys = append(keys, k)
			total += v
		}
		sort.Slice(keys, func(i, j int) bool {
			if (keys[i] == 0) != (keys[j] == 0) {
				return keys[j] == 0
			}
			return keys[i] < keys[j]
		})
		m.p("| Status | Count | Share |")
		m.p("|---|---:|---:|")
		for _, k := range keys {
			label := strconv.Itoa(k)
			if k == 0 {
				label = "no response"
			}
			m.p("| %s | %s | %.2f%% |", label, fmtInt(codes[k]), float64(codes[k])/float64(total)*100)
		}
		m.p("")
	}
	if len(errs) > 0 {
		names := make([]string, 0, len(errs))
		for k := range errs {
			names = append(names, k)
		}
		sort.Slice(names, func(i, j int) bool {
			if errs[names[i]] != errs[names[j]] {
				return errs[names[i]] > errs[names[j]]
			}
			return names[i] < names[j]
		})
		m.p("| Error | Count |")
		m.p("|---|---:|")
		for _, n := range names {
			m.p("| %s | %s |", cell(n), fmtInt(errs[n]))
		}
		m.p("")
	}
	if n := share.ResentNote(r); n != "" {
		m.b.WriteString(share.MarkdownNotes([]string{n}))
		m.p("")
	}
	m.p("</details>")
	m.p("")
}

func (m *mdWriter) phases(ph *models.PhaseStats) {
	if ph == nil || (ph.TTFB.Count == 0 && ph.TTFB.P50 == 0 && ph.NewConns == 0) {
		return
	}
	m.p("<details><summary>Where the time went (httptrace phases)</summary>")
	m.p("")
	m.p("| Phase | p50 | p99 | Requests |")
	m.p("|---|---:|---:|---:|")
	for _, row := range []struct {
		name string
		l    models.LatencyStats
	}{{"DNS", ph.DNS}, {"Connect", ph.Connect}, {"TLS", ph.TLS}, {"Time to first byte", ph.TTFB}, {"Transfer", ph.Transfer}} {
		if row.l.Count == 0 && row.l.P50 == 0 && row.l.P99 == 0 {
			continue
		}
		m.p("| %s | %s | %s | %s |", row.name, fmtMs(row.l.P50), fmtMs(row.l.P99), fmtInt(row.l.Count))
	}
	m.p("")
	m.p("%s, %.1f%% of requests reused one.", countOf(ph.NewConns, "new connection"), ph.ConnReusePct)
	m.p("")
	m.p("</details>")
	m.p("")
}

func (m *mdWriter) stream(st *models.StreamStats) {
	if st == nil {
		return
	}
	msgs := fmtInt(st.Messages) + " messages " + streamMessagesWord(st.Kind)
	if st.Kind == models.GRPCBidi {
		msgs = fmtInt(st.Messages) + " round trips"
	}
	m.p("**Streams (%s):** %s streams, %s, %s messages/s.", st.Kind, fmtInt(st.Streams), msgs, fmtRate(st.MessagesPerSecond))
	m.p("")
	var rows [][2]any
	for _, row := range []struct {
		name string
		l    *models.LatencyStats
	}{{"First message (from intended start)", st.FirstMessage}, {"Gap between messages", st.Gap}, {"Half-close to reply", st.AfterClose}} {
		if row.l != nil {
			rows = append(rows, [2]any{row.name, row.l})
		}
	}
	if len(rows) == 0 {
		return
	}
	m.p("| Stream timing | p50 | p99 | Count |")
	m.p("|---|---:|---:|---:|")
	for _, r := range rows {
		l := r[1].(*models.LatencyStats)
		m.p("| %s | %s | %s | %s |", r[0], fmtMs(l.P50), fmtMs(l.P99), fmtInt(l.Count))
	}
	m.p("")
}

// segments is the run split at its live load changes; open, because the
// summary table above mixes loads.
func (m *mdWriter) segments(r models.FinalResult) {
	if len(r.Segments) == 0 {
		return
	}
	n := changeCount(r.Controls)
	m.p("**Load changed %d %s during the run**: the numbers above mix loads. Each load on its own (the second a change happened in is left out):", n, plural(n, "time", "times"))
	m.p("")
	m.p("| Seconds | Load | req/s | Errors | p50 | p95 | p99 |")
	m.p("|---|---|---:|---:|---:|---:|---:|")
	for _, g := range r.Segments {
		span := fmt.Sprintf("%d-%d", g.FromSec, g.ToSec)
		if g.Windows == 0 {
			m.p("| %s | %s | - | - | - | - | - |", span, cell(g.Label))
			continue
		}
		p50, p95, p99 := "-", "-", "-"
		if g.Latency != nil {
			p50, p95, p99 = fmtMs(g.Latency.P50), fmtMs(g.Latency.P95), fmtMs(g.Latency.P99)
		}
		errs := fmtPct(g.ErrorRate)
		if g.Requests == 0 {
			errs = "-" // a paused load sent nothing
		}
		m.p("| %s | %s | %s | %s | %s | %s | %s |", span, cell(g.Label), fmtRate(g.Throughput), errs, p50, p95, p99)
	}
	m.p("")
}

func (m *mdWriter) steps(steps []models.StepStats, mode string) {
	if len(steps) == 0 {
		return
	}
	m.p("<details><summary>Steps</summary>")
	m.p("")
	skipped := false
	for _, st := range steps {
		skipped = skipped || st.Skipped > 0
	}
	if skipped { // weighted picks that waited for a value (not requests)
		m.p("| Step | Requests | Failed | p50 | p99 | Skipped |")
		m.p("|---|---:|---:|---:|---:|---:|")
	} else {
		m.p("| Step | Requests | Failed | p50 | p99 |")
		m.p("|---|---:|---:|---:|---:|")
	}
	for _, st := range steps {
		row := fmt.Sprintf("| %s | %s | %s | %s | %s |", cell(st.Name), fmtInt(st.Requests), fmtInt(st.Failed), fmtMs(st.Latency.P50), fmtMs(st.Latency.P99))
		if skipped {
			row += " " + fmtInt(st.Skipped) + " |"
		}
		m.p("%s", row)
	}
	if line := sessionRenewalsLine(steps); line != "" {
		m.p("")
		m.p("%s.", line)
	}
	if ns := share.ExtractNotes(steps, mode); len(ns) > 0 {
		m.p("")
		m.b.WriteString(share.MarkdownNotes(ns))
	}
	m.p("")
	m.p("</details>")
	m.p("")
}

// checks is a table of response checks; open when one failed.
func (m *mdWriter) checks(cs []models.CheckStat) {
	if len(cs) == 0 {
		return
	}
	var fails int64
	for _, c := range cs {
		fails += c.Fails
	}
	open := ""
	if fails > 0 {
		open = " open"
	}
	m.p("<details%s><summary>Checks (%d, %s failed)</summary>", open, len(cs), fmtInt(fails))
	m.p("")
	m.p("| | Check | Passed | Failed | Pass |")
	m.p("|---|---|---:|---:|---:|")
	for _, c := range cs {
		mark := "✅"
		if c.Fails > 0 {
			mark = "❌"
		}
		m.p("| %s | %s | %s | %s | %s |", mark, cell(checkLabel(c)), fmtInt(c.Passes), fmtInt(c.Fails), fmtCheckPct(checkPct(c), c.Fails))
	}
	m.p("")
	if ns := share.CheckNotes(cs); len(ns) > 0 {
		m.b.WriteString(share.MarkdownNotes(ns))
		m.p("")
	}
	m.p("</details>")
	m.p("")
}

// data lists the run's test-data sources (never values).
func (m *mdWriter) data(ds []models.DataReport) {
	for _, d := range ds {
		where := ""
		if d.Step != "" {
			where = " (step " + cell(d.Step) + ")"
		}
		m.p("Test data%s: %s, %s rows, %s.", where, code(d.Source), fmtInt(int64(d.Rows)), d.Mode)
		if d.Note != "" {
			m.p("")
			m.p("> %s", cell(d.Note))
		}
		m.p("")
	}
}

func (m *mdWriter) footer(r models.FinalResult) {
	parts := []string{"status " + r.Test.Status}
	if e := r.Environment; e != nil {
		if e.BrenchVersion != "" {
			parts = append(parts, "brench "+e.BrenchVersion)
		}
		if e.GoVersion != "" {
			parts = append(parts, e.GoVersion)
		}
		if e.OS != "" {
			parts = append(parts, e.OS+"/"+e.Arch)
		}
		if e.CPUs > 0 {
			parts = append(parts, fmt.Sprintf("%d CPUs", e.CPUs))
		}
		if e.Seed != nil {
			parts = append(parts, fmt.Sprintf("seed %d", *e.Seed))
		}
	}
	m.p("<sub>%s</sub>", strings.Join(parts, " · "))
}
