package tui

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// VsRound is one finished side-round of `brench vs`.
type VsRound struct {
	Round    int
	P50, P99 float64 // ms
	RPS      float64
	Failed   int64
}

// VsLive is the side-round running right now.
type VsLive struct {
	Elapsed, Duration float64 // measured seconds into this side-round
	Warming           bool    // the side's one-off warmup is running
	RPS, P99          float64
	InFlight, Failed  int64
	Requests          int64
}

// VsFrame is one `brench vs` dashboard frame.
type VsFrame struct {
	LabelA, LabelB   string
	TargetA, TargetB string
	Method           string

	Round, Rounds int    // 1-based round in progress
	Side          string // "a" or "b" running now, "" between runs
	Step, Steps   int    // side-rounds finished / total
	Elapsed       float64
	Total         float64 // planned seconds for the whole comparison
	Live          *VsLive
	A, B          []VsRound
	Stopping      bool
	Done          bool
	// Sequential (--until-confident): Rounds is the most rounds per side and
	// Looks the lines of the looks taken so far (compare.LookInfo.Line).
	Sequential bool
	Looks      []string
}

// RenderVs draws one frame of the live comparison dashboard.
func RenderVs(f VsFrame, o Options) string {
	W := o.width()
	in := W - len(indent)
	p := pen{on: o.Color}
	var lines []string
	add := func(s string) { lines = append(lines, indent+s) }
	blank := func() { lines = append(lines, "") }

	badge := p.cyan(fmt.Sprintf("● round %d/%d", max(f.Round, 1), f.Rounds))
	if f.Sequential {
		badge = p.cyan(fmt.Sprintf("● round %d of up to %d", max(f.Round, 1), f.Rounds))
	}
	switch {
	case f.Done:
		badge = p.bold("■ done")
	case f.Stopping:
		badge = p.yellow("● stopping")
	}
	la, lb := sideTag(p, "A", true), sideTag(p, "B", false)
	head := p.brand("brench vs") + "  "
	nameW := max(visible(f.LabelA), visible(f.LabelB))
	room := in - visible(head) - nameW - 3 - visible(badge) - 2
	add(spread(head+la+" "+padR(f.LabelA, nameW)+"  "+p.dim(truncate(f.TargetA, room)), badge, in))
	add(strings.Repeat(" ", visible(head)) + lb + " " + padR(f.LabelB, nameW) + "  " + p.dim(truncate(f.TargetB, room)))
	if f.Method != "" {
		add(p.dim(truncate(f.Method, in)))
	}
	blank()

	// Overall progress.
	frac := 0.0
	if f.Total > 0 {
		frac = math.Min(f.Elapsed/f.Total, 1)
	}
	right := fmt.Sprintf("%3.0f%%  %s / %s · %s left", math.Floor(frac*100+1e-9), fmtClock(f.Elapsed), fmtClock(f.Total), fmtClock(math.Max(f.Total-f.Elapsed, 0)))
	if f.Sequential { // the total is the most it can take
		right = fmt.Sprintf("%3.0f%%  %s / at most %s", math.Floor(frac*100+1e-9), fmtClock(f.Elapsed), fmtClock(f.Total))
	}
	full, empty := bar(frac, max(in-visible(right)-2, 10))
	add(p.cyan(full) + p.dim(empty) + "  " + right)

	// The side-round running now.
	if l := f.Live; l != nil && f.Side != "" && !f.Done {
		tag, name := la, f.LabelA
		if f.Side == "b" {
			tag, name = lb, f.LabelB
		}
		rf := 0.0
		if l.Duration > 0 {
			rf = math.Min(l.Elapsed/l.Duration, 1)
		}
		rfull, rempty := bar(rf, 12)
		state := fmt.Sprintf("%s/%s", fmtClock(l.Elapsed), fmtClock(l.Duration))
		if l.Warming {
			state = "warmup"
		}
		s := fmt.Sprintf("now %s %s  %s  %s", tag, name, p.cyan(rfull)+p.dim(rempty), padR(state, 9))
		for _, part := range []string{fmtRate(l.RPS) + " req/s", "p99 " + fmtMs(l.P99), fmtInt(l.Failed) + " errors"} {
			if visible(s)+3+visible(part) > in {
				break
			}
			s += "   " + part
		}
		add(s)
	} else {
		add(p.dim(fmt.Sprintf("%d of %d side-rounds finished", f.Step, f.Steps)))
	}
	blank()

	// Running medians across finished rounds.
	const lw, cw = 14, 13
	colA := padL(la+" "+truncate(f.LabelA, cw-3), cw)
	colB := padL(lb+" "+truncate(f.LabelB, cw-3), cw)
	add(p.label(padR("median of", lw)) + colA + colB + p.label(padL("B/A", 9)))
	ma, mb := medians(f.A), medians(f.B)
	row := func(name string, a, b float64, format func(float64) string, lowerBetter bool) {
		ratio := "-"
		if a > 0 && b > 0 {
			ratio = fmt.Sprintf("%.2f×", b/a)
		}
		add(padR(name, lw) + padL(format(a), cw) + padL(format(b), cw) + padL(ratio, 9))
	}
	add(padR("rounds", lw) + padL(fmt.Sprint(len(f.A)), cw) + padL(fmt.Sprint(len(f.B)), cw))
	row("p50", ma.p50, mb.p50, fmtMs, true)
	row("p99", ma.p99, mb.p99, fmtMs, true)
	row("req/s", ma.rps, mb.rps, fmtRate, false)
	if ma.failed+mb.failed > 0 {
		add(padR("errors (sum)", lw) + padL(fmtInt(ma.failed), cw) + padL(fmtInt(mb.failed), cw))
	}

	// Per-round p99 on a shared scale: the spread is what the test weighs.
	if len(f.A)+len(f.B) > 0 {
		blank()
		hi := 0.0
		for _, r := range append(append([]VsRound(nil), f.A...), f.B...) {
			hi = math.Max(hi, r.P99)
		}
		add(padR("p99 by round", lw) + la + " " + p.magenta(scaled(p99s(f.A), hi)) + "   " + lb + " " + p.blue(scaled(p99s(f.B), hi)))
	}
	// --until-confident: each look's test, newest last (at most the last 3)
	if f.Sequential {
		blank()
		if len(f.Looks) == 0 {
			add(p.label("looks") + "  " + p.dim(truncate("p99 is tested after each batch of rounds; it stops at the first clear look", in-7)))
		}
		from := max(0, len(f.Looks)-3)
		for i, l := range f.Looks[from:] {
			lead := "       "
			if i == 0 {
				lead = p.label("looks") + "  "
			}
			for j, part := range wrapWords(l, max(in-9, 20)) {
				if j > 0 {
					lead = "         "
				}
				add(lead + part)
			}
		}
	}
	blank()
	note := "running medians only · the verdict (Mann–Whitney U, bootstrap CI) comes last"
	if f.Stopping {
		note = "stopping: the running round is discarded (Ctrl-C again to quit now)"
	}
	add(p.dim(truncate(note, in)))

	if o.Height > 1 && len(lines) > o.Height-1 {
		lines = lines[:o.Height-1]
	}
	return strings.Join(lines, "\n")
}

func sideTag(p pen, s string, a bool) string {
	if a {
		return p.bold(p.magenta(s))
	}
	return p.bold(p.blue(s))
}

type med struct {
	p50, p99, rps float64
	failed        int64
}

func medians(rs []VsRound) med {
	var m med
	if len(rs) == 0 {
		return m
	}
	get := func(f func(VsRound) float64) float64 {
		v := make([]float64, len(rs))
		for i, r := range rs {
			v[i] = f(r)
		}
		sort.Float64s(v)
		if n := len(v); n%2 == 1 {
			return v[n/2]
		}
		return (v[len(v)/2-1] + v[len(v)/2]) / 2
	}
	m.p50 = get(func(r VsRound) float64 { return r.P50 })
	m.p99 = get(func(r VsRound) float64 { return r.P99 })
	m.rps = get(func(r VsRound) float64 { return r.RPS })
	for _, r := range rs {
		m.failed += r.Failed
	}
	return m
}

func p99s(rs []VsRound) []float64 {
	v := make([]float64, len(rs))
	for i, r := range rs {
		v[i] = r.P99
	}
	return v
}

// scaled is a sparkline against a shared maximum, so two series compare.
func scaled(vals []float64, hi float64) string {
	var b strings.Builder
	for _, v := range vals {
		if v <= 0 || hi <= 0 {
			b.WriteRune(' ')
			continue
		}
		i := int(math.Ceil(v/hi*float64(len(blocks)))) - 1
		b.WriteRune(blocks[min(max(i, 0), len(blocks)-1)])
	}
	return b.String()
}

// wrapWords breaks plain text into lines of at most n columns at spaces (a
// word longer than n is cut).
func wrapWords(s string, n int) []string {
	var out []string
	line := ""
	for _, w := range strings.Fields(s) {
		switch {
		case line == "":
			line = w
		case visible(line)+1+visible(w) <= n:
			line += " " + w
		default:
			out = append(out, line)
			line = w
		}
		for r := []rune(line); len(r) > n; r = []rune(line) {
			out = append(out, string(r[:n]))
			line = string(r[n:])
		}
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}
