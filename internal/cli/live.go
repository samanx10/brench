package cli

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/protowords"
	"github.com/samanx10/brench/internal/tui"
)

// The live dashboard (--live) and the one-line progress share this shape so
// the run loop does not care which one is on screen.
type runDisplay interface {
	start()
	every() time.Duration
	tick()
	// interrupt is called on the first Ctrl-C. It returns true when the
	// display shows the "stopping" state itself, so the caller prints nothing.
	interrupt() bool
	clear()
}

// liveEvery is the dashboard redraw interval (8 Hz): smooth enough to feel
// live, cheap enough that reading the engine never shows up in a profile.
const liveEvery = 125 * time.Millisecond

// liveChoice says whether to draw a dashboard and with what terminal caps.
//
// The dashboard draws on stderr. It is on when asked for (--live) and stderr
// can be redrawn in place, or by default when stdout and stderr are both
// interactive terminals, nothing machine-readable goes to stdout, --quiet is
// off and NO_COLOR is unset. --no-live always wins. Otherwise the plain
// progress line is used (one line every 5 s when stderr is not a terminal).
func (a *App) liveChoice(live, noLive, quiet, machineToStdout bool) (tui.Caps, bool) {
	if noLive || quiet {
		return tui.Caps{}, false
	}
	caps := a.termCaps(a.stderr)
	if !caps.TTY {
		return caps, false
	}
	// Frames are at least tui.MinWidth wide and drawn one column short of the
	// edge (liveSize); a narrower window would wrap every line.
	if caps.Width > 0 && caps.Width <= tui.MinWidth {
		return caps, false
	}
	if live {
		return caps, true
	}
	if machineToStdout || !caps.Color || !a.isTTY(a.stdout) {
		return caps, false
	}
	return caps, true
}

// termCaps detects a terminal on w. Real files go through tui.Detect (which
// also enables VT processing on Windows); writers injected by tests count as
// terminals when App.isTTY says so.
func (a *App) termCaps(w io.Writer) tui.Caps {
	if !a.isTTY(w) || a.getenv("TERM") == "dumb" {
		return tui.Caps{}
	}
	if _, ok := tui.File(w); ok {
		return tui.Detect(w, a.getenv)
	}
	c := tui.Caps{TTY: true, Color: a.getenv("NO_COLOR") == ""}
	if n, err := strconv.Atoi(a.getenv("COLUMNS")); err == nil {
		c.Width = n
	}
	return c
}

// size re-reads the terminal size so a resized window redraws to fit.
func liveSize(w io.Writer, caps tui.Caps) (int, int) {
	if f, ok := tui.File(w); ok {
		if c, r := tui.Size(f); c > 0 {
			return c - 1, r // the last column makes some terminals wrap early
		}
	}
	if caps.Width > 0 {
		return caps.Width - 1, caps.Height
	}
	return tui.DefaultWidth, caps.Height
}

// newRunDisplay picks the dashboard or the progress line for one run.
func (a *App) newRunDisplay(opts runOptions, eng *loadtest.Engine, started time.Time) runDisplay {
	toStdout := opts.jsonOut == "-" || opts.junitOut == "-" || opts.mdOut == "-"
	if caps, ok := a.liveChoice(opts.live, opts.noLive, opts.quiet, toStdout); ok {
		return &runDashboard{w: a.stderr, caps: caps, color: caps.Color && !opts.noColor, eng: eng, started: started, screen: tui.NewScreen(a.stderr)}
	}
	p := a.newProgress(eng.Config(), opts.quiet, opts.noColor, started)
	if opts.set["requests"] {
		p.count = int64(opts.requests)
	}
	p.stream = eng.Live().Stream // the call kind is known once the engine has started
	return &progressDisplay{p: p, eng: eng}
}

// progressDisplay adapts the one-line progress to runDisplay.
type progressDisplay struct {
	p   *progress
	eng *loadtest.Engine
}

func (d *progressDisplay) start()               { d.p.start() }
func (d *progressDisplay) every() time.Duration { return d.p.every() }
func (d *progressDisplay) tick()                { d.p.update(d.eng.MetricsSnapshot()) }
func (d *progressDisplay) interrupt() bool      { return false }
func (d *progressDisplay) clear()               { d.p.clear() }

// runDashboard draws tui.RenderRun frames from Engine.Live.
type runDashboard struct {
	w        io.Writer
	caps     tui.Caps
	color    bool
	eng      *loadtest.Engine
	started  time.Time
	screen   *tui.Screen
	stopping bool
	rate     rateMeter
	msgRate  rateMeter // gRPC streaming: messages per second

	// Live controls (live_keys.go): keys is on when keys are read; note
	// is the outcome of the last key, shown until noteUntil.
	keys      bool
	note      string
	noteUntil time.Time
}

// keyNote shows s on the controls line for a few seconds.
func (d *runDashboard) keyNote(s string) {
	d.note, d.noteUntil = s, time.Now().Add(keyNoteFor)
	d.tick()
}

func (d *runDashboard) start()               { d.tick() }
func (d *runDashboard) every() time.Duration { return liveEvery }
func (d *runDashboard) interrupt() bool {
	d.stopping = true
	d.tick()
	return true
}
func (d *runDashboard) clear() { d.screen.Clear() }

func (d *runDashboard) tick() {
	w, h := liveSize(d.w, d.caps)
	v := d.eng.Live()
	f := runFrame(d.eng.Config(), v, time.Since(d.started).Seconds())
	if r, ok := d.rate.add(time.Now(), v.Snapshot.TotalRequests); ok && !v.Done {
		f.CurrentRPS = r
	}
	if v.Stream != nil {
		if r, ok := d.msgRate.add(time.Now(), v.Stream.Messages); ok && !v.Done {
			f.StreamRate = r
		}
	}
	f.Checks, f.Data = d.eng.LiveChecks()
	f.Stopping = d.stopping
	if d.keys && !v.Done {
		if st, err := d.eng.ControlState(); err == nil {
			f.Keys = keysLine(st)
			f.Paused = st.State == loadtest.ControlPaused
		}
		if d.note != "" && time.Now().Before(d.noteUntil) {
			f.KeyNote = d.note
		}
	}
	d.screen.Draw(tui.RenderRun(f, tui.Options{Width: w, Height: h, Color: d.color}))
}

// rateMeter turns the cumulative request count into "completed per second
// over the last second". Per-second windows count requests by their intended
// send time, so during a backlog they still read the target rate; this rate
// drops as soon as the target falls behind.
type rateMeter struct {
	pts []ratePoint
}

type ratePoint struct {
	t     time.Time
	total int64
}

// add records a sample and returns the rate once at least half a second of
// history exists.
func (m *rateMeter) add(now time.Time, total int64) (float64, bool) {
	m.pts = append(m.pts, ratePoint{now, total})
	for len(m.pts) > 2 && now.Sub(m.pts[1].t) >= time.Second {
		m.pts = m.pts[1:]
	}
	first := m.pts[0]
	dt := now.Sub(first.t).Seconds()
	if dt < 0.5 {
		return 0, false
	}
	return float64(total-first.total) / dt, true
}

// runFrame turns the engine's live view into a dashboard frame.
func runFrame(cfg models.TestConfig, v loadtest.LiveView, elapsed float64) tui.RunFrame {
	s := v.Snapshot
	label := models.FinalResult{Test: models.Test{Config: cfg}, TargetRPS: v.TargetRPS}
	title := runLabel(label)
	if cfg.Name != "" && cfg.URL != "" {
		title = cfg.Name + " · " + methodURL(cfg)
	}
	label.DurationSec = float64(cfg.DurationSeconds)
	open := effectiveExecutor(cfg) == models.ExecutorConstantRate
	f := tui.RunFrame{
		Title:       title,
		Load:        loadDescription(label),
		Elapsed:     elapsed,
		Warmup:      float64(cfg.WarmupSeconds),
		Duration:    float64(cfg.DurationSeconds),
		Phase:       s.Phase,
		Done:        v.Done,
		OpenModel:   open,
		TargetRPS:   v.TargetRPS,
		CurrentRPS:  s.RequestsPerSecond,
		Requests:    s.TotalRequests,
		Failed:      s.FailedRequests,
		InFlight:    s.InFlight,
		Backlog:     v.Backlog,
		Corrected:   tui.Latency{P50: s.P50LatencyMs, P99: s.P99LatencyMs, P999: s.P999LatencyMs},
		Service:     tui.Latency{P50: v.Service.P50, P99: v.Service.P99, P999: v.Service.P999},
		Count:       s.TotalRequests,
		Errors:      s.Errors,
		StatusCodes: s.StatusCodes,
		Intervals:   v.Intervals,
		Histogram:   v.Histogram,
		MinMs:       s.MinLatencyMs,
		MaxMs:       s.MaxLatencyMs,
		Stream:      v.Stream,
		Words:       protowords.Of(cfg, nil, v.Stream),
	}
	if open {
		f.MaxInFlight = cfg.MaxInFlight
	} else {
		f.MaxInFlight = cfg.Workers
		f.Service = f.Corrected // closed loop: the latency is the service time
	}
	if s.Interval != nil {
		f.CurrentRPS = s.Interval.RPS
	}
	return f
}

// loadDescription says how load was generated, in words, on one line.
func loadDescription(r models.FinalResult) string {
	return strings.Join(loadParts(r), " · ")
}

// dumbWidth is the usable width on a TERM=dumb terminal: 80 columns less
// the last one, which makes some terminals wrap early.
const dumbWidth = tui.DefaultWidth - 1

// lineWidth is the usable width of a terminal for plain progress lines, or 0
// when w is not a terminal or its size is unknown (then nothing is cut).
// TERM=dumb is a terminal that cannot redraw (Emacs shell, some IDE
// consoles) and often cannot report its size either: text is laid out for
// 80 columns there, so lines still break on words, not at the edge.
func (a *App) lineWidth(w io.Writer) int {
	if a.getenv("TERM") == "dumb" {
		if a.isTTY(w) {
			return dumbWidth
		}
		return 0
	}
	caps := a.termCaps(w)
	if !caps.TTY {
		return 0
	}
	if _, ok := tui.File(w); !ok && caps.Width <= 0 {
		return 0
	}
	n, _ := liveSize(w, caps)
	return n
}

// printWrapped prints s, broken on spaces to the terminal width when w is a
// terminal of known size (continuation lines indented by two spaces), as is
// otherwise.
func (a *App) printWrapped(w io.Writer, s string) {
	width := a.lineWidth(w)
	if width <= 0 || tui.VisibleWidth(s) <= width {
		fmt.Fprintln(w, s)
		return
	}
	for i, l := range wrapText(s, max(width-2, 20)) {
		if i > 0 {
			// a URL longer than the line moves left to fit, never split
			l = strings.Repeat(" ", min(2, max(width-tui.VisibleWidth(l), 0))) + l
		}
		fmt.Fprintln(w, l)
	}
}
