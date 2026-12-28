package cli

import (
	"io"
	"sync"
	"time"

	"github.com/samanx10/brench/internal/compare"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/tui"
)

// vsDashboard draws the live `brench vs` view from Runner.Progress and the
// side-rounds reported through OnRunEnd. It redraws from its own goroutine;
// every method is safe to call on a nil dashboard (live view off).
type vsDashboard struct {
	w       io.Writer
	runner  *compare.Runner
	cfg     models.VsConfig
	caps    tui.Caps
	color   bool
	screen  *tui.Screen
	started time.Time

	mu       sync.Mutex
	a, b     []tui.VsRound
	looks    []string // --until-confident: one line per look taken
	stopping bool

	quit chan struct{}
	done chan struct{}
	once sync.Once
}

// startVsLive starts the dashboard when the live view is on, or returns nil.
// Call it before runner.Start: it registers the runner's OnRunEnd callback.
func (a *App) startVsLive(opts runOptions, toStdout bool, runner *compare.Runner) *vsDashboard {
	caps, ok := a.liveChoice(opts.live, opts.noLive, opts.quiet, toStdout)
	if !ok {
		return nil
	}
	d := &vsDashboard{
		w: a.stderr, runner: runner, cfg: runner.Config(), caps: caps, color: caps.Color && !opts.noColor,
		screen: tui.NewScreen(a.stderr), started: time.Now(),
		quit: make(chan struct{}), done: make(chan struct{}),
	}
	runner.OnRunEnd(func(side string, round int, fr models.FinalResult) {
		r := tui.VsRound{Round: round, P50: fr.Latency.P50, P99: fr.Latency.P99, RPS: fr.Throughput, Failed: fr.Metrics.FailedRequests}
		d.mu.Lock()
		if side == "a" {
			d.a = append(d.a, r)
		} else {
			d.b = append(d.b, r)
		}
		d.mu.Unlock()
	})
	if d.cfg.UntilConfident {
		runner.OnLook(func(l compare.LookInfo) {
			d.mu.Lock()
			d.looks = append(d.looks, l.Line())
			d.mu.Unlock()
		})
	}
	go d.loop()
	return d
}

func (d *vsDashboard) loop() {
	defer close(d.done)
	t := time.NewTicker(liveEvery)
	defer t.Stop()
	for {
		d.draw()
		select {
		case <-d.quit:
			return
		case <-t.C:
		}
	}
}

func (d *vsDashboard) draw() {
	w, h := liveSize(d.w, d.caps)
	d.screen.Draw(tui.RenderVs(d.frame(), tui.Options{Width: w, Height: h, Color: d.color}))
}

func (d *vsDashboard) frame() tui.VsFrame {
	p := d.runner.Progress()
	d.mu.Lock()
	f := tui.VsFrame{
		LabelA: d.cfg.LabelA, LabelB: d.cfg.LabelB, TargetA: d.cfg.TargetA, TargetB: d.cfg.TargetB,
		Method: compare.Method(d.cfg),
		Round:  p.Round, Rounds: p.Rounds, Side: p.Side, Step: p.Step, Steps: p.Steps,
		Elapsed:    time.Since(d.started).Seconds(),
		Total:      float64(compare.TotalSeconds(d.cfg)),
		A:          append([]tui.VsRound(nil), d.a...),
		B:          append([]tui.VsRound(nil), d.b...),
		Stopping:   d.stopping,
		Sequential: d.cfg.UntilConfident,
		Looks:      append([]string(nil), d.looks...),
	}
	d.mu.Unlock()
	if s := p.Snapshot; s != nil {
		l := &tui.VsLive{
			Elapsed: s.ElapsedSeconds, Duration: float64(d.cfg.RoundSeconds), Warming: s.Phase == "warmup",
			RPS: s.RequestsPerSecond, P99: s.P99LatencyMs, InFlight: s.InFlight, Failed: s.FailedRequests, Requests: s.TotalRequests,
		}
		if s.Interval != nil {
			l.RPS = s.Interval.RPS
		}
		f.Live = l
	}
	return f
}

// interrupt shows the stopping state; it reports whether the dashboard is on.
func (d *vsDashboard) interrupt() bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	d.stopping = true
	d.mu.Unlock()
	return true
}

// close stops redrawing and erases the dashboard.
func (d *vsDashboard) close() {
	if d == nil {
		return
	}
	d.once.Do(func() {
		close(d.quit)
		<-d.done
		d.screen.Clear()
	})
}
