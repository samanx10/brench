package find

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// Step defaults shared by the CLI, the web API and the MCP tool.
const (
	DefaultStepSeconds   = 10
	DefaultWarmupSeconds = 2
	// DefaultMaxInFlight caps the senders of every step unless the caller
	// sets one (the CLI's rate-run default).
	DefaultMaxInFlight = 1000
)

// StepConfig turns cfg into the config of every step: a constant-rate run
// of stepSec measured seconds at o.Start (each probe sets its own rate),
// no ramp, stages, SLO or abort (find judges every step itself).
func StepConfig(cfg models.TestConfig, o Options, stepSec int) (models.TestConfig, error) {
	if cfg.Protocol != "" && cfg.Protocol != models.ProtocolHTTP {
		return cfg, fmt.Errorf("find measures HTTP targets; use brench ws or brench grpc with --rate for %s", cfg.Protocol)
	}
	if len(cfg.Stages) > 0 {
		return cfg, errors.New("find sets the rate of every step itself: drop the stages")
	}
	if stepSec <= 0 {
		stepSec = DefaultStepSeconds
	}
	cfg.Executor = models.ExecutorConstantRate
	cfg.RequestsPerSecond = o.Start
	cfg.DurationSeconds = stepSec
	cfg.RampUpSeconds = 0
	cfg.SLO, cfg.AbortOnFail, cfg.AbortAfterSeconds = "", false, 0
	return cfg, nil
}

// Defaults fills what an API caller left at zero: DefaultWarmupSeconds of
// warmup and DefaultMaxInFlight senders (limits.MaxWorkers at most) when
// neither maxInFlight nor workers is set. The CLI has its own rules for
// --warmup 0 and -c.
func Defaults(cfg *models.TestConfig, limits models.Limits) {
	if cfg.WarmupSeconds == 0 {
		cfg.WarmupSeconds = DefaultWarmupSeconds
	}
	if cfg.MaxInFlight == 0 && cfg.Workers == 0 {
		cfg.MaxInFlight = DefaultMaxInFlight
		if limits.MaxWorkers > 0 {
			cfg.MaxInFlight = min(cfg.MaxInFlight, limits.MaxWorkers)
		}
	}
}

// EngineProbe runs every step on this machine: a fresh engine on cfg at the
// step's rate. setup (optional) configures each engine before it starts
// (data sets, TLS, transport); redact (optional) cleans each result before
// it is judged and kept (the URL's login, auth headers).
func EngineProbe(cfg models.TestConfig, limits models.Limits, setup func(*loadtest.Engine), redact func(models.FinalResult) models.FinalResult) Probe {
	return func(ctx context.Context, rate int) (models.FinalResult, error) {
		c := cfg
		c.RequestsPerSecond = rate
		if err := loadtest.ValidateConfig(c, limits); err != nil {
			return models.FinalResult{}, err
		}
		eng := loadtest.NewEngine(fmt.Sprintf("find-%d-%d", time.Now().UnixNano(), rate), c, limits)
		if setup != nil {
			setup(eng)
		}
		if err := eng.Start(context.Background()); err != nil {
			return models.FinalResult{}, err
		}
		done := make(chan struct{})
		go func() { eng.Wait(); close(done) }()
		select {
		case <-done:
		case <-ctx.Done():
			eng.Stop()
			<-done
		}
		fr := eng.FinalResult()
		if redact != nil {
			fr = redact(fr)
		}
		return fr, nil
	}
}
