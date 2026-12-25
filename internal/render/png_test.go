package render

import (
	"bytes"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPNGFromGoldens(t *testing.T) {
	files, _ := filepath.Glob("testdata/golden/*.svg")
	if len(files) == 0 {
		t.Fatal("no goldens")
	}
	for _, f := range files {
		if strings.Contains(f, "badge") {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		b, err := PNGBytes(string(data))
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		bd := img.Bounds()
		wantW, wantH := 1200, 630
		if strings.Contains(f, "poster") {
			wantW, wantH = 1080, 1350
		}
		if bd.Dx() != wantW || bd.Dy() != wantH {
			t.Errorf("%s: %dx%d, want %dx%d", f, bd.Dx(), bd.Dy(), wantW, wantH)
		}
		// Background at a corner matches the theme.
		bg := darkPalette.bg
		if strings.Contains(f, "light") {
			bg = lightPalette.bg
		}
		want, _ := parseColor(bg)
		if got := color.NRGBAModel.Convert(img.At(1, 1)).(color.NRGBA); got != want {
			t.Errorf("%s: corner %v, want %v", f, got, want)
		}
		// Not blank: many pixels differ from the background (text, bars).
		diff := 0
		for y := bd.Min.Y; y < bd.Max.Y; y += 3 {
			for x := bd.Min.X; x < bd.Max.X; x += 3 {
				if color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA) != want {
					diff++
				}
			}
		}
		if diff < 2000 {
			t.Errorf("%s: only %d non-background samples, looks blank", f, diff)
		}
	}
}

func TestRasterizeShapes(t *testing.T) {
	svg := `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="60"><rect width="100" height="60" fill="#000000"/>` +
		`<rect x="10" y="10" width="20" height="20" fill="#ff0000"/>` +
		`<line x1="50" y1="5" x2="50" y2="55" stroke="#00ff00" stroke-width="4"/>` +
		`<circle cx="80" cy="30" r="8" fill="#0000ff" fill-opacity="0.5"/>` +
		`<polyline points="0,58 100,58" fill="none" stroke="#ffffff" stroke-width="2"/>` +
		`<text x="2" y="50" font-size="12" fill="#ffff00">Hi</text></svg>`
	img, err := Rasterize(svg)
	if err != nil {
		t.Fatal(err)
	}
	at := func(x, y int) color.NRGBA { return color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA) }
	if c := at(20, 20); c != (color.NRGBA{255, 0, 0, 255}) {
		t.Errorf("rect: %v", c)
	}
	if c := at(50, 30); c != (color.NRGBA{0, 255, 0, 255}) {
		t.Errorf("line: %v", c)
	}
	if c := at(80, 30); c.B < 120 || c.B > 135 || c.R != 0 {
		t.Errorf("half-opaque circle: %v", c)
	}
	if c := at(50, 58); c.R < 200 {
		t.Errorf("polyline: %v", c)
	}
	if c := at(5, 5); c != (color.NRGBA{0, 0, 0, 255}) {
		t.Errorf("background: %v", c)
	}
	yellow := 0
	for y := 38; y < 52; y++ {
		for x := 0; x < 20; x++ {
			if c := at(x, y); c.R > 150 && c.G > 150 && c.B < 80 {
				yellow++
			}
		}
	}
	if yellow < 10 {
		t.Errorf("text not drawn: %d yellow pixels", yellow)
	}
}

func TestRasterizeRejectsHugeCanvas(t *testing.T) {
	if _, err := Rasterize(`<svg width="100000" height="100000"></svg>`); err == nil {
		t.Fatal("want error")
	}
	if _, err := Rasterize(`<rect/>`); err == nil {
		t.Fatal("want error without svg")
	}
}
