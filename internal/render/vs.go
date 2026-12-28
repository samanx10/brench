package render

import (
	"fmt"
	"math"
	"strings"

	"github.com/samanx10/brench/internal/models"
)

// metricRead is one VsMetric turned into words: who won, by how much, with
// the CI expressed in the same direction as the factor.
type metricRead struct {
	m            models.VsMetric
	label        string // "p99", "throughput"
	winner       string // "a", "b" or ""
	factor       float64
	ciLo, ciHi   float64
	word         string // "faster", "more throughput", "fewer errors"
	significant  bool
	headlineText string // "2.9× faster at p99"
}

func metricLabel(name string) string {
	switch name {
	case "p999":
		return "p99.9"
	case "errorRate":
		return "error rate"
	case "throughput":
		return "throughput"
	}
	return name
}

func readMetric(m models.VsMetric) metricRead {
	r := metricRead{m: m, label: metricLabel(m.Name)}
	r.significant = m.Significant && (m.Better == "a" || m.Better == "b")
	if r.significant {
		r.winner = m.Better
	}
	ratio, lo, hi := m.Ratio, m.CILow, m.CIHigh // B / A
	if ratio <= 0 || math.IsNaN(ratio) || math.IsInf(ratio, 0) {
		if m.A > 0 {
			ratio = m.B / m.A
		}
	}
	// Express the factor so it is >= 1 and favours the side that is better.
	bBigger := ratio >= 1
	if r.winner == "" {
		r.factor = ratio
		r.ciLo, r.ciHi = lo, hi
	} else if bBigger {
		r.factor, r.ciLo, r.ciHi = ratio, lo, hi
	} else if ratio > 0 {
		r.factor = 1 / ratio
		if hi > 0 {
			r.ciLo = 1 / hi
		}
		if lo > 0 {
			r.ciHi = 1 / lo
		}
	}
	switch {
	case m.Name == "throughput" || strings.Contains(m.Name, "PerSec") || strings.Contains(m.Name, "tok"):
		r.word = "the throughput"
		r.headlineText = fmtFactor(r.factor) + " the throughput"
	case m.Name == "errorRate":
		r.word = "fewer errors"
		r.headlineText = fmtFactor(r.factor) + " fewer errors"
	default:
		r.word = "faster"
		r.headlineText = fmtFactor(r.factor) + " faster at " + r.label
	}
	return r
}

func fmtMetric(v float64, unit string) string {
	switch unit {
	case "ms":
		return fmtMs(v)
	case "%":
		return fmtPct(v)
	case "":
		return fmtRate(v)
	}
	return fmtRate(v) + " " + unit
}

type vsView struct {
	c                models.Comparison
	labelA, labelB   string
	title, subtitle  string
	head             *metricRead
	bars             []metricRead
	method, env      string
	statusLabel      string
	statusFail       bool
	verdictSentence  string
	statLine         string
	roundsLine       string
	targetA, targetB string
}

// headlineMetric picks the metric the poster, OG card and badge lead with. It
// makes the same choice as compare.Verdict: the first significant metric of
// p99, throughput and p50, and p99 when none is significant (then p50 and
// throughput when p99 is missing).
func headlineMetric(byName map[string]models.VsMetric) (models.VsMetric, bool) {
	for _, n := range []string{"p99", "throughput", "p50"} {
		if m, ok := byName[n]; ok && m.Significant && (m.Better == "a" || m.Better == "b") {
			return m, true
		}
	}
	for _, n := range []string{"p99", "p50", "throughput"} {
		if m, ok := byName[n]; ok {
			return m, true
		}
	}
	return models.VsMetric{}, false
}

func sideLabel(s models.VsSide, cfg string, fallback string) string {
	for _, v := range []string{s.Label, cfg, displayTarget(s.Target)} {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return fallback
}

func buildVsView(c models.Comparison) vsView {
	c, u := withUnits(c)
	v := vsView{c: c}
	v.labelA = sideLabel(c.A, c.Config.LabelA, "A")
	v.labelB = sideLabel(c.B, c.Config.LabelB, "B")
	v.targetA = displayTarget(firstNonEmpty(c.A.Target, c.Config.TargetA))
	v.targetB = displayTarget(firstNonEmpty(c.B.Target, c.Config.TargetB))
	v.title = strings.TrimSpace(c.Name)
	if v.title == "" {
		v.title = v.labelA + " vs " + v.labelB
	}

	byName := map[string]models.VsMetric{}
	for _, m := range c.Metrics {
		byName[m.Name] = m
	}
	if m, ok := headlineMetric(byName); ok {
		hm := readMetric(m)
		v.head = &hm
	}
	if v.head == nil && len(c.Metrics) > 0 {
		hm := readMetric(c.Metrics[0])
		v.head = &hm
	}
	for _, n := range []string{"p50", "p99", "throughput"} {
		if m, ok := byName[n]; ok {
			v.bars = append(v.bars, readMetric(m))
		}
	}
	if m, ok := byName["errorRate"]; ok && (m.A > 0 || m.B > 0) {
		v.bars = append(v.bars, readMetric(m))
	}
	if len(v.bars) == 0 {
		for i, m := range c.Metrics {
			if i == 3 {
				break
			}
			v.bars = append(v.bars, readMetric(m))
		}
	}

	if h := v.head; h != nil {
		if h.winner != "" {
			v.verdictSentence = v.side(h.winner) + " is " + h.headlineText
			ci := ""
			if h.ciLo > 0 && h.ciHi > 0 {
				ci = "95% CI " + fmtFactor(h.ciLo) + "–" + fmtFactor(h.ciHi) + " · "
			}
			v.statLine = ci + fmtP(h.m.P)
		} else if c.Winner == "" && strings.HasPrefix(c.Verdict, "No winner:") {
			// a side failed too many requests for its latency to mean
			// anything (compare.failureVerdict): say that, as the terminal
			// and brench vs --md do, never "no significant difference"
			v.verdictSentence = strings.TrimSpace(c.Verdict)
			v.statLine = ""
		} else {
			v.verdictSentence = "No significant difference at " + h.label
			v.statLine = "ratio " + fmtFactor(h.factor)
			if h.ciLo > 0 && h.ciHi > 0 {
				v.statLine += " (95% CI " + fmtFactor(h.ciLo) + "–" + fmtFactor(h.ciHi) + ")"
			}
			v.statLine += " · " + fmtP(h.m.P)
		}
		v.roundsLine = roundsLine(v, *h)
	} else {
		v.verdictSentence = strings.TrimSpace(c.Verdict)
	}

	base := c.Config.Base
	rounds := c.Config.Rounds
	if rounds == 0 {
		rounds = max(len(c.A.Rounds), len(c.B.Rounds))
	}
	var m []string
	m = append(m, fmt.Sprintf("%d interleaved rounds × %d s", rounds, c.Config.RoundSeconds))
	if base.RequestsPerSecond > 0 && base.Executor != models.ExecutorClosed {
		m = append(m, "constant rate "+fmtRate(float64(base.RequestsPerSecond))+" "+u.Rate)
	} else if base.Workers > 0 {
		m = append(m, fmt.Sprintf("closed loop, %d conns", base.Workers))
	}
	if base.WarmupSeconds > 0 {
		m = append(m, fmt.Sprintf("%d s warmup", base.WarmupSeconds))
	}
	m = append(m, "Mann–Whitney U, bootstrap 95% CI")
	v.method = strings.Join(m, " · ")
	v.env = envLine(c.Environment)
	if d := fmtDate(c.CreatedAt); d != "" {
		if v.env != "" {
			v.env += " · "
		}
		v.env += d
	}
	switch c.Status {
	case models.StatusCompleted, "":
	case models.StatusFailed:
		v.statusLabel, v.statusFail = "failed", true
	default:
		v.statusLabel = c.Status
	}
	v.subtitle = v.targetA + "  vs  " + v.targetB
	return v
}

// roundsLine says how consistent the headline result was across rounds:
// "Rust had the lower p99 in 6 of 6 paired rounds".
func roundsLine(v vsView, h metricRead) string {
	n := min(len(h.m.RoundsA), len(h.m.RoundsB))
	if n == 0 {
		return ""
	}
	who := h.winner
	if who == "" {
		who = "b" // no winner: show how often B came out ahead, to show the noise
	}
	wins := 0
	for i := 0; i < n; i++ {
		mine, other := h.m.RoundsB[i], h.m.RoundsA[i]
		if who == "a" {
			mine, other = other, mine
		}
		if (h.m.LowerIsBetter && mine < other) || (!h.m.LowerIsBetter && mine > other) {
			wins++
		}
	}
	adj := "lower"
	if !h.m.LowerIsBetter {
		adj = "higher"
	}
	return fmt.Sprintf("%s had the %s %s in %d of %d paired rounds", v.side(who), adj, h.label, wins, n)
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func (v vsView) side(s string) string {
	if s == "a" {
		return v.labelA
	}
	if s == "b" {
		return v.labelB
	}
	return ""
}

func (v vsView) color(p palette, s string) string {
	if s == "a" {
		return p.sideA
	}
	return p.sideB
}

func vsDesc(v vsView) string {
	parts := []string{v.verdictSentence}
	if v.statLine != "" {
		parts = append(parts, "("+v.statLine+")")
	}
	for _, b := range v.bars {
		parts = append(parts, fmt.Sprintf("%s: %s %s, %s %s.", b.label, v.labelA, fmtMetric(b.m.A, b.m.Unit), v.labelB, fmtMetric(b.m.B, b.m.Unit)))
	}
	parts = append(parts, v.method+".")
	return strings.Join(parts, " ")
}

// vsHeader draws the wordmark, pills and the "A vs B" title line. Returns y below it.
func (c *canvas) vsHeader(v vsView, L, R, y, wmSize, titleSize float64) float64 {
	p := c.p
	c.wordmark(L, y, wmSize)
	x := R
	if v.statusLabel != "" {
		fg, bg := p.warn, p.warnBg
		if v.statusFail {
			fg, bg = p.fail, p.failBg
		}
		x = c.pill(x, y-4, v.statusLabel, fg, bg, fg, true) - 10
	}
	rounds := v.c.Config.Rounds
	if rounds == 0 {
		rounds = len(v.c.A.Rounds)
	}
	c.pill(x, y-4, fmt.Sprintf("comparison · %d rounds", rounds), p.muted, p.surface, p.strong, true)
	return y
}

// vsTitle draws "LabelA vs LabelB" with side swatches, truncating fairly.
func (c *canvas) vsTitle(v vsView, L, R, y, size float64) {
	p := c.p
	half := (R - L - textWidth(" vs ", size, false) - 2*size*0.9) / 2
	a := fit(v.labelA, size, half, false)
	b := fit(v.labelB, size, half, false)
	sw := size * 0.5
	c.rect(L, y-size*0.62, sw, sw, 3, p.sideA, "")
	c.spans(L+sw+size*0.3, y, "",
		span{s: a, size: size, weight: 700, fill: p.ink},
		span{s: " vs ", size: size * 0.7, weight: 400, fill: p.subtle},
	)
	bx := L + sw + size*0.3 + textWidth(a, size, false) + textWidth(" vs ", size*0.7, false) + size*0.12
	c.rect(bx, y-size*0.62, sw, sw, 3, p.sideB, "")
	c.text(txt{x: bx + sw + size*0.3, y: y, size: size, weight: 700, fill: p.ink}, b)
}

// vsHero draws the headline factor and verdict. Returns y below it.
func (c *canvas) vsHero(v vsView, L, R, y float64, big float64) float64 {
	p := c.p
	h := v.head
	if h == nil {
		for _, ln := range wrap(v.verdictSentence, big*0.32, R-L, 2) {
			c.text(txt{x: L, y: y, size: big * 0.32, weight: 600, fill: p.ink}, ln)
			y += big * 0.42
		}
		return y
	}
	if h.winner != "" {
		col := v.color(p, h.winner)
		c.text(txt{x: L, y: y, size: big * 0.2, weight: 600, fill: col, spacing: 1.4, upper: true}, fit(v.side(h.winner)+" is", big*0.2, R-L, false))
		num := fmtFactor(h.factor)
		c.text(txt{x: L - 4, y: y + big*1.02, size: big, weight: 700, fill: p.ink, spacing: -big / 28}, num)
		nx := L + textWidth(num, big, false) - big/28*float64(len([]rune(num))) + big*0.14
		word := h.word
		if word == "faster" {
			c.text(txt{x: nx, y: y + big*0.62, size: big * 0.34, weight: 600, fill: p.ink}, "faster")
			c.text(txt{x: nx, y: y + big*1.0, size: big * 0.34, weight: 400, fill: p.muted}, "at "+h.label)
		} else {
			c.text(txt{x: nx, y: y + big*0.62, size: big * 0.3, weight: 600, fill: p.ink}, word)
		}
	} else {
		// A ratio that is not significant never gets headline type: the big
		// text is the finding itself, and the ratio stays in the stat line.
		c.text(txt{x: L, y: y, size: big * 0.2, weight: 600, fill: p.muted, spacing: 1.4, upper: true}, fit("same "+h.label+", within noise", big*0.2, R-L, false))
		head := "No significant difference"
		size := big * 0.5
		if w := textWidth(head, size, false); w > R-L {
			size *= (R - L) / w
		}
		c.text(txt{x: L - 2, y: y + big*0.7, size: size, weight: 700, fill: p.ink, spacing: -size / 40}, head)
		c.text(txt{x: L, y: y + big*1.02, size: big * 0.2, fill: p.muted}, fit("at "+h.label+" between "+v.labelA+" and "+v.labelB, big*0.2, R-L, false))
	}
	y += big*1.02 + big*0.36
	raw := fmt.Sprintf("%s %s  ·  %s %s", v.labelA, fmtMetric(h.m.A, h.m.Unit), v.labelB, fmtMetric(h.m.B, h.m.Unit))
	c.text(txt{x: L, y: y, size: big * 0.17, fill: p.ink, mono: true}, fit(raw, big*0.17, R-L, true))
	y += big * 0.25
	c.text(txt{x: L, y: y, size: big * 0.15, fill: p.muted}, fit(v.statLine, big*0.15, R-L, false))
	if v.roundsLine != "" {
		y += big * 0.22
		c.text(txt{x: L, y: y, size: big * 0.15, fill: p.muted}, fit(v.roundsLine, big*0.15, R-L, false))
	}
	return y
}

// vsBars draws per-metric paired bars with raw values and a ratio tag.
func (c *canvas) vsBars(v vsView, x, y, w float64, groupH, size float64) float64 {
	p := c.p
	barH := size * 0.95
	valueW := size * 7
	const labelW = 0.0
	for _, b := range v.bars {
		mx := math.Max(b.m.A, b.m.B)
		// header: metric label + verdict tag
		c.text(txt{x: x, y: y, size: size, weight: 700, fill: p.ink, mono: true}, b.label)
		hint := "lower is better"
		if !b.m.LowerIsBetter {
			hint = "higher is better"
		}
		c.text(txt{x: x + textWidth(b.label, size, true) + 10, y: y, size: size * 0.8, fill: p.subtle}, hint)
		tag, tagFill := "no significant difference", p.subtle
		if b.winner != "" {
			tag = v.side(b.winner) + " " + fmtFactor(b.factor)
			switch b.word {
			case "faster":
				tag += " faster"
			case "the throughput":
				tag += " the throughput"
			default:
				tag += " " + b.word
			}
			tagFill = v.color(p, b.winner)
		}
		c.text(txt{x: x + w, y: y, size: size * 0.85, weight: 600, fill: tagFill, anchor: "end"}, fit(tag, size*0.85, w*0.55, false))
		for i, side := range []string{"a", "b"} {
			val := b.m.A
			if side == "b" {
				val = b.m.B
			}
			by := y + size*0.75 + float64(i)*(barH+6)
			bw := 0.0
			track := w - labelW - valueW
			if mx > 0 {
				bw = math.Max(3, val/mx*track)
			}
			col := v.color(p, side)
			op := ""
			if b.winner != "" && b.winner != side {
				op = ` fill-opacity="0.55"`
			}
			c.rect(x+labelW, by, bw, barH, 3, col, op)
			c.text(txt{x: x + labelW + bw + 10, y: by + barH*0.78, size: size * 0.9, fill: p.ink, mono: true, weight: 600}, fmtMetric(val, b.m.Unit))
		}
		y += groupH
	}
	return y
}

// VsOG renders the 1200x630 Open Graph card for a comparison.
func VsOG(c models.Comparison, o Options) string {
	v := buildVsView(c)
	p := o.palette()
	cv := newCanvas(1200, 630, p, v.title+" · brench vs", vsDesc(v))
	const L, R = 64.0, 1136.0
	cv.vsHeader(v, L, R, 84, 26, 0)
	cv.vsTitle(v, L, R, 160, 44)
	if c.Name != "" {
		cv.text(txt{x: L, y: 196, size: 18, fill: p.muted}, fit(c.Name, 18, R-L, false))
	} else if strings.TrimSpace(v.subtitle) != "vs" {
		cv.text(txt{x: L, y: 196, size: 17, fill: p.muted, mono: true}, fit(v.subtitle, 17, R-L, true))
	}
	cv.vsHero(v, L, 600, 262, 112)
	cv.vsBars(v, 650, 262, R-650, 92, 18)
	cv.legendSides(v, L, 548)
	cv.footer(L, R, 572, v.method, v.env)
	return cv.String()
}

// legendSides prints "■ A target  ■ B target".
func (c *canvas) legendSides(v vsView, x, y float64) {
	p := c.p
	for _, s := range []struct{ label, target, col string }{{v.labelA, v.targetA, p.sideA}, {v.labelB, v.targetB, p.sideB}} {
		c.rect(x, y-11, 12, 12, 2, s.col, "")
		t := s.label
		if s.target != "" && s.target != s.label {
			t += "  " + s.target
		}
		t = fit(t, 14, 500, false)
		c.text(txt{x: x + 20, y: y, size: 14, fill: p.muted}, t)
		x += 20 + textWidth(t, 14, false) + 32
	}
}

// VsPoster renders the tall 1080x1350 poster for a comparison.
func VsPoster(c models.Comparison, o Options) string {
	v := buildVsView(c)
	p := o.palette()
	cv := newCanvas(1080, 1350, p, v.title+" · brench vs", vsDesc(v))
	const L, R = 72.0, 1008.0
	cv.vsHeader(v, L, R, 100, 30, 0)
	y := 200.0
	if c.Name != "" {
		for _, ln := range wrap(c.Name, 24, R-L, 2) {
			cv.text(txt{x: L, y: y - 30, size: 24, fill: p.muted}, ln)
			y += 32
		}
	}
	cv.vsTitle(v, L, R, y+20, 56)
	y = cv.vsHero(v, L, R, y+130, 150)

	y += 60
	cv.text(txt{x: L, y: y, size: 14, weight: 600, fill: p.muted, spacing: 1.4, upper: true}, "head to head")
	y = cv.vsBars(v, L, y+44, R-L, 104, 21)

	// per-round dots for the headline metric
	if h := v.head; h != nil && (len(h.m.RoundsA) > 0 || len(h.m.RoundsB) > 0) && y < 1110 {
		cv.text(txt{x: L, y: y, size: 14, weight: 600, fill: p.muted, spacing: 1.4, upper: true}, h.label+" in every round")
		cv.roundDots(v, *h, L, y+24, R-L, 1176-(y+24))
	}
	cv.legendSides(v, L, 1206)
	cv.footerTall(L, R, 1236, v.method, v.env)
	return cv.String()
}

// roundDots plots each round's value per side on one shared horizontal axis.
func (c *canvas) roundDots(v vsView, h metricRead, x, y, w, hgt float64) {
	p := c.p
	if hgt < 60 {
		return
	}
	all := append(append([]float64{}, h.m.RoundsA...), h.m.RoundsB...)
	mx := 0.0
	for _, a := range all {
		mx = math.Max(mx, a)
	}
	top, ticks := niceTicks(mx, 4)
	labelW := 110.0
	px, pw := x+labelW, w-labelW
	rowY := []float64{y + hgt*0.28, y + hgt*0.62}
	for _, t := range append([]float64{0}, ticks...) {
		tx := px + t/top*pw
		c.line(tx, y, tx, y+hgt*0.8, p.grid, 1, "")
		anchor := "middle"
		if t == top {
			anchor = "end"
		}
		c.text(txt{x: tx, y: y + hgt*0.8 + 20, size: 13, fill: p.subtle, mono: true, anchor: anchor}, fmtMetric(t, h.m.Unit))
	}
	for i, side := range []string{"a", "b"} {
		vals := h.m.RoundsA
		if side == "b" {
			vals = h.m.RoundsB
		}
		c.text(txt{x: x, y: rowY[i] + 5, size: 16, weight: 600, fill: p.ink}, fit(v.side(side), 16, labelW-12, false))
		for _, val := range vals {
			c.raw(fmt.Sprintf(`<circle cx="%s" cy="%s" r="7" fill="%s" fill-opacity="0.85"/>`, f1(px+math.Min(val, top)/top*pw), f1(rowY[i]), v.color(p, side)))
		}
	}
}
