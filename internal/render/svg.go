package render

import (
	"fmt"
	"strings"
)

// canvas is a tiny SVG writer. Every text helper escapes its content.
type canvas struct {
	b    strings.Builder
	p    palette
	w, h float64
}

func newCanvas(w, h float64, p palette, title, desc string) *canvas {
	c := &canvas{p: p, w: w, h: h}
	fmt.Fprintf(&c.b, `<svg xmlns="http://www.w3.org/2000/svg" width="%g" height="%g" viewBox="0 0 %g %g" role="img" aria-labelledby="t d">`+"\n", w, h, w, h)
	fmt.Fprintf(&c.b, "<title id=\"t\">%s</title>\n<desc id=\"d\">%s</desc>\n", esc(title), esc(desc))
	fmt.Fprintf(&c.b, `<rect width="%g" height="%g" fill="%s"/>`+"\n", w, h, p.bg)
	return c
}

func (c *canvas) String() string { return c.b.String() + "</svg>\n" }

func (c *canvas) raw(s string) { c.b.WriteString(s); c.b.WriteByte('\n') }

func (c *canvas) rect(x, y, w, h, r float64, fill string, extra string) {
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	fmt.Fprintf(&c.b, `<rect x="%s" y="%s" width="%s" height="%s"`, f1(x), f1(y), f1(w), f1(h))
	if r > 0 {
		fmt.Fprintf(&c.b, ` rx="%s"`, f1(r))
	}
	fmt.Fprintf(&c.b, ` fill="%s"%s/>`+"\n", fill, extra)
}

func (c *canvas) line(x1, y1, x2, y2 float64, stroke string, width float64, extra string) {
	fmt.Fprintf(&c.b, `<line x1="%s" y1="%s" x2="%s" y2="%s" stroke="%s" stroke-width="%s"%s/>`+"\n", f1(x1), f1(y1), f1(x2), f1(y2), stroke, f1(width), extra)
}

// txt describes one text element.
type txt struct {
	x, y    float64
	size    float64
	weight  int
	fill    string
	mono    bool
	anchor  string // "start" (default), "middle", "end"
	spacing float64
	upper   bool
}

func (c *canvas) text(t txt, s string) {
	font := fontSans
	if t.mono {
		font = fontMono
	}
	if t.upper {
		s = strings.ToUpper(s)
	}
	fmt.Fprintf(&c.b, `<text x="%s" y="%s" font-family="%s" font-size="%s"`, f1(t.x), f1(t.y), font, f1(t.size))
	if t.weight != 0 && t.weight != 400 {
		fmt.Fprintf(&c.b, ` font-weight="%d"`, t.weight)
	}
	if t.anchor != "" && t.anchor != "start" {
		fmt.Fprintf(&c.b, ` text-anchor="%s"`, t.anchor)
	}
	if t.spacing != 0 {
		fmt.Fprintf(&c.b, ` letter-spacing="%s"`, f1(t.spacing))
	}
	if t.mono {
		c.b.WriteString(` font-variant-numeric="tabular-nums"`)
	}
	fmt.Fprintf(&c.b, ` fill="%s">%s</text>`+"\n", t.fill, esc(s))
}

// span is one run of differently styled text inside a single text element.
type span struct {
	s      string
	size   float64
	weight int
	fill   string
	mono   bool
	dx     float64
	track  float64 // letter-spacing
}

// spans writes several styled runs on one baseline (e.g. big number + unit).
func (c *canvas) spans(x, y float64, anchor string, parts ...span) {
	fmt.Fprintf(&c.b, `<text x="%s" y="%s" font-family="%s"`, f1(x), f1(y), fontSans)
	if anchor != "" && anchor != "start" {
		fmt.Fprintf(&c.b, ` text-anchor="%s"`, anchor)
	}
	c.b.WriteString(">")
	for _, p := range parts {
		c.b.WriteString("<tspan")
		if p.mono {
			fmt.Fprintf(&c.b, ` font-family="%s" font-variant-numeric="tabular-nums"`, fontMono)
		}
		fmt.Fprintf(&c.b, ` font-size="%s"`, f1(p.size))
		if p.weight != 0 && p.weight != 400 {
			fmt.Fprintf(&c.b, ` font-weight="%d"`, p.weight)
		}
		if p.track != 0 {
			fmt.Fprintf(&c.b, ` letter-spacing="%s"`, f1(p.track))
		}
		if p.dx != 0 {
			fmt.Fprintf(&c.b, ` dx="%s"`, f1(p.dx))
		}
		fmt.Fprintf(&c.b, ` fill="%s">%s</tspan>`, p.fill, esc(p.s))
	}
	c.b.WriteString("</text>\n")
}

// wordmark draws the brench mark and the name. The mark is the same trace
// glyph as the web UI and its favicon (path M3 18h4l3-12 4 12 3-6h4 in a
// 24-unit box), drawn as a polyline so the PNG rasterizer can paint it.
func (c *canvas) wordmark(x, y, size float64) float64 {
	w := size * 0.8
	k := w / 18 // the glyph spans x 3..21 and y 6..18 of its 24-unit box
	pt := func(gx, gy float64) string { return f1(x+(gx-3)*k) + "," + f1(y-size*0.08-(18-gy)*k) }
	pts := strings.Join([]string{pt(3, 18), pt(7, 18), pt(10, 6), pt(14, 18), pt(17, 12), pt(21, 12)}, " ")
	c.raw(fmt.Sprintf(`<polyline points="%s" fill="none" stroke="%s" stroke-width="%s" stroke-linejoin="round" stroke-linecap="round"/>`,
		pts, c.p.accent, f1(2.2*k)))
	tx := x + w + size*0.22
	c.text(txt{x: tx, y: y, size: size, weight: 700, fill: c.p.ink, mono: true, spacing: -0.5}, "brench")
	return tx + textWidth("brench", size, true)
}

// pill draws an uppercase tag right-aligned at xr (when right) or left-aligned at x.
// It returns the x of its far edge.
func (c *canvas) pill(x, y float64, label, fg, bg, border string, right bool) float64 {
	size := 13.0
	label = strings.ToUpper(label)
	w := textWidth(label, size, false) + float64(len([]rune(label)))*1.2 + 20
	if right {
		x -= w
	}
	c.rect(x, y-size-6, w, size+12, 4, bg, fmt.Sprintf(` stroke="%s"`, border))
	c.text(txt{x: x + w/2, y: y, size: size, weight: 600, fill: fg, anchor: "middle", spacing: 1.2}, label)
	if right {
		return x
	}
	return x + w
}
