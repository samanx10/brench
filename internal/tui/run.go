package tui

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/samanx10/brench/internal/models"
)

// Latency is the three percentiles the dashboard shows, in milliseconds.
type Latency struct{ P50, P99, P999 float64 }

// RunFrame is everything one `brench run` dashboard frame shows. It is plain
// data so a frame is a pure function of it (see RenderRun).
type RunFrame struct {
	Title string // "GET http://..." or the run name
	Load  string // how load is generated, one line

	Elapsed  float64 // seconds since the run started (warmup included)
	Warmup   float64 // warmup seconds
	Duration float64 // measured seconds
	Phase    string  // "warmup", "measure"; overridden by Stopping/Done
	Stopping bool    // Ctrl-C pressed, in-flight requests are finishing
	Done     bool

	OpenModel   bool    // constant-rate: latency is corrected, service time differs
	TargetRPS   float64 // constant-rate only
	CurrentRPS  float64 // last closed 1 s window (or cumulative before the first)
	Requests    int64
	Failed      int64
	InFlight    int64
	Backlog     int64 // due but not yet sent (constant-rate)
	MaxInFlight int

	Corrected Latency // from the intended send time (closed loop: service time)
	Service   Latency // from the actual send (equal to Corrected for closed loop)
	Count     int64   // requests in the latency histogram

	Errors      map[string]int64
	StatusCodes map[int]int64
	Intervals   []models.IntervalStat
	Histogram   []models.HistogramBucket
	MinMs       float64
	MaxMs       float64

	// Agents, when set, are a distributed run's load agents; everything
	// else in the frame is then the merged view over them.
	Agents []AgentRow
}

const indent = "  "

// RenderRun draws one frame of the live run dashboard. The result has no
// trailing newline; every line is at most Options.Width columns.
func RenderRun(f RunFrame, o Options) string {
	W := o.width()
	in := W - len(indent)
	p := pen{on: o.Color}
	var lines []string
	add := func(s string) { lines = append(lines, indent+s) }
	blank := func() { lines = append(lines, "") }

	// Header: brand, target, phase badge.
	badge := phaseBadge(f, p)
	head := p.brand("brench") + "  "
	room := in - visible(head) - visible(badge) - 2
	add(spread(head+truncate(f.Title, room), badge, in))
	if f.Load != "" {
		add(p.dim(truncate(f.Load, in)))
	}
	blank()

	// Progress bar with elapsed and remaining.
	add(progressLine(f, p, in))
	blank()

	// Rate, concurrency, backlog, counts.
	for _, l := range grid(statRows(f, p), p, in) {
		add(l)
	}
	blank()

	// Distributed runs: one row per agent.
	if len(f.Agents) > 0 {
		for _, l := range agentRows(f, p, in) {
			add(l)
		}
		blank()
	}

	// Latency table: corrected and service time side by side.
	for _, l := range latencyRows(f, p, in) {
		add(l)
	}

	// Per-second sparklines.
	if len(f.Intervals) > 0 {
		blank()
		for _, l := range sparkRows(f, p, in) {
			add(l)
		}
	}

	// Distribution strip.
	if cells := histStrip(f.Histogram, in-8); len(cells) > 0 {
		blank()
		for _, l := range distRows(f, cells, p, in) {
			add(l)
		}
	}

	blank()
	add(errorLine(f, p, in))
	add(p.dim(truncate(footer(f), in)))

	if o.Height > 1 && len(lines) > o.Height-1 {
		lines = lines[:o.Height-1]
	}
	return strings.Join(lines, "\n")
}

func phaseBadge(f RunFrame, p pen) string {
	switch {
	case f.Done:
		return p.bold("■ done")
	case f.Stopping:
		return p.yellow("● stopping")
	case f.Phase == "connecting":
		return p.yellow("● connecting")
	case f.Phase == "starting":
		return p.yellow("● starting")
	case f.Phase == "warmup":
		return p.yellow("● warmup")
	default:
		return p.cyan("● live")
	}
}

func progressLine(f RunFrame, p pen, in int) string {
	var frac float64
	var right string
	warming := f.Phase == "warmup" && !f.Done
	if warming {
		if f.Warmup > 0 {
			frac = f.Elapsed / f.Warmup
		}
		right = fmt.Sprintf("warmup %s / %s · not recorded", fmtClock(f.Elapsed), fmtClock(f.Warmup))
	} else {
		measured := math.Min(math.Max(f.Elapsed-f.Warmup, 0), f.Duration)
		if f.Done {
			measured = math.Min(measured, f.Duration)
		}
		if f.Duration > 0 {
			frac = measured / f.Duration
		}
		left := math.Max(f.Duration-measured, 0)
		right = fmt.Sprintf("%3.0f%%  %s / %s · %s left", math.Floor(math.Min(frac, 1)*100+1e-9), fmtClock(measured), fmtClock(f.Duration), fmtClock(math.Ceil(left-1e-9)))
	}
	bw := max(in-visible(right)-2, 10)
	full, empty := bar(frac, bw)
	if warming {
		full = p.yellow(full)
	} else {
		full = p.cyan(full)
	}
	return full + p.dim(empty) + "  " + right
}

type item struct{ label, value string }

// statRows are the counters under the progress bar, as rows of cells.
func statRows(f RunFrame, p pen) [][]item {
	warming := f.Phase == "warmup" && !f.Done
	cur := fmtRate(f.CurrentRPS)
	if warming || f.CurrentRPS <= 0 {
		cur = "-"
	}
	rate := p.bold(cur) + " req/s"
	if f.OpenModel && f.TargetRPS > 0 {
		if !warming && f.CurrentRPS > 0 && f.CurrentRPS < 0.95*f.TargetRPS {
			cur = p.yellow(cur)
		}
		rate = p.bold(cur) + p.dim(" / ") + fmtRate(f.TargetRPS) + " req/s"
	}
	inflight := p.bold(fmtInt(f.InFlight))
	if f.MaxInFlight > 0 {
		inflight += p.dim(" / " + fmtInt(int64(f.MaxInFlight)))
	}
	row1 := []item{{"rate", rate}, {"in flight", inflight}}
	if f.OpenModel {
		b := p.bold(fmtInt(f.Backlog))
		if f.Backlog > 0 {
			b = p.bold(p.yellow(fmtInt(f.Backlog))) + p.yellow(" waiting")
		}
		row1 = append(row1, item{"backlog", b})
	}
	errs := p.bold(fmtInt(f.Failed))
	if f.Failed > 0 {
		pct := 100 * float64(f.Failed) / float64(max(f.Requests, 1))
		errs = p.bold(p.red(fmtInt(f.Failed))) + p.red(fmt.Sprintf(" (%.1f%%)", pct))
	}
	row2 := []item{{"requests", p.bold(fmtInt(f.Requests))}, {"errors", errs}}
	return [][]item{row1, row2}
}

// grid aligns cells in columns (label column, value column) when they fit
// in w; otherwise it falls back to one cell per line.
func grid(rows [][]item, p pen, w int) []string {
	cols := 0
	for _, r := range rows {
		cols = max(cols, len(r))
	}
	lw := make([]int, cols)
	vw := make([]int, cols)
	for _, r := range rows {
		for i, it := range r {
			lw[i] = max(lw[i], visible(it.label))
			vw[i] = max(vw[i], visible(it.value))
		}
	}
	const gap = 4
	total := 0
	for i := range lw {
		total += lw[i] + 2 + vw[i] + gap
	}
	total -= gap
	var out []string
	if total > w && cols > 1 {
		// Too wide: reflow the same cells into one column fewer.
		var flat []item
		for _, r := range rows {
			flat = append(flat, r...)
		}
		var re [][]item
		for i := 0; i < len(flat); i += cols - 1 {
			re = append(re, flat[i:min(i+cols-1, len(flat))])
		}
		return grid(re, p, w)
	}
	// Spread spare room evenly between columns.
	extra := 0
	if cols > 1 {
		extra = min((w-total)/(cols-1), 12)
	}
	for _, r := range rows {
		var b strings.Builder
		for i, it := range r {
			b.WriteString(padR(p.label(it.label), lw[i]+2))
			if i < len(r)-1 {
				b.WriteString(padR(it.value, vw[i]+gap+extra))
			} else {
				b.WriteString(it.value)
			}
		}
		out = append(out, b.String())
	}
	return out
}

func latencyRows(f RunFrame, p pen, in int) []string {
	const lw, cw = 11, 11
	row := func(name string, l Latency, hint string, strong bool) string {
		v := func(x float64) string {
			txt := fmtMs(x)
			if x <= 0 && f.Count > 0 {
				txt = "0 ms" // below the clock's resolution, not missing
			}
			s := padL(txt, cw)
			if strong {
				return p.bold(s)
			}
			return s
		}
		s := padR(name, lw) + v(l.P50) + v(l.P99) + v(l.P999)
		if hint != "" && visible(s)+3+visible(hint) <= in {
			s += "   " + p.dim(hint)
		}
		return s
	}
	p999 := padL("p99.9", cw)
	if f.Count > 0 && f.Count < 1000 {
		p999 = padL("p99.9*", cw)
	}
	out := []string{p.label(padR("latency", lw) + padL("p50", cw) + padL("p99", cw) + p999)}
	if f.OpenModel {
		out = append(out,
			row("corrected", f.Corrected, "from each scheduled send", true),
			row("service", f.Service, "from the actual send", false))
		gap := f.Corrected.P99 - f.Service.P99
		switch {
		case f.Requests == 0:
		case gap >= 1 && f.Corrected.P99 >= 2*f.Service.P99:
			out = append(out, p.yellow(truncate(fmt.Sprintf("▲ queueing adds %s to p99: requests waited for a free sender", fmtMs(gap)), in)))
		case f.Backlog > 0:
			out = append(out, p.yellow(truncate(fmt.Sprintf("▲ %s requests are waiting to be sent: the target is falling behind", fmtInt(f.Backlog)), in)))
		}
	} else {
		out = append(out,
			row("service", f.Service, "request sent to response", true),
			p.dim(truncate("closed loop: queueing is hidden; use --rate N to see it", in)))
	}
	if f.Count > 0 && f.Count < 1000 {
		out = append(out, p.dim(truncate("* p99.9 needs 1,000+ requests to differ from the max", in)))
	}
	return out
}

func sparkRows(f RunFrame, p pen, in int) []string {
	const lw = 8
	valW := 10
	n := in - lw - valW - 1
	iv := f.Intervals
	if len(iv) > n {
		iv = iv[len(iv)-n:]
	}
	var p99s, rps []float64
	var maxP99, maxRPS float64
	for _, x := range iv {
		p99s = append(p99s, x.P99Ms)
		rps = append(rps, x.RPS)
		maxP99 = math.Max(maxP99, x.P99Ms)
		maxRPS = math.Max(maxRPS, x.RPS)
	}
	last := iv[len(iv)-1]
	l1 := padR("p99 /s", lw) + p.magenta(padR(sparkline(p99s, n), n)) + " " + padL(fmtMs(last.P99Ms), valW)
	l2 := padR("req /s", lw) + p.cyan(padR(sparkline(rps, n), n)) + " " + padL(fmtRate(last.RPS), valW)
	hint := fmt.Sprintf("last %d s · peak p99 %s · peak %s req/s", len(iv), fmtMs(maxP99), fmtRate(maxRPS))
	return []string{l1, l2, p.dim(padR("", lw) + truncate(hint, in-lw))}
}

func distRows(f RunFrame, cells []histCell, p pen, in int) []string {
	const lw = 8
	var b strings.Builder
	for _, c := range cells {
		g := string(c.glyph)
		switch c.tail {
		case 0:
			g = p.cyan(g)
		case 1:
			g = p.blue(g)
		default:
			g = p.magenta(g)
		}
		b.WriteString(g)
	}
	lo, hi := f.MinMs, f.MaxMs
	if lo <= 0 && len(f.Histogram) > 0 {
		lo = f.Histogram[0].LeMs
	}
	if hi <= 0 && len(f.Histogram) > 0 {
		hi = f.Histogram[len(f.Histogram)-1].LeMs
	}
	axisL, axisR := fmtMs(lo), fmtMs(hi)
	const mid = "log scale"
	w := len(cells)
	axis := spread(axisL, axisR, w)
	if room := w - visible(axisL) - visible(axisR) - 2; room >= len(mid) {
		pad := (room - len(mid)) / 2
		axis = axisL + strings.Repeat(" ", 1+pad) + mid + strings.Repeat(" ", w-visible(axisL)-visible(axisR)-1-pad-len(mid)) + axisR
	}
	return []string{padR("spread", lw) + b.String(), padR("", lw) + p.dim(axis)}
}

func errorLine(f RunFrame, p pen, in int) string {
	type kv struct {
		k string
		n int64
	}
	var all []kv
	for k, n := range f.Errors {
		if n > 0 {
			all = append(all, kv{k, n})
		}
	}
	for code, n := range f.StatusCodes {
		if n > 0 && (code < 200 || code >= 400) && code != 0 {
			all = append(all, kv{fmt.Sprintf("HTTP %d", code), n})
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].n != all[j].n {
			return all[i].n > all[j].n
		}
		return all[i].k < all[j].k
	})
	head := padR("errors", 8)
	if len(all) == 0 {
		return head + p.dim("none")
	}
	room := in - visible(head)
	var parts []string
	used := 0
	for i, e := range all {
		s := e.k + " " + p.bold(fmtInt(e.n))
		sep := 0
		if len(parts) > 0 {
			sep = 3
		}
		if used+sep+visible(s) > room {
			more := fmt.Sprintf("+%d more", len(all)-i)
			if used+3+len(more) <= room {
				parts = append(parts, p.dim(more))
			}
			break
		}
		parts = append(parts, p.red(e.k)+" "+p.bold(fmtInt(e.n)))
		used += sep + visible(s)
	}
	return head + strings.Join(parts, p.dim(" · "))
}

func footer(f RunFrame) string {
	var s string
	switch {
	case f.Done:
		s = "finished: writing the report"
	case f.Stopping:
		s = "stopping: finishing in-flight requests (Ctrl-C again to quit now)"
	case f.Phase == "connecting":
		s = "connecting to agents and measuring their clocks"
	case f.Phase == "starting":
		s = "agents start together in a moment"
	default:
		s = "Ctrl-C stops early and still prints the report"
	}
	if len(f.Agents) > 0 {
		s = agentsSummary(f.Agents) + " · " + s
	}
	return s
}
