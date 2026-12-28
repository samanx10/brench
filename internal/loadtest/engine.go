package loadtest

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net/http"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/samanx10/brench/internal/clock"
	"github.com/samanx10/brench/internal/models"
	"golang.org/x/time/rate"
)

// Engine runs one load test.
//
// Lifecycle, decided in exactly one place (finish):
//
//	idle -> starting -> running -> completed   the measured window ran to its end
//	                            -> cancelled   Stop() or the parent context ended
//	idle/starting -> failed                    invalid config or setup error
//
// While running the status may read "stopping" between Stop() and the moment
// in-flight requests have been aborted.
//
// A run is warmupSeconds of load that is never recorded, followed by the
// measured window of durationSeconds. Every reported number covers the
// measured window only.
type Engine struct {
	id        string
	limits    models.Limits
	createdAt time.Time

	mu          sync.Mutex
	config      models.TestConfig // normalised by Start: what actually ran
	status      string
	errMsg      string
	userStopped bool
	aborted     *models.AbortInfo // set by watchSLO when --abort-on-fail stopped the run
	startedAt   *time.Time
	endedAt     *time.Time
	stoppedAt   time.Time // when the context ended (zero while it has not)
	windowEnd   time.Time // set by finish: end of the measured time actually covered
	final       *models.FinalResult
	intervals   []models.IntervalStat // published 1 s windows, in order
	winHists    []EncodedHistogram    // per-window latency, aligned with intervals (KeepWindowHistograms only)
	keepWinHist bool                  // set before Start

	// Set by Start before any goroutine runs, read-only afterwards.
	plan         *plan
	client       *http.Client    // shared net/http client (https, non-replayable requests, BRENCH_HTTP_CLIENT=nethttp)
	transport    *http.Transport // client's transport
	h1           *h1Pool         // direct HTTP/1.1 connections (see h1Transport); nil when not used
	proto        protoClient     // WebSocket or gRPC; nil for HTTP
	rec          *recorder
	runStart     time.Time // warmup begins
	measureStart time.Time // measured window begins (runStart + warmup)
	measureEnd   time.Time
	ctx          context.Context
	cancel       context.CancelFunc
	workers      []*sender      // one per worker goroutine, created in Start
	senders      []*senderState // their published state, read by the collector
	tlsConfig    *tls.Config    // tests only: trust a local TLS server
	dialRate     int            // new connections per second; 0 = platform default (DefaultDialPacing), < 0 = unlimited
	sched        rateSchedule   // constant-rate only; live changes go through schedule()

	// Live controls (control.go): nil unless EnableControls ran and the run
	// can take them.
	ctl        *controller
	refusedCtl string                       // why Start turned controls off
	schedP     atomic.Pointer[rateSchedule] // the schedule in force, set for controllable constant-rate runs
	workerCap  atomic.Int64                 // closed loop: workers allowed to send

	transportOpts TransportOptions // SetTransportOptions
	maxRequests   int64            // SetMaxRequests; 0 = no count
	requestBudget atomic.Int64     // measured requests claimed against maxRequests
	countDoneAt   time.Time        // under mu: when the last counted request finished
	seed          uint64           // SetSeed
	seeded        bool
	shareIdx      int // SetShare: this engine runs share shareIdx of shareOf
	shareOf       int
	workerSpans   [][]workSpan // worker stages: when each local worker runs (stages.go)

	dataSets  DataSets    // SetDataSets: data files a local run loaded
	dataOut   atomic.Bool // a unique or stop-at-end data source ran out: the run ends
	dataOutAt time.Time   // under mu: when it ran out
	dataWhich string      // under mu: the source that ran out (its report label)

	nextSlot      atomic.Int64 // constant-rate: next unclaimed slot
	activeWorkers atomic.Int64
	// vu grows the senders on demand for a plan with once steps
	// (constant_rate.go); nil otherwise.
	vu       *vuPool
	drainCut atomic.Bool // the drain grace ran out and in-flight requests were aborted

	// Owned by the collector goroutine, then by finish once it has exited.
	nextWindow    int64     // first window not yet published
	cpuStart      cpuSample // process CPU when the measured window began (cpu.go)
	cpuEnd        cpuSample // ... and when it ended; zero: finish samples
	clientCPU     float64   // under mu: set by finish, the measured window's CPU share
	inflightAt    []int64   // in-flight gauge sampled at the end of each window
	collectorDone chan struct{}

	logger *slog.Logger // SetLogger; nil: slog.Default()

	done chan struct{}
}

// SetLogger sends the engine's log lines (run started and finished, drain
// warnings) to l instead of slog.Default(). Call it before Start.
func (e *Engine) SetLogger(l *slog.Logger) { e.logger = l }

func (e *Engine) log() *slog.Logger {
	if e.logger != nil {
		return e.logger
	}
	return slog.Default()
}

// SetDialRate limits how many new connections per second the run may open
// (0: TestConfig.MaxDialsPerSec, else the platform default, see
// DefaultDialPacing; negative: no limit).
// It overrides the config. Call it before Start.
func (e *Engine) SetDialRate(perSec int) { e.dialRate = perSec }

// SetTLSConfig sets the TLS config the run's HTTP, WebSocket and gRPC clients
// start from (nil: the system roots). It exists so tests can trust a local
// TLS server. Call it before Start.
func (e *Engine) SetTLSConfig(c *tls.Config) { e.tlsConfig = c }

// NewEngine prepares a run; nothing happens until Start.
func NewEngine(id string, cfg models.TestConfig, limits models.Limits) *Engine {
	return &Engine{
		id:        id,
		config:    cfg,
		limits:    limits,
		status:    models.StatusIdle,
		createdAt: time.Now(),
		done:      make(chan struct{}),
	}
}

func (e *Engine) ID() string { return e.id }

func (e *Engine) Status() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.status
}

func (e *Engine) Error() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.errMsg
}

// Config is the configuration as run (defaults filled in once started).
func (e *Engine) Config() models.TestConfig {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.config
}

// Wait blocks until the run has finished and its final result is ready.
func (e *Engine) Wait() { <-e.done }

// Start validates the config and launches the run in the background.
func (e *Engine) Start(parent context.Context) error {
	e.mu.Lock()
	if e.status != models.StatusIdle {
		e.mu.Unlock()
		return fmt.Errorf("test already started")
	}
	e.status = models.StatusStarting
	cfg := normalizeConfig(e.config, e.limits)
	// The -n count is part of the run's load shape: recorded in the config
	// (history groups by it), and a stored config that carries it (a rerun)
	// runs that many again.
	if e.maxRequests <= 0 && cfg.Requests > 0 {
		e.maxRequests = cfg.Requests
	}
	if e.maxRequests > 0 {
		cfg.Requests = e.maxRequests
	}
	e.config = cfg
	// Under the lock: Stop may run while the run is still starting and must
	// see the cancel func (it cancels the context; the run then ends at once).
	e.ctx, e.cancel = context.WithCancel(parent)
	e.mu.Unlock()

	if err := ValidateConfig(cfg, e.limits); err != nil {
		e.cancel()
		return e.fail(err)
	}
	planCfg := cfg
	if protocolName(cfg) != "" {
		// WebSocket and gRPC send through e.proto; the HTTP plan only names
		// the (single, unnamed) step.
		planCfg.URL, planCfg.Body = "http://proto.invalid/", ""
	}
	p, err := newPlanData(planCfg, e.dataSets)
	if err != nil {
		e.cancel()
		return e.fail(err)
	}
	conc := concurrency(cfg)
	if workerStaged(cfg) {
		conc = max(1, e.localWorkers(cfg.Workers))
	}
	e.plan = p
	dials := e.dialRate
	if dials == 0 {
		dials = cfg.MaxDialsPerSec
	}
	if err := e.applyConfigClient(cfg); err != nil {
		e.cancel()
		return e.fail(err)
	}
	// After applyConfigClient: a proxy or connectTo from the config (serve,
	// MCP, agents) is checked like one from the CLI.
	if err := e.transportOpts.checkPrivate(policyOf(e.limits)); err != nil {
		e.cancel()
		return e.fail(err)
	}
	e.client = newHTTPClient(cfg, e.limits, conc, e.tlsConfig, dials)
	e.transport = e.client.Transport.(*http.Transport)
	e.client.Transport = e.transportOpts.apply(e.transport, policyOf(e.limits))
	// Outermost: each connection carries its own dial phases (phases.go).
	e.transport.DialContext = recordDials(e.transport.DialContext)
	if e.proto, err = newProtoClient(e, cfg); err != nil {
		e.cancel()
		return e.fail(err)
	}
	if g, ok := e.proto.(*grpcClient); ok && g.kind == models.GRPCBidi && cfg.GRPC.StreamRate > 0 {
		// --stream-rate on a bidi method: every stream (one per worker)
		// sends that many round trips per second on the constant-rate
		// schedule, so latency counts from each intended send.
		if cfg.RequestsPerSecond > 0 {
			e.proto.close()
			e.cancel()
			return e.fail(fmt.Errorf("--stream-rate sets the bidi rate per stream: drop --rate (or drop --stream-rate and give the total with --rate)"))
		}
		cfg.Executor = models.ExecutorConstantRate
		cfg.MaxInFlight = conc
		cfg.RequestsPerSecond = cfg.GRPC.StreamRate * conc
		if e.limits.MaxRPS > 0 && cfg.RequestsPerSecond > e.limits.MaxRPS {
			e.proto.close()
			e.cancel()
			return e.fail(fmt.Errorf("--stream-rate %d x %d streams is %d messages/s, over the %d/s limit (MAX_REQUESTS_PER_SECOND)", cfg.GRPC.StreamRate, conc, cfg.RequestsPerSecond, e.limits.MaxRPS))
		}
		e.mu.Lock()
		e.config = cfg
		e.mu.Unlock()
	}

	if e.proto == nil && h1Enabled() && e.transportOpts.directH1() {
		e.h1 = newH1Pool(e.transport, e.transport.DialContext) // same dialer: SSRF guard, dial pacing
		context.AfterFunc(e.ctx, e.h1.abort)                   // Stop or drain cut: fail requests in flight
		var urls []string
		for _, st := range p.steps {
			if st.urlTmpl == nil {
				urls = append(urls, st.url)
			}
		}
		// Before the clock starts: https takes the direct path only where the
		// server negotiates HTTP/1.1.
		e.h1.probeTLS(e.ctx, urls)
	}
	now := clock.Now()
	e.runStart = now
	e.measureStart = now.Add(time.Duration(cfg.WarmupSeconds) * time.Second)
	e.measureEnd = e.measureStart.Add(time.Duration(cfg.DurationSeconds) * time.Second)
	if cfg.Executor == models.ExecutorConstantRate {
		e.sched = newRateSchedule(cfg.RequestsPerSecond, time.Duration(cfg.RampUpSeconds)*time.Second)
		if len(cfg.Stages) > 0 {
			e.sched = newStagedSchedule(cfg.Stages)
		}
		if cfg.Arrival != "" {
			if IsPoisson(cfg.Arrival) {
				// The result's config records the seed used, so the run
				// can repeat its exact arrivals.
				cfg.ArrivalSeed = arrivalSeed(cfg.ArrivalSeed, e.seeded, e.seed)
				e.mu.Lock()
				e.config.ArrivalSeed = cfg.ArrivalSeed
				e.mu.Unlock()
			}
			e.sched.arr = newArrival(cfg.Arrival, cfg.ArrivalSeed)
		}
		if e.maxRequests > 0 {
			// -n at a fixed rate: the schedule ends after n measured slots
			// and so does the measured window, at the moment the next slot
			// would have been due (a partial last second).
			first := e.sched.fullCountBefore(e.measureStart.Sub(e.runStart))
			e.sched.limit = first + e.maxRequests
			if end := e.runStart.Add(e.sched.countEnd(e.sched.limit)); end.Before(e.measureEnd) {
				e.measureEnd = end
			}
		}
		if e.shareOf > 1 {
			e.sched.shareIdx, e.sched.shareOf = int64(e.shareIdx), int64(e.shareOf)
		}
	}
	e.initControls(cfg, conc)
	if workerStaged(cfg) {
		e.workerSpans = make([][]workSpan, conc)
		for j := range e.workerSpans {
			if g := e.globalWorker(j); g < cfg.Workers {
				e.workerSpans[j] = workerSpans(cfg.Stages, g)
			}
		}
	}
	nShards := min(conc, 2*runtime.GOMAXPROCS(0), 64)
	e.rec = newRecorder(nShards, e.measureStart, int64(cfg.DurationSeconds), p.stepNames())
	e.rec.initChecks(p.nChecks)
	e.inflightAt = make([]int64, cfg.DurationSeconds)
	e.collectorDone = make(chan struct{})
	// Create every sender before any goroutine runs: the collector and live
	// snapshots read e.senders without a lock.
	e.workers = make([]*sender, conc)
	for i := range e.workers {
		e.workers[i] = e.newSender(i)
	}

	e.mu.Lock()
	e.startedAt = &now
	if e.status == models.StatusStarting { // not if Stop already ran
		e.status = models.StatusRunning
	}
	e.mu.Unlock()

	// Remember when the context ended, so a cancelled run reports the
	// measured time it actually covered.
	context.AfterFunc(e.ctx, func() {
		e.mu.Lock()
		if e.stoppedAt.IsZero() {
			e.stoppedAt = clock.Now()
		}
		e.mu.Unlock()
	})

	e.log().Info("test started", "id", e.id, "executor", cfg.Executor, "workers", cfg.Workers,
		"rate", cfg.RequestsPerSecond, "duration", cfg.DurationSeconds, "warmup", cfg.WarmupSeconds)
	go e.run()
	return nil
}

// started reports whether Start has finished setting up the run. Start
// writes the recorder, window bounds and senders without the lock and then
// sets startedAt under it, so a live reader that sees true (through the
// lock) also sees those writes.
func (e *Engine) started() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.startedAt != nil
}

// fail ends a run that could not start.
func (e *Engine) fail(err error) error {
	now := time.Now()
	e.mu.Lock()
	e.status = models.StatusFailed
	e.errMsg = err.Error()
	e.endedAt = &now
	e.mu.Unlock()
	fr := e.buildResult()
	e.mu.Lock()
	e.final = &fr
	e.mu.Unlock()
	close(e.done)
	return err
}

// Stop ends the run early. The result is kept and marked cancelled.
func (e *Engine) Stop() {
	e.mu.Lock()
	if e.status != models.StatusRunning && e.status != models.StatusStarting {
		e.mu.Unlock()
		return
	}
	e.userStopped = true
	e.status = models.StatusStopping
	cancel := e.cancel
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// drainGrace is how long requests still in flight at the end of the measured
// window may take to finish before they are aborted. It is longer than the
// request timeout, so in practice every request finishes or times out (and is
// counted as a timeout) instead of being silently cut off.
func (e *Engine) drainGrace() time.Duration {
	return time.Duration(e.config.TimeoutSeconds)*time.Second + drainSlack
}

// drainSlack is how much longer than the request timeout the drain waits.
// A request can only outlive it when timers fire very late (a starved
// machine); tests shorten it to make that happen on purpose.
var drainSlack = time.Second

func (e *Engine) run() {
	go e.collect()
	if e.config.AbortOnFail && e.config.SLO != "" {
		go e.watchSLO()
	}
	var wg sync.WaitGroup
	switch {
	case e.config.Protocol == models.ProtocolWebSocket && wsMode(e.config) == models.WSModeSubscribe:
		e.runSubscribe(&wg)
	case e.config.Executor == models.ExecutorConstantRate:
		e.runConstantRate(&wg)
	default:
		e.runClosed(&wg)
	}

	workersDone := make(chan struct{})
	go func() { wg.Wait(); close(workersDone) }()

	drain := time.NewTimer(clock.Until(e.measureEnd) + e.drainGrace())
	defer drain.Stop()
	select {
	case <-workersDone:
	case <-e.ctx.Done():
		<-workersDone
	case <-drain.C:
		e.log().Warn("aborting requests still in flight after the drain grace period", "id", e.id)
		e.drainCut.Store(true) // before cancel: senders read it once their request is aborted
		e.cancel()
		<-workersDone
	}
	e.finish()
}

// finish decides the final status, builds the result once and releases Wait.
func (e *Engine) finish() {
	now := clock.Now()
	e.mu.Lock()
	if e.ctx.Err() != nil && e.stoppedAt.IsZero() {
		e.stoppedAt = now // the AfterFunc may not have run yet
	}
	cutShort := !e.stoppedAt.IsZero() && e.stoppedAt.Before(e.measureEnd)
	status := models.StatusCompleted
	e.windowEnd = e.measureEnd
	if at := e.countDoneAt; !at.IsZero() && e.countReached() && !e.userStopped {
		// -n: every counted request finished before the duration ran out;
		// the measured window ends with the last of them.
		cutShort = false
		e.windowEnd = earliest(at, e.measureEnd)
	}
	if at := e.dataOutAt; !at.IsZero() && !e.userStopped {
		// Test data ran out (unique, or onEnd: stop): the run ends cleanly
		// and its measured window with it.
		cutShort = false
		e.windowEnd = earliest(at, e.measureEnd)
		if e.windowEnd.Before(e.measureStart) {
			e.windowEnd = e.measureStart
		}
	}
	if e.userStopped || cutShort {
		status = models.StatusCancelled
		e.windowEnd = earliest(e.stoppedAt, e.measureEnd)
	}
	e.status = status
	e.endedAt = &now
	e.mu.Unlock()
	e.cancel()
	<-e.collectorDone
	if !e.cpuEnd.ok {
		e.cpuEnd = takeCPUSample() // ended before the duration (-n, data, Stop)
	}
	cpu := cpuPercent(e.cpuStart, e.cpuEnd)
	e.mu.Lock()
	e.clientCPU = cpu
	e.mu.Unlock()
	e.publishWindows(int64(e.windowCount()))

	fr := e.buildResult()
	e.mu.Lock()
	e.final = &fr
	e.mu.Unlock()
	e.client.CloseIdleConnections()
	if e.h1 != nil {
		e.h1.abort()
	}
	if e.proto != nil {
		e.proto.close()
	}
	close(e.done)
	e.log().Info("test finished", "id", e.id, "status", status, "requests", fr.Metrics.TotalRequests)
}

// runClosed starts the closed-model workers: each sends its next iteration
// as soon as the previous one finished, optionally throttled to a total rate.
// With a ramp, worker i starts at i/workers of the ramp.
func (e *Engine) runClosed(wg *sync.WaitGroup) {
	n := e.config.Workers
	var limiter *rate.Limiter
	if e.config.RequestsPerSecond > 0 {
		limiter = rate.NewLimiter(rate.Limit(e.config.RequestsPerSecond), 1)
	}
	ramp := time.Duration(e.config.RampUpSeconds) * time.Second
	for i, s := range e.workers {
		wg.Add(1)
		if e.workerSpans != nil {
			go func() {
				defer wg.Done()
				s.stagedLoop(limiter, e.workerSpans[i])
			}()
			continue
		}
		go func() {
			defer wg.Done()
			if ramp > 0 && i > 0 {
				if !sleepUntil(e.ctx, e.runStart.Add(ramp*time.Duration(i)/time.Duration(n))) {
					return
				}
			}
			e.activeWorkers.Add(1)
			defer e.activeWorkers.Add(-1)
			s.closedLoop(limiter, e.measureEnd)
		}()
	}
}

// stagedLoop runs a worker of a worker-staged run: a closed loop during
// each of its spans (see workerSpans), idle in between.
func (s *sender) stagedLoop(limiter *rate.Limiter, spans []workSpan) {
	e := s.e
	for _, sp := range spans {
		if !sleepUntil(s.ctx, e.runStart.Add(sp.start)) {
			return
		}
		e.activeWorkers.Add(1)
		s.closedLoop(limiter, earliest(e.runStart.Add(sp.end), e.measureEnd))
		e.activeWorkers.Add(-1)
		if s.ctx.Err() != nil || e.countReached() || e.dataOut.Load() {
			return
		}
	}
}

// closedLoop sends iterations back to back until until (or the -n count).
func (s *sender) closedLoop(limiter *rate.Limiter, until time.Time) {
	e := s.e
	for s.ctx.Err() == nil {
		if limiter != nil && limiter.Wait(s.ctx) != nil {
			return
		}
		now := clock.Now()
		if !now.Before(until) {
			return
		}
		if e.ctl != nil && !s.closedTurn(until) {
			return
		}
		measured := !now.Before(e.measureStart)
		if e.dataOut.Load() || measured && !e.claimRequest() {
			return
		}
		s.state.sec.Store(e.windowOf(now))
		setUp := measured && e.maxRequests > 0 && s.ps == nil && len(e.plan.once) > 0 && !s.onceDone
		s.iteration(now, measured)
		s.state.sec.Store(idleSec)
		if setUp {
			// A virtual user's set-up (its once steps) is not one of the
			// -n iterations, as at a fixed rate, where set-ups run beside
			// the schedule's slots.
			e.requestBudget.Add(-1)
		}
		if measured && e.countReached() {
			e.noteCountDone()
		}
	}
}

// windowOf returns the measured-window second t falls in; negative during warmup.
func (e *Engine) windowOf(t time.Time) int64 {
	d := t.Sub(e.measureStart)
	if d < 0 {
		return -1 - int64(-d/time.Second)
	}
	return int64(d / time.Second)
}

func earliest(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// sleepUntil waits for t or for ctx to end; it reports whether t was reached.
//
// t is on clock.Now's time line, while timers run on the runtime clock. Where
// the two differ (Windows, where the runtime clock moves in steps of up to a
// few ms) a timer can fire up to one step before t (about 1% of 0.2-1 ms
// waits on a Windows 11 box, by up to 0.8 ms), so the wait continues until
// clock.Now has really passed t: a request is never sent before its slot. A
// short remainder is spun off with Gosched (re-arming a timer would overshoot
// by the timer's own ~0.5 ms floor); a long one re-arms the timer.
func sleepUntil(ctx context.Context, t time.Time) bool {
	d := clock.Until(t)
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
		case <-ctx.Done():
			return false
		}
		for d = clock.Until(t); d > 0 && d <= spinBelow; d = clock.Until(t) {
			if ctx.Err() != nil {
				return false
			}
			runtime.Gosched()
		}
		if d <= 0 {
			return true
		}
		timer.Reset(d)
	}
}

// spinBelow: a timer that fired this close before its target is finished by
// yielding instead of sleeping again.
const spinBelow = 2 * time.Millisecond

// inFlight counts requests currently on the wire.
func (e *Engine) inFlight() int64 {
	var n int64
	for _, s := range e.senders {
		if s.busy.Load() {
			n++
		}
	}
	return n
}

// MetricsSnapshot is the live cumulative view of the measured window.
func (e *Engine) MetricsSnapshot() models.MetricsSnapshot {
	e.mu.Lock()
	status, final, started := e.status, e.final, e.startedAt != nil
	e.mu.Unlock()
	if final != nil {
		return final.Metrics
	}
	snap := models.MetricsSnapshot{
		TestID:      e.id,
		Status:      status,
		StatusCodes: map[int]int64{},
		Errors:      map[string]int64{},
		Timestamp:   time.Now(),
	}
	if !started { // not started yet: the recorder and window bounds may still be being set up
		return snap
	}
	now := clock.Now()
	snap.Phase = "measure"
	if now.Before(e.measureStart) {
		snap.Phase = "warmup"
	}
	elapsed := min(max(now.Sub(e.measureStart), 0), e.measureEnd.Sub(e.measureStart))
	c := e.rec.liveCounts()
	e.fillSnapshot(&snap, c, elapsed)
	return snap
}

func (e *Engine) fillSnapshot(snap *models.MetricsSnapshot, c *counts, elapsed time.Duration) {
	lat := c.latency.Stats()
	snap.ElapsedSeconds = roundTo(elapsed.Seconds(), 3)
	snap.TotalRequests = c.total()
	snap.SuccessfulRequests = c.ok
	snap.FailedRequests = c.failed
	if elapsed > 0 {
		snap.RequestsPerSecond = roundTo(float64(c.total())/elapsed.Seconds(), 2)
	}
	snap.AvgLatencyMs = lat.Avg
	snap.P50LatencyMs = lat.P50
	snap.P90LatencyMs = lat.P90
	snap.P95LatencyMs = lat.P95
	snap.P99LatencyMs = lat.P99
	snap.P999LatencyMs = lat.P999
	snap.MinLatencyMs = lat.Min
	snap.MaxLatencyMs = lat.Max
	snap.ActiveWorkers = int(e.activeWorkers.Load())
	snap.InFlight = e.inFlight()
	snap.StatusCodes = c.status
	snap.Errors = c.errors
	snap.Interval = e.lastInterval()
}

// FinalResult is the report. Once the run has finished it is computed once
// and returned unchanged; while running it reflects the requests so far.
func (e *Engine) FinalResult() models.FinalResult {
	e.mu.Lock()
	final := e.final
	e.mu.Unlock()
	if final != nil {
		return *final
	}
	return e.buildResult()
}
