// Package compare runs `brench vs A B`: the same load against two targets in
// interleaved rounds (A,B then B,A, alternating every round) so that drift on
// the machine or the network hits both sides equally. Each side's rounds are
// merged exactly (histograms are added, never averaged) and every metric is
// tested across rounds with Mann–Whitney U plus a bootstrap CI of the median
// ratio B/A (internal/stats). The result is a models.Comparison.
package compare

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// Defaults for a comparison. Six rounds is the smallest count that can reach
// p < 0.01 with Mann–Whitney U (exact p >= 2/C(12,6) = 0.0022), and four is the
// smallest that can reach p < 0.05.
const (
	DefaultRounds       = 6
	DefaultRoundSeconds = 10
	DefaultAlpha        = 0.05
	DefaultMinChange    = 0.05
	MaxRounds           = 100
	// MinCompareRounds is the fewest finished rounds a side that the
	// verdict compares; below it vs shows the numbers and no verdict.
	MinCompareRounds = 3
)

// CheckRounds refuses a fixed comparison with fewer than MinCompareRounds
// rounds a side before any load is sent: it would run and then report no
// verdict. 0 means the default; with untilConfident rounds is the batch per
// look and any positive count works. Callers outside the CLI (API, MCP)
// use it; the CLI words the same rule with its flag names.
func CheckRounds(rounds int, untilConfident bool) error {
	if rounds > 0 && rounds < MinCompareRounds && !untilConfident {
		return fmt.Errorf("rounds %d is too few to compare: use %d or more (4 can reach significance, %d is the default), or untilConfident", rounds, MinCompareRounds, DefaultRounds)
	}
	return nil
}

// Normalize fills defaults into cfg. It does not validate.
func Normalize(cfg *models.VsConfig) {
	if cfg.Rounds == 0 {
		cfg.Rounds = DefaultRounds
	}
	if cfg.RoundSeconds == 0 {
		cfg.RoundSeconds = DefaultRoundSeconds
	}
	if cfg.Alpha == 0 {
		cfg.Alpha = DefaultAlpha
	}
	if cfg.MinChange == 0 {
		cfg.MinChange = DefaultMinChange
	}
	if cfg.UntilConfident && cfg.MaxRounds == 0 {
		cfg.MaxRounds = max(DefaultMaxRounds, cfg.Rounds)
	}
	cfg.LabelA = strings.TrimSpace(cfg.LabelA)
	cfg.LabelB = strings.TrimSpace(cfg.LabelB)
	if cfg.LabelA == "" {
		cfg.LabelA = "A"
	}
	if cfg.LabelB == "" {
		cfg.LabelB = "B"
	}
	cfg.TargetA = strings.TrimSpace(cfg.TargetA)
	cfg.TargetB = strings.TrimSpace(cfg.TargetB)
	// The base URL is not used: each side runs against its own target.
	cfg.Base.URL = ""
	cfg.Base.DurationSeconds = cfg.RoundSeconds
	cfg.Base.Assertions = nil
}

// Validate checks a normalized config against the same safety rules and limits
// as a single run. Both targets are validated as full run configs.
func Validate(cfg models.VsConfig, limits models.Limits) error {
	switch {
	case cfg.TargetA == "" || cfg.TargetB == "":
		return errors.New("vs needs two targets: brench vs URL_A URL_B")
	case cfg.Rounds < 1 || cfg.Rounds > MaxRounds:
		return fmt.Errorf("--rounds %d is out of range: use 1-%d (4 or more can reach significance, 6 is the default)", cfg.Rounds, MaxRounds)
	case cfg.RoundSeconds < 1:
		return errors.New("--round must be at least 1s, for example --round 10s")
	case cfg.Alpha <= 0 || cfg.Alpha >= 1:
		return fmt.Errorf("--alpha %g is out of range: use a significance level between 0 and 1, for example --alpha 0.05", cfg.Alpha)
	case cfg.MinChange < 0 || cfg.MinChange >= 1:
		return fmt.Errorf("--min-change %g is out of range: use a fraction between 0 and 1, for example 0.05 or 5%%", cfg.MinChange)
	case cfg.Base.Scenario != nil:
		return errors.New("vs compares two URLs with the same request; scenarios are not supported (-f with steps): compare one step at a time, or run the scenario against each target with brench run --json and compare those")
	case cfg.MaxRounds != 0 && !cfg.UntilConfident:
		return errors.New("--max-rounds needs --until-confident (without it vs runs exactly --rounds)")
	case cfg.UntilConfident && (cfg.MaxRounds < cfg.Rounds || cfg.MaxRounds > MaxRounds):
		return fmt.Errorf("--max-rounds %d is out of range: use %d-%d (at least --rounds, the rounds per look)", cfg.MaxRounds, cfg.Rounds, MaxRounds)
	case cfg.LabelA == cfg.LabelB:
		return fmt.Errorf("the two labels must differ (both are %q): set --label-a and --label-b", cfg.LabelA)
	}
	for _, side := range []struct{ name, url string }{{"A", cfg.TargetA}, {"B", cfg.TargetB}} {
		if err := loadtest.ValidateConfig(sideConfig(cfg, side.url, side.name, true), limits); err != nil {
			return fmt.Errorf("target %s: %w", side.name, err)
		}
	}
	if limits.MaxDurationSeconds > 0 {
		total := TotalSeconds(cfg)
		if total > limits.MaxDurationSeconds {
			if cfg.UntilConfident {
				return fmt.Errorf("comparison could run %ds (2 sides x up to %d rounds x %ds + warmup), over the %ds limit: use a smaller --max-rounds or a shorter --round", total, cfg.MaxRounds, cfg.RoundSeconds, limits.MaxDurationSeconds)
			}
			return fmt.Errorf("comparison would run %ds (2 sides x %d rounds x %ds + warmup), over the %ds limit: use fewer --rounds or a shorter --round", total, cfg.Rounds, cfg.RoundSeconds, limits.MaxDurationSeconds)
		}
	}
	return nil
}

// TotalSeconds is how long a comparison runs, warmup included: at most, for
// --until-confident (it may stop at an earlier look).
func TotalSeconds(cfg models.VsConfig) int {
	return 2 * (PlannedRounds(cfg)*cfg.RoundSeconds + cfg.Base.WarmupSeconds)
}

// PlannedRounds is the most rounds per side cfg runs: Rounds, or MaxRounds
// for --until-confident.
func PlannedRounds(cfg models.VsConfig) int {
	if cfg.UntilConfident && cfg.MaxRounds > 0 {
		return cfg.MaxRounds
	}
	return cfg.Rounds
}

// sideConfig is the run config for one side's round.
func sideConfig(cfg models.VsConfig, url, label string, warmup bool) models.TestConfig {
	tc := cfg.Base
	tc.URL = url
	tc.Name = label
	tc.DurationSeconds = cfg.RoundSeconds
	tc.Assertions = nil
	if !warmup {
		tc.WarmupSeconds = 0
	}
	if tc.Headers != nil {
		h := make(map[string]string, len(tc.Headers))
		for k, v := range tc.Headers {
			h[k] = v
		}
		tc.Headers = h
	}
	return tc
}

// Progress is a live view of a running comparison, sent over the WebSocket and
// used by the CLI progress line.
type Progress struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Round  int    `json:"round"`  // 1-based round in progress (0 before the first)
	Rounds int    `json:"rounds"` // total rounds
	Side   string `json:"side"`   // "a" or "b" running now, "" between runs
	Label  string `json:"label,omitempty"`
	Step   int    `json:"step"`  // side-rounds finished
	Steps  int    `json:"steps"` // 2 * rounds
	// Warmup is true while the side now running is in its warmup (not
	// counted), so a UI can say "warming up" instead of "round 1".
	Warmup bool `json:"warmup,omitempty"`
	// Look and Looks count the looks of a --until-confident comparison:
	// Look is the next look (1-based), Looks how many are planned.
	Look     int                     `json:"look,omitempty"`
	Looks    int                     `json:"looks,omitempty"`
	Snapshot *models.MetricsSnapshot `json:"snapshot,omitempty"`
}

// Runner runs one comparison. Create it with New, then Start, then Wait.
type Runner struct {
	id        string
	cfg       models.VsConfig
	limits    models.Limits
	createdAt time.Time

	stopOnce sync.Once
	stopCh   chan struct{}
	done     chan struct{}

	mu       sync.Mutex
	status   string
	errMsg   string
	round    int
	side     string
	step     int
	cur      engine
	sides    [2]*sideAcc
	env      *models.Environment
	final    *models.Comparison
	newEng   func(id string, cfg models.TestConfig, limits models.Limits) engine
	onRunEnd func(side string, round int, fr models.FinalResult)
	setup    func(*loadtest.Engine) // SetEngineSetup
	seq      *seqState              // --until-confident only
	onLook   func(LookInfo)
}

// OnLook registers a callback called after every look of a
// --until-confident comparison, from the runner goroutine. Set it before
// Start.
func (r *Runner) OnLook(f func(LookInfo)) { r.onLook = f }

// SetEngineSetup registers f, called on every round's engine before it
// starts: the CLI uses it for TLS and transport options. Call it before Start.
func (r *Runner) SetEngineSetup(f func(*loadtest.Engine)) { r.setup = f }

// engine is the part of loadtest.Engine the runner uses (an interface for tests).
type engine interface {
	Start(ctx context.Context) error
	Stop()
	Wait()
	Status() string
	Error() string
	MetricsSnapshot() models.MetricsSnapshot
	FinalResult() models.FinalResult
	Histograms() (latency, service *loadtest.Histogram)
}

// New normalizes and validates cfg and returns a runner that has not started.
func New(id string, cfg models.VsConfig, limits models.Limits) (*Runner, error) {
	Normalize(&cfg)
	if err := Validate(cfg, limits); err != nil {
		return nil, err
	}
	r := &Runner{
		id:        id,
		cfg:       cfg,
		limits:    limits,
		createdAt: time.Now().UTC(),
		stopCh:    make(chan struct{}),
		done:      make(chan struct{}),
		status:    models.StatusIdle,
	}
	r.newEng = func(id string, cfg models.TestConfig, limits models.Limits) engine {
		e := loadtest.NewEngine(id, cfg, limits)
		if r.setup != nil {
			r.setup(e)
		}
		return e
	}
	r.sides[0] = newSideAcc(cfg.LabelA, cfg.TargetA)
	r.sides[1] = newSideAcc(cfg.LabelB, cfg.TargetB)
	if cfg.UntilConfident {
		r.seq = &seqState{sched: Schedule(cfg.Rounds, cfg.MaxRounds, cfg.Alpha)}
	}
	return r, nil
}

// ID returns the comparison id.
func (r *Runner) ID() string { return r.id }

// Config returns the normalized config.
func (r *Runner) Config() models.VsConfig { return r.cfg }

// OnRunEnd registers a callback called after every finished side-round, from
// the runner goroutine. Set it before Start.
func (r *Runner) OnRunEnd(f func(side string, round int, fr models.FinalResult)) { r.onRunEnd = f }

// Start runs the comparison in the background. ctx cancellation acts like Stop.
func (r *Runner) Start(ctx context.Context) {
	r.mu.Lock()
	r.status = models.StatusRunning
	r.mu.Unlock()
	go r.loop(ctx)
}

// Stop ends the comparison early. Finished rounds are kept; the round that was
// running is discarded (a partial round would bias its side).
func (r *Runner) Stop() {
	r.stopOnce.Do(func() {
		r.mu.Lock()
		if r.status == models.StatusRunning {
			r.status = models.StatusStopping
		}
		cur := r.cur
		r.mu.Unlock()
		close(r.stopCh)
		if cur != nil {
			cur.Stop()
		}
	})
}

// Wait blocks until the comparison has finished.
func (r *Runner) Wait() { <-r.done }

// Done is closed when the comparison has finished.
func (r *Runner) Done() <-chan struct{} { return r.done }

// Status is the comparison lifecycle status (same values as a Test).
func (r *Runner) Status() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status
}

// Progress returns a live snapshot.
func (r *Runner) Progress() Progress {
	r.mu.Lock()
	planned := PlannedRounds(r.cfg)
	p := Progress{ID: r.id, Status: r.status, Round: r.round, Rounds: planned, Side: r.side, Step: r.step, Steps: 2 * planned}
	if r.seq != nil {
		p.Looks = len(r.seq.sched)
		p.Look = min(r.seq.looks+1, p.Looks)
	}
	cur := r.cur
	r.mu.Unlock()
	switch p.Side {
	case "a":
		p.Label = r.cfg.LabelA
	case "b":
		p.Label = r.cfg.LabelB
	}
	if cur != nil {
		snap := cur.MetricsSnapshot()
		p.Snapshot = &snap
		p.Warmup = snap.Phase == "warmup"
	}
	return p
}

// Result returns the comparison: final once Done is closed, otherwise built
// from the rounds finished so far.
func (r *Runner) Result() models.Comparison {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.final != nil {
		return *r.final
	}
	return r.buildLocked()
}

func (r *Runner) stopped() bool {
	select {
	case <-r.stopCh:
		return true
	default:
		return false
	}
}

func (r *Runner) loop(ctx context.Context) {
	defer close(r.done)
	go func() {
		select {
		case <-ctx.Done():
			r.Stop()
		case <-r.done:
		}
	}()
	end := models.StatusCompleted
	errMsg := ""
rounds:
	for i := 0; i < PlannedRounds(r.cfg); i++ {
		order := []int{0, 1}
		if i%2 == 1 {
			order = []int{1, 0}
		}
		for _, s := range order {
			if r.stopped() {
				end = models.StatusCancelled
				break rounds
			}
			status, err := r.runSide(ctx, i, s)
			if err != nil {
				end, errMsg = models.StatusFailed, err.Error()
				break rounds
			}
			if status != models.StatusCompleted {
				end = models.StatusCancelled
				break rounds
			}
		}
		if r.seq != nil {
			r.mu.Lock()
			looked := lookAt(r.seq.sched, i+1) >= 0
			stop := r.seq.look(r.sides[0].rounds, r.sides[1].rounds, i+1, r.cfg.MinChange)
			info := r.seq.info()
			r.mu.Unlock()
			if looked && r.onLook != nil {
				r.onLook(info)
			}
			if stop {
				break
			}
		}
	}
	r.mu.Lock()
	r.status = end
	r.errMsg = errMsg
	r.side = ""
	r.cur = nil
	c := r.buildLocked()
	r.final = &c
	r.mu.Unlock()
}

// runSide runs side s (0 = A, 1 = B) for round i and records it when it completed.
func (r *Runner) runSide(ctx context.Context, i, s int) (string, error) {
	acc := r.sides[s]
	name := [2]string{"a", "b"}[s]
	cfg := sideConfig(r.cfg, acc.target, acc.label, len(acc.rounds) == 0 && !acc.warmedUp)
	eng := r.newEng(fmt.Sprintf("%s-r%d%s", r.id, i+1, name), cfg, r.limits)
	r.mu.Lock()
	r.round, r.side, r.cur = i+1, name, eng
	r.mu.Unlock()
	if r.stopped() { // Stop raced with the assignment above
		return models.StatusCancelled, nil
	}
	started := time.Now().UTC()
	if err := eng.Start(context.WithoutCancel(ctx)); err != nil {
		return "", fmt.Errorf("round %d, %s: %w", i+1, acc.label, err)
	}
	eng.Wait()
	fr := eng.FinalResult()
	status := eng.Status()
	if status == models.StatusFailed {
		msg := eng.Error()
		if msg == "" {
			msg = "run failed"
		}
		return "", fmt.Errorf("round %d, %s: %s", i+1, acc.label, msg)
	}
	if cfg.WarmupSeconds > 0 {
		acc.warmedUp = true
	}
	if status != models.StatusCompleted {
		return status, nil
	}
	lat, svc := eng.Histograms()
	r.mu.Lock()
	acc.add(i+1, started, fr, lat, svc)
	if r.env == nil {
		r.env = fr.Environment
	} else if e := fr.Environment; e != nil && e.InsecureTLS && !r.env.InsecureTLS {
		// Either side skipping certificate checks marks the comparison.
		env := *r.env
		env.InsecureTLS = true
		r.env = &env
	}
	r.step++
	r.cur = nil
	r.mu.Unlock()
	if r.onRunEnd != nil {
		r.onRunEnd(name, i+1, fr)
	}
	return status, nil
}

// buildLocked assembles the comparison from finished rounds. Caller holds r.mu.
func (r *Runner) buildLocked() models.Comparison {
	c := models.Comparison{
		SchemaVersion: models.SchemaVersion,
		ID:            r.id,
		Name:          r.cfg.Base.Name,
		CreatedAt:     r.createdAt,
		Status:        r.status,
		Config:        r.cfg,
		Environment:   r.env,
		Error:         r.errMsg,
	}
	c.A = r.sides[0].side(r.id+"-a", r.cfg, r.status, r.env)
	c.B = r.sides[1].side(r.id+"-b", r.cfg, r.status, r.env)
	if r.seq != nil {
		n := min(len(c.A.Rounds), len(c.B.Rounds))
		alpha, _ := r.seq.analysisAlpha(n)
		c.Metrics = Analyze(c.A, c.B, alpha, r.cfg.MinChange)
		p99, _ := metricByName(c.Metrics, decisionMetric)
		c.Sequential = r.seq.record(r.cfg, n, r.status, p99)
		c.Winner, c.Verdict = seqVerdict(c.A, c.B, c.Metrics, c.Sequential, r.cfg.MinChange)
	} else {
		c.Metrics = Analyze(c.A, c.B, r.cfg.Alpha, r.cfg.MinChange)
		c.Winner, c.Verdict = Verdict(c.A, c.B, c.Metrics, r.cfg.Alpha)
	}
	if c.Status == models.StatusFailed {
		c.Winner = ""
		c.Verdict = "The comparison failed: " + r.errMsg
	}
	return c
}
