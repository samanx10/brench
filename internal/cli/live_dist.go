package cli

import (
	"fmt"
	"io"
	"math"
	"sync"
	"time"

	"github.com/samanx10/brench/internal/dist"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/protowords"
	"github.com/samanx10/brench/internal/tui"
)

// distDashboard draws the live dashboard for `brench run --agents`. The
// controller hands it a merged dist.Live about twice a second; it redraws
// at liveEvery so the progress bar moves smoothly between updates.
type distDashboard struct {
	w      io.Writer
	caps   tui.Caps
	color  bool
	cfg    models.TestConfig
	screen *tui.Screen

	mu       sync.Mutex
	live     dist.Live
	have     bool
	stopping bool
	msgRate  rateMeter // gRPC streaming: messages per second over all agents

	stop chan struct{}
	done chan struct{}
	once sync.Once
}

func newDistDashboard(w io.Writer, caps tui.Caps, color bool, cfg models.TestConfig) *distDashboard {
	return &distDashboard{w: w, caps: caps, color: color, cfg: cfg, screen: tui.NewScreen(w), stop: make(chan struct{}), done: make(chan struct{})}
}

// update stores the latest merged view (dist.Options.OnLive).
func (d *distDashboard) update(l dist.Live) {
	d.mu.Lock()
	d.live, d.have = l, true
	d.mu.Unlock()
}

// start redraws in the background until close.
func (d *distDashboard) start() {
	go func() {
		defer close(d.done)
		t := time.NewTicker(liveEvery)
		defer t.Stop()
		for {
			d.draw()
			select {
			case <-d.stop:
				return
			case <-t.C:
			}
		}
	}()
}

// interrupt shows the stopping state (first Ctrl-C).
func (d *distDashboard) interrupt() {
	d.mu.Lock()
	d.stopping = true
	d.mu.Unlock()
}

// close stops redrawing and erases the dashboard before the report.
func (d *distDashboard) close() {
	d.once.Do(func() {
		close(d.stop)
		<-d.done
		d.screen.Clear()
	})
}

func (d *distDashboard) draw() {
	d.mu.Lock()
	l, have, stopping := d.live, d.have, d.stopping
	d.mu.Unlock()
	if !have {
		l.Phase = "connecting"
	}
	f := distFrame(d.cfg, l, time.Now())
	if l.Stream != nil {
		if r, ok := d.msgRate.add(time.Now(), l.Stream.Messages); ok && !f.Done {
			f.StreamRate = r
		}
	}
	f.Stopping = stopping && !f.Done
	w, h := liveSize(d.w, d.caps)
	d.screen.Draw(tui.RenderRun(f, tui.Options{Width: w, Height: h, Color: d.color}))
}

// distFrame turns the controller's merged live view into a dashboard frame:
// the usual run frame over all agents, plus one row per agent.
func distFrame(cfg models.TestConfig, l dist.Live, now time.Time) tui.RunFrame {
	if effectiveExecutor(cfg) != models.ExecutorConstantRate && l.TargetRPS > 0 {
		// The agents resolved a fixed schedule the controller's config does
		// not name (bidi gRPC --stream-rate: streamRate x workers per
		// agent): show the run as the schedule it is.
		cfg.Executor, cfg.RequestsPerSecond = models.ExecutorConstantRate, int(math.Round(l.TargetRPS))
		if cfg.MaxInFlight == 0 {
			cfg.MaxInFlight = cfg.Workers
		}
	}
	open := effectiveExecutor(cfg) == models.ExecutorConstantRate
	label := models.FinalResult{Test: models.Test{Config: cfg}, DurationSec: float64(cfg.DurationSeconds)}
	if open {
		label.TargetRPS = float64(cfg.RequestsPerSecond)
	}
	title := runLabel(label)
	if cfg.Name != "" && cfg.URL != "" {
		title = cfg.Name + " · " + cfg.Method + " " + cfg.URL
	}
	var elapsed float64
	if !l.StartAt.IsZero() && now.After(l.StartAt) {
		elapsed = now.Sub(l.StartAt).Seconds()
	}
	phase := l.Phase
	if phase == "starting" && elapsed > 0 {
		phase = "warmup"
	}
	f := tui.RunFrame{
		Title:       title,
		Load:        fmt.Sprintf("%s · %d agents", loadDescription(label), len(l.Agents)),
		Elapsed:     elapsed,
		Warmup:      float64(cfg.WarmupSeconds),
		Duration:    float64(cfg.DurationSeconds),
		Phase:       phase,
		Done:        l.Phase == "done",
		OpenModel:   open,
		CurrentRPS:  l.RPS,
		Requests:    l.Requests,
		Failed:      l.Failed,
		InFlight:    l.InFlight,
		Backlog:     l.Backlog,
		Corrected:   tui.Latency{P50: l.Latency.P50, P99: l.Latency.P99, P999: l.Latency.P999},
		Service:     tui.Latency{P50: l.Service.P50, P99: l.Service.P99, P999: l.Service.P999},
		Count:       l.Latency.Count,
		Errors:      l.Errors,
		StatusCodes: l.StatusCodes,
		Intervals:   l.Intervals,
		Histogram:   l.Histogram,
		MinMs:       l.Latency.Min,
		MaxMs:       l.Latency.Max,
		Stream:      l.Stream,
		Words:       protowords.Of(cfg, nil, l.Stream),
		Checks:      l.Checks, Data: l.Data, ChecksPartial: l.ChecksPartial,
	}
	if open {
		f.TargetRPS = distTarget(cfg, l, elapsed)
		f.MaxInFlight = cfg.MaxInFlight
	} else {
		f.MaxInFlight = cfg.Workers
		f.Service = f.Corrected // closed loop: the latency is the service time
	}
	for _, a := range l.Agents {
		f.Agents = append(f.Agents, tui.AgentRow{
			Label: a.Label, Name: a.Name, Status: a.Status, Error: a.Error,
			RPS: a.RPS, Target: a.Target, Requests: a.Requests, Failed: a.Failed,
			P99Ms: a.P99Ms, OffsetMs: a.OffsetMs, RTTMs: a.RTTMs,
		})
	}
	return f
}

// distTarget is the live target rate of a distributed run: the sum of the
// agents' own live targets, which follow --ramp and stages as a single
// engine's do, so a ramping run is not shown falling behind its final rate.
// Before the agents report one it is the configured rate, unless a ramp or
// stages make that the wrong number to show.
func distTarget(cfg models.TestConfig, l dist.Live, elapsed float64) float64 {
	switch {
	case l.TargetRPS > 0:
		return l.TargetRPS
	case (cfg.RampUpSeconds > 0 || len(cfg.Stages) > 0) && elapsed > 0:
		return 0 // ramping from 0: no target to show yet
	}
	return float64(cfg.RequestsPerSecond)
}
