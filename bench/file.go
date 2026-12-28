package bench

import (
	"errors"
	"fmt"
	"strings"

	"github.com/samanx10/brench/internal/cli"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// FileOptions say what LoadFile reads from a config file.
type FileOptions struct {
	// Env picks an environment of the file (brench run -e NAME).
	Env string
	// EnvFile holds NAME=value lines for ${env:NAME} placeholders (brench
	// run --env-file); a variable set in the environment wins.
	EnvFile string
	// Benchmark names one run of a project file that has benchmarks:
	// (brench run NAME). Required for such a file.
	Benchmark string
	// Getenv is where ${env:NAME} values come from (nil: os.Getenv).
	Getenv func(string) string
	// NoWarmup drops the file's warmup (brench run --warmup 0).
	NoWarmup bool
}

// fileRun is a config file to load when the run starts.
type fileRun struct {
	path string
	opts FileOptions
}

// LoadFile reads a brench config file (brench.yaml, a JSON config, or one
// benchmark of a project file) and returns Options that run it the way
// brench run -f FILE does: environments, vars, baseUrl, ${env:NAME}
// placeholders, duration strings, file paths relative to the file, data
// files, scenarios, checks, SLO, TLS and connection settings.
//
// The returned Options have every field zero: one you set overrides the
// file as the matching brench run flag would (Rate as --rate, Duration as
// -d, Headers as -H, Checks are added to the file's, Steps replace its
// scenario, TLSConfig replaces its tls settings). The file is checked now
// and read again when the run starts (a private target is refused then,
// unless allowed). Safety limits are the library's
// (models defaults), not the ALLOW_PRIVATE or MAX_* environment variables;
// allowPrivate: true in the file or Options.AllowPrivate allow private
// targets.
func LoadFile(path string, fo FileOptions) (Options, error) {
	o := Options{file: &fileRun{path: path, opts: fo}}
	// A private target is judged when the run starts, so AllowPrivate can
	// still be set on the result.
	check := o
	check.AllowPrivate = true
	if _, _, _, err := check.fileConfig(); err != nil {
		return Options{}, err
	}
	return o, nil
}

// fileConfig resolves the file with the fields set on o.
func (o Options) fileConfig() (models.TestConfig, models.Limits, func(*loadtest.Engine), error) {
	f := o.file
	if err := o.checkNumbers(); err != nil {
		return models.TestConfig{}, models.Limits{}, nil, err
	}
	if (o.Sequence || o.Cookies) && len(o.Steps) == 0 {
		return models.TestConfig{}, models.Limits{}, nil, errors.New("bench: Sequence and Cookies go with Steps (a config file sets them in scenario: mode and cookies)")
	}
	sc, err := o.scenario()
	if err != nil {
		return models.TestConfig{}, models.Limits{}, nil, err
	}
	fo := cli.FileRunOptions{
		Path:         f.path,
		Env:          f.opts.Env,
		EnvFile:      f.opts.EnvFile,
		Benchmark:    f.opts.Benchmark,
		Getenv:       f.opts.Getenv,
		URL:          o.URL,
		Method:       o.Method,
		Headers:      o.Headers,
		Body:         o.Body,
		Name:         o.Name,
		Duration:     wholeSeconds(o.Duration),
		Warmup:       wholeSeconds(o.Warmup),
		NoWarmup:     f.opts.NoWarmup && o.Warmup == 0,
		Timeout:      wholeSeconds(o.Timeout),
		Rate:         o.Rate,
		Concurrency:  o.Concurrency,
		Requests:     o.Requests,
		Checks:       o.Checks,
		SLO:          strings.TrimSpace(o.SLO),
		Steps:        sc,
		AllowPrivate: o.AllowPrivate,
	}
	run, err := cli.LoadFileRun(fo)
	if err != nil {
		return models.TestConfig{}, models.Limits{}, nil, fmt.Errorf("bench: %w", err)
	}
	if err := loadtest.ValidateConfig(run.Config, run.Limits); err != nil {
		if errors.Is(err, loadtest.ErrPrivateAddress) {
			return run.Config, run.Limits, nil, fmt.Errorf("%w (set Options.AllowPrivate, or allowPrivate: true in the file, to test a local or private address you own)", libError(err))
		}
		return run.Config, run.Limits, nil, libError(err)
	}
	for _, n := range run.Notes {
		o.logger().Info("brench: " + n)
	}
	return run.Config, run.Limits, run.Setup, nil
}
