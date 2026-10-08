package loadtest

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"api-benchmark/internal/models"

	"golang.org/x/time/rate"
)

// Engine manages one test lifecycle; holds cancel, metrics, etc.
type Engine struct {
	mu         sync.Mutex
	id         string
	config     models.TestConfig
	limits     models.Limits
	status     string
	ctx        context.Context
	cancel     context.CancelFunc
	metrics    *Metrics
	timeSeries []models.MetricsSnapshot
	tsMu       sync.Mutex
	startTime  time.Time
	endTime    *time.Time
	errMsg     string
	client     *http.Client
	done       chan struct{}
	once       sync.Once
}

func NewEngine(id string, cfg models.TestConfig, limits models.Limits) *Engine {
	return &Engine{
		id:      id,
		config:  cfg,
		limits:  limits,
		status:  models.StatusIdle,
		metrics: NewMetrics(),
		done:    make(chan struct{}),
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

func (e *Engine) Config() models.TestConfig { return e.config }

func (e *Engine) MetricsSnapshot() models.MetricsSnapshot {
	e.mu.Lock()
	st := e.status
	e.mu.Unlock()
	return e.metrics.Snapshot(e.id, st)
}

func (e *Engine) TimeSeries() []models.MetricsSnapshot {
	e.tsMu.Lock()
	defer e.tsMu.Unlock()
	cp := make([]models.MetricsSnapshot, len(e.timeSeries))
	copy(cp, e.timeSeries)
	return cp
}

func (e *Engine) FinalResult() models.FinalResult {
	snap := e.MetricsSnapshot()
	e.mu.Lock()
	st := e.status
	e.mu.Unlock()
	elapsed := time.Since(e.startTime).Seconds()
	if e.endTime != nil {
		elapsed = e.endTime.Sub(e.startTime).Seconds()
	}
	if elapsed < 0.001 {
		elapsed = 0.001
	}
	throughput := float64(snap.TotalRequests) / elapsed
	successRate := 0.0
	if snap.TotalRequests > 0 {
		successRate = float64(snap.SuccessfulRequests) / float64(snap.TotalRequests) * 100
	}
	e.tsMu.Lock()
	ts := make([]models.MetricsSnapshot, len(e.timeSeries))
	copy(ts, e.timeSeries)
	e.tsMu.Unlock()
	lat := e.metrics.LatencyStats()
	ar := EvaluateAssertions(e.config.Assertions, snap, lat, successRate)
	return models.FinalResult{
		Test: models.Test{
			ID:        e.id,
			Config:    e.config,
			Status:    st,
			CreatedAt: e.startTime,
			StartedAt: &e.startTime,
			EndedAt:   e.endTime,
			Error:     e.errMsg,
		},
		Metrics:     snap,
		DurationSec: elapsed,
		SuccessRate: successRate,
		Throughput:  throughput,
		Latency:     lat,
		StatusCodes: snap.StatusCodes,
		Errors:      snap.Errors,
		TimeSeries:  ts,
		Assertions:  ar,
	}
}

// EvaluateAssertions checks SLOs; returns nil if no assertions.
func EvaluateAssertions(a *models.Assertions, snap models.MetricsSnapshot, lat models.LatencyStats, successRate float64) *models.AssertionResult {
	if a == nil {
		return nil
	}
	var failures []string
	if a.MaxP95Ms > 0 && lat.P95 > a.MaxP95Ms {
		failures = append(failures, fmt.Sprintf("p95 %.1fms > max %.1fms", lat.P95, a.MaxP95Ms))
	}
	if a.MaxP99Ms > 0 && lat.P99 > a.MaxP99Ms {
		failures = append(failures, fmt.Sprintf("p99 %.1fms > max %.1fms", lat.P99, a.MaxP99Ms))
	}
	if a.MaxAvgMs > 0 && lat.Avg > a.MaxAvgMs {
		failures = append(failures, fmt.Sprintf("avg %.1fms > max %.1fms", lat.Avg, a.MaxAvgMs))
	}
	if a.MaxErrorRate > 0 {
		errRate := 0.0
		if snap.TotalRequests > 0 {
			errRate = float64(snap.FailedRequests) / float64(snap.TotalRequests) * 100
		}
		if errRate > a.MaxErrorRate {
			failures = append(failures, fmt.Sprintf("errorRate %.2f%% > max %.2f%%", errRate, a.MaxErrorRate))
		}
	}
	if a.MinSuccessRate > 0 && successRate < a.MinSuccessRate {
		failures = append(failures, fmt.Sprintf("successRate %.2f%% < min %.2f%%", successRate, a.MinSuccessRate))
	}
	if len(a.RequireStatus) > 0 {
		for code := range snap.StatusCodes {
			if !a.RequireStatus[code] {
				failures = append(failures, fmt.Sprintf("status %d not in required set", code))
				break
			}
		}
		if snap.FailedRequests > 0 && len(snap.StatusCodes) == 0 {
			// network errors without status
			failures = append(failures, "network errors present but RequireStatus set")
		}
	}
	if len(failures) == 0 {
		return &models.AssertionResult{Passed: true}
	}
	return &models.AssertionResult{Passed: false, Failures: failures}
}

func (e *Engine) setStatus(s string) {
	e.mu.Lock()
	e.status = s
	e.mu.Unlock()
}

func (e *Engine) closeDone() {
	e.once.Do(func() { close(e.done) })
}

// Start runs the load test in background goroutines
func (e *Engine) Start(parent context.Context) error {
	e.mu.Lock()
	if e.status != models.StatusIdle {
		e.mu.Unlock()
		return fmt.Errorf("test already started")
	}
	e.status = models.StatusStarting
	e.startTime = time.Now()
	ctx, cancel := context.WithCancel(parent)
	e.ctx = ctx
	e.cancel = cancel
	e.mu.Unlock()

	if err := ValidateConfig(e.config, e.limits); err != nil {
		e.setStatus(models.StatusFailed)
		e.mu.Lock()
		e.errMsg = err.Error()
		e.mu.Unlock()
		e.closeDone()
		return err
	}

	// defense-in-depth: create dialer that re-checks private IPs on every connection
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	secureDial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		// addr is host:port — extract host
		h, _, err := net.SplitHostPort(addr)
		if err != nil {
			h = addr
		}
		// if allowPrivate false, check both literal and resolved? dial uses IP already, so check IP
		if !e.limits.AllowPrivate && h != "" {
			// h may be IP after DNS; check
			if ip := net.ParseIP(h); ip != nil && isPrivateIP(ip) {
				return nil, fmt.Errorf("blocked private IP %s", h)
			}
			// also check original host's DNS again via separate lookup (already validated, but double-check)
			if parsed, err := url.Parse(e.config.URL); err == nil {
				if origHost := parsed.Hostname(); origHost != h {
					if ip := net.ParseIP(origHost); ip == nil {
						// orig was name, check if h resolves private
						if ip2 := net.ParseIP(h); ip2 != nil && isPrivateIP(ip2) {
							return nil, fmt.Errorf("blocked private IP %s", h)
						}
					}
				}
			}
		}
		return dialer.DialContext(ctx, network, addr)
	}

	maxConns := e.config.Workers * 2
	if maxConns < 100 {
		maxConns = 100
	}
	if maxConns > 2000 {
		maxConns = 2000
	}

	transport := &http.Transport{
		MaxIdleConns:          maxConns,
		MaxIdleConnsPerHost:   maxConns,
		MaxConnsPerHost:       maxConns,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: time.Duration(e.config.TimeoutSeconds) * time.Second,
		DialContext:           secureDial,
		TLSClientConfig:       &tls.Config{},
		ForceAttemptHTTP2:     true,
	}
	e.client = &http.Client{
		Transport: transport,
		Timeout:   time.Duration(e.config.TimeoutSeconds) * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}

	e.metrics.Start()
	e.setStatus(models.StatusRunning)
	slog.Info("test started", "id", e.id, "method", e.config.Method, "url", e.config.URL, "workers", e.config.Workers, "duration", e.config.DurationSeconds, "rps", e.config.RequestsPerSecond)

	// rate limiter using x/time/rate
	var limiter *rate.Limiter
	if e.config.RequestsPerSecond > 0 {
		limiter = rate.NewLimiter(rate.Limit(e.config.RequestsPerSecond), e.config.RequestsPerSecond)
	}

	// ramp-up: gradually start workers
	go e.runWorkers(ctx, limiter)

	// duration timer
	go func() {
		select {
		case <-time.After(time.Duration(e.config.DurationSeconds) * time.Second):
			e.Stop()
		case <-ctx.Done():
		}
	}()

	// metrics ticker for timeSeries
	go e.collectTimeSeries(ctx)

	return nil
}

func (e *Engine) runWorkers(ctx context.Context, limiter *rate.Limiter) {
	defer func() {
		e.mu.Lock()
		alreadyDone := e.status == models.StatusCompleted || e.status == models.StatusCancelled || e.status == models.StatusFailed
		e.mu.Unlock()
		if !alreadyDone {
			e.complete()
		}
	}()

	internalCfg := testConfigInternal{
		url:     e.config.URL,
		method:  e.config.Method,
		headers: e.config.Headers,
		body:    e.config.Body,
	}

	var wg sync.WaitGroup

	workers := e.config.Workers
	rampUp := e.config.RampUpSeconds

	isScenario := e.config.Scenario != nil && len(e.config.Scenario.Steps) > 0
	startWorker := func() {
		wg.Add(1)
		e.metrics.IncActiveWorkers(1)
		go func() {
			defer wg.Done()
			defer e.metrics.IncActiveWorkers(-1)
			if isScenario {
				scenarioWorker(ctx, e.client, e.config, limiter, e.metrics, e.limits.MaxResponseBodyBytes)
			} else {
				worker(ctx, e.client, internalCfg, limiter, e.metrics, e.limits.MaxResponseBodyBytes)
			}
		}()
	}

	if rampUp <= 0 {
		for i := 0; i < workers; i++ {
			startWorker()
		}
	} else {
		interval := time.Duration(rampUp) * time.Second / time.Duration(workers)
		if interval < 10*time.Millisecond {
			interval = 10 * time.Millisecond
		}
		timer := time.NewTimer(0)
		defer timer.Stop()
		for i := 0; i < workers; i++ {
			select {
			case <-ctx.Done():
				break
			default:
			}
			startWorker()
			if i < workers-1 {
				// wait for interval or cancellation
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(interval)
				select {
				case <-timer.C:
				case <-ctx.Done():
					break
				}
			}
		}
	}

	<-ctx.Done()
	wg.Wait()
}

func (e *Engine) collectTimeSeries(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			snap := e.MetricsSnapshot()
			e.tsMu.Lock()
			e.timeSeries = append(e.timeSeries, snap)
			if len(e.timeSeries) > 4096 {
				e.timeSeries = e.timeSeries[len(e.timeSeries)-4096:]
			}
			e.tsMu.Unlock()
		}
	}
}

func (e *Engine) Stop() {
	e.mu.Lock()
	if e.status != models.StatusRunning && e.status != models.StatusStarting {
		e.mu.Unlock()
		return
	}
	e.status = models.StatusStopping
	cancel := e.cancel
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	go func() {
		select {
		case <-e.done:
			return
		case <-time.After(2 * time.Second):
		}
		e.complete()
	}()
}

func (e *Engine) complete() {
	e.mu.Lock()
	if e.status == models.StatusCompleted || e.status == models.StatusCancelled || e.status == models.StatusFailed {
		e.mu.Unlock()
		return
	}
	ctxErr := e.ctx != nil && e.ctx.Err() != nil
	prevStatus := e.status
	e.mu.Unlock()

	var newStatus string
	if ctxErr && prevStatus == models.StatusStopping {
		newStatus = models.StatusCancelled
	} else {
		newStatus = models.StatusCompleted
	}

	e.mu.Lock()
	// re-check after acquiring
	if e.status == models.StatusCompleted || e.status == models.StatusCancelled || e.status == models.StatusFailed {
		e.mu.Unlock()
		return
	}
	e.status = newStatus
	now := time.Now()
	e.endTime = &now
	e.mu.Unlock()

	e.closeDone()
	if e.client != nil {
		e.client.CloseIdleConnections()
	}
	slog.Info("test completed", "id", e.id, "status", newStatus)
}

func (e *Engine) Wait() {
	<-e.done
}
