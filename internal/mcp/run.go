package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/envexpand"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/slo"
	"github.com/samanx10/brench/internal/store"
)

func bytesReader(b []byte) *bytes.Reader { return bytes.NewReader(b) }

// runArgs is the run_benchmark input. Field names match models.TestConfig so a
// brench JSON config can be pasted as-is.
type runArgs struct {
	Name              string              `json:"name"`
	URL               string              `json:"url"`
	Method            string              `json:"method"`
	Headers           map[string]string   `json:"headers"`
	Body              string              `json:"body"`
	DurationSeconds   int                 `json:"durationSeconds"`
	Workers           int                 `json:"workers"`
	RequestsPerSecond int                 `json:"requestsPerSecond"`
	RampUpSeconds     int                 `json:"rampUpSeconds"`
	TimeoutSeconds    int                 `json:"timeoutSeconds"`
	Executor          string              `json:"executor"`
	MaxInFlight       int                 `json:"maxInFlight"`
	MaxDialsPerSec    int                 `json:"maxDialsPerSec"`
	WarmupSeconds     int                 `json:"warmupSeconds"`
	Arrival           string              `json:"arrival"`
	ArrivalSeed       uint64              `json:"arrivalSeed"`
	Trace             bool                `json:"trace"`
	TraceURL          string              `json:"traceUrl"`
	Assertions        *models.Assertions  `json:"assertions"`
	SLO               string              `json:"slo"`
	AbortOnFail       bool                `json:"abortOnFail"`
	AbortAfterSeconds *int                `json:"abortAfterSeconds"`
	Scenario          *models.Scenario    `json:"scenario"`
	Data              *models.DataSource  `json:"data"`
	Check             []models.Check      `json:"check"`
	TLS               *mcpTLS             `json:"tls"`
	HTTP              *models.HTTPOptions `json:"http"`
	Connection        *mcpConnection      `json:"connection"`
	AllowPrivate      bool                `json:"allowPrivate"`
	IncludeHistogram  bool                `json:"includeHistogram"`
	IncludeIntervals  bool                `json:"includeIntervals"`
	Save              *bool               `json:"save"`
}

// mcpTLS and mcpConnection are the parts of models.TLSOptions and
// models.ConnectionOptions an MCP call may set: no file paths (the strict
// decoder refuses those fields; see remoteOnlyHint). A proxy URL is taken
// (the engine's proxy guard keeps the private-address rule); "env" is
// refused by loadtest.CheckRemoteConfig.
type mcpTLS struct {
	Insecure   bool   `json:"insecure"`
	SNI        string `json:"sni"`
	MinVersion string `json:"minVersion"`
	CAPEM      string `json:"caPem"`
}

type mcpConnection struct {
	Resolve          []string `json:"resolve"`
	ConnectTo        []string `json:"connectTo"`
	ConnectTimeoutMs int      `json:"connectTimeoutMs"`
	MaxConns         int      `json:"maxConns"`
	DisableKeepAlive bool     `json:"disableKeepAlive"`
	Proxy            string   `json:"proxy"`
}

func (a runArgs) config() models.TestConfig {
	c := models.TestConfig{
		Name: a.Name, URL: a.URL, Method: a.Method, Headers: a.Headers, Body: a.Body,
		DurationSeconds: a.DurationSeconds, Workers: a.Workers, RequestsPerSecond: a.RequestsPerSecond,
		RampUpSeconds: a.RampUpSeconds, TimeoutSeconds: a.TimeoutSeconds, Executor: a.Executor,
		MaxInFlight: a.MaxInFlight, MaxDialsPerSec: a.MaxDialsPerSec, WarmupSeconds: a.WarmupSeconds, Assertions: a.Assertions, Scenario: a.Scenario,
		HTTP: a.HTTP, Data: a.Data, Check: a.Check,
		Arrival: a.Arrival, ArrivalSeed: a.ArrivalSeed, Trace: a.Trace, TraceURL: a.TraceURL,
		SLO: a.SLO, AbortOnFail: a.AbortOnFail,
	}
	if t := a.TLS; t != nil {
		c.TLS = &models.TLSOptions{Insecure: t.Insecure, SNI: t.SNI, MinVersion: t.MinVersion, CAPEM: t.CAPEM}
	}
	if n := a.Connection; n != nil {
		c.Connection = &models.ConnectionOptions{Resolve: n.Resolve, ConnectTo: n.ConnectTo,
			ConnectTimeoutMs: n.ConnectTimeoutMs, MaxConns: n.MaxConns, DisableKeepAlive: n.DisableKeepAlive, Proxy: n.Proxy}
	}
	return c
}

// remoteOnlyHint explains a decode error on a local-only client option.
func remoteOnlyHint(err error) error {
	msg := err.Error()
	for _, f := range []string{"caFile", "certFile", "keyFile"} {
		if strings.Contains(msg, `unknown field "`+f+`"`) {
			return argErrorf("%v: %s is local-only (it names a file on this machine), so MCP calls cannot set it; give a CA inline as tls.caPem, or run brench run locally", err, f)
		}
	}
	return err
}

// callLimits applies the two-key rule for private targets (loopback too:
// ALLOW_LOOPBACK in brench mcp's environment is the server's key, the
// call's "allowPrivate" the other) and the MCP duration cap.
func (s *Server) callLimits(allowPrivate bool) models.Limits {
	l := s.opts.Limits
	l.AllowPrivate = s.opts.Limits.AllowPrivate && allowPrivate
	l.AllowLoopback = s.opts.Limits.AllowLoopback && allowPrivate
	if l.MaxDurationSeconds <= 0 || l.MaxDurationSeconds > s.opts.MaxDurationSeconds {
		l.MaxDurationSeconds = s.opts.MaxDurationSeconds
	}
	return l
}

// privateHint explains why a private target was refused and which key is missing.
func (s *Server) privateHint(err error, asked bool) error {
	msg := strings.ToLower(err.Error())
	if !strings.Contains(msg, "private") && !strings.Contains(msg, "localhost") && !strings.Contains(msg, "loopback") {
		return err
	}
	server := s.opts.Limits.AllowPrivate || (s.opts.Limits.AllowLoopback && loadtest.AllowFlag(err) == "--allow-loopback")
	// The engine's refusal names brench run's and serve's switches; brench
	// mcp has no --allow-loopback flag, only ALLOW_LOOPBACK in its environment.
	if strings.Contains(err.Error(), loadtest.LoopbackHint) {
		err = mcpHintError{err}
	}
	switch {
	case !server:
		return fmt.Errorf("%w (this MCP server was started without --allow-private, so private and loopback targets are blocked; the user must restart it with `brench mcp --allow-private`)", err)
	case !asked:
		return fmt.Errorf("%w (set \"allowPrivate\": true in the call if the user owns this target)", err)
	}
	return err
}

// mcpHintError is a private-target refusal whose loopback hint names what
// brench mcp takes (ALLOW_LOOPBACK in its environment), not a flag it lacks.
type mcpHintError struct{ err error }

const mcpLoopbackHint = "; to allow only this machine, start brench mcp with ALLOW_LOOPBACK=true in its environment"

func (e mcpHintError) Error() string {
	return strings.Replace(e.err.Error(), loadtest.LoopbackHint, mcpLoopbackHint, 1)
}

func (e mcpHintError) Unwrap() error { return e.err }

// envHostsFlag names the setting in refusals.
const envHostsFlag = "brench mcp --env-hosts"

func (s *Server) runBenchmark(ctx context.Context, call *callContext, raw json.RawMessage) (toolResult, error) {
	var a runArgs
	if err := decodeArgs(raw, &a); err != nil {
		return toolResult{}, remoteOnlyHint(err)
	}
	cfg := a.config()
	limits := s.callLimits(a.AllowPrivate)
	if cfg.Scenario == nil && strings.TrimSpace(cfg.URL) == "" {
		return toolResult{}, argErrorf("url is required (or a scenario)")
	}
	if err := a.applySLO(&cfg); err != nil {
		return toolResult{}, err
	}
	applyDefaults(&cfg, limits)
	if s.opts.Prepare != nil {
		s.opts.Prepare(&cfg)
	}
	if err := loadtest.CheckRemoteConfig(cfg); err != nil {
		return toolResult{}, argErrorf("%v", err)
	}
	var shown *envexpand.Text   // placeholders to put back into the result
	var rec *envexpand.Recorder // the filled-in values, hidden from errors
	if s.opts.EnvLookup != nil && envexpand.Uses(cfg) {
		if err := envexpand.CheckHosts(cfg, s.opts.EnvHosts, envHostsFlag); err != nil {
			return toolResult{}, argErrorf("%v", err)
		}
		t := envexpand.Save(cfg)
		rec = envexpand.Record(s.opts.EnvLookup)
		if err := envexpand.Config(&cfg, rec.Lookup); err != nil {
			return toolResult{}, argErrorf("%v", err)
		}
		shown = &t
		limits.EnvHosts = s.opts.EnvHosts.String()
	}
	if err := loadtest.ValidateConfig(cfg, limits); err != nil {
		return toolResult{}, s.privateHint(rec.HideErr(err), a.AllowPrivate)
	}

	id := fmt.Sprintf("mcp-%d", time.Now().UnixNano())
	eng := loadtest.NewEngine(id, cfg, limits)
	if err := eng.Start(context.WithoutCancel(ctx)); err != nil {
		return toolResult{}, fmt.Errorf("run failed to start: %w", err)
	}
	total := float64(cfg.WarmupSeconds + cfg.DurationSeconds)
	start := time.Now()
	done := make(chan struct{})
	go func() { eng.Wait(); close(done) }()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	cancelled := false
wait:
	for {
		select {
		case <-done:
			break wait
		case <-ctx.Done():
			if !cancelled {
				cancelled = true
				go eng.Stop()
			}
		case <-tick.C:
			snap := eng.MetricsSnapshot()
			call.progress(min(time.Since(start).Seconds(), total), total,
				fmt.Sprintf("%s: %d requests, p99 %.1f ms", snap.Phase, snap.TotalRequests, snap.P99LatencyMs))
		}
	}

	res := eng.FinalResult()
	if shown != nil {
		res.Test.Config = shown.Restore(res.Test.Config)
	}
	if res.Environment != nil && (res.Environment.BrenchVersion == "" || res.Environment.BrenchVersion == "dev") {
		res.Environment.BrenchVersion = s.opts.Version
	}
	if s.opts.Redact != nil {
		res = s.opts.Redact(res)
	}

	sum := summarize(res, a.IncludeHistogram, a.IncludeIntervals)
	sum.Findings = ExplainWith(toolWords(res), s.history()).Findings
	if a.Save == nil || *a.Save {
		if err := s.withStore(func(st *store.FileStore) error { return st.Save(res) }); err != nil {
			sum.Notes = append(sum.Notes, "could not save to history: "+err.Error())
		} else {
			sum.Saved = true
		}
	}
	if s.opts.ReportDir != "" {
		if p, err := writeReport(s.opts.ReportDir, res); err != nil {
			sum.Notes = append(sum.Notes, "could not write report file: "+err.Error())
		} else {
			sum.ReportPath = p
		}
	}
	if cancelled {
		sum.Notes = append(sum.Notes, "the call was cancelled; numbers cover the part that ran")
	}
	return toolResult{Structured: sum, Text: sum.text(), IsError: res.Test.Status == models.StatusFailed}, nil
}

// applySLO checks slo, abortOnFail and abortAfterSeconds with brench run's
// rules (--slo, --abort-on-fail, --abort-after): the slo is stored in
// canonical form, abortAfterSeconds implies abortOnFail (0 judges from the
// first second), and stopping early needs an slo to judge.
func (a runArgs) applySLO(cfg *models.TestConfig) error {
	if a.AbortAfterSeconds != nil {
		if *a.AbortAfterSeconds < 0 {
			return argErrorf("abortAfterSeconds must be 0 or more")
		}
		cfg.AbortOnFail = true
		cfg.AbortAfterSeconds = max(*a.AbortAfterSeconds, 1)
	}
	if strings.TrimSpace(a.SLO) == "" {
		cfg.SLO = ""
		if cfg.AbortOnFail {
			return argErrorf("abortOnFail stops a run on a failed slo check: give the checks in slo, for example \"slo\": \"p99<300ms,error-rate<1%%\"")
		}
		return nil
	}
	checks, err := slo.Parse(a.SLO)
	if err != nil {
		return argErrorf("slo: %v", err)
	}
	cfg.SLO = slo.Spec(checks)
	return nil
}

// applyDefaults fills what the CLI flags would: GET, 10 s, 10 workers, the
// default timeout. Rate-only configs get workers from the engine (maxInFlight).
func applyDefaults(c *models.TestConfig, l models.Limits) {
	if c.Method == "" {
		c.Method = "GET"
	}
	if c.DurationSeconds <= 0 {
		c.DurationSeconds = 10
	}
	if c.Workers <= 0 {
		c.Workers = 10
		// Same rule as the CLI: a rate-only run must not be capped at 10 in flight.
		if executorOf(*c) == models.ExecutorConstantRate && c.MaxInFlight == 0 {
			c.MaxInFlight = min(1000, max(1, l.MaxWorkers))
		}
	}
	if c.TimeoutSeconds <= 0 {
		c.TimeoutSeconds = l.DefaultTimeoutSeconds
		if c.TimeoutSeconds <= 0 {
			c.TimeoutSeconds = 10
		}
	}
	if c.Headers == nil {
		c.Headers = map[string]string{}
	}
}

func writeReport(dir string, r models.FinalResult) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	p := filepath.Join(dir, "brench-"+r.Test.ID+".json")
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return "", err
	}
	// 0600 like the run history (a report names the target and settings)
	if err := os.WriteFile(p, append(b, '\n'), 0o600); err != nil {
		return "", err
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return p, nil
	}
	return abs, nil
}

// Summary is the concise result an agent gets back. Full detail lives in the
// report file and the store (get_run).
type Summary struct {
	ID          string                   `json:"id"`
	Name        string                   `json:"name,omitempty"`
	Status      string                   `json:"status"`
	Error       string                   `json:"error,omitempty"`
	Target      string                   `json:"target"`
	Method      string                   `json:"method"`
	Executor    string                   `json:"executor"`
	DurationSec float64                  `json:"durationSec"`
	WarmupSec   float64                  `json:"warmupSec,omitempty"`
	Requests    int64                    `json:"requests"`
	Failed      int64                    `json:"failed"`
	SuccessRate float64                  `json:"successRatePct"`
	Throughput  float64                  `json:"throughputRps"`
	TargetRPS   float64                  `json:"targetRps,omitempty"`
	LatencyMs   latencyBrief             `json:"latencyMs"`
	ServiceMs   *latencyBrief            `json:"serviceTimeMs,omitempty"`
	Omission    *omissionBrief           `json:"omission,omitempty"`
	StatusCodes map[string]int64         `json:"statusCodes"`
	TopErrors   []countedError           `json:"topErrors,omitempty"`
	Assertions  *assertionsBrief         `json:"assertions,omitempty"`
	SLO         *sloBrief                `json:"slo,omitempty"`
	Aborted     *models.AbortInfo        `json:"aborted,omitempty"`
	Steps       []stepBrief              `json:"steps,omitempty"`
	Checks      []models.CheckStat       `json:"checks,omitempty"`
	Data        []models.DataReport      `json:"data,omitempty"`
	Findings    []string                 `json:"findings"`
	Histogram   []models.HistogramBucket `json:"histogram,omitempty"`
	Intervals   []models.IntervalStat    `json:"intervals,omitempty"`
	ReportPath  string                   `json:"reportPath,omitempty"`
	Saved       bool                     `json:"savedToHistory"`
	Notes       []string                 `json:"notes,omitempty"`
}

type latencyBrief struct {
	Count int64   `json:"count"`
	P50   float64 `json:"p50"`
	P90   float64 `json:"p90"`
	P95   float64 `json:"p95"`
	P99   float64 `json:"p99"`
	P999  float64 `json:"p999"`
	Max   float64 `json:"max"`
	Avg   float64 `json:"avg"`
}

type omissionBrief struct {
	Corrected         bool    `json:"corrected"`
	ServiceP99Ms      float64 `json:"serviceP99Ms"`
	CorrectedP99Ms    float64 `json:"correctedP99Ms"`
	HiddenP99Ms       float64 `json:"hiddenP99Ms"`
	DroppedIterations int64   `json:"droppedIterations"`
	Verdict           string  `json:"verdict"`
}

type countedError struct {
	Error string `json:"error"`
	Count int64  `json:"count"`
}

type assertionsBrief struct {
	Passed   bool     `json:"passed"`
	Failures []string `json:"failures,omitempty"`
}

// sloBrief is the slo outcome: pass, and one plain line per check
// ("p99 was 412 ms (want < 300 ms)").
type sloBrief struct {
	Spec   string   `json:"spec"`
	Pass   bool     `json:"pass"`
	Checks []string `json:"checks"`
}

type stepBrief struct {
	Name     string  `json:"name"`
	Requests int64   `json:"requests"`
	Failed   int64   `json:"failed"`
	P50Ms    float64 `json:"p50Ms"`
	P99Ms    float64 `json:"p99Ms"`
}

func brief(l models.LatencyStats) latencyBrief {
	return latencyBrief{Count: l.Count, P50: r2(l.P50), P90: r2(l.P90), P95: r2(l.P95), P99: r2(l.P99), P999: r2(l.P999), Max: r2(l.Max), Avg: r2(l.Avg)}
}

func r2(v float64) float64 { return float64(int64(v*100+0.5)) / 100 }

// safeTarget drops query strings and userinfo: they often carry tokens.
func safeTarget(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	u.User = nil
	if u.RawQuery != "" {
		u.RawQuery = "…"
	}
	u.Fragment = ""
	return u.String()
}

func executorOf(c models.TestConfig) string {
	if c.Executor != "" {
		return c.Executor
	}
	if c.RequestsPerSecond > 0 {
		return models.ExecutorConstantRate
	}
	return models.ExecutorClosed
}

// toolWords is r as a tool caller reads it: the engine's abort reason
// names the CLI flag (--abort-on-fail), the caller set abortOnFail. The
// findings quote the reason, so they read it from here too.
func toolWords(r models.FinalResult) models.FinalResult {
	if a := r.Aborted; a != nil {
		c := *a
		c.Reason = strings.ReplaceAll(c.Reason, "--abort-on-fail", "abortOnFail")
		r.Aborted = &c
	}
	return r
}

func summarize(r models.FinalResult, hist, intervals bool) Summary {
	r = toolWords(r)
	c := r.Test.Config
	s := Summary{
		ID: r.Test.ID, Name: c.Name, Status: r.Test.Status, Error: r.Test.Error,
		Target: safeTarget(c.URL), Method: c.Method, Executor: executorOf(c),
		DurationSec: r2(r.DurationSec), WarmupSec: r2(r.WarmupSec),
		Requests: r.Metrics.TotalRequests, Failed: r.Metrics.FailedRequests,
		SuccessRate: r2(r.SuccessRate), Throughput: r2(r.Throughput), TargetRPS: r.TargetRPS,
		LatencyMs: brief(r.Latency), StatusCodes: map[string]int64{},
	}
	if c.Scenario != nil && c.URL == "" {
		s.Target = "scenario (" + c.Scenario.Mode + ")"
	}
	if r.ServiceTime != nil {
		b := brief(*r.ServiceTime)
		s.ServiceMs = &b
	}
	if o := r.Omission; o != nil {
		s.Omission = &omissionBrief{Corrected: o.Corrected, ServiceP99Ms: r2(o.ServiceP99Ms), CorrectedP99Ms: r2(o.CorrectedP99Ms),
			HiddenP99Ms: r2(o.HiddenP99Ms), DroppedIterations: o.DroppedIterations, Verdict: o.Verdict}
	}
	for code, n := range r.StatusCodes {
		k := fmt.Sprint(code)
		if code == 0 {
			k = "network-error"
		}
		s.StatusCodes[k] = n
	}
	for e, n := range r.Errors {
		s.TopErrors = append(s.TopErrors, countedError{e, n})
	}
	sort.Slice(s.TopErrors, func(i, j int) bool { return s.TopErrors[i].Count > s.TopErrors[j].Count })
	if len(s.TopErrors) > 5 {
		s.TopErrors = s.TopErrors[:5]
	}
	if a := r.Assertions; a != nil {
		s.Assertions = &assertionsBrief{Passed: a.Passed, Failures: a.Failures}
	}
	if o := r.SLO; o != nil {
		b := &sloBrief{Spec: o.Spec, Pass: o.Pass, Checks: []string{}}
		for _, c := range o.Checks {
			mark := "ok: "
			if !c.Pass {
				mark = "miss: "
			}
			b.Checks = append(b.Checks, mark+slo.Describe(c))
		}
		s.SLO = b
	}
	s.Aborted = r.Aborted
	for _, st := range r.Steps {
		s.Steps = append(s.Steps, stepBrief{st.Name, st.Requests, st.Failed, r2(st.Latency.P50), r2(st.Latency.P99)})
	}
	s.Checks, s.Data = r.Checks, r.Data
	s.Findings = Explain(r).Findings
	if hist {
		s.Histogram = r.Histogram
	}
	if intervals {
		s.Intervals = r.Intervals
	}
	return s
}

func (s Summary) text() string {
	var b strings.Builder
	status := s.Status
	if s.Aborted != nil {
		status = "stopped early by abortOnFail" // the engine's status is cancelled
	}
	fmt.Fprintf(&b, "%s %s %s (%s, %.0fs measured): %s\n", s.ID, s.Method, s.Target, s.Executor, s.DurationSec, status)
	if s.Error != "" {
		fmt.Fprintf(&b, "error: %s\n", s.Error)
	}
	fmt.Fprintf(&b, "requests %d, failed %d, success %.2f%%, throughput %.1f req/s\n", s.Requests, s.Failed, s.SuccessRate, s.Throughput)
	l := s.LatencyMs
	fmt.Fprintf(&b, "latency ms: p50 %.2f  p90 %.2f  p99 %.2f  p99.9 %.2f  max %.2f\n", l.P50, l.P90, l.P99, l.P999, l.Max)
	for _, c := range s.Checks {
		fmt.Fprintf(&b, "check %s: %d passed, %d failed\n", strings.TrimSpace(c.Step+" "+c.Name), c.Passes, c.Fails)
	}
	for _, d := range s.Data {
		if d.Note != "" {
			fmt.Fprintf(&b, "data: %s\n", d.Note)
		}
	}
	if s.Aborted != nil && s.Aborted.Reason != "" {
		fmt.Fprintf(&b, "%s\n", s.Aborted.Reason)
	}
	if o := s.SLO; o != nil {
		verdict := "met"
		if !o.Pass {
			verdict = "missed"
		}
		fmt.Fprintf(&b, "slo %s: %s\n", verdict, o.Spec)
		for _, c := range o.Checks {
			fmt.Fprintf(&b, "  %s\n", c)
		}
	}
	if s.Omission != nil && s.Omission.Verdict != "" {
		fmt.Fprintf(&b, "omission: %s\n", s.Omission.Verdict)
	}
	for _, f := range s.Findings {
		fmt.Fprintf(&b, "- %s\n", f)
	}
	if s.ReportPath != "" {
		fmt.Fprintf(&b, "full report: %s\n", s.ReportPath)
	}
	for _, n := range s.Notes {
		fmt.Fprintf(&b, "note: %s\n", n)
	}
	return strings.TrimRight(b.String(), "\n")
}
