package loadtest

import (
	"fmt"
	"strconv"
	"time"

	"github.com/samanx10/brench/internal/clock"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/slo"
)

// DefaultAbortAfter is how much of the measured window runs before
// --abort-on-fail may stop a run, when --abort-after is not given.
const DefaultAbortAfter = 10 * time.Second

// abortEvery is how often a run with --abort-on-fail judges its SLO.
var abortEvery = time.Second

// AbortAfter is the delay TestConfig asks for before an SLO may stop the run.
func AbortAfter(c models.TestConfig) time.Duration {
	if c.AbortAfterSeconds > 0 {
		return time.Duration(c.AbortAfterSeconds) * time.Second
	}
	return DefaultAbortAfter
}

// watchSLO judges the SLO once a second over the requests measured so far,
// from AbortAfter into the measured window, and stops the run as soon as a
// check has clearly failed (slo.Broken: enough requests in its scope, or a
// count that can only grow). The result is then the honest partial run,
// marked with FinalResult.Aborted. It runs off the hot path: one result
// build per second.
func (e *Engine) watchSLO() {
	cfg := e.Config()
	checks, err := slo.Parse(cfg.SLO)
	if err != nil || len(checks) == 0 {
		return
	}
	if !sleepUntil(e.ctx, e.measureStart.Add(AbortAfter(cfg))) {
		return
	}
	tick := time.NewTicker(abortEvery)
	defer tick.Stop()
	for {
		now := clock.Now()
		if !now.Before(e.measureEnd) {
			return // the run is over: the final SLO judges it
		}
		fr := e.buildResult()
		if c, n, ok := slo.Broken(checks, fr); ok {
			at := now.Sub(e.measureStart).Seconds()
			info := &models.AbortInfo{
				Check:     slo.CheckText(c.Metric, c.Step, c.Status, c.Op, c.Threshold),
				Actual:    c.Actual,
				Unit:      c.Unit,
				AtSeconds: roundTo(at, 1),
				Requests:  n,
			}
			info.Reason = AbortReason(*info)
			e.mu.Lock()
			if e.status == models.StatusRunning && e.aborted == nil {
				e.aborted = info
			}
			e.mu.Unlock()
			e.log().Info("SLO failed, stopping the run (--abort-on-fail)", "id", e.id, "check", info.Check, "actual", c.Actual, "requests", n)
			e.Stop()
			return
		}
		select {
		case <-e.ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// AbortReason is the sentence a report shows for an aborted run:
// "Stopped early at 0:12 by --abort-on-fail: p99 was 412ms (want < 200ms)
// after 1,532 requests."
func AbortReason(a models.AbortInfo) string {
	sec := int(a.AtSeconds)
	return fmt.Sprintf("Stopped early at %d:%02d by --abort-on-fail: %s missed (%s after %s requests); the numbers cover the time that ran.",
		sec/60, sec%60, a.Check, fmtAbortValue(a.Actual, a.Unit), groupThousands(a.Requests))
}

func fmtAbortValue(v float64, unit string) string {
	unit = slo.ShowUnit(unit) // 50 req/s, not 50rps
	switch {
	case v == float64(int64(v)):
		return strconv.FormatInt(int64(v), 10) + unit
	case v >= 100:
		return strconv.FormatFloat(v, 'f', 1, 64) + unit
	default:
		return strconv.FormatFloat(v, 'f', 2, 64) + unit
	}
}

func groupThousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	if n < 0 {
		return s
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
