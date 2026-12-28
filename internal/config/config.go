// Package config holds the tunables for `brench serve` and the safety limits
// shared with `brench run`. Flags beat environment variables, which beat defaults.
package config

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/envexpand"
	"github.com/samanx10/brench/internal/flagx"
	"github.com/samanx10/brench/internal/hostlist"
	"github.com/samanx10/brench/internal/models"
)

// Config holds all server tunables.
type Config struct {
	Host             string
	Port             string
	ShutdownTimeout  time.Duration
	EnablePprof      bool
	CORSAllowOrigins string // "*" or comma-separated list
	// AllowedHosts, when set, lists the Host header names the server answers
	// to (comma-separated; "loopback" = localhost and loopback IPs, "*" =
	// any). Empty: loopback names on a loopback listener, any otherwise.
	AllowedHosts string
	StorePath    string // file for history persistence (empty = memory only)
	MaxHistory   int    // max runs to keep (default 1000)

	// ExpandEnv fills ${env:NAME} placeholders in configs submitted to the
	// API, but only for the names in EnvAllow (opt-in; default literal).
	ExpandEnv bool
	EnvAllow  []string
	// EnvHosts are the only hosts a filled-in config may send requests to
	// (--env-hosts); --expand-env needs it.
	EnvHosts *hostlist.List

	Limits models.Limits
}

// Default returns the documented defaults (README "brench serve").
func Default() Config {
	return Config{
		Host:             "127.0.0.1",
		Port:             "8080",
		ShutdownTimeout:  10 * time.Second,
		EnablePprof:      false,
		CORSAllowOrigins: "", // same origin only; "*" opts in to any
		StorePath:        "data/runs.json",
		MaxHistory:       1000,
		Limits:           models.DefaultLimits(),
	}
}

// LoadFromEnv builds Config from the process environment.
func LoadFromEnv() Config { return LoadFromEnvFunc(os.Getenv) }

// LoadFromEnvFunc builds Config from environment variables read through getenv.
// Unparseable values are ignored and the default is kept.
func LoadFromEnvFunc(getenv func(string) string) Config {
	e := env(getenv)
	c := Default()
	c.Host = e.str("HOST", c.Host)
	c.Port = e.str("PORT", c.Port)
	c.ShutdownTimeout = e.duration("SHUTDOWN_TIMEOUT", c.ShutdownTimeout)
	c.EnablePprof = e.bool("ENABLE_PPROF", c.EnablePprof)
	c.CORSAllowOrigins = e.str("CORS_ALLOW_ORIGINS", c.CORSAllowOrigins)
	c.AllowedHosts = e.str("ALLOWED_HOSTS", c.AllowedHosts)
	c.StorePath = e.str("STORE_PATH", c.StorePath)
	c.MaxHistory = e.int("MAX_HISTORY", c.MaxHistory)

	c.Limits.MaxWorkers = e.int("MAX_WORKERS", c.Limits.MaxWorkers)
	c.Limits.MaxDurationSeconds = e.int("MAX_DURATION_SECONDS", c.Limits.MaxDurationSeconds)
	c.Limits.MaxRPS = e.int("MAX_REQUESTS_PER_SECOND", c.Limits.MaxRPS)
	c.Limits.MaxBodyBytes = e.int("MAX_BODY_BYTES", c.Limits.MaxBodyBytes)
	if v := e.int64("MAX_RESPONSE_BODY_BYTES", c.Limits.MaxResponseBodyBytes); v > 0 {
		c.Limits.MaxResponseBodyBytes = v
	}
	c.Limits.DefaultTimeoutSeconds = e.int("DEFAULT_TIMEOUT_SECONDS", c.Limits.DefaultTimeoutSeconds)
	c.Limits.AllowPrivate = e.bool("ALLOW_PRIVATE", c.Limits.AllowPrivate)
	if e.bool("BRENCH_ALLOW_PRIVATE", false) { // the same, under brench's own prefix
		c.Limits.AllowPrivate = true
	}
	// this machine only: loopback targets, other private ranges stay blocked
	c.Limits.AllowLoopback = e.bool("ALLOW_LOOPBACK", c.Limits.AllowLoopback) || e.bool("BRENCH_ALLOW_LOOPBACK", false)
	return c
}

// ApplyFlags parses the `brench serve` flags in args on top of c (normally
// LoadFromEnv()), so a flag beats its environment variable. It returns
// flag.ErrHelp for -h/--help and an error for unknown flags or stray arguments.
func ApplyFlags(c Config, args []string) (Config, error) {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&c.Host, "host", c.Host, "listen host (env HOST)")
	fs.StringVar(&c.Port, "port", c.Port, "listen port (env PORT)")
	fs.DurationVar(&c.ShutdownTimeout, "shutdown-timeout", c.ShutdownTimeout, "graceful shutdown timeout")
	fs.BoolVar(&c.EnablePprof, "pprof", c.EnablePprof, "enable pprof on /debug/pprof (env ENABLE_PPROF)")
	fs.StringVar(&c.CORSAllowOrigins, "cors", c.CORSAllowOrigins, "CORS allow origins (env CORS_ALLOW_ORIGINS)")
	fs.StringVar(&c.AllowedHosts, "allowed-hosts", c.AllowedHosts, "Host names to answer to (env ALLOWED_HOSTS)")
	fs.IntVar(&c.Limits.MaxWorkers, "max-workers", c.Limits.MaxWorkers, "max workers (env MAX_WORKERS)")
	fs.IntVar(&c.Limits.MaxDurationSeconds, "max-duration", c.Limits.MaxDurationSeconds, "max duration seconds (env MAX_DURATION_SECONDS)")
	fs.IntVar(&c.Limits.MaxRPS, "max-rps", c.Limits.MaxRPS, "max RPS (env MAX_REQUESTS_PER_SECOND)")
	fs.BoolVar(&c.Limits.AllowPrivate, "allow-private", c.Limits.AllowPrivate, "allow private IPs (env ALLOW_PRIVATE)")
	fs.BoolVar(&c.Limits.AllowLoopback, "allow-loopback", c.Limits.AllowLoopback, "allow loopback targets only (env ALLOW_LOOPBACK)")
	fs.StringVar(&c.StorePath, "store-path", c.StorePath, "history store path (env STORE_PATH)")
	fs.StringVar(&c.StorePath, "history", c.StorePath, "same as --store-path, the name brench run and brench history use")
	fs.IntVar(&c.MaxHistory, "max-history", c.MaxHistory, "max history runs (env MAX_HISTORY)")
	fs.BoolVar(&c.ExpandEnv, "expand-env", c.ExpandEnv, "fill ${env:NAME} in submitted configs, for --env-allow names only")
	envAllow := strings.Join(c.EnvAllow, ",")
	fs.StringVar(&envAllow, "env-allow", envAllow, "comma-separated variable names --expand-env may read")
	envHosts := c.EnvHosts.String()
	fs.StringVar(&envHosts, "env-hosts", envHosts, "comma-separated hosts filled-in configs may be sent to")
	if err := fs.Parse(args); err != nil {
		return c, flagx.Explain(err, fs)
	}
	if fs.NArg() > 0 {
		return c, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	allow, err := envexpand.ParseAllow(envAllow)
	if err != nil {
		return c, fmt.Errorf("--env-allow: %v", err)
	}
	c.EnvAllow = allow
	hosts, err := hostlist.Parse(envHosts)
	if err != nil {
		return c, fmt.Errorf("--env-hosts: %v", err)
	}
	c.EnvHosts = hosts
	switch {
	case c.ExpandEnv && len(c.EnvAllow) == 0:
		return c, fmt.Errorf("--expand-env needs --env-allow NAME[,NAME2]: list the variables a caller may use, so a remote caller cannot read the rest of the environment")
	case c.ExpandEnv && c.EnvHosts.Len() == 0:
		return c, fmt.Errorf("--expand-env needs --env-hosts HOST[,HOST2]: list the hosts the values may be sent to, for example --env-hosts api.example.com,*.staging.example.com, so a caller cannot send them to a host of its choosing")
	case !c.ExpandEnv && len(c.EnvAllow) > 0:
		return c, fmt.Errorf("--env-allow has no effect without --expand-env")
	case !c.ExpandEnv && c.EnvHosts.Len() > 0:
		return c, fmt.Errorf("--env-hosts has no effect without --expand-env")
	}
	return c, nil
}

type env func(string) string

func (e env) str(k, fallback string) string {
	if v := e(k); v != "" {
		return v
	}
	return fallback
}

func (e env) int(k string, fallback int) int {
	if n, err := strconv.Atoi(e(k)); err == nil {
		return n
	}
	return fallback
}

func (e env) int64(k string, fallback int64) int64 {
	if n, err := strconv.ParseInt(e(k), 10, 64); err == nil {
		return n
	}
	return fallback
}

func (e env) bool(k string, fallback bool) bool {
	if b, err := strconv.ParseBool(e(k)); err == nil {
		return b
	}
	return fallback
}

func (e env) duration(k string, fallback time.Duration) time.Duration {
	v := e(k)
	if d, err := time.ParseDuration(v); err == nil {
		return d
	}
	if n, err := strconv.Atoi(v); err == nil {
		return time.Duration(n) * time.Second
	}
	return fallback
}
