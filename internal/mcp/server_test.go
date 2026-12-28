package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/insights"
	"github.com/samanx10/brench/internal/models"
)

// client drives a server over a pair of pipes, like an MCP host does.
type client struct {
	t   *testing.T
	in  io.WriteCloser
	out *bufio.Reader
	id  int
}

func (c *client) send(v any) {
	c.t.Helper()
	b, _ := json.Marshal(v)
	if _, err := c.in.Write(append(b, '\n')); err != nil {
		c.t.Fatal(err)
	}
}

func (c *client) sendRaw(s string) {
	c.t.Helper()
	if _, err := io.WriteString(c.in, s+"\n"); err != nil {
		c.t.Fatal(err)
	}
}

type rpcMsg struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
	Params json.RawMessage `json:"params"`
}

// next reads the next message that is not a notification.
func (c *client) next() rpcMsg {
	c.t.Helper()
	for {
		line, err := c.out.ReadBytes('\n')
		if err != nil {
			c.t.Fatalf("read: %v", err)
		}
		var m rpcMsg
		if err := json.Unmarshal(line, &m); err != nil {
			c.t.Fatalf("stdout carried a non-JSON line %q: %v", line, err)
		}
		if m.Method != "" {
			continue
		}
		return m
	}
}

func (c *client) call(method string, params any) rpcMsg {
	c.t.Helper()
	c.id++
	c.send(map[string]any{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params})
	m := c.next()
	if string(m.ID) != fmt.Sprint(c.id) {
		c.t.Fatalf("reply id %s, want %d", m.ID, c.id)
	}
	return m
}

type callResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	Structured json.RawMessage `json:"structuredContent"`
	IsError    bool            `json:"isError"`
}

func (c *client) tool(name string, args any) callResult {
	c.t.Helper()
	m := c.call("tools/call", map[string]any{"name": name, "arguments": args})
	if m.Error != nil {
		c.t.Fatalf("%s: protocol error %d %s", name, m.Error.Code, m.Error.Message)
	}
	var r callResult
	if err := json.Unmarshal(m.Result, &r); err != nil {
		c.t.Fatal(err)
	}
	return r
}

func startInProcess(t *testing.T, opts Options) *client {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	srv := New(opts)
	done := make(chan struct{})
	go func() {
		_ = srv.Serve(context.Background(), inR, outW)
		outW.Close()
		close(done)
	}()
	t.Cleanup(func() {
		inW.Close()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("server did not stop after stdin closed")
		}
	})
	return &client{t: t, in: inW, out: bufio.NewReader(outR)}
}

// target listens on the first free port in 127.0.0.1:18140-18149.
func target(t *testing.T) string {
	t.Helper()
	var ln net.Listener
	var err error
	for p := 18140; p <= 18149; p++ {
		if ln, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p)); err == nil {
			break
		}
	}
	if ln == nil {
		t.Fatalf("no free port in 18140-18149: %v", err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fail" {
			http.Error(w, "nope", http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, "ok")
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return "http://" + ln.Addr().String()
}

func TestProtocolBasics(t *testing.T) {
	st := &stubBackends{}
	c := startInProcess(t, Options{Version: "test", Comparer: st, LLM: st, RegressionChecker: st})

	m := c.call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "test", "version": "1"}})
	var init struct {
		ProtocolVersion string         `json:"protocolVersion"`
		Capabilities    map[string]any `json:"capabilities"`
		ServerInfo      struct{ Name, Version string }
	}
	if err := json.Unmarshal(m.Result, &init); err != nil {
		t.Fatal(err)
	}
	if init.ProtocolVersion != "2025-06-18" || init.ServerInfo.Name != "brench" || init.ServerInfo.Version != "test" || init.Capabilities["tools"] == nil {
		t.Fatalf("initialize = %s", m.Result)
	}
	c.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})

	// Unknown version: we answer with ours.
	m = c.call("initialize", map[string]any{"protocolVersion": "1999-01-01"})
	if !strings.Contains(string(m.Result), ProtocolVersion) {
		t.Fatalf("version fallback = %s", m.Result)
	}

	if m = c.call("ping", nil); m.Error != nil || string(m.Result) != "{}" {
		t.Fatalf("ping = %s %v", m.Result, m.Error)
	}

	m = c.call("tools/list", map[string]any{})
	var list struct {
		Tools []struct {
			Name        string         `json:"name"`
			Description string         `json:"description"`
			InputSchema map[string]any `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(m.Result, &list); err != nil {
		t.Fatal(err)
	}
	want := []string{"run_benchmark", "explain_result", "compare_targets", "find_rate", "benchmark_llm", "check_regression", "list_runs", "get_run"}
	if len(list.Tools) != len(want) {
		t.Fatalf("got %d tools", len(list.Tools))
	}
	for i, tl := range list.Tools {
		if tl.Name != want[i] || tl.Description == "" || tl.InputSchema["type"] != "object" {
			t.Errorf("tool %d = %s %v", i, tl.Name, tl.InputSchema["type"])
		}
	}

	if m = c.call("resources/list", nil); m.Error == nil || m.Error.Code != codeMethodNotFound {
		t.Errorf("unknown method: %+v", m.Error)
	}
	if m = c.call("tools/call", map[string]any{"name": "nope"}); m.Error == nil || m.Error.Code != codeInvalidParams {
		t.Errorf("unknown tool: %+v", m.Error)
	}
	c.sendRaw("{not json")
	if m = c.next(); m.Error == nil || m.Error.Code != codeParseError || string(m.ID) != "null" {
		t.Errorf("parse error: %+v id=%s", m.Error, m.ID)
	}
	c.sendRaw(`[{"jsonrpc":"2.0","id":99,"method":"ping"}]`)
	if m = c.next(); m.Error == nil || m.Error.Code != codeInvalidRequest {
		t.Errorf("batch: %+v", m.Error)
	}
	c.sendRaw(`{"id":7,"method":"ping"}`)
	if m = c.next(); m.Error == nil || m.Error.Code != codeInvalidRequest {
		t.Errorf("missing jsonrpc: %+v", m.Error)
	}

	// Bad arguments are tool errors the model can read, not protocol errors.
	r := c.tool("run_benchmark", map[string]any{"url": "http://example.com", "duraton": 5})
	if !r.IsError || !strings.Contains(r.Content[0].Text, "duraton") {
		t.Errorf("typo not reported: %+v", r)
	}
	// MCP runs are HTTP only: protocol and grpc (with its protoset file path)
	// are unknown arguments, so a tool call cannot make brench read a file.
	r = c.tool("run_benchmark", map[string]any{"url": "example.com:443", "protocol": "grpc", "grpc": map[string]any{"method": "a.B/C", "protoset": "/etc/passwd"}})
	if !r.IsError || !strings.Contains(r.Content[0].Text, "unknown field") {
		t.Errorf("grpc config not refused: %+v", r)
	}
	// Wired features reach their backends; check_regression first resolves its reports.
	r = c.tool("compare_targets", map[string]any{"targetA": "http://a.example", "targetB": "http://b.example", "rounds": 3, "roundSeconds": 1})
	if r.IsError || st.vs == nil || st.vs.TargetA != "http://a.example" {
		t.Errorf("compare_targets: %+v", r)
	}
	r = c.tool("benchmark_llm", map[string]any{"baseUrl": "http://x.example/v1", "model": "m", "durationSeconds": 5})
	if r.IsError || st.llm == nil || st.llm.Model != "m" {
		t.Errorf("benchmark_llm: %+v", r)
	}
	r = c.tool("check_regression", map[string]any{"baselineId": "a", "currentId": "b"})
	if !r.IsError || !strings.Contains(r.Content[0].Text, `no run with id "a"`) || st.reg != nil {
		t.Errorf("check_regression with unknown ids: %+v", r)
	}
}

func TestUnwiredToolsSayNotAvailable(t *testing.T) {
	c := startInProcess(t, Options{Version: "test"})
	for _, name := range []string{"compare_targets", "benchmark_llm", "check_regression"} {
		args := map[string]any{"targetA": "http://a.example", "targetB": "http://b.example"}
		switch name {
		case "benchmark_llm":
			args = map[string]any{"baseUrl": "http://x.example/v1", "model": "m"}
		case "check_regression":
			args = map[string]any{"baselineId": "a", "currentId": "b"}
		}
		r := c.tool(name, args)
		if !r.IsError || !strings.Contains(r.Content[0].Text, "not available in this build") {
			t.Errorf("%s: %+v", name, r)
		}
	}
}

// stubBackends record what the vs, llm and gate tools pass to their backends.
type stubBackends struct {
	vs     *models.VsConfig
	vsLim  models.Limits
	llm    *models.LLMConfig
	llmLim models.Limits
	reg    *RegressionRequest
}

func (s *stubBackends) Compare(_ context.Context, c models.VsConfig, l models.Limits) (models.Comparison, error) {
	s.vs, s.vsLim = &c, l
	return models.Comparison{ID: "vs-1", Status: models.StatusCompleted, Verdict: "fast is 2x faster than slow at p99", Winner: "a",
		A: models.VsSide{Label: c.LabelA, Target: c.TargetA}, B: models.VsSide{Label: c.LabelB, Target: c.TargetB}}, nil
}

func (s *stubBackends) BenchmarkLLM(_ context.Context, c models.LLMConfig, l models.Limits) (models.LLMRun, error) {
	s.llm, s.llmLim = &c, l
	return models.LLMRun{ID: "llm-1", Status: models.StatusCompleted, Verdict: "Throughput keeps scaling", Config: c}, nil
}

func (s *stubBackends) CheckRegression(_ context.Context, r RegressionRequest) (any, bool, error) {
	s.reg = &r
	return map[string]any{"regressed": true}, false, nil
}

func TestBackendsGetParsedConfig(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, p99 float64) string {
		p := filepath.Join(dir, name)
		b, _ := json.Marshal(models.FinalResult{SchemaVersion: models.SchemaVersion, Test: models.Test{ID: name}, Latency: models.LatencyStats{Count: 10, P99: p99}})
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	base, cur := write("base.json", 10), write("cur.json", 20)

	st := &stubBackends{}
	lim := models.DefaultLimits()
	lim.AllowPrivate = true
	c := startInProcess(t, Options{Limits: lim, MaxDurationSeconds: 120, Comparer: st, LLM: st, RegressionChecker: st})

	r := c.tool("compare_targets", map[string]any{"targetA": "http://127.0.0.1:1/a", "targetB": "http://127.0.0.1:2/b",
		"labelA": "fast", "labelB": "slow", "rounds": 4, "roundSeconds": 2, "workers": 3, "allowPrivate": true})
	if r.IsError || st.vs == nil {
		t.Fatalf("compare_targets: %+v", r)
	}
	if v := st.vs; v.TargetA != "http://127.0.0.1:1/a" || v.TargetB != "http://127.0.0.1:2/b" || v.LabelA != "fast" || v.LabelB != "slow" ||
		v.Rounds != 4 || v.RoundSeconds != 2 || v.Base.Workers != 3 || v.Base.DurationSeconds != 2 {
		t.Errorf("vs config = %+v", *v)
	}
	if !st.vsLim.AllowPrivate || st.vsLim.MaxDurationSeconds != 120 {
		t.Errorf("vs limits = %+v", st.vsLim)
	}
	if !strings.Contains(r.Content[0].Text, "2x faster") || !strings.Contains(string(r.Structured), `"winner":"a"`) {
		t.Errorf("compare_targets result = %s / %s", r.Content[0].Text, r.Structured)
	}
	r = c.tool("compare_targets", map[string]any{"targetA": "http://127.0.0.1:1/a", "targetB": "http://127.0.0.1:2/b",
		"rounds": 4, "roundSeconds": 1, "untilConfident": true, "maxRounds": 12, "allowPrivate": true})
	if v := st.vs; r.IsError || !v.UntilConfident || v.MaxRounds != 12 || v.Rounds != 4 {
		t.Errorf("until-confident compare_targets: %+v, config %+v", r, *v)
	}
	// The budget counts the most rounds it could run.
	r = c.tool("compare_targets", map[string]any{"targetA": "http://127.0.0.1:1/a", "targetB": "http://127.0.0.1:2/b",
		"roundSeconds": 3, "untilConfident": true, "allowPrivate": true})
	if !r.IsError || !strings.Contains(r.Content[0].Text, "could run 180s (2 x 30 rounds x 3s)") {
		t.Errorf("until-confident budget: %+v", r)
	}

	r = c.tool("benchmark_llm", map[string]any{"baseUrl": "http://127.0.0.1:3/v1", "model": "m1", "concurrency": []int{1, 4}, "durationSeconds": 10, "maxTokens": 64})
	if r.IsError || st.llm == nil {
		t.Fatalf("benchmark_llm: %+v", r)
	}
	if l := st.llm; l.BaseURL != "http://127.0.0.1:3/v1" || l.Model != "m1" || len(l.Concurrency) != 2 || l.Concurrency[1] != 4 || l.DurationSeconds != 10 || l.MaxTokens != 64 {
		t.Errorf("llm config = %+v", *l)
	}
	if st.llmLim.AllowPrivate {
		t.Error("llm call without allowPrivate got private access")
	}

	r = c.tool("check_regression", map[string]any{"baselinePath": base, "currentPath": cur, "maxRegressionPct": 15})
	if r.IsError || st.reg == nil {
		t.Fatalf("check_regression: %+v", r)
	}
	if st.reg.Baseline.Latency.P99 != 10 || st.reg.Current.Latency.P99 != 20 || st.reg.MaxRegressionPct != 15 {
		t.Errorf("regression request = %+v", *st.reg)
	}
	if !strings.Contains(r.Content[0].Text, "regression") || !strings.Contains(string(r.Structured), `"passed":false`) {
		t.Errorf("check_regression result = %s / %s", r.Content[0].Text, r.Structured)
	}

	// The duration cap is checked before the backend runs.
	st.vs = nil
	r = c.tool("compare_targets", map[string]any{"targetA": "http://127.0.0.1:1/", "targetB": "http://127.0.0.1:2/", "rounds": 10, "roundSeconds": 10, "allowPrivate": true})
	if !r.IsError || st.vs != nil {
		t.Errorf("over-budget comparison reached the backend: %+v", r)
	}
}

func TestPrivateTargetsNeedBothKeys(t *testing.T) {
	url := target(t)
	cases := []struct {
		server, call bool
		want         string
	}{
		{false, false, "--allow-private"},
		{false, true, "--allow-private"},
		{true, false, `"allowPrivate": true`},
	}
	for _, tc := range cases {
		lim := models.DefaultLimits()
		lim.AllowPrivate = tc.server
		c := startInProcess(t, Options{Limits: lim})
		r := c.tool("run_benchmark", map[string]any{"url": url, "durationSeconds": 1, "allowPrivate": tc.call})
		if !r.IsError || !strings.Contains(r.Content[0].Text, tc.want) {
			t.Errorf("server=%v call=%v: %+v", tc.server, tc.call, r.Content)
		}
	}
}

func TestDurationCap(t *testing.T) {
	lim := models.DefaultLimits()
	lim.AllowPrivate = true
	c := startInProcess(t, Options{Limits: lim, MaxDurationSeconds: 5})
	r := c.tool("run_benchmark", map[string]any{"url": target(t), "durationSeconds": 60, "allowPrivate": true})
	if !r.IsError {
		t.Fatalf("60s run allowed with a 5s cap: %+v", r.Content)
	}
}

func TestRunListGetExplain(t *testing.T) {
	dir := t.TempDir()
	lim := models.DefaultLimits()
	lim.AllowPrivate = true
	redacted := false
	c := startInProcess(t, Options{
		Limits: lim, StorePath: filepath.Join(dir, "runs.json"), ReportDir: filepath.Join(dir, "reports"),
		Redact: func(r models.FinalResult) models.FinalResult {
			redacted = true
			r.Test.Config.Headers = map[string]string{"Authorization": "[redacted]"}
			return r
		},
	})
	url := target(t)
	c.id++
	c.send(map[string]any{"jsonrpc": "2.0", "id": c.id, "method": "tools/call", "params": map[string]any{
		"name":      "run_benchmark",
		"arguments": map[string]any{"url": url + "/?token=secret", "requestsPerSecond": 100, "durationSeconds": 2, "allowPrivate": true, "headers": map[string]string{"Authorization": "Bearer secret"}},
		"_meta":     map[string]any{"progressToken": "p1"},
	}})
	// Read until the reply, counting progress notifications on the way.
	progress := 0
	var reply rpcMsg
	for {
		line, err := c.out.ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}
		var m rpcMsg
		if err := json.Unmarshal(line, &m); err != nil {
			t.Fatal(err)
		}
		if m.Method == "notifications/progress" {
			progress++
			continue
		}
		reply = m
		break
	}
	if progress == 0 {
		t.Error("no progress notifications for a 2s run with a progressToken")
	}
	var r callResult
	if err := json.Unmarshal(reply.Result, &r); err != nil {
		t.Fatal(err)
	}
	if r.IsError {
		t.Fatalf("run failed: %s", r.Content[0].Text)
	}
	var sum Summary
	if err := json.Unmarshal(r.Structured, &sum); err != nil {
		t.Fatal(err)
	}
	if sum.Requests < 150 || sum.Executor != models.ExecutorConstantRate || sum.LatencyMs.P99 <= 0 || sum.Omission == nil || !sum.Saved {
		t.Fatalf("summary = %+v", sum)
	}
	if strings.Contains(string(r.Structured), "secret") || strings.Contains(r.Content[0].Text, "secret") {
		t.Error("secret leaked into the tool result")
	}
	if !redacted {
		t.Error("Redact was not called")
	}
	b, err := os.ReadFile(sum.ReportPath)
	if err != nil || !strings.Contains(string(b), `"schemaVersion": 2`) || strings.Contains(string(b), "Bearer") {
		t.Fatalf("report file: %v", err)
	}

	lr := c.tool("list_runs", map[string]any{})
	if lr.IsError || !strings.Contains(string(lr.Structured), sum.ID) {
		t.Fatalf("list_runs = %s", lr.Structured)
	}
	if lr = c.tool("list_runs", map[string]any{"target": "no-such-host"}); !strings.Contains(string(lr.Structured), `"total":0`) {
		t.Errorf("filtered list_runs = %s", lr.Structured)
	}
	gr := c.tool("get_run", map[string]any{"id": sum.ID})
	if gr.IsError || !strings.Contains(string(gr.Structured), `"latencyMs"`) {
		t.Fatalf("get_run = %s", gr.Content[0].Text)
	}
	if gr = c.tool("get_run", map[string]any{"id": sum.ID, "full": true}); !strings.Contains(string(gr.Structured), `"histogram"`) {
		t.Errorf("get_run full lacks histogram")
	}
	if gr = c.tool("get_run", map[string]any{"id": "nope"}); !gr.IsError {
		t.Error("missing run not an error")
	}
	for _, args := range []map[string]any{{"id": sum.ID}, {"path": sum.ReportPath}} {
		ex := c.tool("explain_result", args)
		var e Explanation
		if err := json.Unmarshal(ex.Structured, &e); err != nil || ex.IsError {
			t.Fatalf("explain %v: %v %s", args, err, ex.Content[0].Text)
		}
		if e.Headline == "" || e.Omission == "" || e.Trust == "" || len(e.Findings) == 0 {
			t.Errorf("explanation = %+v", e)
		}
	}
	if ex := c.tool("explain_result", map[string]any{}); !ex.IsError {
		t.Error("explain with no input not an error")
	}
}

func TestExplainClosedAndShortRuns(t *testing.T) {
	r := models.FinalResult{SchemaVersion: 2, DurationSec: 3, SuccessRate: 90, Throughput: 500,
		Test:    models.Test{ID: "x", Status: models.StatusCompleted, Config: models.TestConfig{URL: "https://api.example.com/x?key=abc", Method: "GET", Workers: 50}},
		Metrics: models.MetricsSnapshot{TotalRequests: 50, FailedRequests: 5},
		Latency: models.LatencyStats{Count: 50, P50: 2, P99: 40, P999: 41, Max: 41},
		Errors:  map[string]int64{"timeout": 5},
	}
	e := Explain(r)
	rep := insights.Analyze(r)
	if e.Verdict != rep.Verdict || e.Trust != string(rep.Trust) || len(e.Insights) != len(rep.Findings) || len(e.Findings) != len(rep.Findings) {
		t.Fatalf("explain does not match insights:\n%+v\n%+v", e, rep)
	}
	ids := map[string]bool{}
	for _, f := range e.Insights {
		ids[f.ID] = true
	}
	for _, want := range []string{"timeouts", "closed-loop", "few-samples", "short-run"} {
		if !ids[want] {
			t.Errorf("explanation lacks finding %q: %v", want, e.Findings)
		}
	}
	all := strings.Join(append(append([]string{e.Headline, e.Omission, e.Verdict}, e.Findings...), e.Next...), "\n")
	if !strings.Contains(all, "Not corrected") {
		t.Errorf("closed run lacks the omission note:\n%s", all)
	}
	if strings.Contains(all, "abc") {
		t.Error("query string leaked")
	}
	if e.Trust != "low" {
		t.Errorf("trust = %s", e.Trust)
	}
}

func TestCancelStopsRun(t *testing.T) {
	lim := models.DefaultLimits()
	lim.AllowPrivate = true
	c := startInProcess(t, Options{Limits: lim})
	c.id++
	c.send(map[string]any{"jsonrpc": "2.0", "id": c.id, "method": "tools/call", "params": map[string]any{
		"name": "run_benchmark", "arguments": map[string]any{"url": target(t), "durationSeconds": 30, "requestsPerSecond": 50, "allowPrivate": true, "save": false}}})
	time.Sleep(700 * time.Millisecond)
	// ping still answers while the run is going.
	c.send(map[string]any{"jsonrpc": "2.0", "id": "ping-1", "method": "ping"})
	if m := c.next(); string(m.ID) != `"ping-1"` {
		t.Fatalf("ping blocked by a running tool: %s", m.ID)
	}
	start := time.Now()
	c.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/cancelled", "params": map[string]any{"requestId": c.id, "reason": "test"}})
	// MCP: no response to a cancelled request. The run stops and frees the
	// load slot; c.call fails on a reply with another id, so a late answer
	// to the cancelled call would show up here.
	for {
		r := c.tool("run_benchmark", map[string]any{"url": target(t), "durationSeconds": 1, "requestsPerSecond": 5, "allowPrivate": true, "save": false})
		if !r.IsError {
			break
		}
		if !strings.Contains(r.Content[0].Text, "is running") {
			t.Fatalf("second run: %+v", r)
		}
		if time.Since(start) > 10*time.Second {
			t.Fatal("cancel did not stop the run")
		}
		time.Sleep(100 * time.Millisecond)
	}
	c.send(map[string]any{"jsonrpc": "2.0", "id": "ping-2", "method": "ping"})
	if m := c.next(); string(m.ID) != `"ping-2"` {
		t.Fatalf("a reply to the cancelled call arrived: %s %s", m.ID, m.Result)
	}
}

func TestExplainNamesAStall(t *testing.T) {
	r := models.FinalResult{
		Test:        models.Test{Config: models.TestConfig{Executor: models.ExecutorConstantRate, RequestsPerSecond: 100}},
		Metrics:     models.MetricsSnapshot{TotalRequests: 1000},
		TargetRPS:   100,
		Throughput:  100,
		Latency:     models.LatencyStats{Count: 1000, P50: 1.3, P99: 486},
		ServiceTime: &models.LatencyStats{Count: 1000, P50: 1.2, P99: 480},
		Omission:    &models.OmissionReport{Executor: models.ExecutorConstantRate, Corrected: true, ServiceP99Ms: 480, CorrectedP99Ms: 486},
	}
	got := strings.Join(Explain(r).Findings, "\n")
	if !strings.Contains(got, "stall") || strings.Contains(got, "kept up") {
		t.Fatalf("findings must name the stall, not say it kept up:\n%s", got)
	}
}

// ALLOW_LOOPBACK in the environment of brench mcp (set for brench run or
// serve) let every tool call reach this machine without the call's own
// "allowPrivate": true; the two-key rule covers loopback too.
func TestLoopbackNeedsTheCallsKey(t *testing.T) {
	url := target(t)
	lim := models.DefaultLimits()
	lim.AllowLoopback = true
	c := startInProcess(t, Options{Limits: lim})
	r := c.tool("run_benchmark", map[string]any{"url": url, "durationSeconds": 1, "workers": 1, "save": false})
	if !r.IsError || !strings.Contains(r.Content[0].Text, `"allowPrivate": true`) {
		t.Errorf("loopback run without the call's key: %+v", r.Content)
	}
	r = c.tool("run_benchmark", map[string]any{"url": url, "durationSeconds": 1, "workers": 1, "save": false, "allowPrivate": true})
	if r.IsError {
		t.Errorf("loopback run with both keys: %+v", r.Content)
	}
	r = c.tool("run_benchmark", map[string]any{"url": "http://10.0.0.1/", "durationSeconds": 1, "allowPrivate": true})
	if !r.IsError || !strings.Contains(r.Content[0].Text, "--allow-private") {
		t.Errorf("private network under loopback only: %+v", r.Content)
	}
}

// compare_targets refuses fewer than 3 fixed rounds before any load, as the
// CLI does; with untilConfident rounds is the batch per look.
func TestCompareTargetsRoundsRule(t *testing.T) {
	st := &stubBackends{}
	lim := models.DefaultLimits()
	lim.AllowPrivate = true
	c := startInProcess(t, Options{Limits: lim, MaxDurationSeconds: 600, Comparer: st})
	for _, rounds := range []int{1, 2} {
		st.vs = nil
		r := c.tool("compare_targets", map[string]any{"targetA": "http://127.0.0.1:1/a", "targetB": "http://127.0.0.1:2/b",
			"rounds": rounds, "roundSeconds": 1, "allowPrivate": true})
		if !r.IsError || st.vs != nil || !strings.Contains(r.Content[0].Text, "too few to compare: use 3 or more") {
			t.Errorf("rounds %d: %+v (ran: %v)", rounds, r, st.vs != nil)
		}
	}
	st.vs = nil
	r := c.tool("compare_targets", map[string]any{"targetA": "http://127.0.0.1:1/a", "targetB": "http://127.0.0.1:2/b",
		"rounds": 2, "roundSeconds": 1, "untilConfident": true, "maxRounds": 6, "allowPrivate": true})
	if r.IsError || st.vs == nil {
		t.Errorf("until-confident rounds 2: %+v", r)
	}
	r = c.tool("compare_targets", map[string]any{"targetA": "http://127.0.0.1:1/a", "targetB": "http://127.0.0.1:2/b", "rounds": 51})
	if !r.IsError || !strings.Contains(r.Content[0].Text, "out of range") {
		t.Errorf("rounds 51: %+v", r)
	}
}
