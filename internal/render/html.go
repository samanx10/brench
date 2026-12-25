package render

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"github.com/samanx10/brench/internal/insights"
	"github.com/samanx10/brench/internal/models"
)

// htmlPage wraps the dark and light posters plus a Markdown-equivalent table in
// one self-contained page that follows the reader's colour scheme. Used by
// `brench report --html` for comparisons and LLM runs (runs use the full HTML
// report from internal/server).
func htmlPage(w io.Writer, title, dark, light, table string) error {
	var b bytes.Buffer
	b.WriteString(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>`)
	b.WriteString(esc(title))
	b.WriteString(` · brench</title>
<style>
:root{--bg:#f7f5f0;--ink:#23262f;--muted:#575b66;--line:#dedad2}
@media (prefers-color-scheme:dark){:root{--bg:#16181d;--ink:#eceae5;--muted:#b4b8c2;--line:#30343c}}
body{margin:0;background:var(--bg);color:var(--ink);font:14px/1.5 system-ui,-apple-system,"Segoe UI",Roboto,sans-serif}
main{max-width:1080px;margin:0 auto;padding:24px 16px 48px;display:grid;grid-template-columns:minmax(0,1fr);gap:24px}
.tbl{overflow-x:auto}
.poster svg{display:block;width:100%;height:auto;border-radius:10px;border:1px solid var(--line)}
.poster .light{display:none}
@media (prefers-color-scheme:light){.poster .dark{display:none}.poster .light{display:block}}
table{border-collapse:collapse;width:100%;font-size:13px}th,td{padding:8px 10px 8px 0;border-bottom:1px solid var(--line);text-align:right;font-variant-numeric:tabular-nums}
th:first-child,td:first-child{text-align:left}th{font-size:11px;letter-spacing:.06em;text-transform:uppercase;color:var(--muted)}
footer{font-size:12px;color:var(--muted)}
.short{margin:0 0 12px;font-size:15px}.noise{margin:0 0 12px;font-size:13px;color:var(--muted)}
</style></head><body><main>
<div class="poster"><div class="dark">`)
	b.WriteString(dark)
	b.WriteString(`</div><div class="light">`)
	// both posters live in one document: keep their element ids unique
	b.WriteString(strings.NewReplacer(`id="t"`, `id="tl"`, `id="d"`, `id="dl"`, `aria-labelledby="t d"`, `aria-labelledby="tl dl"`).Replace(light))
	b.WriteString("</div></div>\n")
	// a wide table scrolls on its own instead of widening the page (and the poster) on a phone
	b.WriteString(`<div class="tbl">`)
	b.WriteString(table)
	b.WriteString("</div>\n")
	b.WriteString(`<footer>Made with brench. The method line on the poster says how these numbers were measured.</footer>
</main></body></html>
`)
	_, err := w.Write(b.Bytes())
	return err
}

// VsHTML writes a self-contained HTML page for a comparison.
func VsHTML(w io.Writer, c models.Comparison) error {
	v := buildVsView(c)
	var t bytes.Buffer
	if rd := insights.ReadComparison(c); rd.Headline != "" {
		fmt.Fprintf(&t, "<p class=\"short\"><strong>In short:</strong> %s.</p>\n", esc(rd.Headline))
		if rd.Noise != "" {
			fmt.Fprintf(&t, "<p class=\"noise\">%s</p>\n", esc(rd.Noise))
		}
	}
	fmt.Fprintf(&t, "<table><thead><tr><th>Metric</th><th>%s</th><th>%s</th><th>Ratio B/A</th><th>95%% CI</th><th>p</th><th>Result</th></tr></thead><tbody>\n", esc(v.labelA), esc(v.labelB))
	for _, m := range v.c.Metrics {
		r := readMetric(m)
		res := "no significant difference"
		if r.winner != "" {
			res = v.side(r.winner) + " " + fmtFactor(r.factor) + " " + r.word
		}
		ci := "–"
		if m.CILow > 0 && m.CIHigh > 0 {
			ci = fmtFactor(m.CILow) + "–" + fmtFactor(m.CIHigh)
		}
		fmt.Fprintf(&t, "<tr><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td></tr>\n",
			esc(r.label), esc(fmtMetric(m.A, m.Unit)), esc(fmtMetric(m.B, m.Unit)), esc(fmtFactor(m.Ratio)), esc(ci), esc(fmtP(m.P)), esc(res))
	}
	t.WriteString("</tbody></table>\n")
	return htmlPage(w, v.title, VsPoster(c, Options{Theme: "dark"}), VsPoster(c, Options{Theme: "light"}), t.String())
}

// LLMHTML writes a self-contained HTML page for an LLM run.
func LLMHTML(w io.Writer, l models.LLMRun) error {
	v := buildLLMView(l)
	var t bytes.Buffer
	t.WriteString("<table><thead><tr><th>Concurrency</th><th>Requests</th><th>Failed</th><th>TTFT p50</th><th>TTFT p99</th><th>ITL p50</th><th>ITL p99</th><th>Output tok/s</th></tr></thead><tbody>\n")
	for _, lv := range v.levels {
		fmt.Fprintf(&t, "<tr><td>%d</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td></tr>\n",
			lv.Concurrency, fmtInt(lv.Requests), fmtInt(lv.Failed), fmtMs(lv.TTFT.P50), fmtMs(lv.TTFT.P99), fmtMs(lv.ITL.P50), fmtMs(lv.ITL.P99), fmtRate(lv.OutputTokensPerSec))
	}
	t.WriteString("</tbody></table>\n")
	return htmlPage(w, v.title, LLMPoster(l, Options{Theme: "dark"}), LLMPoster(l, Options{Theme: "light"}), t.String())
}
