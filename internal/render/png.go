package render

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gomedium"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/gomonobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// PNG rasterizes an SVG written by this package (posters and Open Graph
// cards) and writes it as a PNG. It is pure Go: no browser, no rsvg-convert.
//
// It understands the subset of SVG the renderers emit: rect (with rx, fill,
// fill-opacity, stroke), line, polyline, circle, text and tspan (font-size,
// font-weight, text-anchor, letter-spacing, dx), g with inherited attributes
// and scale() transforms. defs, gradients and clip paths are skipped. Text is
// drawn with the embedded Go fonts (BSD licence), so widths differ slightly
// from the system fonts a browser would use.
func PNG(w io.Writer, svg string) error {
	img, err := Rasterize(svg)
	if err != nil {
		return err
	}
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	return enc.Encode(w, img)
}

// PNGBytes is PNG into a byte slice.
func PNGBytes(svg string) ([]byte, error) {
	var b bytes.Buffer
	if err := PNG(&b, svg); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// maxRasterPixels bounds the canvas so a hostile SVG cannot exhaust memory.
const maxRasterPixels = 4096 * 4096

// Rasterize renders svg (see PNG) to an RGBA image.
func Rasterize(svg string) (*image.RGBA, error) {
	dec := xml.NewDecoder(strings.NewReader(svg))
	r := &raster{}
	stack := []gstate{{fill: color.NRGBA{A: 255}, size: 16, scale: 1, opacity: 1}}
	skip := 0
	var tx *textRun
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("svg: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if skip > 0 {
				skip++
				continue
			}
			a := attrMap(t.Attr)
			st := stack[len(stack)-1].inherit(a)
			name := t.Name.Local
			switch name {
			case "svg":
				if r.img == nil {
					w, h := num(a["width"]), num(a["height"])
					if w <= 0 || h <= 0 || w*h > maxRasterPixels {
						return nil, fmt.Errorf("svg: bad size %gx%g", w, h)
					}
					r.img = image.NewRGBA(image.Rect(0, 0, int(math.Ceil(w)), int(math.Ceil(h))))
				}
			case "defs", "clipPath", "linearGradient", "radialGradient", "title", "desc", "style", "script":
				skip = 1
				continue
			}
			if r.img == nil {
				return nil, errors.New("svg: drawing before the <svg> element")
			}
			switch name {
			case "rect":
				r.rect(st, a)
			case "line":
				r.line(st, a)
			case "polyline":
				r.polyline(st, a)
			case "circle":
				r.circle(st, a)
			case "text":
				tx = &textRun{x: num(a["x"]) * st.scale, y: num(a["y"]) * st.scale, anchor: st.anchor}
			case "tspan":
				if tx != nil {
					tx.dx = num(a["dx"]) * st.scale
				}
			}
			stack = append(stack, st)
		case xml.EndElement:
			if skip > 0 {
				skip--
				continue
			}
			if t.Name.Local == "text" && tx != nil {
				r.drawText(tx)
				tx = nil
			}
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if skip > 0 || tx == nil {
				continue
			}
			s := string(t)
			if strings.TrimSpace(s) == "" {
				continue
			}
			tx.parts = append(tx.parts, textPart{s: s, st: stack[len(stack)-1], dx: tx.dx})
			tx.dx = 0
		}
	}
	if r.img == nil {
		return nil, errors.New("svg: no <svg> element")
	}
	return r.img, nil
}

// gstate is the inherited presentation state at one element.
type gstate struct {
	fill    color.NRGBA
	noFill  bool
	size    float64
	weight  int
	mono    bool
	anchor  string
	spacing float64
	scale   float64
	opacity float64 // fill-opacity
}

func (g gstate) inherit(a map[string]string) gstate {
	if v, ok := a["fill"]; ok {
		if c, ok := parseColor(v); ok {
			g.fill, g.noFill = c, false
		} else {
			g.noFill = true
		}
	}
	if v, ok := a["fill-opacity"]; ok {
		g.opacity = clamp01(num(v))
	}
	if v, ok := a["font-size"]; ok {
		g.size = num(v)
	}
	if v, ok := a["font-weight"]; ok {
		switch v {
		case "bold":
			g.weight = 700
		default:
			g.weight, _ = strconv.Atoi(v)
		}
	}
	if v, ok := a["font-family"]; ok {
		g.mono = strings.Contains(v, "mono") || strings.Contains(v, "Mono")
	}
	if v, ok := a["text-anchor"]; ok {
		g.anchor = v
	}
	if v, ok := a["letter-spacing"]; ok {
		g.spacing = num(v)
	}
	if v, ok := a["transform"]; ok {
		if s, ok := strings.CutPrefix(strings.TrimSpace(v), "scale("); ok {
			g.scale *= num(strings.TrimSuffix(s, ")"))
		}
	}
	return g
}

func (g gstate) fillColor() (color.NRGBA, bool) {
	if g.noFill {
		return color.NRGBA{}, false
	}
	c := g.fill
	c.A = uint8(float64(c.A)*g.opacity + 0.5)
	return c, true
}

type raster struct {
	img *image.RGBA
}

func (r *raster) newPath() *pen { return &pen{} }

// paint fills the recorded path with c. The rasterizer covers only the
// path's bounding box, so small shapes stay cheap on a large canvas.
func (r *raster) paint(p *pen, c color.NRGBA) {
	if len(p.ops) == 0 {
		return
	}
	b := r.img.Bounds()
	x0, y0 := max(int(math.Floor(float64(p.minX)))-1, b.Min.X), max(int(math.Floor(float64(p.minY)))-1, b.Min.Y)
	x1, y1 := min(int(math.Ceil(float64(p.maxX)))+1, b.Max.X), min(int(math.Ceil(float64(p.maxY)))+1, b.Max.Y)
	if x1 <= x0 || y1 <= y0 {
		return
	}
	z := vector.NewRasterizer(x1-x0, y1-y0)
	ox, oy := float32(x0), float32(y0)
	for _, o := range p.ops {
		switch o.kind {
		case 'M':
			z.MoveTo(o.v[0]-ox, o.v[1]-oy)
		case 'L':
			z.LineTo(o.v[0]-ox, o.v[1]-oy)
		case 'C':
			z.CubeTo(o.v[0]-ox, o.v[1]-oy, o.v[2]-ox, o.v[3]-oy, o.v[4]-ox, o.v[5]-oy)
		case 'Z':
			z.ClosePath()
		}
	}
	z.Draw(r.img, image.Rect(x0, y0, x1, y1), image.NewUniform(c), image.Point{})
}

// pen records a path and its bounding box.
type pen struct {
	ops                    []penOp
	minX, minY, maxX, maxY float32
}

type penOp struct {
	kind byte
	v    [6]float32
}

func (p *pen) see(x, y float32) {
	if len(p.ops) == 0 {
		p.minX, p.minY, p.maxX, p.maxY = x, y, x, y
		return
	}
	p.minX, p.minY = min(p.minX, x), min(p.minY, y)
	p.maxX, p.maxY = max(p.maxX, x), max(p.maxY, y)
}

func (p *pen) MoveTo(x, y float32) {
	p.see(x, y)
	p.ops = append(p.ops, penOp{kind: 'M', v: [6]float32{x, y}})
}
func (p *pen) LineTo(x, y float32) {
	p.see(x, y)
	p.ops = append(p.ops, penOp{kind: 'L', v: [6]float32{x, y}})
}
func (p *pen) CubeTo(a, b, c, d, e, f float32) {
	p.see(a, b)
	p.see(c, d)
	p.see(e, f)
	p.ops = append(p.ops, penOp{kind: 'C', v: [6]float32{a, b, c, d, e, f}})
}
func (p *pen) ClosePath() { p.ops = append(p.ops, penOp{kind: 'Z'}) }

func (r *raster) rect(st gstate, a map[string]string) {
	s := st.scale
	x, y, w, h := num(a["x"])*s, num(a["y"])*s, num(a["width"])*s, num(a["height"])*s
	if w <= 0 || h <= 0 {
		return
	}
	rx := math.Min(num(a["rx"])*s, math.Min(w, h)/2)
	if c, ok := st.fillColor(); ok {
		z := r.newPath()
		roundRect(z, x, y, w, h, rx)
		r.paint(z, c)
	}
	if sc, ok := parseColor(a["stroke"]); ok {
		sw := 1.0
		if v, ok := a["stroke-width"]; ok {
			sw = num(v)
		}
		sw *= s
		// Outer rounded rect minus inner one (non-zero winding: inner reversed).
		z := r.newPath()
		roundRect(z, x-sw/2, y-sw/2, w+sw, h+sw, rx+sw/2)
		roundRectRev(z, x+sw/2, y+sw/2, w-sw, h-sw, math.Max(rx-sw/2, 0))
		r.paint(z, sc)
	}
}

func (r *raster) line(st gstate, a map[string]string) {
	s := st.scale
	sc, ok := parseColor(a["stroke"])
	if !ok {
		return
	}
	sw := num(a["stroke-width"]) * s
	if sw <= 0 {
		sw = s
	}
	sc.A = uint8(float64(sc.A)*strokeOpacity(a) + 0.5)
	z := r.newPath()
	segment(z, num(a["x1"])*s, num(a["y1"])*s, num(a["x2"])*s, num(a["y2"])*s, sw)
	if a["stroke-linecap"] == "round" {
		disc(z, num(a["x1"])*s, num(a["y1"])*s, sw/2)
		disc(z, num(a["x2"])*s, num(a["y2"])*s, sw/2)
	}
	r.paint(z, sc)
}

func (r *raster) polyline(st gstate, a map[string]string) {
	s := st.scale
	sc, ok := parseColor(a["stroke"])
	if !ok {
		return
	}
	sw := num(a["stroke-width"]) * s
	if sw <= 0 {
		sw = s
	}
	var pts [][2]float64
	fs := strings.Fields(strings.ReplaceAll(a["points"], ",", " "))
	for i := 0; i+1 < len(fs); i += 2 {
		pts = append(pts, [2]float64{num(fs[i]) * s, num(fs[i+1]) * s})
	}
	z := r.newPath()
	for i := 0; i+1 < len(pts); i++ {
		segment(z, pts[i][0], pts[i][1], pts[i+1][0], pts[i+1][1], sw)
	}
	for _, p := range pts { // round joins and caps
		disc(z, p[0], p[1], sw/2)
	}
	r.paint(z, sc)
}

func (r *raster) circle(st gstate, a map[string]string) {
	c, ok := st.fillColor()
	if !ok {
		return
	}
	s := st.scale
	z := r.newPath()
	disc(z, num(a["cx"])*s, num(a["cy"])*s, num(a["r"])*s)
	r.paint(z, c)
}

type textPart struct {
	s  string
	st gstate
	dx float64
}

type textRun struct {
	x, y   float64
	anchor string
	dx     float64
	parts  []textPart
}

func (r *raster) drawText(t *textRun) {
	width := 0.0
	for _, p := range t.parts {
		width += p.dx + measure(p.st, p.s)
	}
	x := t.x
	switch t.anchor {
	case "middle":
		x -= width / 2
	case "end":
		x -= width
	}
	for _, p := range t.parts {
		x += p.dx
		c, ok := p.st.fillColor()
		face := faceFor(p.st)
		sp := p.st.spacing * p.st.scale
		for _, ch := range p.s {
			if ok {
				d := font.Drawer{Dst: r.img, Src: image.NewUniform(c), Face: face, Dot: fixed.Point26_6{X: fx(x), Y: fx(t.y)}}
				d.DrawString(string(ch))
			}
			adv, _ := face.GlyphAdvance(ch)
			x += float64(adv)/64 + sp
		}
	}
}

func measure(st gstate, s string) float64 {
	face := faceFor(st)
	w := 0.0
	for _, ch := range s {
		adv, _ := face.GlyphAdvance(ch)
		w += float64(adv)/64 + st.spacing*st.scale
	}
	return w
}

var (
	fontsOnce sync.Once
	fonts     map[string]*opentype.Font
	facesMu   sync.Mutex
	faces     = map[string]font.Face{}
)

func faceFor(st gstate) font.Face {
	fontsOnce.Do(func() {
		fonts = map[string]*opentype.Font{}
		for k, data := range map[string][]byte{
			"regular": goregular.TTF, "medium": gomedium.TTF, "bold": gobold.TTF,
			"mono": gomono.TTF, "monobold": gomonobold.TTF,
		} {
			f, err := opentype.Parse(data)
			if err != nil {
				panic(err) // embedded fonts always parse
			}
			fonts[k] = f
		}
	})
	name := "regular"
	switch {
	case st.mono && st.weight >= 600:
		name = "monobold"
	case st.mono:
		name = "mono"
	case st.weight >= 600:
		name = "bold"
	case st.weight >= 500:
		name = "medium"
	}
	size := st.size * st.scale
	if size <= 0 {
		size = 1
	}
	key := name + "/" + strconv.FormatFloat(size, 'f', 2, 64)
	facesMu.Lock()
	defer facesMu.Unlock()
	if f, ok := faces[key]; ok {
		return f
	}
	f, err := opentype.NewFace(fonts[name], &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		panic(err)
	}
	faces[key] = f
	return f
}

// --- geometry ---

const kappa = 0.5522847498 // cubic Bézier circle approximation

func roundRect(z *pen, x, y, w, h, r float64) {
	if r <= 0 {
		z.MoveTo(f32(x), f32(y))
		z.LineTo(f32(x+w), f32(y))
		z.LineTo(f32(x+w), f32(y+h))
		z.LineTo(f32(x), f32(y+h))
		z.ClosePath()
		return
	}
	k := r * kappa
	z.MoveTo(f32(x+r), f32(y))
	z.LineTo(f32(x+w-r), f32(y))
	z.CubeTo(f32(x+w-r+k), f32(y), f32(x+w), f32(y+r-k), f32(x+w), f32(y+r))
	z.LineTo(f32(x+w), f32(y+h-r))
	z.CubeTo(f32(x+w), f32(y+h-r+k), f32(x+w-r+k), f32(y+h), f32(x+w-r), f32(y+h))
	z.LineTo(f32(x+r), f32(y+h))
	z.CubeTo(f32(x+r-k), f32(y+h), f32(x), f32(y+h-r+k), f32(x), f32(y+h-r))
	z.LineTo(f32(x), f32(y+r))
	z.CubeTo(f32(x), f32(y+r-k), f32(x+r-k), f32(y), f32(x+r), f32(y))
	z.ClosePath()
}

// roundRectRev is roundRect wound the other way, to cut a hole.
func roundRectRev(z *pen, x, y, w, h, r float64) {
	if w <= 0 || h <= 0 {
		return
	}
	if r <= 0 {
		z.MoveTo(f32(x), f32(y))
		z.LineTo(f32(x), f32(y+h))
		z.LineTo(f32(x+w), f32(y+h))
		z.LineTo(f32(x+w), f32(y))
		z.ClosePath()
		return
	}
	k := r * kappa
	z.MoveTo(f32(x+r), f32(y))
	z.CubeTo(f32(x+r-k), f32(y), f32(x), f32(y+r-k), f32(x), f32(y+r))
	z.LineTo(f32(x), f32(y+h-r))
	z.CubeTo(f32(x), f32(y+h-r+k), f32(x+r-k), f32(y+h), f32(x+r), f32(y+h))
	z.LineTo(f32(x+w-r), f32(y+h))
	z.CubeTo(f32(x+w-r+k), f32(y+h), f32(x+w), f32(y+h-r+k), f32(x+w), f32(y+h-r))
	z.LineTo(f32(x+w), f32(y+r))
	z.CubeTo(f32(x+w), f32(y+r-k), f32(x+w-r+k), f32(y), f32(x+w-r), f32(y))
	z.ClosePath()
}

// segment adds a w-wide quad from (x1,y1) to (x2,y2), wound consistently.
func segment(z *pen, x1, y1, x2, y2, w float64) {
	dx, dy := x2-x1, y2-y1
	l := math.Hypot(dx, dy)
	if l == 0 {
		return
	}
	nx, ny := -dy/l*w/2, dx/l*w/2
	pts := [4][2]float64{{x1 + nx, y1 + ny}, {x2 + nx, y2 + ny}, {x2 - nx, y2 - ny}, {x1 - nx, y1 - ny}}
	// Keep one winding direction so overlapping pieces add up (non-zero).
	if cross(pts[0], pts[1], pts[2]) < 0 {
		pts[1], pts[3] = pts[3], pts[1]
	}
	z.MoveTo(f32(pts[0][0]), f32(pts[0][1]))
	for _, p := range pts[1:] {
		z.LineTo(f32(p[0]), f32(p[1]))
	}
	z.ClosePath()
}

func cross(a, b, c [2]float64) float64 {
	return (b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0])
}

func disc(z *pen, cx, cy, r float64) {
	if r <= 0 {
		return
	}
	k := r * kappa
	z.MoveTo(f32(cx+r), f32(cy))
	z.CubeTo(f32(cx+r), f32(cy+k), f32(cx+k), f32(cy+r), f32(cx), f32(cy+r))
	z.CubeTo(f32(cx-k), f32(cy+r), f32(cx-r), f32(cy+k), f32(cx-r), f32(cy))
	z.CubeTo(f32(cx-r), f32(cy-k), f32(cx-k), f32(cy-r), f32(cx), f32(cy-r))
	z.CubeTo(f32(cx+k), f32(cy-r), f32(cx+r), f32(cy-k), f32(cx+r), f32(cy))
	z.ClosePath()
}

// --- parsing ---

func attrMap(as []xml.Attr) map[string]string {
	m := make(map[string]string, len(as))
	for _, a := range as {
		m[a.Name.Local] = a.Value
	}
	return m
}

func num(s string) float64 {
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "px"))
	if s == "" {
		return 0
	}
	if p, ok := strings.CutSuffix(s, "%"); ok {
		v, _ := strconv.ParseFloat(p, 64)
		return v / 100
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

func strokeOpacity(a map[string]string) float64 {
	if v, ok := a["stroke-opacity"]; ok {
		return clamp01(num(v))
	}
	if v, ok := a["opacity"]; ok {
		return clamp01(num(v))
	}
	return 1
}

func clamp01(v float64) float64 { return math.Max(0, math.Min(1, v)) }

func parseColor(s string) (color.NRGBA, bool) {
	s = strings.TrimSpace(s)
	switch s {
	case "white":
		return color.NRGBA{255, 255, 255, 255}, true
	case "black":
		return color.NRGBA{0, 0, 0, 255}, true
	}
	if !strings.HasPrefix(s, "#") {
		return color.NRGBA{}, false
	}
	h := s[1:]
	if len(h) == 3 {
		h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
	}
	if len(h) != 6 {
		return color.NRGBA{}, false
	}
	v, err := strconv.ParseUint(h, 16, 32)
	if err != nil {
		return color.NRGBA{}, false
	}
	return color.NRGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255}, true
}

func f32(v float64) float32      { return float32(v) }
func fx(v float64) fixed.Int26_6 { return fixed.Int26_6(math.Round(v * 64)) }
