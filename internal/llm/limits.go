package llm

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// CheckServerLimits applies a server's limits (brench serve, brench mcp) to
// a validated sweep: no level above MaxWorkers streams, and at most
// MaxDurationSeconds for the whole sweep. A duration sweep is checked up
// front; a sweep by request count (-n) cannot be, so it gets a deadline:
// RunWithin stops it there.
func CheckServerLimits(cfg models.LLMConfig, l models.Limits) error {
	if l.MaxWorkers > 0 {
		for _, c := range cfg.Concurrency {
			if c > l.MaxWorkers {
				return fmt.Errorf("concurrency %d is over the server limit of %d streams (MAX_WORKERS)", c, l.MaxWorkers)
			}
		}
	}
	if max := l.MaxDurationSeconds; max > 0 && cfg.RequestsPerLevel == 0 && cfg.DurationSeconds*len(cfg.Concurrency) > max {
		return fmt.Errorf("total sweep duration exceeds the server limit of %ds", max)
	}
	return nil
}

// RunWithin is Run under the server's duration limit: a sweep still running
// after MaxDurationSeconds is stopped, marked cancelled and says why.
func RunWithin(ctx context.Context, cfg models.LLMConfig, opt Options, l models.Limits) models.LLMRun {
	if l.MaxDurationSeconds <= 0 {
		return Run(ctx, cfg, opt)
	}
	limit := time.Duration(l.MaxDurationSeconds) * time.Second
	ctx, cancel := context.WithTimeoutCause(ctx, limit, errSweepLimit)
	defer cancel()
	run := Run(ctx, cfg, opt)
	if errors.Is(context.Cause(ctx), errSweepLimit) && run.Error == "" {
		run.Error = fmt.Sprintf("stopped at the server's duration limit of %ds (MAX_DURATION); numbers cover the levels that ran", l.MaxDurationSeconds)
	}
	return run
}

var errSweepLimit = errors.New("llm sweep: server duration limit")
