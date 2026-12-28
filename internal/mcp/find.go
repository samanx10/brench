package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/samanx10/brench/internal/envexpand"
	"github.com/samanx10/brench/internal/find"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/slo"
)

// findArgs is the find_rate input: brench find's flags plus the request
// fields of run_benchmark (no rate, duration, executor or stages: find
// sets them per step).
type findArgs struct {
	URL            string              `json:"url"`
	Name           string              `json:"name"`
	Method         string              `json:"method"`
	Headers        map[string]string   `json:"headers"`
	Body           string              `json:"body"`
	SLO            string              `json:"slo"`
	Start          int                 `json:"start"`
	Max            int                 `json:"max"`
	StepSeconds    int                 `json:"stepSeconds"`
	WarmupSeconds  *int                `json:"warmupSeconds"`
	Precision      float64             `json:"precision"`
	MaxSteps       int                 `json:"maxSteps"`
	MaxInFlight    int                 `json:"maxInFlight"`
	MaxDialsPerSec int                 `json:"maxDialsPerSec"`
	TimeoutSeconds int                 `json:"timeoutSeconds"`
	Arrival        string              `json:"arrival"`
	Scenario       *models.Scenario    `json:"scenario"`
	Data           *models.DataSource  `json:"data"`
	Check          []models.Check      `json:"check"`
	TLS            *mcpTLS             `json:"tls"`
	HTTP           *models.HTTPOptions `json:"http"`
	Connection     *mcpConnection      `json:"connection"`
	AllowPrivate   bool                `json:"allowPrivate"`
}

func (a findArgs) config() models.TestConfig {
	r := runArgs{Name: a.Name, URL: a.URL, Method: a.Method, Headers: a.Headers, Body: a.Body,
		MaxInFlight: a.MaxInFlight, MaxDialsPerSec: a.MaxDialsPerSec, TimeoutSeconds: a.TimeoutSeconds, Arrival: a.Arrival,
		Scenario: a.Scenario, Data: a.Data, Check: a.Check, TLS: a.TLS, HTTP: a.HTTP, Connection: a.Connection}
	return r.config()
}

func findSchema(l models.Limits) map[string]any {
	return obj(map[string]any{
		"url":     str("Target URL with scheme. Required unless scenario is given."),
		"name":    str("Free label."),
		"method":  map[string]any{"type": "string", "description": "HTTP method (default GET).", "enum": []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"}},
		"headers": map[string]any{"type": "object", "description": "Request headers. Auth headers are used but never returned.", "additionalProperties": map[string]any{"type": "string"}},
		"body":    str("Request body (never returned)."),
		"slo": str("Required: the objective every step must meet, like brench find --slo, e.g. \"p99<200ms,error-rate<1%\". " +
			"Latency (p50 p90 p95 p99 p999 avg min max), error-rate, success-rate and checks; rps, requests, failed and dropped are refused (find sets the rate and length of every step)."),
		"start":          integer(fmt.Sprintf("First rate in req/s (default %d). The rate doubles until a step fails, then the search halves the gap.", find.DefaultStart), 1, l.MaxRPS),
		"max":            integer(fmt.Sprintf("Highest rate tried (default %d, the server's rate limit).", l.MaxRPS), 1, l.MaxRPS),
		"stepSeconds":    integer(fmt.Sprintf("Measured seconds per step (default %d).", find.DefaultStepSeconds), 1, l.MaxDurationSeconds),
		"warmupSeconds":  integer(fmt.Sprintf("Load before each step, not measured (default %d).", find.DefaultWarmupSeconds), 0, l.MaxDurationSeconds),
		"precision":      number("Stop when (first fail - last pass) / last pass is within this, 0.01-0.5 (default 0.05)."),
		"maxSteps":       integer(fmt.Sprintf("Most steps (default %d).", find.DefaultMaxSteps), 3, 50),
		"maxInFlight":    integer(fmt.Sprintf("Cap on concurrent requests (default %d); arrivals beyond it are dropped and fail the step's rate.", find.DefaultMaxInFlight), 0, 0),
		"maxDialsPerSec": integer("New connections per second (default 0: on Windows a burst of 50, then 500/s, elsewhere no limit; -1: no limit).", -1, 0),
		"timeoutSeconds": integer(fmt.Sprintf("Per-request timeout (default %d).", max(1, l.DefaultTimeoutSeconds)), 1, 300),
		"arrival":        str("How arrivals are spaced in every step: \"uniform\" (default), \"poisson\" or \"burst:N\"."),
		"scenario":       map[string]any{"type": "object", "description": "Multi-step scenario, as in run_benchmark: each step's rate is iterations per second."},
		"data":           map[string]any{"type": "object", "description": "Inline test data, as in run_benchmark."},
		"check":          map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "Response checks, as in run_benchmark; gate on them with slo checks>99%."},
		"tls":            map[string]any{"type": "object", "description": "TLS options, as in run_benchmark: {insecure, sni, minVersion, caPem}."},
		"http":           map[string]any{"type": "object", "description": "{version: \"auto\"|\"1.1\"|\"2\"}, as in run_benchmark."},
		"connection":     map[string]any{"type": "object", "description": "Connection options, as in run_benchmark."},
		"allowPrivate":   allowPrivateProp,
	}, "slo")
}

// findRate is brench find over MCP: the same search, verdict and JSON
// (find.Result) as brench find -o json, with one progress notification per
// step.
func (s *Server) findRate(ctx context.Context, call *callContext, raw json.RawMessage) (toolResult, error) {
	var a findArgs
	if err := decodeArgs(raw, &a); err != nil {
		return toolResult{}, remoteOnlyHint(err)
	}
	cfg := a.config()
	limits := s.callLimits(a.AllowPrivate)
	if cfg.Scenario == nil && strings.TrimSpace(cfg.URL) == "" {
		return toolResult{}, argErrorf("url is required (or a scenario)")
	}
	checks, err := slo.Parse(a.SLO)
	if err != nil {
		return toolResult{}, argErrorf("slo: %v", err)
	}
	o := find.Options{Start: a.Start, Max: a.Max, Precision: a.Precision, MaxSteps: a.MaxSteps, SLO: checks}
	if o.Max == 0 {
		o.Max = limits.MaxRPS
	}
	if o.Max > limits.MaxRPS {
		return toolResult{}, argErrorf("max %d is over the rate limit of %d req/s", o.Max, limits.MaxRPS)
	}
	if err := o.Validate(); err != nil {
		return toolResult{}, argErrorf("%s", flagWords(err.Error()))
	}
	if cfg, err = find.StepConfig(cfg, o, a.StepSeconds); err != nil {
		return toolResult{}, argErrorf("%v", err)
	}
	if a.WarmupSeconds != nil {
		cfg.WarmupSeconds = *a.WarmupSeconds
	} else {
		cfg.WarmupSeconds = find.DefaultWarmupSeconds
	}
	if cfg.MaxInFlight == 0 {
		cfg.MaxInFlight = min(find.DefaultMaxInFlight, max(1, limits.MaxWorkers))
	}
	applyDefaults(&cfg, limits)
	if s.opts.Prepare != nil {
		s.opts.Prepare(&cfg)
	}
	if err := loadtest.CheckRemoteConfig(cfg); err != nil {
		return toolResult{}, argErrorf("%v", err)
	}
	shownURL := cfg.URL
	var rec *envexpand.Recorder // the filled-in values, hidden from errors
	if s.opts.EnvLookup != nil && envexpand.Uses(cfg) {
		if err := envexpand.CheckHosts(cfg, s.opts.EnvHosts, envHostsFlag); err != nil {
			return toolResult{}, argErrorf("%v", err)
		}
		rec = envexpand.Record(s.opts.EnvLookup)
		if err := envexpand.Config(&cfg, rec.Lookup); err != nil {
			return toolResult{}, argErrorf("%v", err)
		}
		limits.EnvHosts = s.opts.EnvHosts.String()
	}
	if err := loadtest.ValidateConfig(cfg, limits); err != nil {
		return toolResult{}, s.privateHint(rec.HideErr(err), a.AllowPrivate)
	}
	redact := func(r models.FinalResult) models.FinalResult {
		if s.opts.Redact != nil {
			r = s.opts.Redact(r)
		}
		return r
	}
	probe := find.EngineProbe(cfg, limits, nil, redact)
	res := find.Search(ctx, o, probe, func(st find.Step) {
		call.progress(float64(st.N), float64(o.MaxSteps), strings.TrimSpace(find.StepLine(st)))
	})
	res.URL = safeTarget(shownURL)
	if cfg.Scenario != nil && cfg.URL == "" {
		res.URL = "scenario (" + cfg.Scenario.Mode + ")"
	}
	res.StepSeconds, res.WarmupSec = cfg.DurationSeconds, cfg.WarmupSeconds
	res.Caveats = find.Caveats(res)
	if res.Environment != nil && (res.Environment.BrenchVersion == "" || res.Environment.BrenchVersion == "dev") {
		env := *res.Environment
		env.BrenchVersion = s.opts.Version
		res.Environment = &env
	}
	var b strings.Builder
	find.WriteText(&b, res, 100, true)
	text := strings.TrimSpace(b.String())
	if res.Status == find.StatusCancelled {
		text += "\nnote: the call was cancelled; the steps cover the part that ran"
	}
	return toolResult{Structured: res, Text: text, IsError: res.Status == find.StatusFailed && res.Sustains == 0}, nil
}

// flagWords turns find's CLI wording (--start, --max-steps) into the
// tool's field names.
func flagWords(s string) string {
	return strings.NewReplacer("--max-steps", "maxSteps", "--precision", "precision", "--start", "start", "--max", "max", "--slo", "slo").Replace(s)
}
