package cli

import (
	"strconv"
	"sync/atomic"
	"time"

	"github.com/samanx10/brench/internal/dist"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/slo"
)

// distAbort is --abort-on-fail for a distributed run. Agents only see their
// own share, so they never judge the SLO: the controller does, once a second
// on the merged live view (exact merged histograms), and stops every agent
// the way Ctrl-C does. Step-filtered checks (step=...) are judged at the end
// only: the live view has no per-step numbers.
type distAbort struct {
	checks []slo.Check
	after  time.Duration
	cancel func()
	info   atomic.Pointer[models.AbortInfo]
}

// newDistAbort returns nil unless cfg asks for --abort-on-fail.
func newDistAbort(cfg models.TestConfig, cancel func()) *distAbort {
	if !cfg.AbortOnFail || cfg.SLO == "" {
		return nil
	}
	checks, err := slo.Parse(cfg.SLO)
	if err != nil || len(checks) == 0 {
		return nil
	}
	return &distAbort{checks: checks, after: loadtest.AbortAfter(cfg), cancel: cancel}
}

// agentConfig is cfg as the agents get it: without the abort, which the
// controller judges.
func (d *distAbort) agentConfig(cfg models.TestConfig) models.TestConfig {
	if d != nil {
		cfg.AbortOnFail, cfg.AbortAfterSeconds = false, 0
	}
	return cfg
}

// judge stops the run once the merged live view has clearly failed a check.
func (d *distAbort) judge(l dist.Live) {
	if d == nil || d.info.Load() != nil || l.Phase != "measure" {
		return
	}
	elapsed := time.Duration(len(l.Intervals)) * time.Second
	if elapsed < d.after {
		return
	}
	fr := models.FinalResult{
		Metrics:     models.MetricsSnapshot{TotalRequests: l.Requests, FailedRequests: l.Failed, SuccessfulRequests: l.Requests - l.Failed},
		Latency:     l.Latency,
		StatusCodes: l.StatusCodes,
	}
	if !l.ChecksPartial {
		fr.Checks = l.Checks
	}
	c, n, ok := slo.Broken(d.checks, fr)
	if !ok {
		return
	}
	info := &models.AbortInfo{
		Check:     slo.Label(c.Metric, c.Step, c.Status) + c.Op + strconv.FormatFloat(c.Threshold, 'f', -1, 64) + c.Unit,
		Actual:    c.Actual,
		Unit:      c.Unit,
		AtSeconds: elapsed.Seconds(),
		Requests:  n,
	}
	info.Reason = loadtest.AbortReason(*info)
	if d.info.CompareAndSwap(nil, info) {
		d.cancel()
	}
}

// aborted is the abort that stopped the run, or nil.
func (d *distAbort) aborted() *models.AbortInfo {
	if d == nil {
		return nil
	}
	return d.info.Load()
}
