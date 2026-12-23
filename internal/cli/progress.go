package cli

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/models"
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
	cfg      models.TestConfig
	drawn    bool
}

const (
	ttyEvery   = 250 * time.Millisecond
	plainEvery = 5 * time.Second
)

func (a *App) newProgress(cfg models.TestConfig, quiet bool, started time.Time) *progress {
	tty := a.isTTY(a.stderr) && a.getenv("TERM") != "dumb"
	return &progress{
		w:        a.stderr,
		s:        style{on: tty && a.getenv("NO_COLOR") == ""},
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
	r := models.FinalResult{Test: models.Test{Config: p.cfg}}
	parts := append(loadParts(r), "measuring "+fmtSeconds(p.duration), "Ctrl-C to stop")
	fmt.Fprintf(p.w, "brench: %s\n", runLabel(r))
	for _, l := range joinWrapped(parts, " · ", textWidth) {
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
	}

	stats := []string{
		fmtRate(rps) + " req/s",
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
	fmt.Fprintf(p.w, "\r\x1b[2K  %s %s  %s", bar, padRight(clock, 8), strings.Join(stats, p.s.dim(" · ")))
	p.drawn = true
}

// clear removes the live line so the next output starts on a clean line.
func (p *progress) clear() {
	if p.tty && p.drawn {
		fmt.Fprint(p.w, "\r\x1b[2K")
		p.drawn = false
	}
}
