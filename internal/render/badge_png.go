package render

import (
	"fmt"
	"math"
	"strings"
)

// BadgePNGScale is the pixel density of PNG badges: 2 draws a 20 px tall
// badge as 40 px so it stays sharp on high-density screens.
const BadgePNGScale = 2

// BadgePNGSVG is the badge as the SVG subset Rasterize understands: no
// gradient or clip path, widths measured with the embedded Go font so the
// text always fits. It is the source of BadgePNG.
func BadgePNGSVG(label, message, color string) string {
	st := gstate{size: 11, scale: 1, weight: 400}
	lw := math.Ceil(measure(st, label)) + 12
	mw := math.Ceil(measure(st, message)) + 12
	w := lw + mw
	label, message = esc(label), esc(message)
	k := float64(BadgePNGScale)
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%g" height="%g">`, w*k, 20*k)
	fmt.Fprintf(&b, `<g transform="scale(%g)">`, k)
	fmt.Fprintf(&b, `<rect width="%g" height="20" rx="3" fill="%s"/>`, w, safeColor(color))
	fmt.Fprintf(&b, `<rect width="%g" height="20" rx="3" fill="%s"/>`, lw, badgeLabelBg)
	fmt.Fprintf(&b, `<rect x="%g" width="3" height="20" fill="%s"/>`, lw-3, badgeLabelBg)
	b.WriteString(`<g font-size="11" text-anchor="middle">`)
	for _, t := range []struct {
		x float64
		s string
	}{{lw / 2, label}, {lw + mw/2, message}} {
		fmt.Fprintf(&b, `<text x="%g" y="15" fill="#010101" fill-opacity=".3">%s</text>`, t.x, t.s)
		fmt.Fprintf(&b, `<text x="%g" y="14" fill="#ffffff">%s</text>`, t.x, t.s)
	}
	b.WriteString("</g></g></svg>\n")
	return b.String()
}

// BadgePNG renders the badge as a PNG at BadgePNGScale.
func BadgePNG(label, message, color string) ([]byte, error) {
	return PNGBytes(BadgePNGSVG(label, message, color))
}

// RendererVersion changes whenever PNG output for the same input changes
// (renderer layout, rasterizer or fonts). Caches key on it so an upgrade
// never serves images drawn by the old code.
const RendererVersion = "1"
