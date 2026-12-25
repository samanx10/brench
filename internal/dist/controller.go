package dist

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// Endpoint is one connected agent. Name is for the terminal only: it never
// goes into a report (it may be a host name).
type Endpoint struct {
	Name string
	RW   io.ReadWriteCloser
}

// Options configure a distributed run.
type Options struct {
	Token string // sent to agents that ask for one
	// OnProgress is called with the sum over agents about once a second.
	OnProgress func(total Progress, agents int)
	// OnLive is called with the merged live view every LiveEvery (default
	// 500 ms), from the handshake until every agent has reported.
	OnLive    func(Live)
	LiveEvery time.Duration
	// StartDelay is how long after the handshake all agents start (default 1 s,
	// raised to 4x the slowest round trip).
	StartDelay time.Duration
	Probes     int // clock probes per agent (default 5)
	// SkewWarn is the clock offset or uncertainty that triggers a warning (default 50 ms).
	SkewWarn time.Duration
	// Grace is extra time after the expected end before an agent counts as lost (default 30 s).
	Grace time.Duration
}

// AgentReport says what one agent did. Label is "agent N", safe for reports.
type AgentReport struct {
	Label    string
	Name     string
	Version  string
	OffsetMs float64 // agent clock minus controller clock
	RTTMs    float64
	Share    models.TestConfig
	Requests int64
	// RPS is the rate this agent measured (its requests over its measured
	// duration, warmup excluded); 0 when it sent no result.
	RPS    float64
	Status string
	Error  string
}

// Result is the merged run plus per-agent detail and warnings.
type Result struct {
	Final    models.FinalResult
	Agents   []AgentReport
	Warnings []string
	Partial  bool // at least one agent did not report
}

// SplitConfig divides rate, workers, maxInFlight and maxDialsPerSec across n agents as evenly
// as possible (the first agents get the remainder).
func SplitConfig(cfg models.TestConfig, n int) ([]models.TestConfig, error) {
	if n <= 0 {
		return nil, errors.New("no agents")
	}
	if cfg.RequestsPerSecond > 0 && cfg.RequestsPerSecond < n {
		return nil, fmt.Errorf("rate %d/s is lower than the number of agents (%d)", cfg.RequestsPerSecond, n)
	}
	if cfg.Workers > 0 && cfg.Workers < n {
		return nil, fmt.Errorf("%d workers cannot be split across %d agents (each needs at least 1): use -c %d or more, or fewer agents", cfg.Workers, n, n)
	}
	if cfg.MaxInFlight > 0 && cfg.MaxInFlight < n {
		// Each agent needs at least 1, so the total cap would be exceeded.
		return nil, fmt.Errorf("--max-in-flight %d cannot be split across %d agents (each needs at least 1): raise it to %d or more, or use fewer agents", cfg.MaxInFlight, n, n)
	}
	// Connection pacing protects the target's accept queue, which every agent
	// shares, so a set total is split like the rate. Unset (0) stays 0: each
	// agent then uses its own platform's default (paced only on Windows).
	dials := cfg.MaxDialsPerSec
	part := func(total, i int) int {
		if total <= 0 {
			return total
		}
		v := total / n
		if i < total%n {
			v++
		}
		return max(v, 1)
	}
	out := make([]models.TestConfig, n)
	for i := range out {
		c := cfg
		c.Headers = cfg.Headers // read-only, shared is fine
		c.RequestsPerSecond = part(cfg.RequestsPerSecond, i)
		c.Workers = part(cfg.Workers, i)
		c.MaxInFlight = part(cfg.MaxInFlight, i)
		c.MaxDialsPerSec = part(dials, i)
		if cfg.GRPC != nil {
			// Every agent opens its own HTTP/2 connections: split the total.
			g := *cfg.GRPC
			g.Connections = part(cfg.GRPC.Connections, i)
			c.GRPC = &g
		}
		out[i] = c
	}
	return out, nil
}

// resolveShare records the schedule an agent actually ran. A bidi gRPC run
// with --stream-rate is sent as a closed-loop share (workers, no rate); the
// agent turns it into a constant-rate schedule of streamRate x its workers,
// and the report and agent table must show that schedule, not the 0 req/s
// that was sent.
func resolveShare(share *models.TestConfig, p *loadtest.Partial) {
	if p == nil || p.Executor != models.ExecutorConstantRate || share.Executor == models.ExecutorConstantRate && share.RequestsPerSecond > 0 {
		return
	}
	share.Executor, share.RequestsPerSecond = p.Executor, p.Rate
	if p.MaxInFlight > 0 {
		share.MaxInFlight = p.MaxInFlight
	}
}

type agentState struct {
	ep     Endpoint
	c      *conn
	rep    AgentReport
	alive  bool
	part   *loadtest.Partial
	offset time.Duration
	rtt    time.Duration
	prog   Progress
	live   liveState // guarded by the Run mutex
	caps   []string
}

func (a *agentState) has(c string) bool {
	return slices.Contains(a.caps, c)
}

// isProto says whether cfg is a WebSocket or gRPC run.
func isProto(cfg models.TestConfig) bool {
	return cfg.Protocol != "" && cfg.Protocol != models.ProtocolHTTP
}

// Run handshakes with every endpoint, splits cfg across the agents that
// answered, starts them together and merges their results. It closes every
// endpoint before returning. Cancelling ctx stops the agents early; their
// partial numbers are still merged.
func Run(ctx context.Context, id string, cfg models.TestConfig, eps []Endpoint, opts Options) (*Result, error) {
	if opts.Probes <= 0 {
		opts.Probes = 5
	}
	if opts.SkewWarn <= 0 {
		opts.SkewWarn = 50 * time.Millisecond
	}
	if opts.StartDelay <= 0 {
		opts.StartDelay = time.Second
	}
	if opts.Grace <= 0 {
		opts.Grace = 30 * time.Second
	}
	defer func() {
		for _, ep := range eps {
			ep.RW.Close()
		}
	}()
	if opts.LiveEvery <= 0 {
		opts.LiveEvery = 500 * time.Millisecond
	}
	res := &Result{}
	agents := make([]*agentState, len(eps))
	var mu sync.Mutex // guards agentState.prog and agentState.live
	var startAt time.Time
	scheduled, finished := false, false
	liveDone := make(chan struct{})
	liveStopped := make(chan struct{})
	for i, ep := range eps {
		agents[i] = &agentState{ep: ep, c: newConn(ep.RW), rep: AgentReport{Label: fmt.Sprintf("agent %d", i+1), Name: ep.Name}, live: liveState{status: AgentConnecting}}
	}
	emitLive := func() {
		mu.Lock()
		states := make([]*liveState, len(agents))
		labels := make([]string, len(agents))
		names := make([]string, len(agents))
		for i, a := range agents {
			st := a.live
			states[i], labels[i], names[i] = &st, a.rep.Label, a.ep.Name
		}
		l := mergeLive(states, labels, names)
		switch {
		case finished:
			l.Phase = "done"
		case !scheduled:
			l.Phase = "connecting"
		case time.Now().Before(startAt):
			l.Phase = "starting"
		default:
			l.Phase = "warmup"
			for _, st := range states {
				if st.prog.Phase == "measure" || st.status == AgentDone {
					l.Phase = "measure"
				}
			}
		}
		if scheduled {
			l.StartAt = startAt
		}
		mu.Unlock()
		opts.OnLive(l)
	}
	if opts.OnLive != nil {
		go func() {
			defer close(liveStopped)
			t := time.NewTicker(opts.LiveEvery)
			defer t.Stop()
			emitLive()
			for {
				select {
				case <-liveDone:
					return
				case <-t.C:
					emitLive()
				}
			}
		}()
	} else {
		close(liveStopped)
	}
	stopLive := sync.OnceFunc(func() { close(liveDone); <-liveStopped })
	defer stopLive()

	var wg sync.WaitGroup
	for _, a := range agents {
		wg.Add(1)
		go func() {
			defer wg.Done()
			hctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			err := withContext(hctx, a.ep.RW, func() error { return a.handshake(opts) })
			if err == nil && isProto(cfg) && !a.has(CapProto) {
				v := a.rep.Version
				if v == "" {
					v = "an older version"
				}
				err = fmt.Errorf("agent runs brench %s, which cannot run distributed %s benchmarks: install the same brench version as the controller on every agent", v, cfg.Protocol)
			}
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				a.rep.Status = models.StatusFailed
				a.rep.Error = err.Error()
				a.live.status, a.live.err = AgentFailed, err.Error()
				return
			}
			a.alive = true
			a.live.status = AgentReady
			a.live.offsetMs, a.live.rttMs = a.rep.OffsetMs, a.rep.RTTMs
		}()
	}
	wg.Wait()

	var live []*agentState
	maxRTT := time.Duration(0)
	for _, a := range agents {
		if !a.alive {
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s (%s) did not connect: %s", a.rep.Label, a.ep.Name, a.rep.Error))
			continue
		}
		live = append(live, a)
		maxRTT = max(maxRTT, a.rtt)
		if abs(a.offset) > opts.SkewWarn {
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s clock is %s off the controller (corrected when scheduling the start; check NTP on that machine)", a.rep.Label, a.offset.Round(time.Millisecond)))
		}
		if a.rtt/2 > opts.SkewWarn {
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s round trip is %s: agents may start up to %s apart", a.rep.Label, a.rtt.Round(time.Millisecond), (a.rtt/2).Round(time.Millisecond)))
		}
	}
	if len(live) == 0 {
		res.Agents = reports(agents)
		return res, errors.New("no agent could be reached")
	}
	shares, err := SplitConfig(cfg, len(live))
	if err != nil {
		res.Agents = reports(agents)
		return res, err
	}

	delay := max(opts.StartDelay, 4*maxRTT)
	mu.Lock()
	startAt = time.Now().Add(delay)
	scheduled = true
	mu.Unlock()
	expected := delay + time.Duration(cfg.WarmupSeconds+cfg.DurationSeconds+cfg.TimeoutSeconds)*time.Second + opts.Grace
	rctx, cancel := context.WithTimeout(context.Background(), expected)
	defer cancel()
	go func() {
		select {
		case <-ctx.Done():
			for _, a := range live {
				_ = a.c.send(Message{Type: MsgStop})
			}
		case <-rctx.Done():
		}
	}()

	progTick := time.NewTicker(time.Second)
	defer progTick.Stop()
	stopProg := make(chan struct{})
	if opts.OnProgress != nil {
		go func() {
			for {
				select {
				case <-stopProg:
					return
				case <-progTick.C:
					var sum Progress
					mu.Lock()
					for _, a := range live {
						sum.Requests += a.prog.Requests
						sum.Failed += a.prog.Failed
						sum.RPS += a.prog.RPS
						sum.InFlight += a.prog.InFlight
						sum.Elapsed = max(sum.Elapsed, a.prog.Elapsed)
						if a.prog.Phase != "" {
							sum.Phase = a.prog.Phase
						}
						// The sum names the gRPC call kind only (for the
						// progress line's words); OnLive has the totals.
						if st := a.live.stream; st != nil && sum.Stream == nil {
							sum.Stream = &loadtest.PartialStream{Kind: st.Kind}
						}
					}
					mu.Unlock()
					opts.OnProgress(sum, len(live))
				}
			}
		}()
	}

	for i, a := range live {
		a.rep.Share = shares[i]
		wg.Add(1)
		go func() {
			defer wg.Done()
			at := startAt.Add(a.offset).UnixNano()
			share := shares[i]
			err := withContext(rctx, a.ep.RW, func() error {
				if err := a.c.send(Message{Type: MsgRun, RunID: fmt.Sprintf("%s-a%d", id, i+1), Config: &share, StartAtNs: at}); err != nil {
					return err
				}
				for {
					m, err := a.c.recv()
					if err != nil {
						if errors.Is(err, io.EOF) {
							return errors.New("connection closed before the result")
						}
						return err
					}
					switch m.Type {
					case MsgProgress:
						if m.Snapshot != nil {
							mu.Lock()
							a.prog = *m.Snapshot
							a.live.apply(m.Snapshot)
							mu.Unlock()
						}
					case MsgResult:
						if m.Partial == nil {
							return errors.New("empty result")
						}
						mu.Lock()
						a.part = m.Partial
						a.live.status = AgentDone
						mu.Unlock()
						return nil
					case MsgError:
						return errors.New(m.Error)
					case MsgPong:
					}
				}
			})
			if err != nil {
				mu.Lock()
				a.rep.Status = models.StatusFailed
				a.rep.Error = err.Error()
				a.live.status, a.live.err = AgentFailed, err.Error()
				mu.Unlock()
				return
			}
			a.rep.Status = a.part.Status
			a.rep.Requests = a.part.OK + a.part.Failed
			if a.part.DurationSec > 0 {
				a.rep.RPS = float64(a.rep.Requests) / a.part.DurationSec
			}
			resolveShare(&a.rep.Share, a.part)
		}()
	}
	wg.Wait()
	close(stopProg)
	if opts.OnLive != nil {
		mu.Lock()
		finished = true
		mu.Unlock()
		stopLive()
		emitLive() // the final frame: every agent done or failed
	}

	var parts []*loadtest.Partial
	status := models.StatusCompleted
	var failed []string
	for _, a := range agents {
		if a.part == nil {
			if a.alive {
				failed = append(failed, fmt.Sprintf("%s: %s", a.rep.Label, a.rep.Error))
				res.Warnings = append(res.Warnings, fmt.Sprintf("%s (%s) failed: %s", a.rep.Label, a.ep.Name, a.rep.Error))
			} else {
				failed = append(failed, fmt.Sprintf("%s: did not connect", a.rep.Label))
			}
			continue
		}
		parts = append(parts, a.part)
		if a.part.Status == models.StatusCancelled || ctx.Err() != nil {
			status = models.StatusCancelled
		}
		if a.part.Status == models.StatusFailed {
			failed = append(failed, fmt.Sprintf("%s: %s", a.rep.Label, a.part.Error))
		}
	}
	res.Agents = reports(agents)
	if len(parts) == 0 {
		return res, errors.New("no agent returned a result: " + strings.Join(failed, "; "))
	}
	test := models.Test{ID: id, Config: cfg, Status: status, CreatedAt: time.Now()}
	started := startAt
	ended := time.Now()
	test.StartedAt, test.EndedAt = &started, &ended
	if len(failed) > 0 {
		res.Partial = true
		test.Error = fmt.Sprintf("partial result: %d of %d agents reported (%s); totals, throughput and percentiles cover only the agents that reported", len(parts), len(agents), strings.Join(failed, "; "))
	}
	fr, err := loadtest.MergePartials(test, parts)
	if err != nil {
		return res, err
	}
	fr.Partial = res.Partial
	fr.Environment = withAgents(fr.Environment, agents)
	res.Final = fr
	return res, nil
}

// withAgents copies env and records every agent (label only, never its name).
func withAgents(env *models.Environment, agents []*agentState) *models.Environment {
	var e models.Environment
	if env != nil {
		e = *env
	}
	for _, a := range agents {
		ae := models.AgentEnv{Label: a.rep.Label, BrenchVersion: a.rep.Version, ClockOffsetMs: a.rep.OffsetMs, RTTMs: a.rep.RTTMs,
			Rate: a.rep.Share.RequestsPerSecond, Workers: a.rep.Share.Workers, Requests: a.rep.Requests, Status: a.rep.Status, Error: a.rep.Error}
		if a.part != nil && a.part.Environment != nil {
			ae.OS, ae.Arch, ae.CPUs = a.part.Environment.OS, a.part.Environment.Arch, a.part.Environment.CPUs
			if ae.BrenchVersion == "" {
				ae.BrenchVersion = a.part.Environment.BrenchVersion
			}
		}
		if a.ep.Name != "" { // a dial error may name the host: keep it out of the report
			ae.Error = strings.ReplaceAll(ae.Error, a.ep.Name, a.rep.Label)
		}
		if !a.alive || ae.Status == "" {
			ae.Status = models.StatusFailed
			if ae.Error == "" {
				ae.Error = "did not connect"
			}
		}
		e.Agents = append(e.Agents, ae)
	}
	return &e
}

// handshake reads hello, authenticates and estimates the clock offset with
// NTP-style probes, keeping the probe with the shortest round trip.
func (a *agentState) handshake(opts Options) error {
	m, err := a.c.recv()
	if err != nil {
		return err
	}
	if m.Type != MsgHello {
		return fmt.Errorf("expected hello, got %q", m.Type)
	}
	a.rep.Version = m.Agent
	a.caps = m.Caps
	if m.NeedAu {
		if opts.Token == "" {
			return errors.New("agent needs a token: pass --agent-token")
		}
		if err := a.c.send(Message{Type: MsgAuth, Token: opts.Token}); err != nil {
			return err
		}
	}
	if m, err = a.c.recv(); err != nil {
		return err
	}
	if m.Type == MsgError {
		return errors.New(m.Error)
	}
	if m.Type != MsgReady {
		return fmt.Errorf("expected ready, got %q", m.Type)
	}
	best := time.Duration(math.MaxInt64)
	for i := 1; i <= opts.Probes; i++ {
		t0 := nowNs()
		if err := a.c.send(Message{Type: MsgPing, Seq: i}); err != nil {
			return err
		}
		pong, err := a.c.recv()
		if err != nil {
			return err
		}
		t3 := nowNs()
		if pong.Type != MsgPong || pong.Seq != i {
			return fmt.Errorf("bad clock probe reply %q", pong.Type)
		}
		rtt := time.Duration(t3 - t0)
		if rtt < best {
			best = rtt
			a.rtt = rtt
			a.offset = time.Duration(pong.TimeNs - (t0+t3)/2)
		}
	}
	a.rep.OffsetMs = float64(a.offset) / 1e6
	a.rep.RTTMs = float64(a.rtt) / 1e6
	return nil
}

// withContext runs fn and closes rw if ctx ends first, which unblocks fn.
func withContext(ctx context.Context, rw io.Closer, fn func() error) error {
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		rw.Close()
		<-done
		return fmt.Errorf("timed out: %w", ctx.Err())
	}
}

func reports(as []*agentState) []AgentReport {
	out := make([]AgentReport, len(as))
	for i, a := range as {
		out[i] = a.rep
	}
	return out
}

func abs(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}
