package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// FileRunOptions say which run of a config file to load and what to change
// in it, for the Go library (bench.LoadFile). The overrides act as the
// matching brench run flags do; a zero value keeps the file's.
type FileRunOptions struct {
	Path      string              // the config file
	Env       string              // -e NAME
	EnvFile   string              // --env-file FILE
	Benchmark string              // a named benchmark of a project file
	Getenv    func(string) string // fills ${env:NAME}; nil: os.Getenv

	URL          string            // the positional URL
	Method       string            // -m
	Headers      map[string]string // -H, one per entry
	Body         string            // the body as given (never read as @file)
	Name         string            // --name
	Duration     int               // -d, whole seconds
	Warmup       int               // --warmup, whole seconds
	NoWarmup     bool              // --warmup 0
	Timeout      int               // --timeout, whole seconds
	Rate         int               // --rate
	Concurrency  int               // -c
	Requests     int64             // -n
	Checks       []string          // --check, added to the file's
	SLO          string            // --slo, replaces the file's
	Steps        *models.Scenario  // replaces the file's scenario
	AllowPrivate bool              // --allow-private
}

// FileRun is a config file resolved the way brench run -f FILE resolves it:
// environments, vars, baseUrl, ${env:NAME}, duration strings, relative
// paths, CLI defaults and the flags above.
type FileRun struct {
	Config models.TestConfig
	// Limits are the default safety limits (not read from the
	// environment), with AllowPrivate from the options or the file.
	Limits models.Limits
	// Setup applies the file's data sets, TLS and connection settings and
	// the request count to an engine before it starts (nil: nothing to do).
	Setup func(*loadtest.Engine)
	// Notes are what brench run would print as notes.
	Notes []string
}

// LoadFileRun loads a run from a config file for the Go library. The engine
// limits are checked (loadtest.ValidateConfig) by the caller.
func LoadFileRun(fo FileRunOptions) (*FileRun, error) {
	if strings.TrimSpace(fo.Path) == "" {
		return nil, errors.New("no config file: give the path of a brench.yaml")
	}
	if fo.Path == "-" {
		return nil, errors.New("a config file path is needed (- reads stdin only on the command line)")
	}
	getenv := fo.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	o := runOptions{
		set:        map[string]bool{},
		info:       &configInfo{},
		configPath: fo.Path,
		envName:    fo.Env,
		envFile:    fo.EnvFile,
		url:        fo.URL,
		steps:      fo.Steps,
		limitsEnv:  func(string) string { return "" },
	}
	p, err := readProject(fo.Path)
	if err != nil {
		return nil, err
	}
	switch {
	case p != nil && fo.Benchmark == "":
		return nil, fmt.Errorf("%s holds %d benchmarks (%s): name one in Benchmark", fo.Path, len(p.names), strings.Join(p.names, ", "))
	case p != nil:
		if _, ok := p.entries[fo.Benchmark]; !ok {
			return nil, plainError(p.unknown(fo.Benchmark))
		}
		o.bench, o.project = fo.Benchmark, p
	case fo.Benchmark != "":
		if _, err := os.Stat(fo.Path); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("benchmark %s: %s has no benchmarks: section (leave Benchmark empty to run the file)", fo.Benchmark, fo.Path)
	}
	set := func(name string, on bool) {
		if on {
			o.set[name] = true
		}
	}
	o.method = fo.Method
	set("method", fo.Method != "")
	for k, v := range fo.Headers {
		o.headers = append(o.headers, k+": "+v)
	}
	o.name = fo.Name
	set("name", fo.Name != "")
	o.duration = seconds{n: fo.Duration}
	set("duration", fo.Duration > 0)
	o.warmup = seconds{n: fo.Warmup}
	set("warmup", fo.Warmup > 0 || fo.NoWarmup)
	o.timeout = seconds{n: fo.Timeout}
	set("timeout", fo.Timeout > 0)
	o.rate = fo.Rate
	set("rate", fo.Rate > 0)
	o.concurrency = fo.Concurrency
	set("concurrency", fo.Concurrency > 0)
	o.requests = int(fo.Requests)
	set("requests", fo.Requests > 0)
	o.checks = append(stringList(nil), fo.Checks...)
	set("check", len(fo.Checks) > 0)
	if strings.TrimSpace(fo.SLO) != "" {
		o.slo = stringList{fo.SLO}
		set("slo", true)
	}
	o.allowPrivate = fo.AllowPrivate

	cfg, limits, notes, err := o.testConfig(getenv)
	if err != nil {
		return nil, plainError(err)
	}
	if fo.Body != "" {
		cfg.Body = fo.Body
	}
	setup, err := o.engineSetup(cfg)
	if err != nil {
		return nil, plainError(err)
	}
	return &FileRun{Config: cfg, Limits: limits, Setup: setup, Notes: notes}, nil
}

// plainError drops the CLI's usage-error wrapper.
func plainError(err error) error {
	var ue usageError
	if errors.As(err, &ue) {
		return ue.err
	}
	return err
}
