package cli

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/protowords"
	"github.com/samanx10/brench/internal/tui"
)

// progress shows a live status line on stderr while a run is going. On a
// terminal it redraws one line in place; otherwise (CI logs, pipes) it prints
// a plain line every few seconds so logs stay readable.
type progress struct {
	w        io.Writer
	s        style
	tty      bool
	quiet    bool
	started  time.Time
	warmup   float64
	duration float64
	count    int64 // -n N: the run ends after N requests (duration is only a cap)
	cfg      models.TestConfig
	stream   *models.StreamStats // a gRPC stream's kind, for the start line's words
	caps     tui.Caps            // terminal size for the in-place line
	drawn    bool
}

const (
	ttyEvery   = 250 * time.Millisecond
	plainEvery = 5 * time.Second
)

func (a *App) newProgress(cfg models.TestConfig, quiet, noColor bool, started time.Time) *progress {
	tty := a.isTTY(a.stderr) && a.getenv("TERM") != "dumb"
	var caps tui.Caps
	if tty {
		caps = a.termCaps(a.stderr)
	}
	return &progress{
		caps:     caps,
		w:        a.stderr,
		s:        style{on: tty && !noColor && a.getenv("NO_COLOR") == ""},
		tty:      tty,
		quiet:    quiet,
		started:  started,
		warmup:   float64(cfg.WarmupSeconds),
		duration: float64(cfg.DurationSeconds),
		cfg:      cfg,
	}
}

func (p *progress) every() time.Duration {
	if p.tty {
		return ttyEvery
	}
	return plainEvery
}

// start prints what is about to happen.
func (p *progress) start() {
	if p.quiet {
		return
	}
	r := models.FinalResult{Test: models.Test{Config: p.cfg}, Stream: p.stream}
	measure := "measuring " + fmtSeconds(p.duration)
	if p.count > 0 {
		measure = fmt.Sprintf("%s %s (at most %s)", fmtInt(p.count), plural(int(min(p.count, 2)), "request", "requests"), fmtSeconds(p.duration))
	}
	parts := append(loadParts(r), measure)
	if p.cfg.AbortOnFail && p.cfg.SLO != "" {
		parts = append(parts, "stops early on a failed SLO after "+fmtSeconds(loadtest.AbortAfter(p.cfg).Seconds()))
	}
	parts = append(parts, "Ctrl-C to stop")
	fmt.Fprintf(p.w, "brench: %s\n", runLabel(r))
	width := textWidth
	if w := p.width(); w > 0 && w-2 < width {
		width = max(w-2, 20) // the lines are indented by two spaces
	}
	for _, l := range joinWrapped(parts, " · ", width) {
		fmt.Fprintf(p.w, "  %s\n", l)
	}
}

func (p *progress) update(snap models.MetricsSnapshot) {
	if p.quiet {
		return
	}
	elapsed := time.Since(p.started).Seconds()
	rps, p99 := snap.RequestsPerSecond, snap.P99LatencyMs
	if snap.Interval != nil {
		rps, p99 = snap.Interval.RPS, snap.Interval.P99Ms
	}
	warming := snap.Phase == "warmup" || (snap.Phase == "" && elapsed < p.warmup)

	var clock string
	var frac float64
	if warming {
		clock = fmt.Sprintf("warmup %.0f/%.0fs", elapsed, p.warmup)
		if p.warmup > 0 {
			frac = elapsed / p.warmup
		}
	} else {
		measured := elapsed - p.warmup
		if measured < 0 {
			measured = 0
		}
		if measured > p.duration {
			measured = p.duration
		}
		clock = fmt.Sprintf("%.0f/%.0fs", measured, p.duration)
		if p.duration > 0 {
			frac = measured / p.duration
		}
		if p.count > 0 {
			clock = fmt.Sprintf("%s/%s", fmtInt(snap.TotalRequests), fmtInt(p.count))
			frac = float64(snap.TotalRequests) / float64(p.count)
		}
	}

	stats := []string{
		fmtRate(rps) + " " + protowords.Of(p.cfg, nil, p.stream).Rate,
		"p99 " + fmtMs(p99),
	}
	errs := fmtInt(snap.FailedRequests) + " errors"
	if snap.FailedRequests > 0 {
		errs = p.s.red(errs)
	}
	stats = append(stats, errs)
	if snap.InFlight > 0 {
		stats = append(stats, fmtInt(snap.InFlight)+" in flight")
	}
	if snap.DroppedIterations > 0 {
		stats = append(stats, p.s.yellow(fmtInt(snap.DroppedIterations)+" dropped"))
	}

	if !p.tty {
		fmt.Fprintf(p.w, "brench: %s  %s  %s requests\n", clock, strings.Join(stats, "  "), fmtInt(snap.TotalRequests))
		return
	}
	const w = 20
	if frac > 1 {
		frac = 1
	}
	n := int(frac * w)
	bar := strings.Repeat("█", n) + strings.Repeat("░", w-n)
	if warming {
		bar = p.s.dim(bar)
	} else {
		bar = p.s.cyan(bar)
	}
	fmt.Fprintf(p.w, "\r\x1b[2K%s", fitLine(bar, padRight(clock, 8), stats, p.s.dim(" · "), p.width()))
	p.drawn = true
}

// clear removes the live line so the next output starts on a clean line.
func (p *progress) clear() {
	if p.tty && p.drawn {
		fmt.Fprint(p.w, "\r\x1b[2K")
		p.drawn = false
	}
}

// width is the usable width of the terminal for the in-place line, or 0
// when unknown (then nothing is cut).
func (p *progress) width() int {
	if p.caps.Width <= 0 {
		if _, ok := tui.File(p.w); !ok {
			return 0
		}
	}
	w, _ := liveSize(p.w, p.caps)
	return w
}

// fitLine builds the in-place progress line and keeps it inside width
// columns: a line wider than the terminal wraps, and each "\r" redraw then
// leaves the wrapped part behind (seen at 50 columns: 17 stacked lines in
// 4 s). Trailing stats go first, then the bar; the clock is cut last.
func fitLine(bar, clock string, stats []string, sep string, width int) string {
	build := func(bar string, stats []string) string {
		line := "  "
		if bar != "" {
			line += bar + " "
		}
		line += clock
		if len(stats) > 0 {
			line += "  " + strings.Join(stats, sep)
		}
		return line
	}
	line := build(bar, stats)
	if width <= 0 {
		return line
	}
	for len(stats) > 0 && tui.VisibleWidth(line) > width {
		stats = stats[:len(stats)-1]
		line = build(bar, stats)
	}
	if tui.VisibleWidth(line) > width {
		line = build("", stats)
	}
	if tui.VisibleWidth(line) > width {
		line = tui.TruncatePlain(tui.StripANSI(line), width)
	}
	return line
}
