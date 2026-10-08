package config

import (
	"flag"
	"os"
	"strconv"
	"time"

	"api-benchmark/internal/models"
)

// Config holds all server tunables. Env takes precedence, then flags, then defaults.
type Config struct {
	Host            string
	Port            string
	ShutdownTimeout time.Duration
	EnablePprof     bool
	CORSAllowOrigins string // "*" or comma-separated list
	StorePath       string // file for history persistence (empty = memory only)
	MaxHistory      int    // max runs to keep (default 1000)

	Limits models.Limits
}

// Default returns sane defaults matching README.
func Default() Config {
	return Config{
		Host:            "127.0.0.1",
		Port:            "8080",
		ShutdownTimeout: 10 * time.Second,
		EnablePprof:     false,
		CORSAllowOrigins: "*",
		StorePath:       "data/runs.json",
		MaxHistory:      1000,
		Limits:          models.DefaultLimits(),
	}
}

// LoadFromEnv builds Config from env vars. Flags can override afterwards via ApplyFlags.
func LoadFromEnv() Config {
	c := Default()
	c.Host = envOr("HOST", c.Host)
	c.Port = envOr("PORT", c.Port)
	c.ShutdownTimeout = envDuration("SHUTDOWN_TIMEOUT", c.ShutdownTimeout)
	c.EnablePprof = envBool("ENABLE_PPROF", c.EnablePprof)
	c.CORSAllowOrigins = envOr("CORS_ALLOW_ORIGINS", c.CORSAllowOrigins)
	c.StorePath = envOr("STORE_PATH", c.StorePath)
	c.MaxHistory = envInt("MAX_HISTORY", c.MaxHistory)

	c.Limits.MaxWorkers = envInt("MAX_WORKERS", c.Limits.MaxWorkers)
	c.Limits.MaxDurationSeconds = envInt("MAX_DURATION_SECONDS", c.Limits.MaxDurationSeconds)
	c.Limits.MaxRPS = envInt("MAX_REQUESTS_PER_SECOND", c.Limits.MaxRPS)
	c.Limits.MaxBodyBytes = envInt("MAX_BODY_BYTES", c.Limits.MaxBodyBytes)
	if v := envInt64("MAX_RESPONSE_BODY_BYTES", c.Limits.MaxResponseBodyBytes); v > 0 {
		c.Limits.MaxResponseBodyBytes = v
	}
	c.Limits.DefaultTimeoutSeconds = envInt("DEFAULT_TIMEOUT_SECONDS", c.Limits.DefaultTimeoutSeconds)
	c.Limits.AllowPrivate = envBool("ALLOW_PRIVATE", c.Limits.AllowPrivate)
	// also accept 1/true string
	if v := os.Getenv("ALLOW_PRIVATE"); v == "1" || v == "true" {
		c.Limits.AllowPrivate = true
	}
	return c
}

// ApplyFlags binds standard flags and returns Config with flag overrides.
// Call after LoadFromEnv; it parses flags once.
func ApplyFlags(c Config) Config {
	fs := flag.NewFlagSet(os.Args[0], flag.ContinueOnError)
	fs.StringVar(&c.Host, "host", c.Host, "listen host (env HOST)")
	fs.StringVar(&c.Port, "port", c.Port, "listen port (env PORT)")
	fs.DurationVar(&c.ShutdownTimeout, "shutdown-timeout", c.ShutdownTimeout, "graceful shutdown timeout")
	fs.BoolVar(&c.EnablePprof, "pprof", c.EnablePprof, "enable pprof on /debug/pprof (env ENABLE_PPROF)")
	fs.StringVar(&c.CORSAllowOrigins, "cors", c.CORSAllowOrigins, "CORS allow origins (env CORS_ALLOW_ORIGINS)")
	maxWorkers := fs.Int("max-workers", c.Limits.MaxWorkers, "max workers (env MAX_WORKERS)")
	maxDur := fs.Int("max-duration", c.Limits.MaxDurationSeconds, "max duration seconds (env MAX_DURATION_SECONDS)")
	maxRPS := fs.Int("max-rps", c.Limits.MaxRPS, "max RPS (env MAX_REQUESTS_PER_SECOND)")
	allowPrivate := fs.Bool("allow-private", c.Limits.AllowPrivate, "allow private IPs (env ALLOW_PRIVATE)")
	storePath := fs.String("store-path", c.StorePath, "history store path (env STORE_PATH)")
	maxHistory := fs.Int("max-history", c.MaxHistory, "max history runs (env MAX_HISTORY)")
	_ = fs.Parse(os.Args[1:])
	c.Limits.MaxWorkers = *maxWorkers
	c.Limits.MaxDurationSeconds = *maxDur
	c.Limits.MaxRPS = *maxRPS
	c.Limits.AllowPrivate = *allowPrivate
	c.StorePath = *storePath
	c.MaxHistory = *maxHistory
	return c
}

func envOr(k, fallback string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return fallback
}
func envInt(k string, fallback int) int {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}
func envInt64(k string, fallback int64) int64 {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
	}
	return fallback
}
func envBool(k string, fallback bool) bool {
	if v := os.Getenv(k); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return fallback
}
func envDuration(k string, fallback time.Duration) time.Duration {
	if v := os.Getenv(k); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
		if n, err := strconv.Atoi(v); err == nil {
			return time.Duration(n) * time.Second
		}
	}
	return fallback
}
