package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/samanx10/brench/internal/insights"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// runPlan is what --dry-run prints: the run as it would start, every
// default filled in, secrets hidden, nothing sent.
type runPlan struct {
	DryRun       bool               `json:"dryRun"`
	Config       string             `json:"config,omitempty"`
	Environment  string             `json:"environment,omitempty"`
	Environments []string           `json:"environments,omitempty"`
	EnvFile      string             `json:"envFile,omitempty"`
	BaseURL      string             `json:"baseUrl,omitempty"`
	Vars         map[string]string  `json:"vars,omitempty"`
	Protocol     string             `json:"protocol"`
	Executor     string             `json:"executor"`
	Load         string             `json:"load"`
	AllowPrivate bool               `json:"allowPrivate"`
	Requests     []planRequest      `json:"requests"`
	Mode         string             `json:"scenarioMode,omitempty"`
	Data         []string           `json:"data,omitempty"`
	Checks       []string           `json:"checks,omitempty"`
	SLO          string             `json:"slo,omitempty"`
	Assertions   *models.Assertions `json:"assertions,omitempty"`
	Outputs      []string           `json:"outputs,omitempty"`
	Notes        []string           `json:"notes,omitempty"`
	// Resolved is the full config the engine would get (redacted).
	Resolved models.TestConfig `json:"resolved"`
}

// planRequest is one request shape: the URL, or one scenario step.
type planRequest struct {
	Name    string            `json:"name,omitempty"`
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    string            `json:"body,omitempty"`
	Weight  int               `json:"weight,omitempty"`
	Extract []string          `json:"extract,omitempty"`
	Checks  int               `json:"checks,omitempty"`
	ThinkMs int               `json:"thinkTimeMs,omitempty"`
}

// hider replaces the values of ${env:NAME} placeholders with the
// placeholder, so nothing read from the environment is printed.
type hider struct{ pairs []string }

func newHider(secrets map[string]string) hider {
	names := make([]string, 0, len(secrets))
	for n, v := range secrets {
		if len(v) >= 3 { // too short to hide without mangling other text
			names = append(names, n)
		}
	}
	// Longest value first, so a value inside another is not half replaced.
	sort.Slice(names, func(i, j int) bool { return len(secrets[names[i]]) > len(secrets[names[j]]) })
	var h hider
	for _, n := range names {
		h.pairs = append(h.pairs, secrets[n], "${env:"+n+"}")
	}
	return h
}

func (h hider) hide(s string) string {
	if len(h.pairs) == 0 || s == "" {
		return s
	}
	return strings.NewReplacer(h.pairs...).Replace(s)
}

func (h hider) headers(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		if sensitiveHeader(k) {
			v = redacted
		}
		out[k] = h.hide(v)
	}
	return out
}

// bodyPreview is the first part of a body, secrets hidden.
func (h hider) bodyPreview(b string, max int) string {
	if b == "" {
		return ""
	}
	s := h.hide(b)
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + fmt.Sprintf("… (%d bytes)", len(b))
}

// buildPlan describes cfg as the run would start it.
func buildPlan(o runOptions, cfg models.TestConfig, limits models.Limits, targets []outputTarget, notes []string) runPlan {
	info := o.info
	if info == nil {
		info = &configInfo{}
	}
	h := newHider(info.secrets)
	p := runPlan{
		DryRun: true, Config: info.path, Environment: info.env, Environments: info.envs, EnvFile: info.envFile,
		BaseURL: h.hide(info.baseURL), Protocol: cfg.Protocol, Executor: effectiveExecutor(cfg),
		AllowPrivate: limits.AllowPrivate, SLO: cfg.SLO, Assertions: cfg.Assertions, Notes: notes,
	}
	if p.Protocol == "" {
		p.Protocol = models.ProtocolHTTP
	}
	if len(info.vars) > 0 {
		p.Vars = map[string]string{}
		for _, v := range info.vars {
			val := h.hide(v.value)
			if len(v.env) > 0 && val == v.value {
				val = "(from ${env:" + strings.Join(v.env, "}, ${env:") + "})"
			}
			p.Vars[v.name] = val
		}
	}
	p.Load = loadSummary(o, cfg)
	if cfg.Scenario != nil && len(cfg.Scenario.Steps) > 0 {
		p.Mode = cfg.Scenario.Mode
		if p.Mode == "" {
			p.Mode = models.ScenarioWeighted
		}
		for _, st := range cfg.Scenario.Steps {
			r := planRequest{Name: st.Name, Method: st.Method, URL: h.hide(loadtest.RedactURL(st.URL)), Headers: h.headers(mergeHeaders(cfg.Headers, st.Headers)),
				Body: h.bodyPreview(st.Body, 120), Checks: len(cfg.Check) + len(st.Check), ThinkMs: st.ThinkTimeMs}
			if p.Mode == models.ScenarioWeighted {
				r.Weight = st.Weight
			}
			for n, from := range st.Extract {
				r.Extract = append(r.Extract, n+" <- "+from)
			}
			sort.Strings(r.Extract)
			p.Requests = append(p.Requests, r)
		}
	} else {
		p.Requests = []planRequest{{Method: cfg.Method, URL: h.hide(loadtest.RedactURL(cfg.URL)), Headers: h.headers(cfg.Headers), Body: h.bodyPreview(cfg.Body, 120), Checks: len(cfg.Check)}}
		if cfg.Protocol == models.ProtocolGRPC && cfg.GRPC != nil {
			p.Requests[0].Method = cfg.GRPC.Method
			p.Requests[0].Body = h.bodyPreview(cfg.GRPC.Data, 120)
		}
		if cfg.Protocol == models.ProtocolWebSocket && cfg.WebSocket != nil {
			p.Requests[0].Method = "websocket " + cfg.WebSocket.Mode
			p.Requests[0].Body = h.bodyPreview(cfg.WebSocket.Message, 120)
		}
	}
	if sets, err := loadtest.LoadDataSets(cfg); err == nil {
		add := func(d *models.DataSource, at string) {
			if d == nil {
				return
			}
			rows, cols := len(d.Rows), []string{}
			if d.File != "" && sets[d.File] != nil {
				rows, cols = sets[d.File].Len(), sets[d.File].Columns()
			} else if len(d.Rows) > 0 {
				for c := range d.Rows[0] {
					cols = append(cols, c)
				}
				sort.Strings(cols)
			}
			mode := d.Mode
			if mode == "" {
				mode = models.DataSequential
			}
			p.Data = append(p.Data, fmt.Sprintf("%s%s: %d rows, columns %s, %s", at, d.Label(), rows, strings.Join(cols, ","), mode))
		}
		add(cfg.Data, "")
		if cfg.Scenario != nil {
			for i, st := range cfg.Scenario.Steps {
				add(st.Data, fmt.Sprintf("step %d: ", i+1))
			}
		}
	}
	if sh, err := loadtest.RunShape(cfg); err == nil {
		for _, c := range sh.Checks {
			n := c.Name
			if c.Step != "" {
				n = c.Step + ": " + n
			}
			p.Checks = append(p.Checks, h.hide(n))
		}
	}
	for _, t := range targets {
		where := t.path
		if where == "-" {
			where = "stdout"
		}
		p.Outputs = append(p.Outputs, t.format+" -> "+where)
	}
	r := redactResult(models.FinalResult{Test: models.Test{Config: cfg}}).Test.Config
	r.Headers = h.headers(r.Headers)
	r.URL = h.hide(r.URL)
	if r.Scenario != nil {
		for i := range r.Scenario.Steps {
			r.Scenario.Steps[i].URL = h.hide(r.Scenario.Steps[i].URL)
			r.Scenario.Steps[i].Headers = h.headers(r.Scenario.Steps[i].Headers)
		}
	}
	p.Resolved = loadtest.RedactData(r)
	return p
}

func mergeHeaders(base, step map[string]string) map[string]string {
	out := make(map[string]string, len(base)+len(step))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range step {
		out[k] = v
	}
	return out
}

// loadSummary says in one line how the load is generated.
func loadSummary(o runOptions, cfg models.TestConfig) string {
	var b strings.Builder
	secs := func(n int) string { return fmt.Sprintf("%ds", n) }
	// a sequence scenario's rate (and closed-loop cap) counts iterations
	unit := insights.RateUnit(models.FinalResult{Test: models.Test{Config: cfg}})
	switch {
	case len(cfg.Stages) > 0 && effectiveExecutor(cfg) == models.ExecutorClosed:
		fmt.Fprintf(&b, "closed loop, worker stages %s (peak %d workers) for %s", stagesText(cfg.Stages), cfg.Workers, secs(cfg.DurationSeconds))
		if cfg.RequestsPerSecond > 0 {
			fmt.Fprintf(&b, ", at most %d %s in total", cfg.RequestsPerSecond, unit)
		}
	case len(cfg.Stages) > 0:
		fmt.Fprintf(&b, "constant rate, stages %s (peak %d %s) for %s, at most %d in flight", stagesText(cfg.Stages), cfg.RequestsPerSecond, unit, secs(cfg.DurationSeconds), maxInFlight(cfg))
	case effectiveExecutor(cfg) == models.ExecutorConstantRate:
		fmt.Fprintf(&b, "constant rate, %d %s for %s, at most %d in flight (latency counts from each intended send)", cfg.RequestsPerSecond, unit, secs(cfg.DurationSeconds), maxInFlight(cfg))
	default:
		fmt.Fprintf(&b, "closed loop, %s for %s", countOf(cfg.Workers, "worker"), secs(cfg.DurationSeconds))
		if cfg.RequestsPerSecond > 0 {
			fmt.Fprintf(&b, ", at most %d %s in total", cfg.RequestsPerSecond, unit)
		}
	}
	if o.set["requests"] {
		fmt.Fprintf(&b, ", stops after %s", countText(cfg, int64(o.requests)))
	}
	if cfg.WarmupSeconds > 0 {
		fmt.Fprintf(&b, ", after %s of warmup (not counted)", secs(cfg.WarmupSeconds))
	}
	if cfg.RampUpSeconds > 0 {
		fmt.Fprintf(&b, ", ramping up over %s", secs(cfg.RampUpSeconds))
	}
	fmt.Fprintf(&b, "; timeout %s per request", secs(cfg.TimeoutSeconds))
	return b.String()
}

func maxInFlight(cfg models.TestConfig) int {
	if cfg.MaxInFlight > 0 {
		return cfg.MaxInFlight
	}
	return cfg.Workers
}

// dryRun prints the plan (JSON with -o json) and sends nothing.
func (a *App) dryRun(o runOptions, cfg models.TestConfig, limits models.Limits, targets []outputTarget, notes []string) int {
	var shown []outputTarget
	asJSON := false
	for _, t := range targets {
		if t.format == "json" && t.path == "-" {
			asJSON = true
			continue
		}
		shown = append(shown, t)
	}
	p := buildPlan(o, cfg, limits, shown, notes)
	if asJSON {
		enc := json.NewEncoder(a.stdout)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		if err := enc.Encode(p); err != nil {
			fmt.Fprintf(a.stderr, "brench: %v\n", err)
			return ExitRunFailed
		}
		return ExitOK
	}
	writePlan(a.stdout, p)
	return ExitOK
}

// writePlan prints p for a person.
func writePlan(w io.Writer, p runPlan) {
	row := func(k, v string) {
		if v != "" {
			fmt.Fprintf(w, "  %-12s %s\n", k, v)
		}
	}
	fmt.Fprintln(w, "brench dry run: the plan, nothing sent")
	cfg := p.Config
	if cfg == "" {
		cfg = "(none: flags only)"
	}
	row("config", cfg)
	if len(p.Environments) > 0 {
		env := p.Environment
		if env == "" {
			env = "(none: the top level)"
		}
		row("environment", env+"   (has: "+strings.Join(p.Environments, ", ")+")")
	}
	row("env file", p.EnvFile)
	row("baseUrl", p.BaseURL)
	if len(p.Vars) > 0 {
		names := make([]string, 0, len(p.Vars))
		for n := range p.Vars {
			names = append(names, n)
		}
		sort.Strings(names)
		parts := make([]string, len(names))
		for i, n := range names {
			parts[i] = n + "=" + p.Vars[n]
		}
		row("vars", strings.Join(parts, "  "))
	}
	row("load", p.Load)
	if p.Mode != "" {
		row("scenario", fmt.Sprintf("%s, %d steps", p.Mode, len(p.Requests)))
	}
	for i, r := range p.Requests {
		label := "request"
		if p.Mode != "" {
			label = fmt.Sprintf("step %d", i+1)
		}
		line := r.Method + " " + r.URL
		if r.Name != "" {
			line = r.Name + ": " + line
		}
		if r.Weight > 0 {
			line += fmt.Sprintf("   (weight %d)", r.Weight)
		}
		row(label, line)
		hs := make([]string, 0, len(r.Headers))
		for k, v := range r.Headers {
			hs = append(hs, k+": "+v)
		}
		sort.Strings(hs)
		for _, x := range hs {
			fmt.Fprintf(w, "  %-12s   %s\n", "", x)
		}
		if r.Body != "" {
			fmt.Fprintf(w, "  %-12s   body %s\n", "", oneLine(r.Body))
		}
		if len(r.Extract) > 0 {
			fmt.Fprintf(w, "  %-12s   extract %s\n", "", strings.Join(r.Extract, ", "))
		}
		if r.ThinkMs > 0 {
			fmt.Fprintf(w, "  %-12s   then wait %d ms\n", "", r.ThinkMs)
		}
	}
	for _, d := range p.Data {
		row("data", d)
	}
	if len(p.Checks) > 0 {
		row("checks", strings.Join(p.Checks, "; "))
	}
	row("slo", p.SLO)
	if p.Assertions != nil {
		b, _ := json.Marshal(p.Assertions)
		row("assertions", string(b))
	}
	if len(p.Outputs) > 0 {
		row("outputs", strings.Join(p.Outputs, ", "))
	}
	if p.AllowPrivate {
		row("safety", "loopback and private targets allowed")
	} else {
		row("safety", "public targets only (--allow-private to reach your own machine)")
	}
	for _, n := range p.Notes {
		row("note", n)
	}
	fmt.Fprintln(w, "Nothing was sent. Drop --dry-run to run it, or use --once to send one request and see the response.")
}

func oneLine(s string) string {
	return strings.NewReplacer("\r\n", `\n`, "\n", `\n`, "\t", `\t`).Replace(s)
}
