package render

import (
	"fmt"
	"math"
	"strings"

	"github.com/samanx10/brench/internal/insights"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/protowords"
)

// runView is everything a run poster shows, computed once.
type runView struct {
	title, target, load, method, env, date string
	statusLabel, statusKind                string // "", "warn" or "fail"
	assertLabel, assertKind                string // "", "pass" or "fail"
	executor                               string
	lat                                    models.LatencyStats
	count                                  int64
	failed                                 int64
	throughput, target_rps                 float64
	success                                float64
	note                                   string
	noteWarn                               bool
	ladder                                 []ladderRow
	u                                      protowords.Words
	intervals                              []models.IntervalStat
	hint                                   string
}

type ladderRow struct {
	label string
	v     float64
	key   bool
}

func effectiveExecutor(r models.FinalResult) string {
	if r.Omission != nil && r.Omission.Executor != "" {
		return r.Omission.Executor
	}
	cfg := r.Test.Config
	if cfg.Executor != "" {
		return cfg.Executor
	}
	if cfg.RequestsPerSecond > 0 {
		return models.ExecutorConstantRate
	}
	return models.ExecutorClosed
}

func buildRunView(r models.FinalResult) runView {
	cfg := r.Test.Config
	v := runView{lat: r.Latency, executor: effectiveExecutor(r), intervals: r.Intervals, u: protowords.Of(r.Test.Config, r.Environment, r.Stream)}
	v.count = r.Latency.Count
	if v.count == 0 {
		v.count = r.Metrics.TotalRequests
	}
	v.failed = r.Metrics.FailedRequests
	v.throughput = r.Throughput
	v.success = r.SuccessRate
	v.target_rps = r.TargetRPS
	if v.target_rps == 0 && v.executor == models.ExecutorConstantRate {
		v.target_rps = float64(cfg.RequestsPerSecond)
	}

	method := cfg.Method
	if method == "" {
		method = "GET"
	}
	switch cfg.Protocol {
	case models.ProtocolWebSocket:
		method = "WebSocket"
	case models.ProtocolGRPC:
		method = "gRPC"
	}
	v.target = displayTarget(cfg.URL)
	if cfg.Scenario != nil && len(cfg.Scenario.Steps) > 0 {
		mode := cfg.Scenario.Mode
		if mode == "" {
			mode = models.ScenarioWeighted
		}
		v.target = fmt.Sprintf("%s scenario · %d steps · %s", mode, len(cfg.Scenario.Steps), displayTarget(cfg.Scenario.Steps[0].URL))
	}
	switch {
	case strings.TrimSpace(cfg.Name) != "":
		v.title = strings.TrimSpace(cfg.Name)
	case cfg.Scenario != nil && cfg.Scenario.Name != "":
		v.title = cfg.Scenario.Name
	case v.target != "":
		v.title = method + " " + v.target
		if cfg.Scenario == nil {
			v.target = ""
		}
	default:
		v.title = "brench run"
	}

	rateUnit := v.u.Rate
	if u := insights.RateUnit(r); u != "req/s" {
		rateUnit = u // a sequence scenario's rate counts iterations
	}
	if v.executor == models.ExecutorConstantRate {
		v.load = fmt.Sprintf("constant rate %s %s", fmtRate(v.target_rps), rateUnit)
		if len(cfg.Stages) > 0 {
			v.load = fmt.Sprintf("stages up to %s %s", fmtRate(float64(cfg.RequestsPerSecond)), rateUnit)
		} else if cfg.RampUpSeconds > 0 && cfg.RequestsPerSecond > 0 {
			// the target is the schedule's average, under the rate asked for
			v.load = fmt.Sprintf("constant rate %s %s after a %ds ramp", fmtRate(float64(cfg.RequestsPerSecond)), rateUnit, cfg.RampUpSeconds)
		}
	} else {
		w := cfg.Workers
		if w <= 0 {
			w = r.Metrics.ActiveWorkers
		}
		conns := "connections"
		if w == 1 {
			conns = "connection"
		}
		v.load = fmt.Sprintf("closed loop · %d %s", w, conns)
		if cfg.RequestsPerSecond > 0 {
			v.load += fmt.Sprintf(" · throttled to %s %s", fmtRate(float64(cfg.RequestsPerSecond)), rateUnit)
		}
	}

	m := []string{v.load, fmtSeconds(r.DurationSec) + " measured"}
	if r.WarmupSec > 0 {
		m[1] += " after " + fmtSeconds(r.WarmupSec) + " warmup"
	}
	if r.SchemaVersion >= 2 {
		m = append(m, "HDR histogram over all "+fmtInt(v.count)+" "+v.u.Many)
	} else {
		m = append(m, "schema 1 report (sampled percentiles)")
	}
	v.method = strings.Join(m, " · ")
	v.env = envLine(r.Environment)
	v.date = fmtDate(r.Test.CreatedAt)
	if v.date != "" {
		if v.env != "" {
			v.env += " · "
		}
		v.env += v.date
	}

	switch r.Test.Status {
	case models.StatusCompleted, "":
	case models.StatusFailed:
		v.statusLabel, v.statusKind = "failed", "fail"
	default:
		v.statusLabel, v.statusKind = r.Test.Status, "warn"
	}
	if r.Assertions != nil {
		if r.Assertions.Passed {
			v.assertLabel, v.assertKind = "SLO passed", "pass"
		} else {
			v.assertLabel, v.assertKind = "SLO failed", "fail"
		}
	}

	switch {
	case v.executor == models.ExecutorConstantRate && r.Omission != nil && r.Omission.Corrected:
		v.note = "Latency is measured from each " + v.u.One + "'s scheduled send time, so queueing counts"
		if r.ServiceTime != nil && r.ServiceTime.P99 > 0 {
			v.note += " (service time alone: p99 " + fmtMs(r.ServiceTime.P99) + ")"
		}
		v.note += "."
	case v.executor == models.ExecutorClosed:
		v.note = "Closed loop: latency is service time only, queueing delay is not visible. Use --rate for user-facing latency."
		v.noteWarn = true
	}
	if r.Omission != nil && r.Omission.DroppedIterations > 0 {
		v.note = fmt.Sprintf("%s %s could not start (max in flight reached) and are counted as dropped.", fmtInt(r.Omission.DroppedIterations), v.u.Many)
		v.noteWarn = true
	}

	v.ladder = []ladderRow{{"p50", r.Latency.P50, false}, {"p90", r.Latency.P90, false}, {"p95", r.Latency.P95, false}, {"p99", r.Latency.P99, true}}
	if r.Latency.P999 > 0 {
		v.ladder = append(v.ladder, ladderRow{"p99.9", r.Latency.P999, false})
	}
	switch {
	case v.count == 0:
		v.hint = "No " + v.u.Many + " were measured."
	case v.count < 100:
		v.hint = fmt.Sprintf("Only %d %s: p99 is simply the slowest one.", v.count, v.u.Many)
	default:
		v.hint = "99 of 100 " + v.u.Many + " finished faster than this."
	}
	return v
}

func (c *canvas) statusPills(xr, y float64, v runView) {
	x := xr
	if v.assertKind != "" {
		fg, bg := c.p.pass, c.p.passBg
		if v.assertKind == "fail" {
			fg, bg = c.p.fail, c.p.failBg
		}
		x = c.pill(x, y, v.assertLabel, fg, bg, fg, true) - 10
	}
	if v.statusKind != "" {
		fg, bg := c.p.warn, c.p.warnBg
		if v.statusKind == "fail" {
			fg, bg = c.p.fail, c.p.failBg
		}
		x = c.pill(x, y, v.statusLabel, fg, bg, fg, true) - 10
	}
	label := "closed loop"
	if v.executor == models.ExecutorConstantRate {
		label = "constant rate"
	}
	c.pill(x, y, label, c.p.muted, c.p.surface, c.p.strong, true)
}

// ladder draws the percentile rows with linear bars scaled to the largest value.
func (c *canvas) ladder(x, y, w, rowH float64, rows []ladderRow, labelSize, valueSize float64) {
	maxV := 0.0
	for _, r := range rows {
		maxV = math.Max(maxV, r.v)
	}
	labelW := labelSize * 4.2
	valueW := valueSize * 5.6
	barX := x + labelW
	barW := w - labelW - valueW - 16
	barH := rowH * 0.36
	for i, r := range rows {
		cy := y + float64(i)*rowH
		fill, ink, weight := c.p.strong, c.p.ink, 500
		if r.key {
			fill, ink, weight = c.p.p99, c.p.p99, 700
		}
		c.text(txt{x: x, y: cy + labelSize*0.36, size: labelSize, fill: c.p.muted, mono: true, weight: map[bool]int{true: 700, false: 400}[r.key]}, r.label)
		c.rect(barX, cy-barH/2, barW, barH, barH/2, c.p.grid, "")
		bw := 0.0
		if maxV > 0 {
			bw = math.Max(barH, r.v/maxV*barW)
		}
		c.rect(barX, cy-barH/2, bw, barH, barH/2, fill, "")
		c.text(txt{x: x + w, y: cy + valueSize*0.36, size: valueSize, fill: ink, mono: true, anchor: "end", weight: weight}, fmtMs(r.v))
	}
}

type readout struct{ label, value, unit, sub string }

func (v runView) readouts() []readout {
	tpSub := "achieved"
	if v.target_rps > 0 {
		tpSub = "target " + fmtRate(v.target_rps)
	}
	failSub := "0 failed"
	if v.failed > 0 {
		failSub = fmtInt(v.failed) + " failed"
	}
	okSub := "2xx/3xx, no network error"
	if !v.u.IsHTTP() {
		okSub = "no error"
	}
	return []readout{
		{"throughput", fmtRate(v.throughput), v.u.Rate, tpSub},
		{v.u.Many, fmtInt(v.count), "", failSub},
		{"success", fmtPct(v.success), "", okSub},
		{"slowest", fmtMs(v.lat.Max), "", "max latency"},
	}
}

func (c *canvas) readoutRow(x, y, w float64, items []readout, valueSize float64) {
	cell := w / float64(len(items))
	c.line(x, y, x+w, y, c.p.line, 1, "")
	for i, it := range items {
		cx := x + float64(i)*cell
		if i > 0 {
			c.line(cx-12, y+14, cx-12, y+valueSize*2.6, c.p.line, 1, "")
		}
		c.text(txt{x: cx, y: y + 30, size: 13, fill: c.p.muted, weight: 600, spacing: 1.2, upper: true}, it.label)
		parts := []span{{s: fit(it.value, valueSize, cell-20, true), size: valueSize, weight: 600, fill: c.p.ink, mono: true}}
		if it.unit != "" {
			parts = append(parts, span{s: it.unit, size: valueSize * 0.5, fill: c.p.muted, dx: 6})
		}
		c.spans(cx, y+30+valueSize*1.25, "", parts...)
		c.text(txt{x: cx, y: y + 30 + valueSize*1.25 + 24, size: 13, fill: c.p.subtle}, fit(it.sub, 13, cell-20, false))
	}
}

// RunOG renders the 1200x630 Open Graph card for a run.
func RunOG(r models.FinalResult, o Options) string {
	v := buildRunView(r)
	p := o.palette()
	c := newCanvas(1200, 630, p, v.title+" · brench", runDesc(v))
	const L, R = 64.0, 1136.0

	c.wordmark(L, 84, 26)
	c.statusPills(R, 80, v)

	c.text(txt{x: L, y: 152, size: 40, weight: 700, fill: p.ink, spacing: -0.6}, fit(v.title, 40, R-L, false))
	sub := v.load
	if v.target != "" {
		sub = v.target + "  ·  " + v.load
	}
	c.text(txt{x: L, y: 188, size: 18, fill: p.muted, mono: true}, fit(sub, 18, R-L, true))

	// hero: p99
	c.text(txt{x: L, y: 262, size: 15, weight: 600, fill: p.p99, spacing: 1.6, upper: true}, "p99 latency")
	n, u := msParts(v.lat.P99)
	c.spans(L-4, 372, "", span{s: n, size: 124, weight: 700, fill: p.ink, track: -4}, span{s: u, size: 40, fill: p.muted, dx: 10})
	c.text(txt{x: L, y: 412, size: 18, fill: p.muted}, v.hint)

	// percentile ladder
	c.ladder(620, 254, R-620, 36, v.ladder, 16, 18)

	c.readoutRow(L, 444, R-L, v.readouts(), 28)

	if v.note != "" {
		fill := p.subtle
		if v.noteWarn {
			fill = p.warn
		}
		c.text(txt{x: L, y: 562, size: 15, fill: fill}, fit(v.note, 15, R-L, false))
	}
	c.footer(L, R, 584, v.method, v.env)
	return c.String()
}

// footer draws the method line (left) and environment (right) under a rule.
func (c *canvas) footer(L, R, y float64, method, env string) {
	c.line(L, y, R, y, c.p.line, 1, "")
	ew := textWidth(env, 13, false)
	c.text(txt{x: R, y: y + 26, size: 13, fill: c.p.subtle, anchor: "end"}, env)
	c.text(txt{x: L, y: y + 26, size: 13, fill: c.p.muted}, fit(method, 13, R-L-ew-28, false))
}

// footerTall is the poster footer: the method line may wrap to two lines and
// the environment gets its own line, so nothing is truncated.
func (c *canvas) footerTall(L, R, y float64, method, env string) {
	c.line(L, y, R, y, c.p.line, 1, "")
	ly := y + 30
	for _, ln := range wrap(method, 15, R-L, 2) {
		c.text(txt{x: L, y: ly, size: 15, fill: c.p.muted}, ln)
		ly += 22
	}
	c.text(txt{x: L, y: ly + 2, size: 14, fill: c.p.subtle}, fit(env, 14, R-L, false))
}

func runDesc(v runView) string {
	return fmt.Sprintf("p99 %s, p50 %s, %s %s, %s success. %s.", fmtMs(v.lat.P99), fmtMs(v.lat.P50), fmtRate(v.throughput), v.u.Rate, fmtPct(v.success), v.method)
}

// RunPoster renders the tall 1080x1350 poster for a run.
func RunPoster(r models.FinalResult, o Options) string {
	v := buildRunView(r)
	p := o.palette()
	c := newCanvas(1080, 1350, p, v.title+" · brench", runDesc(v))
	const L, R = 72.0, 1008.0

	c.wordmark(L, 100, 30)
	c.statusPills(R, 96, v)

	y := 196.0
	for _, ln := range wrap(v.title, 50, R-L, 2) {
		c.text(txt{x: L, y: y, size: 50, weight: 700, fill: p.ink, spacing: -0.8}, ln)
		y += 60
	}
	if v.target != "" {
		c.text(txt{x: L, y: y - 8, size: 20, fill: p.muted, mono: true}, fit(v.target, 20, R-L, true))
		y += 30
	}
	c.text(txt{x: L, y: y - 8, size: 20, fill: p.muted}, fit(v.load, 20, R-L, false))

	hy := y + 70
	c.text(txt{x: L, y: hy, size: 17, weight: 600, fill: p.p99, spacing: 1.8, upper: true}, "p99 latency")
	n, u := msParts(v.lat.P99)
	c.spans(L-6, hy+148, "", span{s: n, size: 176, weight: 700, fill: p.ink, track: -6}, span{s: u, size: 52, fill: p.muted, dx: 12})
	c.text(txt{x: L, y: hy + 196, size: 21, fill: p.muted}, v.hint)

	ly := hy + 268
	c.text(txt{x: L, y: ly, size: 14, weight: 600, fill: p.muted, spacing: 1.4, upper: true}, "latency percentiles")
	c.ladder(L, ly+40, R-L, 44, v.ladder, 19, 21)

	ry := ly + 40 + float64(len(v.ladder))*44
	c.readoutRow(L, ry, R-L, v.readouts(), 30)

	cy := ry + 150
	c.text(txt{x: L, y: cy, size: 14, weight: 600, fill: p.muted, spacing: 1.4, upper: true}, "every second of the run")
	c.legend(R, cy, []legendItem{{"p50", p.p50}, {"p99", p.p99}})
	c.intervalChart(L, cy+20, R-L, 1166-(cy+20), v.intervals)

	if v.note != "" {
		fill := p.subtle
		if v.noteWarn {
			fill = p.warn
		}
		ny := 1196.0
		for _, ln := range wrap(v.note, 17, R-L, 2) {
			c.text(txt{x: L, y: ny, size: 17, fill: fill}, ln)
			ny += 24
		}
	}
	c.footerTall(L, R, 1236, v.method, v.env)
	return c.String()
}

type legendItem struct{ label, color string }

func (c *canvas) legend(xr, y float64, items []legendItem) {
	x := xr
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		w := textWidth(it.label, 14, true)
		c.text(txt{x: x, y: y, size: 14, fill: c.p.muted, mono: true, anchor: "end"}, it.label)
		x -= w + 8
		c.rect(x-14, y-6, 14, 3, 1.5, it.color, "")
		x -= 30
	}
}

// intervalChart plots per-second p50 and p99 as lines on a shared axis.
func (c *canvas) intervalChart(x, y, w, h float64, iv []models.IntervalStat) {
	p := c.p
	axisW := 70.0
	px, pw := x+axisW, w-axisW
	ph := h - 34
	if len(iv) < 2 {
		c.rect(px, y, pw, ph, 6, p.sunk, fmt.Sprintf(` stroke="%s" stroke-dasharray="4 4"`, p.line))
		c.text(txt{x: px + pw/2, y: y + ph/2 + 6, size: 16, fill: p.subtle, anchor: "middle"}, "Per-second data was not recorded for this run.")
		return
	}
	maxV := 0.0
	for _, s := range iv {
		maxV = math.Max(maxV, s.P99Ms)
	}
	top, ticks := niceTicks(maxV, 4)
	for _, t := range ticks {
		ty := y + ph - t/top*ph
		c.line(px, ty, px+pw, ty, p.grid, 1, "")
		c.text(txt{x: px - 10, y: ty + 5, size: 13, fill: p.subtle, mono: true, anchor: "end"}, fmtMs(t))
	}
	c.line(px, y+ph, px+pw, y+ph, p.strong, 1, "")
	tMax := iv[len(iv)-1].T
	t0 := iv[0].T - 1
	if t0 < 0 {
		t0 = 0
	}
	span := tMax - t0
	if span <= 0 {
		span = 1
	}
	pt := func(t, v float64) string {
		return f1(px+(t-t0)/span*pw) + "," + f1(y+ph-math.Min(v, top)/top*ph)
	}
	var p50, p99 strings.Builder
	for i, s := range iv {
		if i > 0 {
			p50.WriteByte(' ')
			p99.WriteByte(' ')
		}
		p50.WriteString(pt(s.T, s.P50Ms))
		p99.WriteString(pt(s.T, s.P99Ms))
	}
	c.raw(fmt.Sprintf(`<polyline points="%s" fill="none" stroke="%s" stroke-width="2.5" stroke-linejoin="round" stroke-linecap="round"/>`, p50.String(), p.p50))
	c.raw(fmt.Sprintf(`<polyline points="%s" fill="none" stroke="%s" stroke-width="3" stroke-linejoin="round" stroke-linecap="round"/>`, p99.String(), p.p99))
	c.text(txt{x: px, y: y + ph + 26, size: 13, fill: p.subtle, mono: true}, fmtSeconds(t0))
	c.text(txt{x: px + pw, y: y + ph + 26, size: 13, fill: p.subtle, mono: true, anchor: "end"}, fmtSeconds(tMax))
	c.text(txt{x: px + pw/2, y: y + ph + 26, size: 13, fill: p.subtle, anchor: "middle"}, "seconds into the measured window")
}

// niceTicks returns an axis top and evenly spaced ticks (excluding 0).
func niceTicks(maxV float64, n int) (float64, []float64) {
	if maxV <= 0 || math.IsNaN(maxV) || math.IsInf(maxV, 0) {
		return 1, []float64{1}
	}
	raw := maxV / float64(n)
	mag := math.Pow(10, math.Floor(math.Log10(raw)))
	step := mag
	for _, m := range []float64{1, 2, 2.5, 5, 10} {
		if m*mag >= raw {
			step = m * mag
			break
		}
	}
	top := math.Ceil(maxV/step) * step
	var ticks []float64
	for t := step; t <= top+step/1000; t += step {
		ticks = append(ticks, t)
	}
	return top, ticks
}
