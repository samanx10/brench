package render

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/samanx10/brench/internal/models"
)

type llmView struct {
	l           models.LLMRun
	title, sub  string
	levels      []models.LLMLevel
	best, first *models.LLMLevel
	estimated   bool
	method, env string
	verdict     string
	statusLabel string
	statusFail  bool
}

func buildLLMView(l models.LLMRun) llmView {
	v := llmView{l: l, verdict: strings.TrimSpace(l.Verdict)}
	v.levels = append(v.levels, l.Levels...)
	sort.SliceStable(v.levels, func(i, j int) bool { return v.levels[i].Concurrency < v.levels[j].Concurrency })
	for i := range v.levels {
		lv := &v.levels[i]
		if lv.Requests == 0 {
			continue
		}
		if v.first == nil {
			v.first = lv
		}
		if v.best == nil || lv.OutputTokensPerSec > v.best.OutputTokensPerSec {
			v.best = lv
		}
		if lv.TokensEstimated {
			v.estimated = true
		}
	}
	model := strings.TrimSpace(l.Config.Model)
	v.title = strings.TrimSpace(l.Name)
	if v.title == "" {
		v.title = model
	}
	if v.title == "" {
		v.title = "LLM endpoint"
	}
	var sub []string
	if model != "" && model != v.title {
		sub = append(sub, model)
	}
	if t := displayTarget(l.Config.BaseURL); t != "" {
		sub = append(sub, t)
	}
	v.sub = strings.Join(sub, "  ·  ")

	var conc []string
	for _, c := range l.Config.Concurrency {
		conc = append(conc, strconv.Itoa(c))
	}
	var m []string
	if len(conc) > 0 {
		m = append(m, "concurrency "+strings.Join(conc, ", "))
	}
	if l.Config.DurationSeconds > 0 {
		m = append(m, fmt.Sprintf("%d s per level", l.Config.DurationSeconds))
	} else if l.Config.RequestsPerLevel > 0 {
		m = append(m, fmt.Sprintf("%d requests per level", l.Config.RequestsPerLevel))
	}
	if l.Config.MaxTokens > 0 {
		m = append(m, fmt.Sprintf("max_tokens %d", l.Config.MaxTokens))
	}
	if l.Config.PromptSet != "" {
		m = append(m, l.Config.PromptSet+" prompts")
	}
	if v.estimated {
		m = append(m, "tokens estimated from chunks")
	} else {
		m = append(m, "tokens from server usage")
	}
	v.method = strings.Join(m, " · ")
	v.env = envLine(l.Environment)
	if d := fmtDate(l.CreatedAt); d != "" {
		if v.env != "" {
			v.env += " · "
		}
		v.env += d
	}
	switch l.Status {
	case models.StatusCompleted, "":
	case models.StatusFailed:
		v.statusLabel, v.statusFail = "failed", true
	default:
		v.statusLabel = l.Status
	}
	return v
}

func llmDesc(v llmView) string {
	var parts []string
	if v.verdict != "" {
		parts = append(parts, v.verdict)
	}
	for _, lv := range v.levels {
		parts = append(parts, fmt.Sprintf("concurrency %d: TTFT p50 %s, p99 %s, ITL p50 %s, %s tok/s.", lv.Concurrency, fmtMs(lv.TTFT.P50), fmtMs(lv.TTFT.P99), fmtMs(lv.ITL.P50), fmtRate(lv.OutputTokensPerSec)))
	}
	parts = append(parts, v.method+".")
	return strings.Join(parts, " ")
}

func (c *canvas) llmHeader(v llmView, L, R, y, size float64) {
	p := c.p
	c.wordmark(L, y, size)
	x := R
	if v.statusLabel != "" {
		fg, bg := p.warn, p.warnBg
		if v.statusFail {
			fg, bg = p.fail, p.failBg
		}
		x = c.pill(x, y-4, v.statusLabel, fg, bg, fg, true) - 10
	}
	if v.estimated {
		x = c.pill(x, y-4, "tokens estimated", p.warn, p.warnBg, p.warn, true) - 10
	}
	c.pill(x, y-4, "llm streaming", p.muted, p.surface, p.strong, true)
}

// llmTable draws one row per concurrency level with a tok/s bar.
func (c *canvas) llmTable(v llmView, x, y, w, rowH, size float64) float64 {
	p := c.p
	type col struct {
		h   string
		end float64 // right edge as a fraction of w; 0 = left aligned at x
	}
	cols := []col{{"conc.", 0}, {"TTFT p50", 0.27}, {"TTFT p99", 0.44}, {"ITL p50", 0.61}, {"tok/s", 1}}
	hs := size * 0.68
	for _, cl := range cols {
		if cl.end == 0 {
			c.text(txt{x: x, y: y, size: hs, weight: 600, fill: p.muted, spacing: 1, upper: true}, cl.h)
			continue
		}
		c.text(txt{x: x + cl.end*w, y: y, size: hs, weight: 600, fill: p.muted, spacing: 1, upper: true, anchor: "end"}, cl.h)
	}
	c.line(x, y+10, x+w, y+10, p.strong, 1, "")
	maxTok := 0.0
	for _, lv := range v.levels {
		maxTok = math.Max(maxTok, lv.OutputTokensPerSec)
	}
	y += 10
	valueW := textWidth("00,000", size, true) + 12
	bx := x + 0.66*w
	track := x + w - valueW - bx
	for i, lv := range v.levels {
		ry := y + float64(i+1)*rowH - rowH*0.34
		best := v.best != nil && lv.Concurrency == v.best.Concurrency
		c.text(txt{x: x, y: ry, size: size, weight: 700, fill: p.ink, mono: true}, strconv.Itoa(lv.Concurrency))
		for j, val := range []float64{lv.TTFT.P50, lv.TTFT.P99, lv.ITL.P50} {
			c.text(txt{x: x + cols[j+1].end*w, y: ry, size: size, fill: p.ink, mono: true, anchor: "end"}, fmtMs(val))
		}
		barW := 0.0
		if maxTok > 0 {
			barW = math.Max(3, lv.OutputTokensPerSec/maxTok*track)
		}
		fill := p.strong
		if best {
			fill = p.accent
		}
		c.rect(bx, ry-size*0.72, barW, size*0.8, 3, fill, "")
		weight := 500
		if best {
			weight = 700
		}
		c.text(txt{x: x + w, y: ry, size: size, fill: p.ink, mono: true, anchor: "end", weight: weight}, fmtRate(lv.OutputTokensPerSec))
		if lv.Failed > 0 {
			c.text(txt{x: bx, y: ry + size*0.55, size: size * 0.6, fill: p.fail}, fmtInt(lv.Failed)+" failed")
		}
		c.line(x, y+float64(i+1)*rowH, x+w, y+float64(i+1)*rowH, p.line, 1, "")
	}
	return y + float64(len(v.levels))*rowH
}

func (c *canvas) llmHero(v llmView, L, y, big float64) float64 {
	p := c.p
	if v.best == nil {
		c.text(txt{x: L, y: y + big*0.5, size: big * 0.3, fill: p.muted}, "No streams completed.")
		return y + big
	}
	c.text(txt{x: L, y: y, size: big * 0.15, weight: 600, fill: p.accent, spacing: 1.6, upper: true}, "peak output")
	c.spans(L-4, y+big, "", span{s: fmtRate(v.best.OutputTokensPerSec), size: big, weight: 700, fill: p.ink, track: -big / 30}, span{s: "tok/s", size: big * 0.32, fill: p.muted, dx: 10})
	c.text(txt{x: L, y: y + big*1.36, size: big * 0.17, fill: p.muted}, fmt.Sprintf("all streams together at concurrency %d", v.best.Concurrency))
	y += big * 1.36
	if v.first != nil {
		y += big * 0.5
		c.text(txt{x: L, y: y, size: big * 0.15, weight: 600, fill: p.p99, spacing: 1.6, upper: true}, fmt.Sprintf("time to first token · concurrency %d", v.first.Concurrency))
		n, u := msParts(v.first.TTFT.P50)
		c.spans(L-2, y+big*0.62, "", span{s: n, size: big * 0.55, weight: 700, fill: p.ink, track: -big / 60}, span{s: u + " p50", size: big * 0.2, fill: p.muted, dx: 8},
			span{s: "·  p99 " + fmtMs(v.first.TTFT.P99), size: big * 0.2, fill: p.muted, dx: 14})
		y += big * 0.62
	}
	return y
}

// LLMOG renders the 1200x630 Open Graph card for an LLM run.
func LLMOG(l models.LLMRun, o Options) string {
	v := buildLLMView(l)
	p := o.palette()
	c := newCanvas(1200, 630, p, v.title+" · brench llm", llmDesc(v))
	const L, R = 64.0, 1136.0
	c.llmHeader(v, L, R, 84, 26)
	c.text(txt{x: L, y: 152, size: 40, weight: 700, fill: p.ink, spacing: -0.6}, fit(v.title, 40, R-L, false))
	if v.sub != "" {
		c.text(txt{x: L, y: 188, size: 18, fill: p.muted, mono: true}, fit(v.sub, 18, R-L, true))
	}
	c.llmHero(v, L, 250, 92)
	levels := v
	if len(levels.levels) > 6 {
		levels.levels = levels.levels[:6]
	}
	c.llmTable(levels, 600, 256, R-600, 40, 18)
	if v.verdict != "" {
		c.text(txt{x: L, y: 556, size: 16, fill: p.ink}, fit(v.verdict, 16, R-L, false))
	}
	c.footer(L, R, 578, v.method, v.env)
	return c.String()
}

// LLMPoster renders the tall 1080x1350 poster for an LLM run.
func LLMPoster(l models.LLMRun, o Options) string {
	v := buildLLMView(l)
	p := o.palette()
	c := newCanvas(1080, 1350, p, v.title+" · brench llm", llmDesc(v))
	const L, R = 72.0, 1008.0
	c.llmHeader(v, L, R, 100, 30)
	y := 196.0
	for _, ln := range wrap(v.title, 50, R-L, 2) {
		c.text(txt{x: L, y: y, size: 50, weight: 700, fill: p.ink, spacing: -0.8}, ln)
		y += 60
	}
	if v.sub != "" {
		c.text(txt{x: L, y: y - 8, size: 20, fill: p.muted, mono: true}, fit(v.sub, 20, R-L, true))
		y += 30
	}
	y = c.llmHero(v, L, y+60, 140)
	y += 80
	c.text(txt{x: L, y: y, size: 14, weight: 600, fill: p.muted, spacing: 1.4, upper: true}, "every concurrency level")
	levels := v
	if len(levels.levels) > 8 {
		levels.levels = levels.levels[:8]
	}
	y = c.llmTable(levels, L, y+40, R-L, 52, 22)
	if v.verdict != "" {
		y += 50
		for _, ln := range wrap(v.verdict, 22, R-L, 3) {
			c.text(txt{x: L, y: y, size: 22, fill: p.ink}, ln)
			y += 32
		}
	}
	c.footerTall(L, R, 1236, v.method, v.env)
	return c.String()
}
