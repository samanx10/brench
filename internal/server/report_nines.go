package server

import (
	"fmt"
	"html/template"
	"math"
	"strconv"
	"strings"

	"github.com/samanx10/brench/internal/models"
)

// Two charts read from data every report already has:
//
//   - Latency by percentile (Gil Tene's HdrHistogram plot): the histogram's
//     cumulative share on a "nines" x axis (0 = 0%, 1 = 90%, 2 = 99%, ...),
//     so the tail gets as much room as the median.
//   - Latency heatmap (Brendan Gregg): seconds across, log latency bands up,
//     shade = how many requests fell in the cell. It is drawn from the
//     engine's per-second band counts (intervals[].heat, every request) when
//     the report has them, else from the (up to 5,000) samples, which show
//     shape, not totals.
//
// web/js/charts.js draws the same two charts with the same constants; keep
// them in step.

const (
	// rptNinesMaxX caps the nines axis at 99.9999%.
	rptNinesMaxX = 6
	// rptNinesMinX keeps at least 0..99% on the axis.
	rptNinesMinX = 2
	// rptNinesLogRatio: above this hi/lo spread the latency axis is logarithmic.
	rptNinesLogRatio = 100.0
	// rptHeatMinSamples: fewer plotted samples than this draw no heatmap.
	rptHeatMinSamples = 50
	// rptHeatMaxCols: longer runs merge seconds so at most this many columns remain.
	rptHeatMaxCols = 120
	// rptHeatRowsPerDecade: latency bands per factor of ten.
	rptHeatRowsPerDecade = 4
)

// rptNinesLabels names each whole nine on the x axis.
var rptNinesLabels = []string{"0%", "90%", "99%", "99.9%", "99.99%", "99.999%", "99.9999%"}

// rptNines is the x position of cumulative share f out of n requests:
// -log10(1-f), and log10(n) (the last nine n requests can resolve) at f >= 1.
func rptNines(f float64, n int64) float64 {
	if f >= 1 {
		if n < 1 {
			n = 1
		}
		return math.Log10(float64(n))
	}
	if f <= 0 {
		return 0
	}
	return -math.Log10(1 - f)
}

// rptNinesPoint is the step line's corner: share f (as nines) reached at latency ms.
type rptNinesPoint struct{ X, Ms float64 }

// rptNinesSteps walks the non-empty buckets: for shares in (F_prev, F_i] the
// latency is bucket i's upper bound. It returns one point per bucket (x = F_i
// as nines), the x domain and the latency range of the non-empty buckets.
func rptNinesSteps(buckets []models.HistogramBucket) (pts []rptNinesPoint, xMax, lo, hi float64) {
	var n int64
	for _, b := range buckets {
		if b.Count > 0 {
			n += b.Count
		}
	}
	if n == 0 {
		return nil, 0, 0, 0
	}
	var cum int64
	maxNines := 0.0
	for _, b := range buckets {
		if b.Count <= 0 {
			continue
		}
		cum += b.Count
		x := rptNines(float64(cum)/float64(n), n)
		pts = append(pts, rptNinesPoint{X: x, Ms: b.LeMs})
		maxNines = math.Max(maxNines, x)
		if lo == 0 {
			lo = b.LeMs
		}
		hi = b.LeMs
	}
	xMax = rptNinesXMax(maxNines)
	return pts, xMax, lo, hi
}

// rptNinesXMax is min(max(ceil(maxNines), 2), 6).
func rptNinesXMax(maxNines float64) float64 {
	return math.Min(math.Max(math.Ceil(maxNines-1e-9), rptNinesMinX), rptNinesMaxX)
}

// rptNinesLogY reports whether the latency axis should be logarithmic.
func rptNinesLogY(lo, hi float64) bool { return lo > 0 && hi/lo > rptNinesLogRatio }

func rptMsLabel(v float64) string {
	if v >= 1000 {
		return strconv.FormatFloat(v/1000, 'f', -1, 64) + "s"
	}
	return strconv.FormatFloat(v, 'f', -1, 64) + "ms"
}

func rptNinesSVG(buckets []models.HistogramBucket, lat models.LatencyStats) template.HTML {
	pts, xMax, lo, hi := rptNinesSteps(buckets)
	if len(pts) == 0 {
		return ""
	}
	return rptBoth(func(z rptSize) template.HTML { return rptNinesSVGAt(z, pts, xMax, lo, hi, lat) })
}

func rptNinesSVGAt(z rptSize, pts []rptNinesPoint, xMax, lo, hi float64, lat models.LatencyStats) template.HTML {
	w := z.W
	l, r, t, b := 54.0, 14.0, 14.0, 24.0
	h := rptH
	pw, ph := w-l-r, h-t-b
	X := func(x float64) float64 { return l + math.Min(x, xMax)/xMax*pw }
	logY := rptNinesLogY(lo, hi)
	var Y func(float64) float64
	var yticks []float64
	if logY {
		l0 := math.Floor(math.Log10(lo))
		l1 := math.Ceil(math.Log10(hi))
		if l1 <= l0 {
			l1 = l0 + 1
		}
		Y = func(v float64) float64 { return t + ph - (math.Log10(math.Max(v, 1e-6))-l0)/(l1-l0)*ph }
		for e := l0; e <= l1; e++ {
			yticks = append(yticks, math.Pow(10, e))
		}
	} else {
		ymax, ticks := rptAxisTicks(hi, 4)
		Y = func(v float64) float64 { return t + ph - v/ymax*ph }
		yticks = ticks
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg viewBox="0 0 %.0f %.0f" role="img" aria-label="Latency by percentile: p50 %s ms, p99 %s ms, p99.9 %s ms; the share of requests runs left to right on a nines scale" class="%s">`,
		w, h, rptFmtMs(lat.P50), rptFmtMs(lat.P99), rptFmtMs(lat.P999), z.Class)
	for _, v := range yticks {
		y := Y(v)
		fmt.Fprintf(&sb, `<line x1="%s" x2="%s" y1="%s" y2="%s" class="grid"/><text x="%s" y="%s" class="ax" text-anchor="end">%s</text>`,
			rptF1(l), rptF1(w-r), rptF1(y), rptF1(y), rptF1(l-6), rptF1(y+3.5), rptMsLabel(v))
	}
	for i := 0; i <= int(xMax); i++ {
		x := X(float64(i))
		anchor := "middle"
		if i == int(xMax) {
			anchor = "end"
		} else if i == 0 {
			anchor = "start"
		}
		fmt.Fprintf(&sb, `<line x1="%s" x2="%s" y1="%s" y2="%s" class="grid"/><text x="%s" y="%s" class="ax" text-anchor="%s">%s</text>`,
			rptF1(x), rptF1(x), rptF1(t), rptF1(t+ph), rptF1(x), rptF1(h-6), anchor, rptNinesLabels[i])
	}
	// the step line: flat at each bucket's bound from the previous share to its own
	var d strings.Builder
	prev := 0.0
	fmt.Fprintf(&d, "M%s %s", rptF1(X(0)), rptF1(Y(pts[0].Ms)))
	for _, p := range pts {
		y := Y(p.Ms)
		fmt.Fprintf(&d, "L%s %s", rptF1(X(prev)), rptF1(y))
		fmt.Fprintf(&d, "L%s %s", rptF1(X(p.X)), rptF1(y))
		prev = p.X
		if prev >= xMax {
			break
		}
	}
	fmt.Fprintf(&sb, `<path d="%s" style="fill:none;stroke:var(--accent);stroke-width:2;stroke-linejoin:round"/>`, d.String())
	marks := []struct {
		f     float64
		v     float64
		label string
		color string
	}{{0.5, lat.P50, "p50", "var(--p50)"}, {0.9, lat.P90, "p90", "var(--ink)"}, {0.99, lat.P99, "p99", "var(--p99)"}, {0.999, lat.P999, "p99.9", "var(--ink)"}}
	// a percentile is marked only where this many requests can resolve it
	// (p99.9 needs 1,000): the same rule as the web chart (web/js/charts.js)
	last := math.Min(xMax, pts[len(pts)-1].X)
	// Labels go above-left of their dot (the line rises to the right), else
	// above-right, moving up a row until the box clears every label placed so
	// far; with no room left the dot stands alone (the table has the value).
	// Width is estimated from the monospace axis font (about 0.6em a character).
	type box struct{ x0, x1, y0, y1 float64 }
	var placed []box
	var labels strings.Builder
	for _, m := range marks {
		x := rptNines(m.f, 0)
		if m.v <= 0 || x > last+1e-9 || (logY && m.v < lo/10) {
			continue
		}
		cx, cy := X(x), Y(m.v)
		fmt.Fprintf(&sb, `<circle cx="%s" cy="%s" r="3.2" style="fill:var(--surface);stroke:%s;stroke-width:1.6"/>`, rptF1(cx), rptF1(cy), m.color)
		text := m.label + " " + rptFmtMs(m.v)
		tw := float64(len(text)) * z.Font * 0.6
		var at *box
		for up := 6.0; up <= 6+4*(z.Font+3) && at == nil; up += z.Font + 3 {
			for _, x0 := range []float64{cx - 6 - tw, cx + 6} {
				b := box{x0, x0 + tw, cy - up - z.Font, cy - up + 2}
				if b.x0 < l || b.x1 > w-2 || b.y0 < 0 {
					continue
				}
				clash := false
				for _, o := range placed {
					if b.x0 < o.x1+4 && b.x1 > o.x0-4 && b.y0 < o.y1 && b.y1 > o.y0 {
						clash = true
						break
					}
				}
				if !clash {
					at = &b
					break
				}
			}
		}
		if at == nil {
			continue
		}
		placed = append(placed, *at)
		fmt.Fprintf(&labels, `<text x="%s" y="%s" class="ax mk" style="fill:%s">%s</text>`, rptF1(at.x0), rptF1(at.y1-2), m.color, text)
	}
	sb.WriteString(labels.String())
	fmt.Fprintf(&sb, `<line x1="%s" x2="%s" y1="%s" y2="%s" class="base"/></svg>`, rptF1(l), rptF1(w-r), rptF1(t+ph), rptF1(t+ph))
	return template.HTML(sb.String())
}

// rptHeat is the heatmap's grid: Counts[col][row], row 0 the fastest band.
type rptHeat struct {
	BinSec     float64 // seconds per column
	Cols, Rows int
	L0, L1     float64 // log10 latency range of the rows
	Counts     [][]int
	Max, N     int  // the fullest cell, and the requests plotted
	Exact      bool // from the per-second band counts: every request
}

// rptHeatFromIntervals builds the grid from the engine's per-second band
// counts (IntervalStat.Heat, 4 bands per decade). nil when a window with
// requests has none, or its counts do not add up to its requests (an
// older report, a distributed second merged inexactly).
func rptHeatFromIntervals(ivs []models.IntervalStat, xMax float64) *rptHeat {
	lo, hi, total, tmax := math.MaxInt, math.MinInt, 0, xMax
	for _, iv := range ivs {
		tmax = math.Max(tmax, iv.T)
		if iv.Requests <= 0 {
			continue
		}
		var sum int64
		for i, n := range iv.Heat {
			if n > 0 {
				lo, hi = min(lo, iv.HeatBand0+i), max(hi, iv.HeatBand0+i)
				sum += n
			}
		}
		if len(iv.Heat) == 0 || sum != iv.Requests {
			return nil
		}
		total += int(sum)
	}
	if total == 0 {
		return nil
	}
	const per = rptHeatRowsPerDecade
	g := &rptHeat{N: total, BinSec: 1, Exact: true}
	g.L0 = math.Floor(float64(lo) / per)
	g.L1 = math.Ceil(float64(hi+1) / per)
	if g.L1 <= g.L0 {
		g.L1 = g.L0 + 1
	}
	if tmax > rptHeatMaxCols {
		g.BinSec = math.Ceil(tmax / rptHeatMaxCols)
	}
	g.Cols = int(math.Max(1, math.Ceil(tmax/g.BinSec)))
	g.Rows = int(math.Round((g.L1 - g.L0) * per))
	g.Counts = make([][]int, g.Cols)
	for i := range g.Counts {
		g.Counts[i] = make([]int, g.Rows)
	}
	base := int(g.L0) * per
	for _, iv := range ivs {
		if iv.Requests <= 0 {
			continue
		}
		w := math.Max(0, math.Ceil(iv.T-1e-9)-1) // the window: T is its end
		c := min(int(w/g.BinSec), g.Cols-1)
		for i, n := range iv.Heat {
			if n <= 0 {
				continue
			}
			rw := max(0, min(iv.HeatBand0+i-base, g.Rows-1))
			g.Counts[c][rw] += int(n)
			g.Max = max(g.Max, g.Counts[c][rw])
		}
	}
	return g
}

// rptHeatGrid bins samples with a latency above 0: 1 s columns (merged so at
// most 120 remain), 4 log bands per decade. It returns nil below 50 samples.
func rptHeatGrid(samples []models.Sample, xMax float64) *rptHeat {
	lo, hi, tmax := math.Inf(1), 0.0, xMax
	n := 0
	for _, s := range samples {
		if s.LatencyMs > 0 && !math.IsNaN(s.LatencyMs) && !math.IsInf(s.LatencyMs, 0) {
			lo, hi = math.Min(lo, s.LatencyMs), math.Max(hi, s.LatencyMs)
			tmax = math.Max(tmax, s.T)
			n++
		}
	}
	if n < rptHeatMinSamples {
		return nil
	}
	g := &rptHeat{N: n, BinSec: 1}
	if tmax > rptHeatMaxCols {
		g.BinSec = math.Ceil(tmax / rptHeatMaxCols)
	}
	g.Cols = int(math.Max(1, math.Ceil(tmax/g.BinSec)))
	g.L0, g.L1 = math.Floor(math.Log10(lo)), math.Ceil(math.Log10(hi))
	if g.L1 <= g.L0 {
		g.L1 = g.L0 + 1
	}
	g.Rows = int(math.Round((g.L1 - g.L0) * rptHeatRowsPerDecade))
	g.Counts = make([][]int, g.Cols)
	for i := range g.Counts {
		g.Counts[i] = make([]int, g.Rows)
	}
	for _, s := range samples {
		if !(s.LatencyMs > 0) || math.IsInf(s.LatencyMs, 0) {
			continue
		}
		c := int(math.Max(0, s.T) / g.BinSec)
		if c >= g.Cols {
			c = g.Cols - 1
		}
		rw := int((math.Log10(s.LatencyMs) - g.L0) * rptHeatRowsPerDecade)
		rw = max(0, min(rw, g.Rows-1))
		g.Counts[c][rw]++
		if g.Counts[c][rw] > g.Max {
			g.Max = g.Counts[c][rw]
		}
	}
	return g
}

// rptHeatSVG draws the heatmap, exact from the per-second counts when the
// report has them, else from the samples, and returns how many requests it
// plotted and whether that was every request; "" and 0 when there are too
// few samples and no counts.
func rptHeatSVG(ivs []models.IntervalStat, samples []models.Sample, xMax float64) (template.HTML, int, bool) {
	g := rptHeatFromIntervals(ivs, xMax)
	if g == nil {
		g = rptHeatGrid(samples, xMax)
	}
	if g == nil {
		return "", 0, false
	}
	return rptBoth(func(z rptSize) template.HTML { return rptHeatSVGAt(z, g) }), g.N, g.Exact
}

func rptHeatSVGAt(z rptSize, g *rptHeat) template.HTML {
	w := z.W
	l, r, t, b := 54.0, 14.0, 10.0, 24.0
	h := 220.0
	pw, ph := w-l-r, h-t-b
	cw, rh := pw/float64(g.Cols), ph/float64(g.Rows)
	var sb strings.Builder
	what := "sampled requests"
	if g.Exact {
		what = "requests, every one"
	}
	fmt.Fprintf(&sb, `<svg viewBox="0 0 %.0f %.0f" role="img" aria-label="Latency heatmap from %s %s: seconds on x, latency bands on a log scale on y, darker cells hold more requests" class="%s">`, w, h, rptFmtInt(int64(g.N)), what, z.Class)
	for e := g.L0; e <= g.L1; e++ {
		y := t + ph - (e-g.L0)/(g.L1-g.L0)*ph
		fmt.Fprintf(&sb, `<line x1="%s" x2="%s" y1="%s" y2="%s" class="grid"/><text x="%s" y="%s" class="ax" text-anchor="end">%s</text>`,
			rptF1(l), rptF1(w-r), rptF1(y), rptF1(y), rptF1(l-6), rptF1(y+3.5), rptMsLabel(math.Pow(10, e)))
	}
	dur := float64(g.Cols) * g.BinSec
	for _, x := range rptSecondTicksN(dur, z.XTicks) {
		fmt.Fprintf(&sb, `<text x="%s" y="%s" class="ax" text-anchor="middle">%ss</text>`, rptF1(l+x/dur*pw), rptF1(h-6), strconv.FormatFloat(x, 'f', 0, 64))
	}
	for c := 0; c < g.Cols; c++ {
		for rw := 0; rw < g.Rows; rw++ {
			k := g.Counts[c][rw]
			if k == 0 {
				continue
			}
			op := 0.12 + 0.88*math.Sqrt(float64(k)/float64(g.Max))
			fmt.Fprintf(&sb, `<rect x="%s" y="%s" width="%s" height="%s" style="fill:var(--accent);opacity:%s"/>`,
				rptF1(l+float64(c)*cw), rptF1(t+ph-float64(rw+1)*rh), rptF1(math.Max(0.6, cw-0.4)), rptF1(math.Max(0.6, rh-0.4)), strconv.FormatFloat(op, 'f', 2, 64))
		}
	}
	fmt.Fprintf(&sb, `<line x1="%s" x2="%s" y1="%s" y2="%s" class="base"/></svg>`, rptF1(l), rptF1(w-r), rptF1(t+ph), rptF1(t+ph))
	return template.HTML(sb.String())
}
