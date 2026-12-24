package cli

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/samanx10/brench/internal/models"
)

// WriteMarkdown writes a GitHub-flavoured Markdown summary of a run, sized for
// a pull-request comment or $GITHUB_STEP_SUMMARY: headline numbers in one
// table, the coordinated-omission note, assertions, and details folded away.
func WriteMarkdown(w io.Writer, r models.FinalResult) error {
	var b strings.Builder
	md := &mdWriter{b: &b}
	md.title(r)
	md.summaryTable(r)
	md.omission(r)
	md.assertions(r.Assertions)
	md.histogram(r.Histogram)
	md.responses(r)
	md.phases(r.Phases)
	md.steps(r.Steps)
	md.footer(r)
	_, err := io.WriteString(w, b.String())
	return err
}

type mdWriter struct{ b *strings.Builder }

func (m *mdWriter) p(format string, args ...any) { fmt.Fprintf(m.b, format+"\n", args...) }

// cell escapes text for a table cell.
func cell(s string) string {
	s = strings.ReplaceAll(s, "|", `\|`)
	return strings.ReplaceAll(s, "\n", " ")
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
	case r.Assertions != nil && !r.Assertions.Passed:
		badge = " ❌ assertions failed"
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
		method := cfg.Method
		if method == "" {
			method = "GET"
		}
		lead = append(lead, code(method+" "+cfg.URL))
	}
	lead = append(lead, loadParts(r)...)
	m.p("%s", strings.Join(lead, " · "))
	if r.Test.Status == models.StatusFailed && r.Test.Error != "" {
		m.p("")
		m.p("**Error:** %s", code(r.Test.Error))
	}
	m.p("")
}

func (m *mdWriter) summaryTable(r models.FinalResult) {
	lat := r.Latency
	p999 := "-"
	if lat.P999 > 0 {
		p999 = fmtMs(lat.P999)
	}
	m.p("| Requests | Throughput | Success | p50 | p90 | p95 | p99 | p99.9 | max |")
	m.p("|---:|---:|---:|---:|---:|---:|---:|---:|---:|")
	m.p("| %s | %s req/s | %s | %s | %s | %s | **%s** | %s | %s |", fmtInt(r.Metrics.TotalRequests), fmtRate(r.Throughput),
		fmtPct(r.SuccessRate), fmtMs(lat.P50), fmtMs(lat.P90), fmtMs(lat.P95), fmtMs(lat.P99), p999, fmtMs(lat.Max))
	m.p("")
	var notes []string
	if r.Metrics.FailedRequests > 0 {
		notes = append(notes, fmtInt(r.Metrics.FailedRequests)+" failed requests")
	}
	if d := r.Metrics.DroppedIterations; d > 0 {
		notes = append(notes, fmtInt(d)+" scheduled requests dropped (max in flight was full)")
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
	om := r.Omission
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
		text := fmt.Sprintf("**Coordinated omission:** service time p99 (send to response) = %s. Measured from when each request was due, users waited p99 = %s",
			fmtMs(om.ServiceP99Ms), fmtMs(om.CorrectedP99Ms))
		if om.HiddenP99Ms > 0 {
			text += fmt.Sprintf(" (%s of queueing)", fmtMs(om.HiddenP99Ms))
		}
		text += "."
		if om.Verdict != "" {
			text += " " + om.Verdict
		}
		m.p("> %s", text)
		m.p("")
	case exec == models.ExecutorClosed:
		m.p("> [!NOTE]")
		m.p("> Closed-loop run (fixed concurrency): latency is service time and hides queueing. Run with `--rate N` to measure what users would wait at a fixed request rate.")
		m.p("")
	}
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
	m.p("%s new connections, %.1f%% of requests reused one.", fmtInt(ph.NewConns), ph.ConnReusePct)
	m.p("")
	m.p("</details>")
	m.p("")
}

func (m *mdWriter) steps(steps []models.StepStats) {
	if len(steps) == 0 {
		return
	}
	m.p("<details><summary>Steps</summary>")
	m.p("")
	m.p("| Step | Requests | Failed | p50 | p99 |")
	m.p("|---|---:|---:|---:|---:|")
	for _, st := range steps {
		m.p("| %s | %s | %s | %s | %s |", cell(st.Name), fmtInt(st.Requests), fmtInt(st.Failed), fmtMs(st.Latency.P50), fmtMs(st.Latency.P99))
	}
	m.p("")
	m.p("</details>")
	m.p("")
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
	}
	m.p("<sub>%s</sub>", strings.Join(parts, " · "))
}
