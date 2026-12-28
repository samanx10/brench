package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"strings"
	"sync"

	"github.com/samanx10/brench/internal/envexpand"
	"github.com/samanx10/brench/internal/hostlist"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/store"
)

// Comparer runs `brench vs`: two targets, interleaved rounds, a verdict.
// The orchestrator wires internal/vs to this at merge time.
type Comparer interface {
	Compare(ctx context.Context, cfg models.VsConfig, limits models.Limits) (models.Comparison, error)
}

// LLMBenchmarker runs `brench llm` against an OpenAI-compatible streaming endpoint.
type LLMBenchmarker interface {
	BenchmarkLLM(ctx context.Context, cfg models.LLMConfig, limits models.Limits) (models.LLMRun, error)
}

// RegressionRequest is what check_regression passes to the gate.
type RegressionRequest struct {
	Baseline models.FinalResult
	Current  models.FinalResult
	// MaxRegressionPct is the allowed slowdown, e.g. 10 = 10 % worse p99 is still OK.
	// 0 means "use the gate's default".
	MaxRegressionPct float64
}

// RegressionChecker compares a run against a baseline (`brench gate`). The
// result must marshal to JSON; it is returned to the agent as structuredContent.
// Passed reports whether the current run is within budget.
type RegressionChecker interface {
	CheckRegression(ctx context.Context, req RegressionRequest) (result any, passed bool, err error)
}

// Options configure a Server. Zero values are safe: no store, default limits.
type Options struct {
	Version string
	// Limits are the hard safety limits (env MAX_WORKERS, ...). Limits.AllowPrivate
	// is the server-level switch (--allow-private); a tool call must also ask
	// for allowPrivate before a private target is allowed.
	Limits models.Limits
	// MaxDurationSeconds caps one benchmark started over MCP (default 300), on
	// top of Limits.MaxDurationSeconds, so an agent cannot tie a session up for an hour.
	MaxDurationSeconds int
	// StorePath is the JSON history file shared with `brench serve` ("" = memory only).
	StorePath string
	// ReportDir is where run_benchmark writes the full JSON report ("" = do not write).
	ReportDir string
	// Prepare normalises a config like the CLI does (methods, headers). Optional.
	Prepare func(*models.TestConfig)
	// EnvLookup, when set, fills ${env:NAME} placeholders in the url, headers
	// and body of run_benchmark calls; results keep the placeholders.
	// compare_targets refuses placeholders then. nil (the default) sends
	// them as written. The CLI sets an allowlist lookup only with
	// --expand-env --env-allow.
	EnvLookup envexpand.Lookup
	// EnvHosts are the only hosts a call whose arguments use ${env:NAME} may
	// send requests to (--env-hosts); a call to another host is refused
	// before any variable is read. Required with EnvLookup.
	EnvHosts *hostlist.List
	// Redact strips secrets (auth headers, bodies) before a result is stored,
	// written or returned. Optional but the CLI always sets it.
	Redact func(models.FinalResult) models.FinalResult
	// Log receives diagnostics. Never stdout.
	Log *slog.Logger

	Comparer          Comparer
	LLM               LLMBenchmarker
	RegressionChecker RegressionChecker
}

// Server is an MCP server exposing brench tools.
type Server struct {
	opts  Options
	log   *slog.Logger
	tools map[string]*tool

	storeMu sync.Mutex
	mem     *store.FileStore // used when StorePath is ""

	// loadMu guards loading: the tool whose load is running ("" when
	// none). One load at a time, as in brench serve: two runs on one
	// machine measure each other.
	loadMu  sync.Mutex
	loading string
}

// New builds a server with the standard tool set.
func New(opts Options) *Server {
	if opts.Version == "" {
		opts.Version = "dev"
	}
	if opts.Limits == (models.Limits{}) {
		opts.Limits = models.DefaultLimits()
	}
	if opts.MaxDurationSeconds <= 0 {
		opts.MaxDurationSeconds = 300
	}
	s := &Server{opts: opts, log: opts.Log, tools: map[string]*tool{}}
	if s.log == nil {
		s.log = silentLogger()
	}
	s.registerAll()
	return s
}

// ErrNotAvailable is returned by tools whose backing feature is not wired in this build.
var ErrNotAvailable = errors.New("not available in this build")

// toolResult is what a handler returns: structured data plus a short text
// rendering for clients that only show text.
type toolResult struct {
	Structured any
	Text       string
	IsError    bool
}

type handler func(ctx context.Context, call *callContext, args json.RawMessage) (toolResult, error)

type tool struct {
	Name        string         `json:"name"`
	Title       string         `json:"title,omitempty"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations,omitempty"`
	run         handler
	// load: the tool sends load (run_benchmark, find_rate,
	// compare_targets, benchmark_llm) and takes the one load slot.
	load bool
}

func (s *Server) register(t *tool) { s.tools[t.Name] = t }

func (s *Server) toolList() []*tool {
	out := make([]*tool, 0, len(s.tools))
	for _, t := range s.tools {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return toolOrder(out[i].Name) < toolOrder(out[j].Name) })
	return out
}

var order = []string{"run_benchmark", "explain_result", "compare_targets", "find_rate", "benchmark_llm", "check_regression", "list_runs", "get_run"}

func toolOrder(name string) int {
	for i, n := range order {
		if n == name {
			return i
		}
	}
	return len(order)
}

// callContext lets a handler report progress back to the client.
type callContext struct {
	conn          *conn
	progressToken json.RawMessage
	sent          bool    // a progress notification went out
	last          float64 // its progress value
}

// progress sends notifications/progress. MCP requires the value to grow
// with every notification, so one that does not (a run past its planned
// time while it drains) is not sent.
func (c *callContext) progress(done, total float64, msg string) {
	if c == nil || c.conn == nil || len(c.progressToken) == 0 {
		return
	}
	if c.sent && done <= c.last {
		return
	}
	c.sent, c.last = true, done
	p := map[string]any{"progressToken": c.progressToken, "progress": done, "message": msg}
	if total > 0 {
		p["total"] = total
	}
	c.conn.notify("notifications/progress", p)
}

func (s *Server) callTool(ctx context.Context, c *conn, raw json.RawMessage) (any, *rpcError) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
		Meta      struct {
			ProgressToken json.RawMessage `json:"progressToken"`
		} `json:"_meta"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, errInvalidParams(`tools/call: params %s, like {"name": "list_runs", "arguments": {}}`, jsonProblem(err))
	}
	t, ok := s.tools[p.Name]
	if !ok {
		return nil, errInvalidParams("unknown tool: %q", p.Name)
	}
	if len(p.Arguments) == 0 || string(p.Arguments) == "null" {
		p.Arguments = json.RawMessage("{}")
	}
	var res toolResult
	var err error
	if t.load && !s.takeLoad(t.Name) {
		err = fmt.Errorf("%s is running: brench runs one load at a time so two runs do not measure each other on this machine; call this tool again when it has returned", s.loadingNow())
	} else {
		if t.load {
			defer s.freeLoad()
		}
		res, err = t.run(ctx, &callContext{conn: c, progressToken: p.Meta.ProgressToken}, p.Arguments)
	}
	if err != nil {
		// Tool failures are results with isError, so the model can read and react.
		var ae argError
		msg := err.Error()
		if errors.As(err, &ae) {
			msg = "invalid arguments: " + ae.Error()
		}
		s.log.Info("mcp: tool error", "tool", p.Name, "err", msg)
		return map[string]any{
			"content": []map[string]any{{"type": "text", "text": fmt.Sprintf("%s: %s", p.Name, msg)}},
			"isError": true,
		}, nil
	}
	out := map[string]any{
		"content": []map[string]any{{"type": "text", "text": res.Text}},
		"isError": res.IsError,
	}
	if res.Structured != nil {
		out["structuredContent"] = res.Structured
	}
	return out, nil
}

func (s *Server) takeLoad(name string) bool {
	s.loadMu.Lock()
	defer s.loadMu.Unlock()
	if s.loading != "" {
		return false
	}
	s.loading = name
	return true
}

func (s *Server) freeLoad() {
	s.loadMu.Lock()
	s.loading = ""
	s.loadMu.Unlock()
}

func (s *Server) loadingNow() string {
	s.loadMu.Lock()
	defer s.loadMu.Unlock()
	return orDefault(s.loading, "another benchmark")
}

// argError marks a bad tool argument (reported as a tool error, not a protocol error).
type argError struct{ msg string }

func (e argError) Error() string { return e.msg }

func argErrorf(format string, a ...any) error { return argError{fmt.Sprintf(format, a...)} }

// decodeArgs unmarshals arguments strictly: unknown fields are reported so an
// agent learns about typos instead of silently getting defaults.
func decodeArgs(raw json.RawMessage, v any) error {
	dec := json.NewDecoder(bytesReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil && !errors.Is(err, io.EOF) {
		// callTool prefixes "invalid arguments: "
		msg := jsonProblem(err)
		if strings.HasPrefix(msg, "must be ") { // the arguments themselves
			msg = "need " + strings.TrimPrefix(msg, "must be ")
		}
		return argErrorf("%s", msg)
	}
	return nil
}

// history is every run in the history (nil when it cannot be read): the
// trend finding reads it.
func (s *Server) history() []models.FinalResult {
	var runs []models.FinalResult
	_ = s.withStore(func(st *store.FileStore) error { runs = store.All(st); return nil })
	return runs
}

// openStore opens the history file fresh for each operation so runs saved by a
// concurrently running `brench serve` are seen and not overwritten.
func (s *Server) withStore(fn func(*store.FileStore) error) error {
	s.storeMu.Lock()
	defer s.storeMu.Unlock()
	if s.opts.StorePath == "" {
		if s.mem == nil {
			m, err := store.NewMemoryStore(1000)
			if err != nil {
				return err
			}
			s.mem = m
		}
		return fn(s.mem)
	}
	st, err := store.NewFileStore(s.opts.StorePath, 1000)
	if err != nil {
		return fmt.Errorf("open history %s: %w", s.opts.StorePath, err)
	}
	return fn(st)
}
