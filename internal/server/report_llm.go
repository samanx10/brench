package server

import (
	"fmt"
	"html/template"
	"io"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// The HTML report for a brench llm sweep: one self-contained file like the
// run report (same stylesheet, inline SVG, no scripts, no requests). The
// endpoint is shown by host only and a custom prompt by its length, as in
// the web view.

// rptStyle is the run report's stylesheet, shared so both files look alike.
var rptStyle = func() template.HTML {
	i, j := strings.Index(reportHTML, "<style>"), strings.Index(reportHTML, "</style>")
	return template.HTML(reportHTML[i : j+len("</style>")]) //nolint:gosec // a constant of this package
}()

type llmReportView struct {
	Title, Status, StatusClass, Model, Host, When, Plan, EnvLine, Error, Verdict, Generated string
	Estimated, AllFailed                                                                    bool
	Summary                                                                                 []llmReadout
	Failures                                                                                []llmFailure
	TTFTSVG, ITLSVG, TPSSVG                                                                 template.HTML
	Levels                                                                                  []llmLevelRow
	Setup                                                                                   []rvKV
	SLO                                                                                     string // goodput SLO, "" without
}

type llmReadout struct{ Label, Value, Unit, Sub, Hint string }
type llmFailure struct {
	Reason string
	Count  string
}
type llmLevelRow struct {
	Conc, Requests, Failed, TTFT50, TTFT99, ITL50, ITL99, E2E50, E2E99, TPS, Stream string
	HasFailed, Best, Estimated                                                      bool
	GoodPct, GoodPerSec                                                             string // with an SLO
	Meets                                                                           bool
}

const (
	llmHintTTFT   = "Time until the first token appears: how long the user stares at a blank reply."
	llmHintITL    = "Gap between one token and the next. Feels like typing speed."
	llmHintAgg    = "Output tokens per second across all streams together: what the server delivers."
	llmHintStream = "Tokens per second one user sees in their own stream (median request)."
	llmHintFailed = "Streams that errored, timed out or got a non-2xx status."
)

// RenderLLMReport writes the HTML report for an LLM run.
func RenderLLMReport(w io.Writer, run models.LLMRun) error {
	return llmReportTmpl.Execute(w, buildLLMReportView(run))
}

func llmHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Host
}

func buildLLMReportView(run models.LLMRun) llmReportView {
	cfg := run.Config
	ls := append([]models.LLMLevel(nil), run.Levels...)
	sort.SliceStable(ls, func(i, j int) bool { return ls[i].Concurrency < ls[j].Concurrency })
	v := llmReportView{
		Title: run.Name, Status: run.Status, Model: cfg.Model, Host: llmHost(cfg.BaseURL),
		Error: run.Error, Verdict: run.Verdict, Generated: time.Now().UTC().Format("2006-01-02 15:04 UTC"),
	}
	if v.Title == "" {
		v.Title = cfg.Model
	}
	if v.Title == "" {
		v.Title = "LLM run"
	}
	v.StatusClass = map[string]string{models.StatusCancelled: "pill warn", models.StatusFailed: "pill fail"}[run.Status]
	if v.StatusClass == "" {
		v.StatusClass = "pill"
	}
	if !run.CreatedAt.IsZero() {
		v.When = rptWhen(run.CreatedAt)
	}
	conc := make([]string, 0, len(cfg.Concurrency))
	for _, c := range cfg.Concurrency {
		conc = append(conc, strconv.Itoa(c))
	}
	if len(conc) == 0 {
		for _, l := range ls {
			conc = append(conc, strconv.Itoa(l.Concurrency))
		}
	}
	per := fmt.Sprintf("%d s per level", cfg.DurationSeconds)
	if cfg.RequestsPerLevel > 0 {
		per = fmt.Sprintf("%s requests per level", rptFmtInt(int64(cfg.RequestsPerLevel)))
	}
	v.Plan = "concurrency " + strings.Join(conc, ", ") + " · " + per
	if e := run.Environment; e != nil {
		v.EnvLine = fmt.Sprintf("brench %s · %s · %s/%s · %d CPUs", e.BrenchVersion, e.GoVersion, e.OS, e.Arch, e.CPUs)
	}

	var total, failed int64
	var best *models.LLMLevel
	reasons := map[string]int64{}
	for i := range ls {
		l := &ls[i]
		total += l.Requests
		failed += l.Failed
		if l.TokensEstimated {
			v.Estimated = true
		}
		if best == nil || l.OutputTokensPerSec > best.OutputTokensPerSec {
			best = l
		}
		for k, n := range l.Errors {
			if k != "cancelled" {
				reasons[k] += n
			}
		}
		for c, n := range l.StatusCodes {
			if c < 200 || c > 299 {
				reasons["HTTP "+strconv.Itoa(c)] += n
			}
		}
	}
	v.AllFailed = total > 0 && failed >= total
	for k, n := range reasons {
		v.Failures = append(v.Failures, llmFailure{Reason: k, Count: rptFmtInt(n)})
	}
	sort.Slice(v.Failures, func(i, j int) bool {
		a, b := reasons[v.Failures[i].Reason], reasons[v.Failures[j].Reason]
		if a != b {
			return a > b
		}
		return v.Failures[i].Reason < v.Failures[j].Reason
	})

	if len(ls) > 0 {
		f := ls[0]
		v.Summary = []llmReadout{
			{"TTFT p50 · " + strconv.Itoa(f.Concurrency) + " stream", rptLat(f.TTFT.P50), llmUnit(f.TTFT.P50, "ms"), "p99 " + rptLatU(f.TTFT.P99), llmHintTTFT},
			{"ITL p50 · " + strconv.Itoa(f.Concurrency) + " stream", rptLat(f.ITL.P50), llmUnit(f.ITL.P50, "ms"), "p99 " + rptLatU(f.ITL.P99), llmHintITL},
			{"Peak output", rptFmtRate(best.OutputTokensPerSec), "tok/s", "at concurrency " + strconv.Itoa(best.Concurrency), llmHintAgg},
			{"Per stream · 1 user", rptFmtRate(f.PerStreamTokensPerSec.P50), "tok/s", "median request", llmHintStream},
			{"Failed streams", rptFmtInt(failed), "", "of " + rptFmtInt(total), llmHintFailed},
		}
		if !v.AllFailed {
			xs := make([]int, len(ls))
			for i, l := range ls {
				xs[i] = l.Concurrency
			}
			col := func(g func(models.LLMLevel) float64) []float64 {
				out := make([]float64, len(ls))
				for i, l := range ls {
					out[i] = g(l)
				}
				return out
			}
			v.TTFTSVG = llmXYSVG(xs, []llmSeries{{"var(--p50)", col(func(l models.LLMLevel) float64 { return l.TTFT.P50 }), false}, {"var(--p99)", col(func(l models.LLMLevel) float64 { return l.TTFT.P99 }), false}}, rptFmtAxis, "Time to first token by concurrency, ms")
			v.ITLSVG = llmXYSVG(xs, []llmSeries{{"var(--p50)", col(func(l models.LLMLevel) float64 { return l.ITL.P50 }), false}, {"var(--p99)", col(func(l models.LLMLevel) float64 { return l.ITL.P99 }), false}}, rptFmtAxis, "Inter-token latency by concurrency, ms")
			one := ls[0].PerStreamTokensPerSec.P50
			v.TPSSVG = llmXYSVG(xs, []llmSeries{{"var(--accent)", col(func(l models.LLMLevel) float64 { return l.OutputTokensPerSec }), false}, {"var(--pmax)", col(func(l models.LLMLevel) float64 { return one * float64(l.Concurrency) }), true}}, rptFmtAxis, "Output tokens per second by concurrency")
		}
	}
	for _, l := range ls {
		if g := run.Goodput; g != nil {
			v.SLO = fmt.Sprintf("%s for %s%% of requests", g.Spec, strconv.FormatFloat(g.Attainment, 'f', -1, 64))
		}
		v.Levels = append(v.Levels, llmLevelRow{
			Conc: strconv.Itoa(l.Concurrency), Requests: rptFmtInt(l.Requests), Failed: rptFmtInt(l.Failed),
			TTFT50: rptLat(l.TTFT.P50), TTFT99: rptLat(l.TTFT.P99), ITL50: rptLat(l.ITL.P50), ITL99: rptLat(l.ITL.P99),
			E2E50: rptLat(l.E2E.P50), E2E99: rptLat(l.E2E.P99), TPS: rptFmtRate(l.OutputTokensPerSec), Stream: rptFmtRate(l.PerStreamTokensPerSec.P50),
			HasFailed: l.Failed > 0, Best: best != nil && l.Concurrency == best.Concurrency && !v.AllFailed, Estimated: l.TokensEstimated,
			GoodPct: strconv.FormatFloat(l.GoodPct, 'f', -1, 64) + "%", GoodPerSec: strconv.FormatFloat(l.GoodPerSec, 'f', -1, 64), Meets: l.MeetsSLO,
		})
	}

	prompt := cfg.PromptSet
	if cfg.Prompt != "" {
		prompt = fmt.Sprintf("custom prompt (%d characters)", len([]rune(cfg.Prompt)))
	}
	v.Setup = []rvKV{{"Model", llmOr(cfg.Model)}, {"Endpoint host", llmOr(v.Host)}, {"Prompt", llmOr(prompt)}, {"Max tokens", strconv.Itoa(cfg.MaxTokens)},
		{"Temperature", strconv.FormatFloat(cfg.Temperature, 'f', -1, 64)}, {"Per level", per}, {"Timeout", fmt.Sprintf("%d s", cfg.TimeoutSeconds)}}
	if e := run.Environment; e != nil {
		v.Setup = append(v.Setup, rvKV{"Brench", e.BrenchVersion}, rvKV{"OS / arch", e.OS + "/" + e.Arch}, rvKV{"CPUs", strconv.Itoa(e.CPUs)})
	}
	return v
}

func llmOr(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func llmUnit(v float64, unit string) string {
	if v == 0 {
		return ""
	}
	return unit
}

type llmSeries struct {
	Color  string
	Values []float64
	Dash   bool
}

// llmXYSVG draws series against the concurrency levels, evenly spaced (the
// levels are usually 1, 4, 16, ... so a linear axis would bunch them).
func llmXYSVG(xs []int, series []llmSeries, yf func(float64) string, label string) template.HTML {
	return xySVG(xs, series, yf, label, "concurrent streams")
}

// xySVG draws series against evenly spaced x values, named by xAxis.
func xySVG(xs []int, series []llmSeries, yf func(float64) string, label, xAxis string) template.HTML {
	const w, h, l, r, t, b = 340.0, 200.0, 48.0, 12.0, 10.0, 34.0
	ymax := 0.0
	for _, s := range series {
		for _, y := range s.Values {
			ymax = max(ymax, y)
		}
	}
	ymax, ticks := rptAxisTicks(ymax, 4)
	px := func(i int) float64 {
		if len(xs) == 1 {
			return l + (w-l-r)/2
		}
		return l + float64(i)*(w-l-r)/float64(len(xs)-1)
	}
	py := func(y float64) float64 { return t + (h-t-b)*(1-y/ymax) }
	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg class="chart" viewBox="0 0 %.0f %.0f" role="img" aria-label="%s">`, w, h, template.HTMLEscapeString(label))
	for _, y := range ticks {
		fmt.Fprintf(&sb, `<line class="grid" x1="%.1f" x2="%.1f" y1="%.1f" y2="%.1f"/><text class="ax" x="%.1f" y="%.1f" text-anchor="end">%s</text>`,
			l, w-r, py(y), py(y), l-6, py(y)+3.5, template.HTMLEscapeString(yf(y)))
	}
	fmt.Fprintf(&sb, `<line class="base" x1="%.1f" x2="%.1f" y1="%.1f" y2="%.1f"/>`, l, w-r, h-b, h-b)
	for i, x := range xs {
		fmt.Fprintf(&sb, `<text class="ax" x="%.1f" y="%.1f" text-anchor="middle">%d</text>`, px(i), h-b+14, x)
	}
	fmt.Fprintf(&sb, `<text class="ax" x="%.1f" y="%.1f" text-anchor="middle">%s</text>`, (l+w-r)/2, h-4, template.HTMLEscapeString(xAxis))
	for _, s := range series {
		var pts []string
		for i, y := range s.Values {
			pts = append(pts, fmt.Sprintf("%.1f,%.1f", px(i), py(y)))
		}
		dash := ""
		if s.Dash {
			dash = ` stroke-dasharray="4 4"`
		}
		fmt.Fprintf(&sb, `<polyline fill="none" stroke="%s" stroke-width="2"%s points="%s"/>`, s.Color, dash, strings.Join(pts, " "))
		if !s.Dash {
			for i, y := range s.Values {
				fmt.Fprintf(&sb, `<circle cx="%.1f" cy="%.1f" r="3" fill="var(--surface)" stroke="%s" stroke-width="2"/>`, px(i), py(y), s.Color)
			}
		}
	}
	sb.WriteString(`</svg>`)
	return template.HTML(sb.String()) //nolint:gosec // numbers and escaped text only
}

var llmReportTmpl = template.Must(template.New("llm").Funcs(template.FuncMap{
	"na":    func(s string) template.HTML { return rptNA(s, "") },
	"style": func() template.HTML { return rptStyle },
}).Parse(llmReportHTML))

const llmReportHTML = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>{{.Title}} · brench llm report</title>
{{style}}</head>
<body><main>
<header style="display:grid;gap:8px">
  <div class="pills"><span class="brand">brench</span><span class="{{.StatusClass}}">{{.Status}}</span><span class="pill">brench llm</span>{{if .Estimated}}<span class="pill warn">tokens estimated</span>{{end}}</div>
  <h1>{{.Title}}</h1>
  <p class="mono hint">{{.Model}}{{if .Host}} · {{.Host}}{{end}}</p>
  <p class="meta">{{if .When}}<span>{{.When}}</span>{{end}}<span>{{.Plan}}</span>{{if .EnvLine}}<span>{{.EnvLine}}</span>{{end}}</p>
  {{if .Error}}<div class="banner">{{.Error}}</div>{{end}}
</header>
{{if .Verdict}}<section class="headline{{if .AllFailed}} t-low{{end}}" aria-label="Verdict"><span class="label">Verdict</span><p class="hl-v">{{.Verdict}}</p></section>{{end}}
{{if .Estimated}}<div class="banner"><strong>Tokens estimated.</strong> The server did not report token usage for some levels, so tokens were counted from streamed chunks. A chunk can hold more than one token, so tok/s may be low and ITL high.</div>{{end}}
{{if .Summary}}<section class="readouts" aria-label="Summary">{{range $i, $r := .Summary}}<div class="ro{{if eq $i 0}} key{{end}}"><span class="label">{{.Label}}</span><span class="v">{{na .Value}}{{if .Unit}}<small>&#8239;{{.Unit}}</small>{{end}}</span>{{if .Sub}}<span class="sub">{{.Sub}}</span>{{end}}<span class="hint">{{.Hint}}</span></div>{{end}}</section>{{end}}
{{if .Failures}}<section class="panel"{{if .AllFailed}} style="border-left:3px solid var(--fail)"{{end}}><h2>{{if .AllFailed}}Why every stream failed{{else}}Why some streams failed{{end}}</h2><p class="hint">{{if .AllFailed}}Nothing was measured, so there are no charts.{{else}}Failed streams are left out of the latency and token numbers.{{end}}</p>
<table class="cards" style="margin-top:8px"><thead><tr><th>Reason</th><th class="r">Streams</th></tr></thead><tbody>{{range .Failures}}<tr><td class="c-head mono">{{.Reason}}</td><td class="num r" data-label="Streams">{{.Count}}</td></tr>{{end}}</tbody></table></section>{{end}}
{{if .TTFTSVG}}<section class="panel"><h2>As more users stream at once</h2><p class="hint">x is the number of streams open at the same time. Look for the knee: where tokens per second stop growing but waiting keeps rising.</p>
<div style="margin-top:12px;display:grid;gap:20px;grid-template-columns:repeat(auto-fit,minmax(260px,1fr))">
<div><div class="chead"><span class="label">Time to first token, ms</span><span class="legend"><span><i class="ln" style="background:var(--p50)"></i>p50</span><span><i class="ln" style="background:var(--p99)"></i>p99</span></span></div>{{.TTFTSVG}}</div>
<div><div class="chead"><span class="label">Inter-token latency, ms</span><span class="legend"><span><i class="ln" style="background:var(--p50)"></i>p50</span><span><i class="ln" style="background:var(--p99)"></i>p99</span></span></div>{{.ITLSVG}}</div>
<div><div class="chead"><span class="label">Output tokens per second</span><span class="legend"><span><i class="ln" style="background:var(--accent)"></i>all streams</span><span><i class="dash" style="color:var(--pmax)"></i>one stream p50 ×N</span></span></div>{{.TPSSVG}}</div>
</div></section>{{end}}
{{if .Levels}}<section class="panel"><h2>Per concurrency level</h2><p class="hint">The highlighted row has the highest total output. All times in ms, measured from when each request was sent.{{if .SLO}} Good: requests that met the SLO ({{.SLO}}); a level in red missed it.{{end}}</p>
<div class="tscroll" style="overflow-x:auto"><table class="cards" style="margin-top:10px"><thead><tr><th class="r">Streams</th><th class="r">Requests</th><th class="r">Failed</th><th class="r">TTFT p50</th><th class="r">TTFT p99</th><th class="r">ITL p50</th><th class="r">ITL p99</th><th class="r">E2E p50</th><th class="r">E2E p99</th><th class="r">Total tok/s</th><th class="r">Stream tok/s p50</th>{{if $.SLO}}<th class="r">Good</th><th class="r">Good req/s</th>{{end}}</tr></thead><tbody>
{{range .Levels}}<tr{{if .Best}} class="hl"{{end}}><td class="num r c-head"><b>{{.Conc}}</b>{{if .Estimated}} <span class="flag">est.</span>{{end}}</td><td class="num r" data-label="Requests">{{.Requests}}</td><td class="num r" data-label="Failed"{{if .HasFailed}} style="color:var(--fail)"{{end}}>{{.Failed}}</td><td class="num r" data-label="TTFT p50">{{na .TTFT50}}</td><td class="num r" data-label="TTFT p99">{{na .TTFT99}}</td><td class="num r" data-label="ITL p50">{{na .ITL50}}</td><td class="num r" data-label="ITL p99">{{na .ITL99}}</td><td class="num r" data-label="E2E p50">{{na .E2E50}}</td><td class="num r" data-label="E2E p99">{{na .E2E99}}</td><td class="num r" data-label="Total tok/s"><b>{{.TPS}}</b></td><td class="num r" data-label="Stream tok/s p50">{{.Stream}}</td>{{if $.SLO}}<td class="num r" data-label="Good"{{if not .Meets}} style="color:var(--fail)"{{end}}>{{.GoodPct}}</td><td class="num r" data-label="Good req/s">{{.GoodPerSec}}</td>{{end}}</tr>{{end}}
</tbody></table></div></section>{{end}}
<section class="panel"><h2>Setup</h2><p class="hint" style="margin-bottom:12px">Only the host of the endpoint is shown. API keys and prompt text are never written to reports.</p>
<dl>{{range .Setup}}<div><dt>{{.K}}</dt><dd>{{.V}}</dd></div>{{end}}</dl></section>
<footer><span>Generated by brench · {{.Generated}}</span><span>Self-contained: this file makes no network requests.</span></footer>
</main></body></html>`
