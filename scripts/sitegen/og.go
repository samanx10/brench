package main

// Social cards (1200x630 PNG) for every generated page, and the PNG icons.
//
// A docs or site page gets a card drawn here: its title, its group and the
// hidden-tail strip. A case study uses the real card brench drew for its
// run (docs/case-studies/*/og.svg). Both are rasterized by internal/render,
// in pure Go.
//
// Rasterizing is float maths, so a PNG may differ by a pixel between CPU
// architectures. Each PNG therefore carries the SHA-256 of the SVG it was
// drawn from in a tEXt chunk, and `-check` compares that hash, not the
// pixels.

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/samanx10/brench/internal/render"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
)

const ogDir = "docs/og/"

// caseCards are the real cards of the case studies.
var caseCards = map[string]string{
	"docs/case-studies/p99-hiding.html":   "docs/case-studies/p99-hiding/open/og.svg",
	"docs/case-studies/is-it-faster.html": "docs/case-studies/is-it-faster/slower-12-rounds/og.svg",
	"docs/case-studies/llm-knee.html":     "docs/case-studies/llm-knee/sweep/og.svg",
}

// ogPath is the card of the page at out, as a path under site/.
func ogPath(out string) string {
	return ogDir + strings.ReplaceAll(strings.TrimSuffix(out, ".html"), "/", "-") + ".png"
}

// Card colours: the light ("paper") theme.
const (
	cBg    = "#f8f5f1"
	cInk   = "#191d24"
	cMuted = "#51565d"
	cLine  = "#ddd8d0"
	cSeen  = "#567896"
	cTail  = "#c1291b"
	cBlue  = "#1f53b8"
)

func (g *gen) ogImages() error {
	type job struct{ out, title, group, lede string }
	var jobs []job
	for i, p := range pages {
		jobs = append(jobs, job{p.out, g.docs[i].Title, p.group, g.docs[i].LedeText})
	}
	for i, p := range sitePages {
		jobs = append(jobs, job{p.out, g.sites[i].Title, p.group, g.sites[i].LedeText})
	}
	jobs = append(jobs, job{"license.html", "Licence", "Project", "brench is free software under the MIT licence, with the licences of everything compiled into it."})
	for _, j := range jobs {
		var svg string
		if src, ok := caseCards[j.out]; ok {
			b, err := os.ReadFile(filepath.FromSlash(src))
			if err != nil {
				return err
			}
			svg = normalizeNL(string(b))
		} else {
			svg = cardSVG(j.title, j.group, j.lede, strings.TrimPrefix(canonical(j.out), "https://"))
		}
		b, err := cachedPNG(ogPath(j.out), svg, true)
		if err != nil {
			return fmt.Errorf("og card for %s: %w", j.out, err)
		}
		g.files[ogPath(j.out)] = b
	}
	return nil
}

var (
	fBold, fRegular *opentype.Font
)

func init() {
	var err error
	if fBold, err = opentype.Parse(gobold.TTF); err != nil {
		panic(err)
	}
	if fRegular, err = opentype.Parse(goregular.TTF); err != nil {
		panic(err)
	}
}

// wrap breaks s into lines no wider than width at the given font and size,
// at most max lines (the last one ends with an ellipsis if cut).
func wrap(f *opentype.Font, size, width float64, s string, max int) []string {
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return []string{s}
	}
	defer face.Close()
	measure := func(t string) float64 { return float64(font.MeasureString(face, t)) / 64 }
	var lines []string
	cur := ""
	words := strings.Fields(s)
	for i, w := range words {
		try := strings.TrimSpace(cur + " " + w)
		if cur != "" && measure(try) > width {
			lines = append(lines, cur)
			cur = w
			if len(lines) == max {
				lines[max-1] = strings.TrimRight(lines[max-1], ",.:;") + "…"
				_ = i
				return lines
			}
			continue
		}
		cur = try
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	if len(lines) > max {
		lines = lines[:max]
		lines[max-1] += "…"
	}
	return lines
}

// cardSVG draws a 1200x630 card: brand, group, title, lede and the
// hidden-tail strip (seen samples in steel, the hidden tail hatched red).
func cardSVG(title, group, lede, url string) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	w(`<svg xmlns="http://www.w3.org/2000/svg" width="1200" height="630" viewBox="0 0 1200 630">`)
	w(`<rect width="1200" height="630" fill="%s"/>`, cBg)
	// brand
	w(`<polyline points="80,76 88,76 94,52 102,76 108,64 116,64" fill="none" stroke="%s" stroke-width="4.8"/>`, cBlue)
	w(`<text x="132" y="82" font-family="mono" font-weight="700" font-size="34" fill="%s">brench</text>`, cInk)
	w(`<text x="1120" y="80" text-anchor="end" font-family="mono" font-weight="700" font-size="20" letter-spacing="2.4" fill="%s">%s</text>`, cMuted, xmlEsc(strings.ToUpper(group)))
	w(`<line x1="80" y1="118" x2="1120" y2="118" stroke="%s" stroke-width="2"/>`, cLine)
	// title
	size := 72.0
	lines := wrap(fBold, size, 1040, title, 2)
	if len(lines) > 1 && len(wrap(fBold, 60, 1040, title, 3)) <= 2 {
		size = 60
		lines = wrap(fBold, size, 1040, title, 2)
	}
	y := 210
	step := 80
	if size == 60 {
		step = 68
	}
	for _, l := range lines {
		w(`<text x="80" y="%d" font-weight="700" font-size="%.0f" letter-spacing="-1.5" fill="%s">%s</text>`, y, size, cInk, xmlEsc(l))
		y += step
	}
	// lede
	if lede != "" {
		y += 6
		for _, l := range wrap(fRegular, 28, 1040, oneLine(lede), 2) {
			w(`<text x="80" y="%d" font-size="28" fill="%s">%s</text>`, y, cMuted, xmlEsc(l))
			y += 40
		}
	}
	// hidden-tail strip: the seen distribution (a fast peak that falls
	// away) in steel, then the long, low hidden tail hatched in red.
	base := 548
	for i, h := range stripBars {
		x := 80 + i*20
		if i < stripSeen {
			w(`<rect x="%d" y="%d" width="14" height="%d" fill="%s"/>`, x, base-h, h, cSeen)
			continue
		}
		hatch(&b, float64(x), float64(base-h), 14, float64(h), cTail)
	}
	w(`<line x1="80" y1="%d" x2="1120" y2="%d" stroke="%s" stroke-width="2"/>`, base+1, base+1, cInk)
	w(`<text x="80" y="596" font-family="mono" font-size="20" fill="%s">%s</text>`, cMuted, xmlEsc(url))
	w(`<text x="1120" y="596" text-anchor="end" font-family="mono" font-size="20" fill="%s">the hidden tail, counted</text>`, cTail)
	w(`</svg>`)
	return b.String()
}

// stripBars are the bar heights of the card strip; the first stripSeen are
// the seen samples. Integers, so the SVG is the same on every platform.
var stripBars = []int{53, 63, 72, 80, 86, 91, 92, 91, 86, 80, 72, 63, 53, 44, 36, 28, 22, 17, 14, 11, 9, 8, 7, 7, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 20, 21, 22, 23, 24, 26, 28, 30, 32, 34, 34, 34, 32, 30, 28, 26, 24, 23}

const stripSeen = 34

// hatch draws an outlined rectangle filled with 45° lines.
func hatch(b *strings.Builder, x, y, wd, h float64, c string) {
	fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="%s" fill-opacity="0.16" stroke="%s" stroke-width="2"/>`, x, y, wd, h, c, c)
	for k := -h; k < wd; k += 6 {
		// line from (x+k, y+h) going up-right at 45°, clipped to the rect
		x1, y1 := x+k, y+h
		x2, y2 := x+k+h, y
		if x1 < x {
			y1 -= x - x1
			x1 = x
		}
		if x2 > x+wd {
			y2 += x2 - (x + wd)
			x2 = x + wd
		}
		if y1 <= y2 {
			continue
		}
		fmt.Fprintf(b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="1.6"/>`, x1, y1, x2, y2, c)
	}
}

// ---------- icons ----------

func (g *gen) icons() error {
	icon := func(size int, pad float64) string {
		s := (float64(size) - 2*pad) / 18 // the mark spans 18 units (3..21)
		var b strings.Builder
		fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d">`, size, size)
		if pad > 0 {
			fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="%s"/>`, size, size, themeLight)
		}
		// Units of the 24-unit favicon; offsets by division and subtraction
		// only, so the SVG text is the same on every platform.
		ox := pad/s - 3
		oy := (float64(size)/s-12)/2 - 6
		fmt.Fprintf(&b, `<g transform="scale(%.4f)">`, s)
		fmt.Fprintf(&b, `<polyline points="%s" fill="none" stroke="%s" stroke-width="2.4"/></g>`, iconPoints(ox, oy), cBlue)
		b.WriteString(`</svg>`)
		return b.String()
	}
	for _, ic := range []struct {
		out  string
		size int
		pad  float64
	}{{"favicon-32.png", 32, 0}, {"apple-touch-icon.png", 180, 34}} {
		b, err := cachedPNG(ic.out, icon(ic.size, ic.pad), false)
		if err != nil {
			return err
		}
		g.files[ic.out] = b
	}
	g.files["site.webmanifest"] = []byte(`{
  "name": "brench",
  "short_name": "brench",
  "description": "Honest HTTP benchmarks from one Go binary.",
  "start_url": "./",
  "display": "browser",
  "background_color": "` + themeLight + `",
  "theme_color": "` + themeLight + `",
  "icons": [
    { "src": "favicon.svg", "sizes": "any", "type": "image/svg+xml" },
    { "src": "favicon-32.png", "sizes": "32x32", "type": "image/png" },
    { "src": "apple-touch-icon.png", "sizes": "180x180", "type": "image/png" }
  ]
}
`)
	return nil
}

func iconPoints(ox, oy float64) string {
	pts := [][2]float64{{3, 18}, {7, 18}, {10, 6}, {14, 18}, {17, 12}, {21, 12}}
	var ps []string
	for _, p := range pts {
		ps = append(ps, fmt.Sprintf("%.3f,%.3f", p[0]+ox, p[1]+oy))
	}
	return strings.Join(ps, " ")
}

// ---------- PNG with a source hash ----------

const pngHashKey = "sitegen-source-sha256"

// cachedPNG is the PNG at site/out if it was drawn from this svg, or a
// newly drawn one. Drawing is the slow part of a build.
func cachedPNG(out, svg string, palette bool) ([]byte, error) {
	if old, err := os.ReadFile(filepath.FromSlash("site/" + out)); err == nil {
		sum := sha256.Sum256([]byte(svg))
		if pngSourceHash(old) == hex.EncodeToString(sum[:]) {
			return old, nil
		}
	}
	return pngFromSVG(svg, palette)
}

// pngFromSVG rasterizes svg, reduces it to a palette when opaque (cards are
// flat colour, so this roughly halves the size) and tags it with the
// SVG's hash.
func pngFromSVG(svg string, palette bool) ([]byte, error) {
	img, err := render.Rasterize(svg)
	if err != nil {
		return nil, err
	}
	var m image.Image = img
	if palette {
		m = toPaletted(img)
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, m); err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(svg))
	return withText(buf.Bytes(), pngHashKey, hex.EncodeToString(sum[:])), nil
}

// toPaletted maps the image onto its 256 most common colours; every other
// pixel (antialiasing) takes the nearest of them.
func toPaletted(img *image.RGBA) *image.Paletted {
	px := img.Pix
	key := func(i int) uint32 { return uint32(px[i])<<16 | uint32(px[i+1])<<8 | uint32(px[i+2]) }
	counts := map[uint32]int{}
	for i := 0; i+3 < len(px); i += 4 {
		counts[key(i)]++
	}
	all := make([]uint32, 0, len(counts))
	for c := range counts {
		all = append(all, c)
	}
	// Most common first; ties by value so the palette is deterministic.
	sort.Slice(all, func(i, j int) bool {
		if counts[all[i]] != counts[all[j]] {
			return counts[all[i]] > counts[all[j]]
		}
		return all[i] < all[j]
	})
	if len(all) > 256 {
		all = all[:256]
	}
	pal := make(color.Palette, len(all))
	for i, c := range all {
		pal[i] = color.RGBA{uint8(c >> 16), uint8(c >> 8), uint8(c), 255}
	}
	out := image.NewPaletted(img.Bounds(), pal)
	cache := map[uint32]uint8{}
	for i, j := 0, 0; i+3 < len(px); i, j = i+4, j+1 {
		k := key(i)
		idx, ok := cache[k]
		if !ok {
			idx = uint8(pal.Index(color.RGBA{px[i], px[i+1], px[i+2], 255}))
			cache[k] = idx
		}
		out.Pix[j] = idx
	}
	return out
}

// withText inserts a tEXt chunk right after IHDR.
func withText(p []byte, key, val string) []byte {
	const ihdrEnd = 8 + 4 + 4 + 13 + 4
	data := append([]byte(key+"\x00"), val...)
	var chunk bytes.Buffer
	_ = binary.Write(&chunk, binary.BigEndian, uint32(len(data)))
	chunk.WriteString("tEXt")
	chunk.Write(data)
	crc := crc32.NewIEEE()
	crc.Write([]byte("tEXt"))
	crc.Write(data)
	_ = binary.Write(&chunk, binary.BigEndian, crc.Sum32())
	out := append([]byte{}, p[:ihdrEnd]...)
	out = append(out, chunk.Bytes()...)
	return append(out, p[ihdrEnd:]...)
}

// pngSourceHash reads the hash tag of a PNG written by pngFromSVG.
func pngSourceHash(p []byte) string {
	i := bytes.Index(p, []byte("tEXt"+pngHashKey+"\x00"))
	if i < 0 {
		return ""
	}
	start := i + 4 + len(pngHashKey) + 1
	if start+64 > len(p) {
		return ""
	}
	return string(p[start : start+64])
}
