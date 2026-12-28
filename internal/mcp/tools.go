package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/compare"
	"github.com/samanx10/brench/internal/envexpand"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/store"
	"github.com/samanx10/brench/internal/trend"
)

// JSON Schema helpers (draft 2020-12 subset; what MCP clients render).
func obj(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}
func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func integer(desc string, minimum, maximum int) map[string]any {
	s := map[string]any{"type": "integer", "description": desc, "minimum": minimum}
	if maximum > 0 {
		s["maximum"] = maximum
	}
	return s
}
func number(desc string) map[string]any { return map[string]any{"type": "number", "description": desc} }
func boolean(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}

var allowPrivateProp = boolean("Allow private, loopback and link-local targets (localhost, 10.x, 192.168.x, ...). Works only if the server was started with --allow-private. Set it only for systems the user owns.")

func assertionsSchema() map[string]any {
	return obj(map[string]any{
		"maxP95Ms":       number("Fail if p95 latency (ms) is above this."),
		"maxP99Ms":       number("Fail if p99 latency (ms) is above this."),
		"maxP999Ms":      number("Fail if p99.9 latency (ms) is above this."),
		"maxAvgMs":       number("Fail if mean latency (ms) is above this."),
		"maxErrorRate":   number("Fail if the error rate (percent, 0-100) is above this."),
		"minSuccessRate": number("Fail if the success rate (percent, 0-100) is below this."),
		"minRps":         number("Fail if achieved throughput (req/s) is below this."),
		"requireStatus":  map[string]any{"type": "object", "description": "Allowed status codes, e.g. {\"200\": true}.", "additionalProperties": map[string]any{"type": "boolean"}},
	})
}

func (s *Server) registerAll() {
	l := s.callLimits(true)
	s.register(&tool{
		Name:  "run_benchmark",
		Title: "Run an HTTP benchmark",
		Description: "Load-test one HTTP endpoint (or a multi-step scenario) and return a concise summary: requests, success rate, throughput, " +
			"HDR latency percentiles in ms, the coordinated-omission verdict, findings in plain English, and the path of the full JSON report. " +
			"Set requestsPerSecond for an open, constant-rate run (latency includes queueing; the honest default for 'what will users see'); " +
			"omit it for a closed run with N workers ('how fast can N clients go'). The call blocks for warmupSeconds + durationSeconds. " +
			fmt.Sprintf("Limits: duration <= %ds, workers <= %d, rate <= %d req/s. ", l.MaxDurationSeconds, l.MaxWorkers, l.MaxRPS) +
			"Only benchmark systems the user owns or is allowed to test.",
		InputSchema: obj(map[string]any{
			"url":               str("Target URL with scheme, e.g. https://api.example.com/health. Required unless scenario is given."),
			"name":              str("Free label shown in history and reports."),
			"method":            map[string]any{"type": "string", "description": "HTTP method (default GET).", "enum": []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"}},
			"headers":           map[string]any{"type": "object", "description": "Request headers. Auth headers are used but never stored or returned.", "additionalProperties": map[string]any{"type": "string"}},
			"body":              str("Request body (never stored; replaced by its size in reports)."),
			"durationSeconds":   integer("Measured duration in seconds (default 10). Use 30+ for numbers you will quote.", 1, l.MaxDurationSeconds),
			"warmupSeconds":     integer("Load applied first and excluded from every number (default 0; 5 is a good start).", 0, l.MaxDurationSeconds),
			"workers":           integer("Closed load: concurrent workers (default 10). Constant-rate: default maxInFlight.", 1, l.MaxWorkers),
			"requestsPerSecond": integer("Fixed arrival rate. Set it to measure latency including queueing (constant-rate executor).", 0, l.MaxRPS),
			"maxInFlight":       integer("Constant-rate only: cap on concurrent requests; arrivals beyond it are counted as dropped (default 1000).", 0, 0),
			"maxDialsPerSec":    integer("New connections per second (default 0: on Windows a burst of 50, then 500/s, elsewhere no limit; -1: no limit). Lower it if a local target refuses connections at the start of a run.", -1, 0),
			"rampUpSeconds":     integer("Closed: start workers gradually. Constant-rate: ramp the rate from 0.", 0, l.MaxDurationSeconds),
			"timeoutSeconds":    integer(fmt.Sprintf("Per-request timeout (default %d).", max(1, l.DefaultTimeoutSeconds)), 1, 300),
			"executor":          map[string]any{"type": "string", "enum": []string{"closed", "constant-rate"}, "description": "Override the load model. Empty picks constant-rate when requestsPerSecond > 0."},
			"arrival":           str("Constant-rate only: how arrivals are spaced. \"uniform\" (default, evenly), \"poisson\" (random gaps at the same average rate: many independent users) or \"burst:N\" (N at once). Latency still counts from each scheduled send."),
			"arrivalSeed":       integer("Seed of a poisson arrival process: the same seed repeats the same arrivals (default: random, recorded in the result's config).", 0, 0),
			"trace":             boolean("Send a W3C traceparent header with every request and return the trace ids of the slowest and failed requests (exemplars in the full report)."),
			"traceUrl":          str("Link template for exemplar trace ids, {trace_id} replaced, e.g. https://jaeger.example.com/trace/{trace_id}. Implies trace."),
			"assertions":        assertionsSchema(),
			"slo": str("Service-level checks judged on the finished run, like brench run --slo: comma-separated, e.g. \"p99<200ms,error-rate<1%\". " +
				"Metrics: p50 p90 p95 p99 p999 avg min max (ms, s or us), error-rate, success-rate, checks (%), rps, requests, failed, dropped; {step=NAME} and {status=503 or 5xx} filters. " +
				"The result's slo says met or missed with one line per check."),
			"abortOnFail":       boolean("Stop the run as soon as an slo check has clearly failed (enough requests, or a count that can only grow), after abortAfterSeconds of the measured window; the numbers then cover the part that ran and the result's aborted says why. Needs slo."),
			"abortAfterSeconds": integer(fmt.Sprintf("Measured seconds before abortOnFail may stop the run (default %d; 0 judges from the first second). Implies abortOnFail.", int(loadtest.DefaultAbortAfter.Seconds())), 0, l.MaxDurationSeconds),
			"scenario": map[string]any{
				"type":        "object",
				"description": "Multi-step scenario: {mode: \"weighted\" or \"sequence\", steps: [{name, url, method, headers, body, weight, extract, thinkTimeMs, data, check}]}. Same shape as a brench config file.",
			},
			"data": map[string]any{
				"type":        "object",
				"description": fmt.Sprintf("Test data for templates, read as {{.Data.<column>}}: {rows: [{\"email\": \"a@example.com\", \"password\": \"...\"}, ...], mode: \"sequential\" (default, rows in order, wrap) | \"random\" | \"unique\" (each row once, then the run ends) | \"per-worker\" (worker i uses row i), onEnd: \"wrap\" | \"stop\"}. Inline rows only (at most %d rows, %d KiB); file paths are refused over MCP. Values never appear in results or history.", loadtest.MaxInlineDataRows, loadtest.MaxInlineDataBytes>>10),
			},
			"check": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "object"},
				"description": "Response checks on every request (steps take their own as steps[].check): each one of {status: \"200\"|\"2xx\"|\"200,201\"}, {header: NAME, contains|notContains|matches|notMatches|equals}, {json: PATH, equals|exists|lt|lte|gt|gte|contains|notContains|matches|notMatches}, {contains|notContains|matches|notMatches} on the body, {maxMs: N}. Counted per check in the result (checks); a failed check does not fail the request. Gate with slo checks>99%.",
			},
			"tls": obj(map[string]any{
				"insecure":   boolean("Skip certificate checks (self-signed test servers only; the run then cannot detect an impostor)."),
				"sni":        str("TLS server name to send and verify (default: the URL's host)."),
				"minVersion": map[string]any{"type": "string", "enum": []string{"1.0", "1.1", "1.2", "1.3"}, "description": "Lowest TLS version accepted (default 1.2)."},
				"caPem":      str(fmt.Sprintf("Extra trusted CA certificates as PEM text (max %d KiB), added to the system roots. File paths are not accepted over MCP.", loadtest.MaxCAPEMBytes>>10)),
			}),
			"http": obj(map[string]any{
				"version": map[string]any{"type": "string", "enum": []string{"auto", "1.1", "2"}, "description": "Force the HTTP version: 1.1, or 2 (h2 over TLS, h2c over http://). Default auto."},
			}),
			"connection": obj(map[string]any{
				"resolve":          map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "host:port:address entries, like curl --resolve. A private address needs allowPrivate."},
				"connectTo":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "host:port:host2:port2 entries, like curl --connect-to. A private destination needs allowPrivate."},
				"connectTimeoutMs": integer("TCP connect timeout in ms (default 10000).", 0, 60000),
				"maxConns":         integer("Cap on connections per host (default 0: no cap beyond the workers). HTTP only.", 0, 0),
				"disableKeepAlive": boolean("Open a new connection for every request. HTTP only."),
				"proxy":            str("Send HTTP requests through this proxy: http://, https:// or socks5:// URL (user:password@ allowed, hidden in history). Without allowPrivate, brench resolves each target itself, refuses private addresses and gives the proxy only the checked IP; the proxy must be a public address. \"env\" (this machine's proxy variables) is refused."),
			}),
			"allowPrivate":     allowPrivateProp,
			"includeHistogram": boolean("Also return the latency histogram buckets (larger output)."),
			"includeIntervals": boolean("Also return per-second intervals (larger output)."),
			"save":             boolean("Save the result to brench history (default true) so list_runs/get_run and the web UI can see it."),
		}),
		Annotations: map[string]any{"title": "Run an HTTP benchmark", "readOnlyHint": false, "destructiveHint": false, "idempotentHint": false, "openWorldHint": true},
		run:         s.runBenchmark,
		load:        true,
	})
	s.register(&tool{
		Name:  "explain_result",
		Title: "Explain a benchmark result",
		Description: "Plain-English reading of a brench report (the same findings as the terminal, HTML and web reports): a verdict, headline numbers, whether coordinated omission hides latency, " +
			"trust (high/medium/low, with why), ranked findings with severity and suggested next steps, and the slo outcome when the run had one. Give exactly one of: id (a run in history), " +
			"path (a report JSON written by `brench run --json`), or report (the report object itself).",
		InputSchema: obj(map[string]any{
			"id":     str("Run id from run_benchmark or list_runs, or the short id brench history list prints."),
			"path":   str("Path to a brench report JSON file (schema v2, from --json or reportPath)."),
			"report": map[string]any{"type": "object", "description": "A brench report object (FinalResult, schema v2)."},
		}),
		Annotations: map[string]any{"title": "Explain a benchmark result", "readOnlyHint": true, "openWorldHint": false},
		run:         s.explainResult,
	})
	s.register(&tool{
		Name:        "list_runs",
		Title:       "List saved runs",
		Description: "List benchmark runs in brench history (shared with `brench serve`), newest first, one line each: id, name, target, status, throughput, p50/p99, success rate.",
		InputSchema: obj(map[string]any{
			"limit":  integer("How many runs (default 20, max 200).", 1, 200),
			"offset": integer("Skip this many of the newest runs.", 0, 0),
			"target": str("Only runs whose URL or name contains this text."),
		}),
		Annotations: map[string]any{"title": "List saved runs", "readOnlyHint": true, "openWorldHint": false},
		run:         s.listRuns,
	})
	s.register(&tool{
		Name:        "get_run",
		Title:       "Get one saved run",
		Description: "Fetch one run from history by id. Returns the concise summary by default; set full:true for the complete report (histogram, intervals, phases, samples), which can be large.",
		InputSchema: obj(map[string]any{
			"id":   str("Run id, or the short id brench history list prints."),
			"full": boolean("Return the full report instead of the summary."),
		}, "id"),
		Annotations: map[string]any{"title": "Get one saved run", "readOnlyHint": true, "openWorldHint": false},
		run:         s.getRun,
	})
	s.register(&tool{
		Name:  "compare_targets",
		Title: "Compare two targets (A/B)",
		Description: "Benchmark two URLs on this machine with interleaved rounds (A, B, B, A, ...) so drift and noise hit both, then test the difference " +
			"(Mann-Whitney U, bootstrap CI of the median ratio). Returns a verdict like 'B is 2.9x faster at p99 (95% CI 2.7x-3.1x)' or 'no significant difference'. " +
			"Use it instead of two run_benchmark calls whenever the question is 'which is faster'. Blocks for about 2 x rounds x roundSeconds.",
		InputSchema: obj(map[string]any{
			"targetA": str("First URL (the baseline)."),
			"targetB": str("Second URL (the candidate)."),
			"labelA":  str("Short name for A (default 'A')."),
			"labelB":  str("Short name for B (default 'B')."),
			"rounds": integer("Rounds per side (default 6): at least 3, or the rounds per look (1 or more) with untilConfident.",
				1, 50),
			"roundSeconds":      integer("Seconds per round (default 10).", 1, l.MaxDurationSeconds),
			"requestsPerSecond": integer("Fixed rate for both sides (recommended).", 0, l.MaxRPS),
			"workers":           integer("Closed-load workers when no rate is set.", 1, l.MaxWorkers),
			"method":            str("HTTP method (default GET)."),
			"headers":           map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
			"body":              str("Request body."),
			"warmupSeconds":     integer("Warmup before each round.", 0, l.MaxDurationSeconds),
			"alpha":             number("Significance level (default 0.05)."),
			"minChange":         number("Smallest ratio change that counts, e.g. 0.05 = 5% (default)."),
			"untilConfident": boolean("Run `rounds` at a time and stop as soon as p99 clearly differs or is within minChange either way, " +
				"up to maxRounds; each look tests at its share of alpha, so stopping early does not raise the false-positive rate."),
			"maxRounds":    integer("Most rounds per side with untilConfident (default 30).", 2, 100),
			"allowPrivate": allowPrivateProp,
		}, "targetA", "targetB"),
		Annotations: map[string]any{"title": "Compare two targets", "readOnlyHint": false, "openWorldHint": true},
		run:         s.compareTargets,
		load:        true,
	})
	s.register(&tool{
		Name:  "benchmark_llm",
		Title: "Benchmark an LLM endpoint",
		Description: "Benchmark an OpenAI-compatible streaming chat endpoint (vLLM, Ollama, llama.cpp, OpenRouter, Groq, OpenAI) across a concurrency sweep: " +
			"time to first token, inter-token latency, end-to-end latency and output tokens/s per level. The API key is read from the environment of the brench process (never pass it here).",
		InputSchema: obj(map[string]any{
			"baseUrl":          str("API base, e.g. http://127.0.0.1:11434/v1."),
			"model":            str("Model name."),
			"prompt":           str("Prompt text (or use promptSet)."),
			"promptSet":        map[string]any{"type": "string", "enum": []string{"short", "medium", "long"}},
			"maxTokens":        integer("Max output tokens per request (default 256).", 1, 32768),
			"concurrency":      map[string]any{"type": "array", "items": map[string]any{"type": "integer", "minimum": 1}, "description": "Concurrency sweep, e.g. [1, 4, 16]."},
			"durationSeconds":  integer("Seconds per level.", 1, l.MaxDurationSeconds),
			"requestsPerLevel": integer("Alternative to duration: requests per level.", 0, 0),
			"timeoutSeconds":   integer("Per-request timeout.", 1, 600),
			"temperature":      number("Sampling temperature (default 0)."),
			"slo":              str("Per-request goodput SLO, e.g. ttft<500ms,itl<50ms (ttft, itl = mean gap between tokens, e2e). Each level then reports good requests/s and the result names the highest concurrency meeting it."),
			"sloAttainment":    number("Percent of requests that must be good for a level to meet the SLO (default 99)."),
			"allowPrivate":     allowPrivateProp,
		}, "baseUrl", "model"),
		Annotations: map[string]any{"title": "Benchmark an LLM endpoint", "readOnlyHint": false, "openWorldHint": true},
		run:         s.benchmarkLLM,
		load:        true,
	})
	s.register(&tool{
		Name:  "find_rate",
		Title: "Find the highest rate under an SLO",
		Description: "brench find: the highest fixed request rate the target sustains while meeting an SLO. Short constant-rate steps (latency from each request's scheduled send time, so queueing counts) " +
			"double from start until one misses the slo or reaches under 95% of its rate, then the gap between the last pass and the first fail is halved until it is within precision. " +
			"Returns status (found, at-max, none, client-limited, failed, cancelled, step-limit), sustainsRps, every step (rate, achievedRps, p50Ms, p99Ms, errorPct, inFlight, clientCpuPct, pass, why, cause), " +
			"a verdict that names why the failing step failed, caveats and a capacity model when it fits. The same JSON as brench find -o json. " +
			"Blocks for about (warmupSeconds + stepSeconds) x steps: 2-3 minutes with the defaults; one progress notification per step. Only test systems the user owns or may test.",
		InputSchema: findSchema(l),
		Annotations: map[string]any{"title": "Find the highest rate under an SLO", "readOnlyHint": false, "destructiveHint": false, "idempotentHint": false, "openWorldHint": true},
		run:         s.findRate,
		load:        true,
	})
	s.register(&tool{
		Name:  "check_regression",
		Title: "Check a run against a baseline",
		Description: "CI-style gate: compare a current run with a baseline run and say whether latency, throughput or errors regressed beyond the budget. " +
			"Runs are given by history id or report file path.",
		InputSchema: obj(map[string]any{
			"baselineId":       str("Baseline run id in history."),
			"baselinePath":     str("Baseline report JSON path."),
			"currentId":        str("Current run id in history."),
			"currentPath":      str("Current report JSON path."),
			"maxRegressionPct": number("Allowed slowdown in percent (default: the gate's default)."),
		}),
		Annotations: map[string]any{"title": "Check a run against a baseline", "readOnlyHint": true, "openWorldHint": false},
		run:         s.checkRegression,
	})
}

// lookupRun finds a run by its full id or by the short id brench history
// list and the web UI print (trend.ShortID), so an id copied from the CLI
// works here too. many > 1 means the short id is ambiguous.
func lookupRun(st *store.FileStore, id string) (r models.FinalResult, ok bool, many int) {
	if r, ok = st.Get(id); ok {
		return r, true, 1
	}
	for off := 0; ; off += 200 {
		page, total, err := st.List(200, off)
		if err != nil {
			return r, false, 0
		}
		for _, x := range page {
			if trend.ShortID(x.Test.ID) == id {
				if many == 0 {
					r = x
				}
				many++
			}
		}
		if off+len(page) >= total || len(page) == 0 {
			break
		}
	}
	return r, many == 1, many
}

// loadReport resolves one of id / path / inline report.
func (s *Server) loadReport(id, path string, inline json.RawMessage) (models.FinalResult, error) {
	n := 0
	for _, set := range []bool{id != "", path != "", len(inline) > 0 && string(inline) != "null"} {
		if set {
			n++
		}
	}
	if n != 1 {
		return models.FinalResult{}, argErrorf("give exactly one of id, path or report")
	}
	var r models.FinalResult
	switch {
	case id != "":
		var ok bool
		var many int
		if err := s.withStore(func(st *store.FileStore) error { r, ok, many = lookupRun(st, id); return nil }); err != nil {
			return r, err
		}
		if many > 1 {
			return r, argErrorf("id %q matches %d runs in history; give the full id from list_runs", id, many)
		}
		if !ok {
			return r, fmt.Errorf("no run with id %q in history (%s); use list_runs", id, orDefault(s.opts.StorePath, "memory"))
		}
		return r, nil
	case path != "":
		if !strings.EqualFold(filepath.Ext(path), ".json") {
			return r, argErrorf("path must be a .json report")
		}
		fi, err := os.Stat(path)
		if err != nil {
			return r, err
		}
		if fi.Size() > 64<<20 {
			return r, fmt.Errorf("report is %d bytes; the limit is 64 MiB", fi.Size())
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return r, err
		}
		inline = b
	}
	// An LLM run or a comparison also carries schemaVersion, and would read
	// as a run with no requests.
	var probe struct {
		Levels json.RawMessage `json:"levels"`
		A      json.RawMessage `json:"a"`
	}
	if json.Unmarshal(inline, &probe) == nil && ((len(probe.Levels) > 0 && probe.Levels[0] == '[') || (len(probe.A) > 0 && probe.A[0] == '{')) {
		return r, argErrorf("this is an LLM run or a comparison, not a run report: its verdict field already says what it found")
	}
	if err := json.Unmarshal(inline, &r); err != nil {
		return r, argErrorf("not a brench report: %s", jsonProblem(err))
	}
	if r.SchemaVersion == 0 && r.Test.ID == "" {
		return r, argErrorf("not a brench report (no schemaVersion or test.id)")
	}
	return r, nil
}

func (s *Server) explainResult(_ context.Context, _ *callContext, raw json.RawMessage) (toolResult, error) {
	var a struct {
		ID     string          `json:"id"`
		Path   string          `json:"path"`
		Report json.RawMessage `json:"report"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return toolResult{}, err
	}
	r, err := s.loadReport(a.ID, a.Path, a.Report)
	if err != nil {
		return toolResult{}, err
	}
	ex := ExplainWith(toolWords(r), s.history())
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n%s\nTrust: %s", ex.Headline, ex.Verdict, ex.Trust)
	if ex.TrustWhy != "" {
		fmt.Fprintf(&b, " (%s)", ex.TrustWhy)
	}
	fmt.Fprintf(&b, "\nOmission: %s\n", ex.Omission)
	for _, f := range ex.Findings {
		fmt.Fprintf(&b, "- %s\n", f)
	}
	for _, n := range ex.Next {
		fmt.Fprintf(&b, "next: %s\n", n)
	}
	return toolResult{Structured: ex, Text: strings.TrimRight(b.String(), "\n")}, nil
}

type runLine struct {
	ID          string    `json:"id"`
	Name        string    `json:"name,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	Status      string    `json:"status"`
	Target      string    `json:"target"`
	Executor    string    `json:"executor"`
	Requests    int64     `json:"requests"`
	Throughput  float64   `json:"throughputRps"`
	P50Ms       float64   `json:"p50Ms"`
	P99Ms       float64   `json:"p99Ms"`
	SuccessRate float64   `json:"successRatePct"`
}

func (s *Server) listRuns(_ context.Context, _ *callContext, raw json.RawMessage) (toolResult, error) {
	var a struct {
		Limit  int    `json:"limit"`
		Offset int    `json:"offset"`
		Target string `json:"target"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return toolResult{}, err
	}
	if a.Limit <= 0 {
		a.Limit = 20
	}
	a.Limit = min(a.Limit, 200)
	a.Offset = max(a.Offset, 0)
	var runs []models.FinalResult
	var total int
	err := s.withStore(func(st *store.FileStore) error {
		if a.Target == "" {
			var err error
			runs, total, err = st.List(a.Limit, a.Offset)
			return err
		}
		all, _, err := st.List(st.Count(), 0)
		if err != nil {
			return err
		}
		needle := strings.ToLower(a.Target)
		var match []models.FinalResult
		for _, r := range all {
			if strings.Contains(strings.ToLower(r.Test.Config.URL), needle) || strings.Contains(strings.ToLower(r.Test.Config.Name), needle) {
				match = append(match, r)
			}
		}
		total = len(match)
		lo := min(a.Offset, len(match))
		hi := min(lo+a.Limit, len(match))
		runs = match[lo:hi]
		return nil
	})
	if err != nil {
		return toolResult{}, err
	}
	lines := make([]runLine, 0, len(runs))
	var b strings.Builder
	fmt.Fprintf(&b, "%d of %d runs (history: %s)\n", len(runs), total, orDefault(s.opts.StorePath, "memory only"))
	for _, r := range runs {
		ln := runLine{
			ID: r.Test.ID, Name: r.Test.Config.Name, CreatedAt: r.Test.CreatedAt, Status: r.Test.Status,
			Target: safeTarget(r.Test.Config.URL), Executor: executorOf(r.Test.Config), Requests: r.Metrics.TotalRequests,
			Throughput: r2(r.Throughput), P50Ms: r2(r.Latency.P50), P99Ms: r2(r.Latency.P99), SuccessRate: r2(r.SuccessRate),
		}
		lines = append(lines, ln)
		fmt.Fprintf(&b, "%s  %s  %s  %.1f req/s  p50 %s  p99 %s  %.2f%% ok\n", ln.ID, ln.CreatedAt.Format(time.RFC3339), ln.Target, ln.Throughput, ms(ln.P50Ms), ms(ln.P99Ms), ln.SuccessRate)
	}
	return toolResult{Structured: map[string]any{"total": total, "runs": lines}, Text: strings.TrimRight(b.String(), "\n")}, nil
}

func (s *Server) getRun(_ context.Context, _ *callContext, raw json.RawMessage) (toolResult, error) {
	var a struct {
		ID   string `json:"id"`
		Full bool   `json:"full"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return toolResult{}, err
	}
	if a.ID == "" {
		return toolResult{}, argErrorf("id is required")
	}
	r, err := s.loadReport(a.ID, "", nil)
	if err != nil {
		return toolResult{}, err
	}
	if s.opts.Redact != nil {
		r = s.opts.Redact(r)
	}
	sum := summarize(r, false, false)
	sum.Findings = ExplainWith(toolWords(r), s.history()).Findings
	if a.Full {
		b, _ := json.Marshal(r)
		return toolResult{Structured: r, Text: string(b)}, nil
	}
	return toolResult{Structured: sum, Text: sum.text()}, nil
}

func notWired(feature string) error {
	return fmt.Errorf("%w: %s is not compiled into this brench binary yet; use run_benchmark (and explain_result) instead", ErrNotAvailable, feature)
}

func (s *Server) compareTargets(ctx context.Context, _ *callContext, raw json.RawMessage) (toolResult, error) {
	var a struct {
		TargetA           string            `json:"targetA"`
		TargetB           string            `json:"targetB"`
		LabelA            string            `json:"labelA"`
		LabelB            string            `json:"labelB"`
		Rounds            int               `json:"rounds"`
		RoundSeconds      int               `json:"roundSeconds"`
		RequestsPerSecond int               `json:"requestsPerSecond"`
		Workers           int               `json:"workers"`
		Method            string            `json:"method"`
		Headers           map[string]string `json:"headers"`
		Body              string            `json:"body"`
		WarmupSeconds     int               `json:"warmupSeconds"`
		Alpha             float64           `json:"alpha"`
		MinChange         float64           `json:"minChange"`
		UntilConfident    bool              `json:"untilConfident"`
		MaxRounds         int               `json:"maxRounds"`
		AllowPrivate      bool              `json:"allowPrivate"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return toolResult{}, err
	}
	if a.TargetA == "" || a.TargetB == "" {
		return toolResult{}, argErrorf("targetA and targetB are required")
	}
	if s.opts.Comparer == nil {
		return toolResult{}, notWired("compare_targets (brench vs)")
	}
	if a.Rounds < 0 || a.Rounds > 50 {
		return toolResult{}, argErrorf("rounds %d is out of range: use 3-50 (6 is the default)", a.Rounds)
	}
	if err := compare.CheckRounds(a.Rounds, a.UntilConfident); err != nil {
		return toolResult{}, argErrorf("%v", err)
	}
	limits := s.callLimits(a.AllowPrivate)
	if a.Rounds <= 0 {
		a.Rounds = 6
	}
	if a.RoundSeconds <= 0 {
		a.RoundSeconds = 10
	}
	planned := a.Rounds
	if a.UntilConfident {
		if a.MaxRounds <= 0 {
			a.MaxRounds = max(30, a.Rounds)
		}
		planned = a.MaxRounds
	}
	if budget := 2 * planned * (a.RoundSeconds + a.WarmupSeconds); budget > limits.MaxDurationSeconds {
		verb := "would"
		if a.UntilConfident {
			verb = "could"
		}
		return toolResult{}, argErrorf("this comparison %s run %ds (2 x %d rounds x %ds); the MCP limit is %ds", verb, budget, planned, a.RoundSeconds+a.WarmupSeconds, limits.MaxDurationSeconds)
	}
	base := models.TestConfig{Method: a.Method, Headers: a.Headers, Body: a.Body, Workers: a.Workers,
		RequestsPerSecond: a.RequestsPerSecond, WarmupSeconds: a.WarmupSeconds, DurationSeconds: a.RoundSeconds}
	if s.opts.EnvLookup != nil && (envexpand.Uses(base) || envexpand.Has(a.TargetA) || envexpand.Has(a.TargetB)) {
		return toolResult{}, argErrorf("${env:NAME} is filled for run_benchmark only; compare_targets sends its arguments as written, so pass the values themselves")
	}
	applyDefaults(&base, limits)
	if s.opts.Prepare != nil {
		s.opts.Prepare(&base)
	}
	cfg := models.VsConfig{Base: base, TargetA: a.TargetA, TargetB: a.TargetB, LabelA: orDefault(a.LabelA, "A"), LabelB: orDefault(a.LabelB, "B"),
		Rounds: a.Rounds, RoundSeconds: a.RoundSeconds, Alpha: a.Alpha, MinChange: a.MinChange,
		UntilConfident: a.UntilConfident, MaxRounds: a.MaxRounds}
	cmp, err := s.opts.Comparer.Compare(ctx, cfg, limits)
	if err != nil {
		return toolResult{}, s.privateHint(err, a.AllowPrivate)
	}
	brief := map[string]any{
		"id": cmp.ID, "status": cmp.Status, "verdict": cmp.Verdict, "winner": cmp.Winner, "metrics": cmp.Metrics,
		"a": map[string]any{"label": cmp.A.Label, "target": safeTarget(cmp.A.Target), "summary": summarize(cmp.A.Result, false, false)},
		"b": map[string]any{"label": cmp.B.Label, "target": safeTarget(cmp.B.Target), "summary": summarize(cmp.B.Result, false, false)},
	}
	if cmp.Error != "" {
		brief["error"] = cmp.Error
	}
	return toolResult{Structured: brief, Text: orDefault(cmp.Verdict, "comparison finished: "+cmp.Status), IsError: cmp.Status == models.StatusFailed}, nil
}

func (s *Server) benchmarkLLM(ctx context.Context, _ *callContext, raw json.RawMessage) (toolResult, error) {
	var a struct {
		models.LLMConfig
		AllowPrivate bool `json:"allowPrivate"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return toolResult{}, err
	}
	if a.BaseURL == "" || a.Model == "" {
		return toolResult{}, argErrorf("baseUrl and model are required")
	}
	if s.opts.LLM == nil {
		return toolResult{}, notWired("benchmark_llm (brench llm)")
	}
	limits := s.callLimits(a.AllowPrivate)
	if len(a.Concurrency) == 0 {
		a.Concurrency = []int{1}
	}
	if a.DurationSeconds > 0 && a.DurationSeconds*len(a.Concurrency) > limits.MaxDurationSeconds {
		return toolResult{}, argErrorf("%d levels x %ds exceeds the MCP limit of %ds", len(a.Concurrency), a.DurationSeconds, limits.MaxDurationSeconds)
	}
	run, err := s.opts.LLM.BenchmarkLLM(ctx, a.LLMConfig, limits)
	if err != nil {
		return toolResult{}, s.privateHint(err, a.AllowPrivate)
	}
	return toolResult{Structured: run, Text: orDefault(run.Verdict, "llm benchmark finished: "+run.Status), IsError: run.Status == models.StatusFailed}, nil
}

func (s *Server) checkRegression(ctx context.Context, _ *callContext, raw json.RawMessage) (toolResult, error) {
	var a struct {
		BaselineID       string  `json:"baselineId"`
		BaselinePath     string  `json:"baselinePath"`
		CurrentID        string  `json:"currentId"`
		CurrentPath      string  `json:"currentPath"`
		MaxRegressionPct float64 `json:"maxRegressionPct"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return toolResult{}, err
	}
	if s.opts.RegressionChecker == nil {
		return toolResult{}, notWired("check_regression (brench gate)")
	}
	base, err := s.loadReport(a.BaselineID, a.BaselinePath, nil)
	if err != nil {
		return toolResult{}, fmt.Errorf("baseline: %w", err)
	}
	cur, err := s.loadReport(a.CurrentID, a.CurrentPath, nil)
	if err != nil {
		return toolResult{}, fmt.Errorf("current: %w", err)
	}
	res, passed, err := s.opts.RegressionChecker.CheckRegression(ctx, RegressionRequest{Baseline: base, Current: cur, MaxRegressionPct: a.MaxRegressionPct})
	if err != nil {
		return toolResult{}, err
	}
	text := "no significant regression detected; one run per side cannot prove a regression or rule one out (see warnings), so use brench gate with --runs 5 or more for a CI decision"
	if !passed {
		text = "regression: the current run is outside the budget"
	}
	b, _ := json.Marshal(res)
	return toolResult{Structured: map[string]any{"passed": passed, "result": json.RawMessage(b)}, Text: text + "\n" + string(b)}, nil
}
