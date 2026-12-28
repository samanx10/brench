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
	// OnProgress is called with the sum over agents about once a second
	// (Checks: the agents' check counts so far, merged).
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
	// Seed (--seed) seeds every agent: agent i gets Seed+i, so the run
	// repeats and no two agents draw the same values. The merged
	// environment.seed is Seed.
	Seed *uint64
	// MaxRequests (-n) ends the run after that many measured requests in
	// total. A fixed-rate run is then sent like stages: every agent gets
	// the whole rate and runs an interleaved share of its first n slots,
	// so the agents together send exactly the single-machine schedule. A
	// closed-loop run splits n like workers (CheckRequests).
	MaxRequests int64
}

// CheckRequests reports whether -n n can be split across agents for cfg: a
// closed-loop run gives every agent a part of n, and each needs at least 1.
func CheckRequests(cfg models.TestConfig, n int64, agents int) error {
	if n <= 0 || fixedRate(cfg) || n >= int64(agents) {
		return nil
	}
	return fmt.Errorf("-n %d cannot be split across %d agents (each needs at least 1 request): use -n %d or more, or fewer agents", n, agents, agents)
}

// countShared reports whether a -n run is sent as interleaved shares of
// one fixed-rate schedule.
func countShared(cfg models.TestConfig, n int64) bool {
	return n > 0 && !staged(cfg) && fixedRate(cfg)
}

// rampShare reports whether cfg is a fixed-rate ramp the agents run as
// interleaved slots of one schedule (CapRampShare).
func rampShare(cfg models.TestConfig) bool {
	return cfg.RampUpSeconds > 0 && !staged(cfg) && fixedRate(cfg)
}

// allHave reports whether every agent announced capability c.
func allHave(agents []*agentState, c string) bool {
	for _, a := range agents {
		if !a.has(c) {
			return false
		}
	}
	return true
}

// fixedRate reports whether cfg runs on a fixed schedule (an empty
// executor with a rate is constant-rate, as the engine reads it).
func fixedRate(cfg models.TestConfig) bool {
	return cfg.Executor == models.ExecutorConstantRate || cfg.Executor == "" && cfg.RequestsPerSecond > 0
}

// partOf is agent i's part of total split across n agents (the first
// agents get the remainder).
func partOf(total int64, i, n int) int64 {
	v := total / int64(n)
	if int64(i) < total%int64(n) {
		v++
	}
	return v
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
	// Schedule describes a staged share (which slots or workers of the
	// run's stages this agent ran); "" for an unstaged run.
	Schedule string
	// Workers is how many workers this agent ran when that differs from
	// Share.Workers (worker stages: Share carries the run's peak).
	Workers int
	// CPUPct is how busy the agent's brench was during its measured
	// window (its environment.clientCpuPct); 0 when it did not say.
	CPUPct float64
}

// Result is the merged run plus per-agent detail and warnings.
type Result struct {
	Final    models.FinalResult
	Agents   []AgentReport
	Warnings []string
	Partial  bool // at least one agent did not report
	// Latency and Service are the agents' final corrected-latency and
	// service-time histograms merged bucket by bucket (the numbers behind
	// Final.Latency and Final.ServiceTime), for metric exporters.
	Latency, Service *loadtest.Histogram
}

// SplitConfig divides rate, workers, maxInFlight and maxDialsPerSec across n agents as evenly
// as possible (the first agents get the remainder).
//
// A staged config is not split this way: every agent gets the whole stages
// (with the run's peak rate or workers) and runs share i of n of them
// (Message.Share, Engine.SetShare), which interleaves the agents' slots or
// workers so their sum is exactly the requested schedule, second by
// second. maxInFlight, maxDialsPerSec and gRPC connections still split.
func SplitConfig(cfg models.TestConfig, n int) ([]models.TestConfig, error) {
	if n <= 0 {
		return nil, errors.New("no agents")
	}
	if staged(cfg) && cfg.Workers > 0 && cfg.Workers < n {
		return nil, fmt.Errorf("the worker stages peak at %d workers, which cannot be split across %d agents (each needs at least 1): raise the peak to %d or more, or use fewer agents", cfg.Workers, n, n)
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
		if staged(cfg) {
			// The whole schedule; the agent runs its share of it. A rate
			// cap on worker stages (--max-rate) stays split like the rate:
			// each agent caps its own workers at its part.
			c.Workers = cfg.Workers
			if !workerStaged(cfg) {
				c.RequestsPerSecond = cfg.RequestsPerSecond
			}
		}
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

// hasOnce reports whether cfg's scenario has a once step.
func hasOnce(cfg models.TestConfig) bool {
	if cfg.Scenario == nil {
		return false
	}
	for _, st := range cfg.Scenario.Steps {
		if st.Once {
			return true
		}
	}
	return false
}

// staged reports whether cfg has stages (rate or worker stages).
func staged(cfg models.TestConfig) bool { return len(cfg.Stages) > 0 }

// workerStaged reports whether cfg's stages are worker stages.
func workerStaged(cfg models.TestConfig) bool {
	for _, st := range cfg.Stages {
		if st.Workers > 0 {
			return true
		}
	}
	return false
}

// shareWorkers is how many of peak workers agent i of n runs (workers
// i, i+n, ...).
func shareWorkers(peak, i, n int) int {
	if peak <= i {
		return 0
	}
	return (peak - i + n - 1) / n
}

// describeShare says which part of a staged schedule agent i of n runs.
func describeShare(cfg models.TestConfig, i, n int) string {
	st := stagesText(cfg.Stages)
	if workerStaged(cfg) {
		out := fmt.Sprintf("%d of %d workers of stages %s (worker %d of every %d)", shareWorkers(cfg.Workers, i, n), cfg.Workers, st, i+1, n)
		if cfg.RequestsPerSecond > 0 {
			out += fmt.Sprintf(", capped at %d of %d req/s", partOf(int64(cfg.RequestsPerSecond), i, n), cfg.RequestsPerSecond)
		}
		return out
	}
	return fmt.Sprintf("1/%d of stages %s (slot %d of every %d)", n, st, i+1, n)
}

// stagesText writes stages in --stages syntax (30s:100,1m:0 or 30s:10w).
func stagesText(stages []models.Stage) string {
	workers := false
	for _, st := range stages {
		workers = workers || st.Workers > 0
	}
	parts := make([]string, len(stages))
	for i, st := range stages {
		if workers {
			parts[i] = fmt.Sprintf("%ds:%dw", st.DurationSeconds, st.Workers)
		} else {
			parts[i] = fmt.Sprintf("%ds:%d", st.DurationSeconds, st.Rate)
		}
	}
	return strings.Join(parts, ",")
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
	// A config that carries its -n count (a stored run) is a count run;
	// agents get their part of it in the run message, never in the config.
	if opts.MaxRequests <= 0 && cfg.Requests > 0 {
		opts.MaxRequests = cfg.Requests
	}
	cfg.Requests = 0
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
	withChecks := loadtest.HasData(cfg)
	emitLive := func() {
		mu.Lock()
		states := make([]*liveState, len(agents))
		labels := make([]string, len(agents))
		names := make([]string, len(agents))
		for i, a := range agents {
			st := a.live
			states[i], labels[i], names[i] = &st, a.rep.Label, a.ep.Name
		}
		l := mergeLive(states, labels, names, withChecks)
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
		// The first frame (connecting) is drawn before any handshake, not
		// whenever the ticker goroutine first runs.
		emitLive()
		go func() {
			defer close(liveStopped)
			t := time.NewTicker(opts.LiveEvery)
			defer t.Stop()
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
			if err == nil {
				mu.Lock()
				a.live.liveChecks = a.has(CapLiveChecks)
				mu.Unlock()
			}
			if err == nil && staged(cfg) && !a.has(CapStages) {
				v := a.rep.Version
				if v == "" {
					v = "an older version"
				}
				err = fmt.Errorf("agent runs brench %s, which cannot run its share of --stages: install the same brench version as the controller on every agent", v)
			}
			if err == nil && workerStaged(cfg) && cfg.RequestsPerSecond > 0 && !a.has(CapStageCap) {
				v := a.rep.Version
				if v == "" {
					v = "an older version"
				}
				err = fmt.Errorf("agent runs brench %s, which cannot cap worker stages with --max-rate: install the same brench version as the controller on every agent", v)
			}
			if err == nil && cfg.Connection != nil && cfg.Connection.Proxy != "" && !a.has(CapProxy) {
				v := a.rep.Version
				if v == "" {
					v = "an older version"
				}
				err = fmt.Errorf("agent runs brench %s, which does not send through a proxy (connection.proxy, --proxy): install the same brench version as the controller on every agent", v)
			}
			if err == nil && isProto(cfg) && !a.has(CapProto) {
				v := a.rep.Version
				if v == "" {
					v = "an older version"
				}
				err = fmt.Errorf("agent runs brench %s, which cannot run distributed %s benchmarks: install the same brench version as the controller on every agent", v, cfg.Protocol)
			}
			if err == nil && (opts.Seed != nil || opts.MaxRequests > 0) && !a.has(CapSeedCount) {
				v := a.rep.Version
				if v == "" {
					v = "an older version"
				}
				err = fmt.Errorf("agent runs brench %s, which does not apply --seed or -n: install the same brench version as the controller on every agent", v)
			}
			if err == nil && loadtest.HasData(cfg) && !a.has(CapData) {
				v := a.rep.Version
				if v == "" {
					v = "an older version"
				}
				err = fmt.Errorf("agent runs brench %s, which does not run test data (data:, --data) or response checks (check:, --check): install the same brench version as the controller on every agent", v)
			}
			for _, need := range []struct {
				on        bool
				cap, what string
			}{
				{cfg.Trace, CapTrace, "send trace context (trace:, --trace)"},
				{cfg.Arrival != "" && cfg.Arrival != models.ArrivalUniform, CapArrival, "run poisson or burst arrivals (arrival:, --arrival)"},
				{hasOnce(cfg), CapOnce, "run once steps (once: true)"},
			} {
				if err == nil && need.on && !a.has(need.cap) {
					v := a.rep.Version
					if v == "" {
						v = "an older version"
					}
					err = fmt.Errorf("agent runs brench %s, which cannot %s: install the same brench version as the controller on every agent", v, need.what)
				}
			}
			if err == nil && loadtest.HasClientOptions(cfg) && !a.has(CapConn) {
				v := a.rep.Version
				if v == "" {
					v = "an older version"
				}
				err = fmt.Errorf("agent runs brench %s, which does not apply the config's tls, http and connection options: install the same brench version as the controller on every agent", v)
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
	if err == nil {
		err = CheckRequests(cfg, opts.MaxRequests, len(live))
	}
	if err != nil {
		res.Agents = reports(agents)
		return res, err
	}
	// Test data: sequential and unique rows are dealt out so no row runs on
	// two agents; per-worker data learns each agent's first worker.
	workerOffset := 0
	for i := range shares {
		var derr error
		if shares[i], derr = loadtest.PartitionData(shares[i], i, len(live), workerOffset); derr != nil {
			res.Agents = reports(agents)
			return res, derr
		}
		workerOffset += shares[i].Workers
	}
	// A ramp is shared like a -n count when every agent can run its share:
	// each agent ramping its own part starts one slot per agent early.
	rampShared := rampShare(cfg) && len(live) > 1 && allHave(live, CapRampShare)
	shared := (countShared(cfg, opts.MaxRequests) || rampShared) && len(live) > 1
	if shared {
		for i := range shares {
			// The whole schedule; the agent runs its slots of it.
			shares[i].RequestsPerSecond = cfg.RequestsPerSecond
		}
	}
	if loadtest.IsPoisson(cfg.Arrival) {
		// Agents that run slots of one schedule (stages, -n) must draw the
		// same arrivals; agents that run their own part of the rate draw
		// independent ones (independent Poisson processes add up to one at
		// the total rate; identical ones would arrive in lockstep).
		var seed uint64
		if opts.Seed != nil {
			seed = *opts.Seed
		}
		base := loadtest.ArrivalSeed(cfg.ArrivalSeed, opts.Seed != nil, seed)
		one := shared || (staged(cfg) && !workerStaged(cfg))
		for i := range shares {
			shares[i].ArrivalSeed = base
			if !one && len(shares) > 1 {
				shares[i].ArrivalSeed = loadtest.AgentArrivalSeed(base, i)
			}
		}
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
					var checks [][]models.CheckStat
					mu.Lock()
					for _, a := range live {
						if a.live.checks != nil {
							checks = append(checks, a.live.checks)
						}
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
					// the agents' check counts so far (livechecks1), merged
					if len(checks) > 0 {
						sum.Checks = loadtest.MergeCheckStats(checks...)
					}
					opts.OnProgress(sum, len(live))
				}
			}
		}()
	}

	for i, a := range live {
		a.rep.Share = shares[i]
		shape := newCheckShape(shares[i]) // what this agent may report
		mu.Lock()
		a.live.shape = shape
		mu.Unlock()
		var slots *Share
		if staged(cfg) && len(live) > 1 {
			slots = &Share{Index: i, Of: len(live)}
			a.rep.Schedule = describeShare(cfg, i, len(live))
			switch {
			case opts.MaxRequests > 0 && workerStaged(cfg):
				a.rep.Schedule += fmt.Sprintf("; ends after %d of the run's %d requests", partOf(opts.MaxRequests, i, len(live)), opts.MaxRequests)
			case opts.MaxRequests > 0:
				a.rep.Schedule += fmt.Sprintf("; the schedule ends after %d requests in all", opts.MaxRequests)
			}
			if workerStaged(cfg) {
				a.rep.Workers = shareWorkers(cfg.Workers, i, len(live))
			}
		}
		var budget int64
		switch {
		case shared && opts.MaxRequests > 0:
			slots = &Share{Index: i, Of: len(live)}
			a.rep.Schedule = fmt.Sprintf("%d of %d requests at %d/s (slot %d of every %d)", partOf(opts.MaxRequests, i, len(live)), opts.MaxRequests, cfg.RequestsPerSecond, i+1, len(live))
			if cfg.RampUpSeconds > 0 {
				a.rep.Schedule += fmt.Sprintf(", ramped over %ds", cfg.RampUpSeconds)
			}
			budget = opts.MaxRequests
		case shared:
			slots = &Share{Index: i, Of: len(live)}
			a.rep.Schedule = fmt.Sprintf("slot %d of every %d of a %d/s schedule ramped over %ds", i+1, len(live), cfg.RequestsPerSecond, cfg.RampUpSeconds)
		case opts.MaxRequests > 0 && fixedRate(cfg):
			budget = opts.MaxRequests // one agent, or rate stages: n slots of the shared schedule
		case opts.MaxRequests > 0:
			budget = partOf(opts.MaxRequests, i, len(live))
		}
		var seed *uint64
		if opts.Seed != nil {
			s := *opts.Seed + uint64(i)
			seed = &s
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			at := startAt.Add(a.offset).UnixNano()
			share := shares[i]
			err := withContext(rctx, a.ep.RW, func() error {
				if err := a.c.send(Message{Type: MsgRun, RunID: fmt.Sprintf("%s-a%d", id, i+1), Config: &share, StartAtNs: at, Share: slots, Seed: seed, MaxRequests: budget}); err != nil {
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
							holdProgress(m.Snapshot) // agent text: agenttext.go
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
						holdPartial(m.Partial, a.live.shape)
						if m.Partial.Checks != nil {
							m.Partial.Checks = a.live.holdChecks(m.Partial.Checks)
						}
						if m.Partial.Data != nil {
							m.Partial.Data = a.live.holdData(m.Partial.Data)
						}
						a.part = m.Partial
						a.live.status = AgentDone
						// an agent without CapLiveChecks reports its counts here
						if m.Partial.Checks != nil {
							a.live.checks = m.Partial.Checks
						}
						if m.Partial.Data != nil {
							a.live.data = m.Partial.Data
						}
						mu.Unlock()
						return nil
					case MsgError:
						return errors.New(agentText(m.Error, maxAgentError))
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
			if a.part.Environment != nil {
				a.rep.CPUPct = a.part.Environment.ClientCPUPct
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
	test.Config.Requests = opts.MaxRequests // the run's load shape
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
	if opts.Seed != nil {
		s := *opts.Seed
		fr.Environment.Seed = &s
	} else {
		fr.Environment.Seed = nil
	}
	res.Final = fr
	res.Latency, res.Service = &loadtest.Histogram{}, &loadtest.Histogram{}
	for _, p := range parts {
		if h, err := loadtest.DecodeHistogram(p.Latency); err == nil {
			res.Latency.Merge(h)
		}
		if h, err := loadtest.DecodeHistogram(p.Service); err == nil {
			res.Service.Merge(h)
		}
	}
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
			Rate: a.rep.Share.RequestsPerSecond, Workers: a.rep.Share.Workers, Requests: a.rep.Requests, Status: a.rep.Status, Error: a.rep.Error,
			Schedule: a.rep.Schedule, ClientCPUPct: a.rep.CPUPct}
		if a.rep.Schedule != "" {
			// A staged share's config carries the run's peak; the agent ran
			// a part of it, which Schedule describes.
			ae.Rate = 0
			if a.rep.Workers > 0 {
				ae.Workers = a.rep.Workers
			}
		}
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
	a.rep.Version = agentText(m.Agent, maxAgentShort) // shown in reports and the terminal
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
		return errors.New(agentText(m.Error, maxAgentError))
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
