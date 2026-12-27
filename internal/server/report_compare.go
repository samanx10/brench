package server

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/compare"
	"github.com/samanx10/brench/internal/insights"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/render"
)

// The HTML report for a brench vs comparison: one self-contained file like
// the run and LLM reports (same stylesheet, inline SVG, no scripts, no
// requests). The words come from render.ReadVs, so the report, the poster,
// the card and the Markdown read the comparison the same way.

type cmpReportView struct {
	Title, Status, StatusClass, LabelA, LabelB, TargetA, TargetB string
	When, Method, EnvLine, Error, Generated                      string
	Verdict, StatLine, RoundsLine, InShort, Noise                string
	Winner                                                       bool
	Readouts                                                     []cmpReadout
	ReadoutCols                                                  int
	Metrics                                                      []cmpMetricRow
	RoundsSVG                                                    template.HTML
	RoundsMetric                                                 string
	Rounds                                                       []cmpRoundRow
	Setup                                                        []rvKV
}

type cmpReadout struct {
	Label, Value, Sub, Hint string
	Key                     bool
}

type cmpMetricRow struct {
	Label, A, B, Ratio, CI, P, Result string
	Winner                            string
	Headline                          bool
}

type cmpRoundRow struct {
	N                      string
	AThr, AP50, AP99, AErr string
	BThr, BP50, BP99, BErr string
	HasA, HasB             bool
	AErrHot, BErrHot       bool
}

// RenderCompareReport writes the HTML report for a comparison.
func RenderCompareReport(w io.Writer, c models.Comparison) error {
	return cmpReportTmpl.Execute(w, buildCompareReportView(c))
}

func buildCompareReportView(c models.Comparison) cmpReportView {
	rd := render.ReadVs(c)
	// The targets in full (query included: two paths of one host often differ
	// only there), already redacted by compare.Redact / redactComparison.
	ta, tb := cmpTarget(c.A.Target, c.Config.TargetA, rd.TargetA), cmpTarget(c.B.Target, c.Config.TargetB, rd.TargetB)
	v := cmpReportView{Title: rd.Title, LabelA: rd.LabelA, LabelB: rd.LabelB, TargetA: ta, TargetB: tb,
		Method: rd.Method, Error: c.Error, Verdict: rd.Verdict, StatLine: rd.StatLine, RoundsLine: rd.RoundsLine,
		Generated: time.Now().UTC().Format("2006-01-02 15:04 UTC"), Winner: c.Winner == "a" || c.Winner == "b"}
	if strings.TrimSpace(c.Verdict) != "" && v.Verdict == "" {
		v.Verdict = c.Verdict
	}
	v.Status = c.Status
	if v.Status == "" {
		v.Status = models.StatusCompleted
	}
	v.StatusClass = map[string]string{models.StatusCancelled: "pill warn", models.StatusFailed: "pill fail"}[v.Status]
	if v.StatusClass == "" {
		v.StatusClass = "pill"
	}
	if !c.CreatedAt.IsZero() {
		v.When = rptWhen(c.CreatedAt)
	}
	if e := c.Environment; e != nil {
		v.EnvLine = fmt.Sprintf("brench %s · %s · %s/%s · %d CPUs", e.BrenchVersion, e.GoVersion, e.OS, e.Arch, e.CPUs)
	}
	if r := insights.ReadComparison(c); r.Headline != "" {
		v.InShort, v.Noise = r.Headline, r.Noise
	}

	// Readouts: the headline metric first, then p50, p99, throughput and the
	// error rate when either side had errors.
	byName := map[string]int{}
	for i, m := range rd.Metrics {
		byName[m.Name] = i
		v.Metrics = append(v.Metrics, cmpMetricRow{Label: m.Label, A: m.A, B: m.B, Ratio: m.Ratio, CI: m.CI, P: m.P,
			Result: m.Result, Winner: m.Winner, Headline: i == rd.Headline})
	}
	var order []int
	if rd.Headline >= 0 {
		order = append(order, rd.Headline)
	}
	for _, n := range []string{"p50", "p99", "throughput"} {
		if i, ok := byName[n]; ok && !slices.Contains(order, i) {
			order = append(order, i)
		}
	}
	if i, ok := byName["errorRate"]; ok && !slices.Contains(order, i) {
		if m := c.Metrics[i]; m.A > 0 || m.B > 0 {
			order = append(order, i)
		}
	}
	for k, i := range order {
		m := rd.Metrics[i]
		label := m.Label
		if k == 0 && rd.Headline >= 0 {
			label += " · headline"
		}
		v.Readouts = append(v.Readouts, cmpReadout{Label: label, Value: m.Ratio, Sub: rd.LabelA + " " + m.A + " · " + rd.LabelB + " " + m.B,
			Hint: cmpReadoutHint(m), Key: k == 0})
	}
	v.ReadoutCols = max(len(v.Readouts), 1)

	// Rounds: the headline metric round by round, and a table of both sides.
	if rd.Headline >= 0 {
		m := rd.Metrics[rd.Headline]
		n := max(len(m.RoundsA), len(m.RoundsB))
		if n > 0 {
			xs := make([]int, n)
			for i := range xs {
				xs[i] = i + 1
			}
			pad := func(vals []float64) []float64 {
				out := make([]float64, n)
				copy(out, vals)
				return out
			}
			unit := m.Unit
			if unit == "" {
				unit = "per second"
			}
			v.RoundsMetric = m.Label + ", " + unit
			v.RoundsSVG = xySVG(xs, []llmSeries{{"var(--accent)", pad(m.RoundsA), false}, {"var(--p99)", pad(m.RoundsB), false}},
				rptFmtAxis, m.Label+" per round, "+rd.LabelA+" and "+rd.LabelB, "round")
		}
	}
	nr := max(len(c.A.Rounds), len(c.B.Rounds))
	for i := 0; i < nr; i++ {
		row := cmpRoundRow{N: strconv.Itoa(i + 1)}
		if i < len(c.A.Rounds) {
			r := c.A.Rounds[i]
			row.HasA, row.AThr, row.AP50, row.AP99, row.AErr, row.AErrHot = true, rptFmtRate(r.Throughput), rptLat(r.Latency.P50), rptLat(r.Latency.P99), rptFmtPct(r.ErrorRate), r.ErrorRate > 0
		}
		if i < len(c.B.Rounds) {
			r := c.B.Rounds[i]
			row.HasB, row.BThr, row.BP50, row.BP99, row.BErr, row.BErrHot = true, rptFmtRate(r.Throughput), rptLat(r.Latency.P50), rptLat(r.Latency.P99), rptFmtPct(r.ErrorRate), r.ErrorRate > 0
		}
		v.Rounds = append(v.Rounds, row)
	}

	// Setup: what both sides shared, and the machine.
	cfg, b := c.Config, c.Config.Base
	add := func(k, val string) { v.Setup = append(v.Setup, rvKV{k, val}) }
	add("A · "+rd.LabelA, llmOr(ta))
	add("B · "+rd.LabelB, llmOr(tb))
	if b.Method != "" {
		add("Method", b.Method)
	}
	if q := c.Sequential; q != nil {
		add("Rounds", fmt.Sprintf("%d per side, interleaved (until confident: a look every %d, up to %d)", q.RoundsUsed, q.Batch, q.MaxRounds))
		add("Looks", compare.LooksLine(q, cfg.Alpha))
		add("Stopped", q.Reason)
	} else {
		add("Rounds", fmt.Sprintf("%d per side, interleaved", cfg.Rounds))
	}
	add("Round", rptFmtSec(float64(cfg.RoundSeconds))+" per side")
	if b.WarmupSeconds > 0 {
		add("Warmup", rptFmtSec(float64(b.WarmupSeconds))+" per side (excluded)")
	} else {
		add("Warmup", "none")
	}
	if b.TimeoutSeconds > 0 {
		add("Timeout", rptFmtSec(float64(b.TimeoutSeconds)))
	}
	if cfg.Alpha > 0 {
		add("Significance", "p < "+strconv.FormatFloat(cfg.Alpha, 'f', -1, 64)+" (Mann–Whitney U)")
	}
	if cfg.MinChange > 0 {
		add("Smallest change", strconv.FormatFloat(cfg.MinChange*100, 'f', -1, 64)+"%")
	}
	hn := make([]string, 0, len(b.Headers))
	for k := range b.Headers {
		hn = append(hn, k)
	}
	sort.Strings(hn)
	add("Headers sent", llmOr(strings.Join(hn, ", ")))
	if e := c.Environment; e != nil {
		add("brench", e.BrenchVersion)
		add("OS / arch", e.OS+"/"+e.Arch)
		add("CPUs · GOMAXPROCS", fmt.Sprintf("%d · %d", e.CPUs, e.GOMAXPROCS))
	}
	for _, s := range []struct {
		label string
		env   *models.Environment
	}{{rd.LabelA, c.A.Result.Environment}, {rd.LabelB, c.B.Result.Environment}} {
		if s.env != nil && s.env.ClientCPUPct > 0 {
			add("brench CPU · "+s.label, rptCPU(s.env.ClientCPUPct)+" of the CPUs it may use")
		}
	}
	add("Comparison id", llmOr(c.ID))
	return v
}

// cmpTarget is a side's target as stored (redacted), redacted again in
// case an older file was not.
func cmpTarget(side, cfg, fallback string) string {
	for _, t := range []string{side, cfg} {
		if t = strings.TrimSpace(t); t != "" {
			return loadtest.RedactURL(t)
		}
	}
	return fallback
}

// rptCPU writes a client CPU share: whole percents, "<1%" below one (like
// the terminal report).
func rptCPU(pct float64) string {
	if pct < 1 {
		return "<1%"
	}
	return fmt.Sprintf("%.0f%%", pct)
}

func cmpReadoutHint(m render.VsMetricRow) string {
	dir := "lower is better"
	if !m.LowerIsBetter {
		dir = "higher is better"
	}
	return "B / A, " + dir + ": " + m.Result + " (" + m.P + ")."
}

var cmpReportTmpl = template.Must(template.New("cmp").Funcs(template.FuncMap{
	"na":    func(s string) template.HTML { return rptNA(s, "") },
	"style": func() template.HTML { return rptStyle },
}).Parse(cmpReportHTML))

const cmpReportHTML = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>{{.Title}} · brench vs report</title>
{{style}}<style>.readouts.cmp{grid-template-columns:repeat({{.ReadoutCols}},minmax(0,1fr))}.ab{display:inline-block;min-width:18px;padding:1px 5px;margin-right:6px;border-radius:3px;font:600 11px/1.4 var(--mono);text-align:center;color:var(--surface);background:var(--accent)}.ab.b{background:var(--p99)}td.win{font-weight:600}
@media (max-width:760px){.readouts.cmp{grid-template-columns:1fr 1fr}}</style></head>
<body><main>
<header style="display:grid;gap:8px">
  <div class="pills"><span class="brand">brench</span><span class="{{.StatusClass}}">{{.Status}}</span><span class="pill">brench vs</span></div>
  <h1>{{.Title}}</h1>
  <p class="mono hint"><span class="ab">A</span>{{.LabelA}}{{if .TargetA}} · {{.TargetA}}{{end}}</p>
  <p class="mono hint"><span class="ab b">B</span>{{.LabelB}}{{if .TargetB}} · {{.TargetB}}{{end}}</p>
  <p class="meta">{{if .When}}<span>{{.When}}</span>{{end}}<span>{{.Method}}</span>{{if .EnvLine}}<span>{{.EnvLine}}</span>{{end}}</p>
  {{if .Error}}<div class="banner">{{.Error}}</div>{{end}}
</header>
{{if .Verdict}}<section class="headline{{if not .Winner}} t-medium{{end}}" aria-label="Verdict"><span class="label">Verdict</span><p class="hl-v">{{.Verdict}}</p>{{if .StatLine}}<p class="hl-k mono">{{.StatLine}}</p>{{end}}{{if .RoundsLine}}<p class="hl-n">{{.RoundsLine}}.</p>{{end}}{{if .InShort}}<p class="hl-n"><strong>In short:</strong> {{.InShort}}.</p>{{end}}{{if .Noise}}<p class="hl-k">{{.Noise}}</p>{{end}}</section>{{end}}
{{if .Readouts}}<section class="readouts cmp" aria-label="Summary">{{range .Readouts}}<div class="ro{{if .Key}} key{{end}}"><span class="label">{{.Label}}</span><span class="v">{{.Value}}</span><span class="sub">{{.Sub}}</span><span class="hint">{{.Hint}}</span></div>{{end}}</section>{{end}}
{{if .Metrics}}<section class="panel"><h2>Every metric</h2><p class="hint">B / A is the median of the per-round ratios, with its bootstrap 95% confidence interval. A result needs p below the significance level and a change of at least the smallest change.</p>
<div class="tscroll" style="overflow-x:auto"><table class="cards" style="margin-top:10px"><thead><tr><th>Metric</th><th class="r">{{.LabelA}}</th><th class="r">{{.LabelB}}</th><th class="r">B / A</th><th class="r">95% CI</th><th class="r">p</th><th>Result</th></tr></thead><tbody>
{{range .Metrics}}<tr{{if .Headline}} class="hl"{{end}}><td class="c-head"><b>{{.Label}}</b></td><td class="num r{{if eq .Winner "a"}} win{{end}}" data-label="A">{{na .A}}</td><td class="num r{{if eq .Winner "b"}} win{{end}}" data-label="B">{{na .B}}</td><td class="num r" data-label="B / A">{{.Ratio}}</td><td class="num r" data-label="95% CI">{{.CI}}</td><td class="num r" data-label="p">{{.P}}</td><td data-label="Result">{{.Result}}</td></tr>{{end}}
</tbody></table></div></section>{{end}}
{{if .Rounds}}<section class="panel"><h2>Round by round</h2><p class="hint">Rounds ran A, B, then B, A, alternating, so drift on the machine hits both sides. A result that holds in most rounds is one you can trust.</p>
{{if .RoundsSVG}}<div style="margin-top:12px;max-width:420px"><div class="chead"><span class="label">{{.RoundsMetric}}</span><span class="legend"><span><i class="ln" style="background:var(--accent)"></i>{{.LabelA}}</span><span><i class="ln" style="background:var(--p99)"></i>{{.LabelB}}</span></span></div>{{.RoundsSVG}}</div>{{end}}
<div class="tscroll" style="overflow-x:auto"><table class="cards" style="margin-top:10px"><thead><tr><th class="r">Round</th><th class="r">{{.LabelA}} rate</th><th class="r">{{.LabelA}} p50</th><th class="r">{{.LabelA}} p99</th><th class="r">{{.LabelA}} errors</th><th class="r">{{.LabelB}} rate</th><th class="r">{{.LabelB}} p50</th><th class="r">{{.LabelB}} p99</th><th class="r">{{.LabelB}} errors</th></tr></thead><tbody>
{{$la := .LabelA}}{{$lb := .LabelB}}{{range .Rounds}}<tr><td class="num r c-head"><b>{{.N}}</b></td>{{if .HasA}}<td class="num r" data-label="{{$la}} rate">{{.AThr}}</td><td class="num r" data-label="{{$la}} p50">{{na .AP50}}</td><td class="num r" data-label="{{$la}} p99">{{na .AP99}}</td><td class="num r" data-label="{{$la}} errors"{{if .AErrHot}} style="color:var(--fail)"{{end}}>{{.AErr}}</td>{{else}}<td class="r" data-label="{{$la}}" colspan="4">not run</td>{{end}}{{if .HasB}}<td class="num r" data-label="{{$lb}} rate">{{.BThr}}</td><td class="num r" data-label="{{$lb}} p50">{{na .BP50}}</td><td class="num r" data-label="{{$lb}} p99">{{na .BP99}}</td><td class="num r" data-label="{{$lb}} errors"{{if .BErrHot}} style="color:var(--fail)"{{end}}>{{.BErr}}</td>{{else}}<td class="r" data-label="{{$lb}}" colspan="4">not run</td>{{end}}</tr>{{end}}
</tbody></table></div></section>{{end}}
<section class="panel"><h2>Setup</h2><p class="hint" style="margin-bottom:12px">Both sides ran the same load. Header values, bodies and logins are never written to reports, only header names.</p>
<dl>{{range .Setup}}<div><dt>{{.K}}</dt><dd>{{.V}}</dd></div>{{end}}</dl></section>
<footer><span>Generated by brench · {{.Generated}}</span><span>Self-contained: this file makes no network requests.</span></footer>
</main></body></html>`

// serveCompareReportHTML answers a comparison's HTML report, with the run
// report's headers.
func serveCompareReportHTML(w http.ResponseWriter, r *http.Request, c models.Comparison) {
	var buf bytes.Buffer
	if err := RenderCompareReport(&buf, c); err != nil {
		http.Error(w, "report render failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src data:")
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", attachment("brench-vs-"+compareFileName(c)+".html"))
	}
	_, _ = w.Write(buf.Bytes())
}

// serveCompareCSV answers a comparison table as CSV (render.VsCSV):
// ?kind=metrics (default) or rounds.
func serveCompareCSV(w http.ResponseWriter, r *http.Request, c models.Comparison) {
	kind := r.URL.Query().Get("kind")
	if kind == "" {
		kind = render.CSVMetrics
	}
	if !slices.Contains(render.VsCSVTables, kind) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("unknown CSV kind %q: use metrics or rounds", kind)})
		return
	}
	var buf bytes.Buffer
	if err := render.VsCSV(&buf, c, kind); err != nil {
		if errors.Is(err, render.ErrNoCSVData) {
			msg := "this comparison has no compared metrics yet (it is running, or no round finished)"
			if kind == render.CSVRounds {
				msg = "this comparison has no finished rounds"
			}
			writeJSON(w, http.StatusNotFound, map[string]string{"error": msg})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "csv render failed"})
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", attachment("brench-vs-"+compareFileName(c)+"-"+kind+".csv"))
	_, _ = w.Write(buf.Bytes())
}

// compareFileName names a comparison's downloads like the web UI does
// (compare.js cmpExportItems): its name, else "A-vs-B" from the side labels.
func compareFileName(c models.Comparison) string {
	side := func(s models.VsSide, label, def string) string { return firstSet(s.Label, label, def) }
	return safeFileName(firstSet(c.Name, side(c.A, c.Config.LabelA, "A")+"-vs-"+side(c.B, c.Config.LabelB, "B")))
}
