package render

import (
	"bytes"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func TestBadgePNG(t *testing.T) {
	b, err := BadgePNG("brench", "p99 12.4 ms @ 4.98k rps <&>", BadgePass)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	bd := img.Bounds()
	if bd.Dy() != 20*BadgePNGScale || bd.Dx() < 150*BadgePNGScale {
		t.Fatalf("badge is %v", bd)
	}
	at := func(x, y int) color.NRGBA { return color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA) }
	// Rounded corner is transparent; left part is the label colour, the far
	// right is the message colour.
	if c := at(0, 0); c.A > 40 {
		t.Errorf("corner not rounded: %v", c)
	}
	label, _ := parseColor(badgeLabelBg)
	msg, _ := parseColor(BadgePass)
	if c := at(4, 3); c != label {
		t.Errorf("label background %v, want %v", c, label)
	}
	if c := at(bd.Dx()-6, 3); c != msg {
		t.Errorf("message background %v, want %v", c, msg)
	}
	// Some white text pixels exist in both halves.
	white := func(x0, x1 int) int {
		n := 0
		for y := 0; y < bd.Dy(); y++ {
			for x := x0; x < x1; x++ {
				if c := at(x, y); c.R > 230 && c.G > 230 && c.B > 230 {
					n++
				}
			}
		}
		return n
	}
	if white(0, 40) == 0 || white(bd.Dx()/2, bd.Dx()) == 0 {
		t.Error("badge text missing")
	}
	if !strings.Contains(BadgePNGSVG("a", "<&>", "#fff"), "&lt;&amp;&gt;") {
		t.Error("badge text not escaped")
	}
}
