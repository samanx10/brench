package tui

import (
	"fmt"
	"math"
	"strings"
)

// LLMLevel is one concurrency level of `brench llm`, live or finished.
type LLMLevel struct {
	Concurrency int
	State       string // "queued", "running", "done"
	Done        int64  // finished requests
	Target      int64  // requests per level, 0 when the level runs for Duration
	Failed      int64
	Elapsed     float64 // seconds this level has run
	Duration    float64 // seconds per level when Target is 0
	TTFTP50     float64 // ms
	TTFTP99     float64
	TokPerSec   float64 // output tokens per second, all streams
}

// LLMFrame is one `brench llm` dashboard frame.
type LLMFrame struct {
	Model, BaseURL string
	Levels         []LLMLevel
	Stopping, Done bool
	Estimated      bool // token counts are estimated (server sent no usage)
}

// RenderLLM draws one frame of the live LLM sweep dashboard.
func RenderLLM(f LLMFrame, o Options) string {
	W := o.width()
	in := W - len(indent)
	p := pen{on: o.Color}
	var lines []string
	add := func(s string) { lines = append(lines, indent+s) }
	blank := func() { lines = append(lines, "") }

	cur := 0
	for i, l := range f.Levels {
		if l.State != "queued" {
			cur = i + 1
		}
	}
	badge := p.cyan(fmt.Sprintf("● level %d/%d", max(cur, 1), len(f.Levels)))
	switch {
	case f.Done:
		badge = p.bold("■ done")
	case f.Stopping:
		badge = p.yellow("● stopping")
	}
	head := p.brand("brench llm") + "  " + p.bold(f.Model) + "  "
	add(spread(head+p.dim(truncate(f.BaseURL, in-visible(head)-visible(badge)-2)), badge, in))
	blank()

	// Column widths; narrow terminals drop the bar and tighten the numbers.
	cw, bw, ew, tw, kw := 6, 12, 6, 11, 10
	if in < 76 {
		bw, ew, tw, kw = 0, 5, 10, 9
	}
	progHdr := padR("progress", bw+7)
	if bw == 0 {
		progHdr = padR("state", 6)
	}
	hdr := padL("conc", cw) + "  " + progHdr + padL("reqs", 7) + padL("err", ew) + padL("TTFT p50", tw) + padL("TTFT p99", tw) + padL("tok/s", kw)
	add(p.label(hdr))
	var tps []float64
	for _, l := range f.Levels {
		frac := 0.0
		switch {
		case l.State == "done":
			frac = 1
		case l.Target > 0:
			frac = float64(l.Done) / float64(l.Target)
		case l.Duration > 0:
			frac = l.Elapsed / l.Duration
		}
		frac = math.Min(frac, 1)
		full, empty := bar(frac, max(bw, 1))
		status := fmt.Sprintf("%3.0f%%", math.Floor(frac*100+1e-9))
		switch l.State {
		case "done":
			status = "done"
		case "queued":
			status = "-"
		}
		cells := padL(fmt.Sprint(l.Concurrency), cw) + "  "
		if bw > 0 {
			cells += p.cyan(full) + p.dim(empty) + " "
		}
		cells += padR(status, 6)
		if l.State == "queued" {
			cells += padL("-", 7) + padL("-", ew) + padL("-", tw) + padL("-", tw) + padL("-", kw)
			add(p.dim(StripANSI(cells)))
			tps = append(tps, 0)
			continue
		}
		errs := fmtInt(l.Failed)
		if l.Failed > 0 {
			errs = p.red(errs)
		}
		tok := fmtRate(l.TokPerSec)
		if l.State == "running" {
			tok = "≈" + tok
		}
		cells += padL(fmtInt(l.Done), 7) + padL(errs, ew) + padL(fmtMs(l.TTFTP50), tw) + padL(p.bold(fmtMs(l.TTFTP99)), tw) + padL(p.bold(tok), kw)
		add(cells)
		tps = append(tps, l.TokPerSec)
	}
	blank()
	hi := 0.0
	for _, v := range tps {
		hi = math.Max(hi, v)
	}
	spark := padR("tok/s by level", 16) + p.cyan(scaled(tps, hi))
	if hint := "   does throughput keep scaling with concurrency?"; visible(spark)+len(hint) <= in {
		spark += p.dim(hint)
	}
	add(strings.TrimRight(spark, " "))
	blank()
	note := "TTFT: sent to first content token · ≈ live estimate, exact numbers at the end"
	if f.Estimated {
		note = "tokens estimated from chunks (no usage from the server) · " + note
	}
	if f.Stopping {
		note = "stopping: unfinished streams are not counted"
	}
	add(p.dim(truncate(note, in)))
	if o.Height > 1 && len(lines) > o.Height-1 {
		lines = lines[:o.Height-1]
	}
	return strings.Join(lines, "\n")
}
