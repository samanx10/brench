package cli

import (
	"io"
	"sync"
	"time"

	"github.com/samanx10/brench/internal/llm"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/tui"
)

// llmDashboard draws the live `brench llm` sweep from llm.Options.Observe.
// Live TTFT percentiles come from an HDR histogram of the requests finished
// so far; live tok/s is an estimate (tokens so far / time so far) and is
// marked ≈. The final report recomputes everything exactly.
type llmDashboard struct {
	w      io.Writer
	caps   tui.Caps
	color  bool
	screen *tui.Screen
	cfg    models.LLMConfig

	mu       sync.Mutex
	levels   []llmAcc
	started  time.Time
	stopping bool

	quit chan struct{}
	done chan struct{}
	once sync.Once
}

type llmAcc struct {
	state        string // queued, running, done
	start, last  time.Time
	done, failed int64
	tokens       int64
	ttft         loadtest.Histogram
}

// startLLMLive starts the dashboard when the live view is on, or returns nil.
// Set opt.Observe = d.observe before llm.Run.
func (a *App) startLLMLive(live, noLive, noColor, toStdout bool, cfg models.LLMConfig) *llmDashboard {
	caps, ok := a.liveChoice(live, noLive, false, toStdout)
	if !ok {
		return nil
	}
	d := &llmDashboard{
		w: a.stderr, caps: caps, color: caps.Color && !noColor, screen: tui.NewScreen(a.stderr), cfg: cfg,
		levels: make([]llmAcc, len(cfg.Concurrency)), started: time.Now(),
		quit: make(chan struct{}), done: make(chan struct{}),
	}
	for i := range d.levels {
		d.levels[i].state = "queued"
	}
	d.levels[0].state, d.levels[0].start = "running", d.started
	go d.loop()
	return d
}

// observe records one finished request. A level ends when the next level
// reports its first request; the next level started when the previous one's
// last request finished (levels run back to back).
func (d *llmDashboard) observe(level int, s llm.Sample) {
	now := time.Now()
	d.mu.Lock()
	defer d.mu.Unlock()
	if level < 0 || level >= len(d.levels) {
		return
	}
	for i := 0; i < level; i++ {
		if d.levels[i].state != "done" {
			d.levels[i].state = "done"
		}
	}
	l := &d.levels[level]
	if l.state == "queued" {
		l.state = "running"
		l.start = d.started
		if level > 0 && !d.levels[level-1].last.IsZero() {
			l.start = d.levels[level-1].last
		}
	}
	l.last = now
	l.done++
	if !s.OK {
		l.failed++
		return
	}
	l.tokens += s.OutputTokens
	l.ttft.Record(s.TTFT)
}

func (d *llmDashboard) loop() {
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

func (d *llmDashboard) draw() {
	w, h := liveSize(d.w, d.caps)
	d.screen.Draw(tui.RenderLLM(d.frame(time.Now()), tui.Options{Width: w, Height: h, Color: d.color}))
}

func (d *llmDashboard) frame(now time.Time) tui.LLMFrame {
	d.mu.Lock()
	defer d.mu.Unlock()
	f := tui.LLMFrame{Model: d.cfg.Model, BaseURL: loadtest.RedactURL(d.cfg.BaseURL), Stopping: d.stopping}
	for i, l := range d.levels {
		lv := tui.LLMLevel{
			Concurrency: d.cfg.Concurrency[i], State: l.state, Done: l.done, Failed: l.failed,
			Target: int64(d.cfg.RequestsPerLevel), Duration: float64(d.cfg.DurationSeconds),
		}
		if l.state != "queued" {
			end := now
			if l.state == "done" {
				end = l.last
			}
			lv.Elapsed = end.Sub(l.start).Seconds()
			if lv.Elapsed > 0 {
				lv.TokPerSec = float64(l.tokens) / lv.Elapsed
			}
			st := l.ttft.Stats()
			lv.TTFTP50, lv.TTFTP99 = st.P50, st.P99
		}
		f.Levels = append(f.Levels, lv)
	}
	return f
}

func (d *llmDashboard) interrupt() {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.stopping = true
	d.mu.Unlock()
}

func (d *llmDashboard) close() {
	if d == nil {
		return
	}
	d.once.Do(func() {
		close(d.quit)
		<-d.done
		d.screen.Clear()
	})
}
