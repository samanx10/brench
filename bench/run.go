package bench

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync/atomic"
	"time"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/slo"
)

var runSeq atomic.Int64

// Run sends the load described by o and returns the result once the run has
// ended. It blocks for the run's warmup plus duration.
//
// Cancelling ctx stops the run early: in-flight requests are aborted and
// Run returns the result measured so far (Status "cancelled") together with
// ctx's error. A run that could not start returns a nil result. A run that
// breaks its SLO or its checks is not an error: read Result.SLO and
// Result.Failed.
func Run(ctx context.Context, o Options) (*Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var cfg models.TestConfig
	var limits models.Limits
	var setup func(*loadtest.Engine)
	var err error
	if o.file != nil {
		cfg, limits, setup, err = o.fileConfig()
	} else {
		cfg, limits, err = o.testConfig()
	}
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("bench: not started: %w", err)
	}
	id := fmt.Sprintf("lib-%d-%d", time.Now().UnixNano(), runSeq.Add(1))
	eng := loadtest.NewEngine(id, cfg, limits)
	eng.SetLogger(o.logger())
	if setup != nil {
		setup(eng)
	}
	if o.TLSConfig != nil {
		eng.SetTLSConfig(o.TLSConfig.Clone())
	}
	if o.Seed != nil {
		eng.SetSeed(*o.Seed)
	}
	if o.Requests > 0 && o.file == nil {
		eng.SetMaxRequests(o.Requests) // (a file run's setup does it)
	}
	if err := eng.Start(ctx); err != nil {
		if errors.Is(err, loadtest.ErrPrivateAddress) {
			return nil, fmt.Errorf("bench: run failed to start: %w (set Options.AllowPrivate to test a local or private address you own)", err)
		}
		return nil, fmt.Errorf("bench: run failed to start: %w", err)
	}
	eng.Wait()
	fr := eng.FinalResult()
	finishReport(&fr)
	res := newResult(fr)
	switch {
	case fr.Test.Status == models.StatusFailed:
		msg := fr.Test.Error
		if msg == "" {
			msg = eng.Error()
		}
		return res, fmt.Errorf("bench: run failed: %s", msg)
	case ctx.Err() != nil:
		return res, fmt.Errorf("bench: run cancelled after %s: %w", res.Duration.Round(time.Millisecond), ctx.Err())
	}
	return res, nil
}

// finishReport does what brench run does to a report after the engine:
// the SLO outcome and the library's version.
func finishReport(fr *models.FinalResult) {
	if spec := fr.Test.Config.SLO; spec != "" {
		fr.SLO = loadtest.EvaluateSLO(spec, *fr)
	}
	if fr.Environment != nil && (fr.Environment.BrenchVersion == "" || fr.Environment.BrenchVersion == "dev") {
		if v := moduleVersion(); v != "" {
			env := *fr.Environment
			env.BrenchVersion = v
			fr.Environment = &env
		}
	}
}

// moduleVersion is the brench module version a program was built with, when
// brench is a dependency ("" when unknown or when brench is the main module).
func moduleVersion() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	for _, d := range bi.Deps {
		if d.Path == "github.com/samanx10/brench" {
			if d.Replace != nil && d.Replace.Version != "" {
				return d.Replace.Version
			}
			return d.Version
		}
	}
	return ""
}

func sloParse(spec string) ([]slo.Check, error) { return slo.Parse(spec) }
func sloSpec(c []slo.Check) string              { return slo.Spec(c) }

// discard drops every log record.
var discard = slog.New(slog.DiscardHandler)

func (o Options) logger() *slog.Logger {
	if o.Logger != nil {
		return o.Logger
	}
	return discard
}
