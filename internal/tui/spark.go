package tui

import (
	"math"
	"strings"

	"github.com/samanx10/brench/internal/models"
)

var blocks = []rune("▁▂▃▄▅▆▇█")

// sparkline draws the last n values as one row of block glyphs scaled to the
// largest value shown. Zero (or missing) values are blank so a gap reads as
// "nothing happened", never as "a little".
func sparkline(vals []float64, n int) string {
	if n <= 0 {
		return ""
	}
	if len(vals) > n {
		vals = vals[len(vals)-n:]
	}
	hi := 0.0
	for _, v := range vals {
		hi = math.Max(hi, v)
	}
	var b strings.Builder
	for _, v := range vals {
		switch {
		case v <= 0 || hi <= 0:
			b.WriteRune(' ')
		default:
			i := int(math.Ceil(v/hi*float64(len(blocks)))) - 1
			b.WriteRune(blocks[min(max(i, 0), len(blocks)-1)])
		}
	}
	return b.String()
}

// bar is a progress bar of width w filled to frac (0..1).
func bar(frac float64, w int) (filled, empty string) {
	frac = math.Min(math.Max(frac, 0), 1)
	n := int(math.Round(frac * float64(w)))
	return strings.Repeat("█", n), strings.Repeat("░", w-n)
}

// histCell is one column of the distribution strip.
type histCell struct {
	glyph rune
	// tail: 0 = at or below p50, 1 = up to p99, 2 = beyond p99.
	tail int
}

// histStrip resamples log-spaced buckets into at most w cells. Heights use a
// square-root scale so the rare slow requests in the tail stay visible next
// to a tall body. Each cell is tagged with where it sits in the distribution
// so the renderer can tint the tail.
func histStrip(b []models.HistogramBucket, w int) []histCell {
	if len(b) == 0 || w <= 0 {
		return nil
	}
	n := min(len(b), w)
	counts := make([]int64, n)
	var total int64
	for i, x := range b {
		counts[i*n/len(b)] += x.Count
		total += x.Count
	}
	// Few buckets: widen each to several cells so the strip keeps its width.
	if k := w / n; k > 1 {
		wide := make([]int64, 0, n*k)
		for _, c := range counts {
			for j := 0; j < k; j++ {
				wide = append(wide, c)
			}
		}
		counts, n = wide, len(wide)
		total *= int64(k)
	}
	var hi int64
	for _, c := range counts {
		hi = max(hi, c)
	}
	cells := make([]histCell, n)
	var cum int64
	for i, c := range counts {
		cum += c
		g := ' '
		if c > 0 && hi > 0 {
			k := int(math.Ceil(math.Sqrt(float64(c)/float64(hi))*float64(len(blocks)))) - 1
			g = blocks[min(max(k, 0), len(blocks)-1)]
		}
		tail := 0
		// A cell belongs to the tail once the requests before it already
		// cover the percentile.
		before := float64(cum-c) / float64(max(total, 1))
		switch {
		case before >= 0.99:
			tail = 2
		case before >= 0.50:
			tail = 1
		}
		cells[i] = histCell{glyph: g, tail: tail}
	}
	return cells
}
