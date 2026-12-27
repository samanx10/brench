package importer

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeMCP is a minimal Streamable HTTP MCP server for the importer's tests
// (scripts/fakemcp is the full one, for runs).
type fakeMCP struct {
	stateless, sse, spaced bool
	pageSize               int
	tools                  []map[string]any
	noTools                bool   // initialize without the tools capability
	status                 int    // answer every request with this status
	contentType            string // override the response type
	initErr                bool   // initialize answers a JSON-RPC error

	mu       sync.Mutex
	headers  []http.Header // every request's headers
	methods  []string
	deletes  int
	notified bool
}

func (f *fakeMCP) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.headers = append(f.headers, r.Header.Clone())
		f.mu.Unlock()
		if f.status != 0 {
			http.Error(w, "nope", f.status)
			return
		}
		if r.Method == http.MethodDelete {
			f.mu.Lock()
			f.deletes++
			f.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var req struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id"`
			Method  string          `json:"method"`
			Params  struct {
				Cursor string `json:"cursor"`
			} `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.JSONRPC != "2.0" {
			http.Error(w, "bad JSON-RPC", http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.methods = append(f.methods, req.Method)
		f.mu.Unlock()
		if !f.stateless && req.Method != "initialize" && r.Header.Get("Mcp-Session-Id") != "s-1" {
			http.Error(w, "unknown session", http.StatusNotFound)
			return
		}
		if req.Method == "notifications/initialized" {
			f.mu.Lock()
			f.notified = true
			f.mu.Unlock()
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any
		switch req.Method {
		case "initialize":
			if !f.stateless {
				w.Header().Set("Mcp-Session-Id", "s-1")
			}
			caps := map[string]any{"tools": map[string]any{}}
			if f.noTools {
				caps = map[string]any{}
			}
			result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": caps, "serverInfo": map[string]any{"name": "fake", "version": "0.1"}}
			if f.initErr {
				f.write(w, map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32602, "message": "unsupported version"}})
				return
			}
		case "tools/list":
			start := 0
			if req.Params.Cursor != "" {
				start, _ = strconv.Atoi(req.Params.Cursor)
			}
			end := len(f.tools)
			if f.pageSize > 0 && start+f.pageSize < end {
				end = start + f.pageSize
			}
			res := map[string]any{"tools": f.tools[start:end]}
			if end < len(f.tools) {
				res["nextCursor"] = strconv.Itoa(end)
			}
			result = res
		}
		f.write(w, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	})
}

func (f *fakeMCP) write(w http.ResponseWriter, msg any) {
	var b []byte
	if f.spaced {
		b, _ = json.MarshalIndent(msg, "", " ")
	} else {
		b, _ = json.Marshal(msg)
	}
	ct := "application/json"
	if f.sse {
		ct = "text/event-stream"
	}
	if f.contentType != "" {
		ct = f.contentType
	}
	w.Header().Set("Content-Type", ct)
	if f.sse {
		// a log notification first, as servers may send before the answer
		fmt.Fprintf(w, ": comment\nevent: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/message\",\"params\":{}}\n\n")
		fmt.Fprintf(w, "event: message\ndata: %s\n\n", strings.ReplaceAll(string(b), "\n", "\ndata: "))
		return
	}
	_, _ = w.Write(b)
}

func tool(name string, required []string, ann map[string]any, props map[string]any) map[string]any {
	t := map[string]any{"name": name, "inputSchema": map[string]any{"type": "object", "properties": props, "required": required}}
	if ann != nil {
		t["annotations"] = ann
	}
	return t
}

func standardTools() []map[string]any {
	return []map[string]any{
		tool("ping", nil, map[string]any{"readOnlyHint": true}, nil),
		tool("echo", []string{"text"}, map[string]any{"readOnlyHint": true}, map[string]any{"text": map[string]any{"type": "string"}}),
		tool("add", []string{"a", "b"}, map[string]any{"readOnlyHint": true}, map[string]any{"a": map[string]any{"type": "integer"}, "b": map[string]any{"type": "number"}}),
		tool("delete_all", nil, map[string]any{"destructiveHint": true}, nil),
		tool("write", nil, nil, nil),
	}
}

func runImport(t *testing.T, f *fakeMCP, o MCPOptions) (MCPResult, error) {
	t.Helper()
	if f.tools == nil {
		f.tools = standardTools()
	}
	srv := httptest.NewServer(f.handler(t))
	t.Cleanup(srv.Close)
	o.URL = srv.URL + "/mcp"
	o.Client = srv.Client()
	return ImportMCP(context.Background(), o)
}

func mcpStepNames(cfg MCPResult) []string {
	var out []string
	for _, s := range cfg.Config.Scenario.Steps {
		out = append(out, s.Name)
	}
	return out
}

func TestImportMCPTransports(t *testing.T) {
	args := map[string]MCPArgs{"echo": {Object: map[string]any{"text": "hi {{randString 4}}"}}}
	cases := []struct {
		name            string
		f               *fakeMCP
		stateful, sse   bool
		isError         string
		sessionInConfig bool
	}{
		{"json stateful", &fakeMCP{}, true, false, `"isError":true`, true},
		{"json stateless", &fakeMCP{stateless: true}, false, false, `"isError":true`, false},
		{"sse stateful", &fakeMCP{sse: true}, true, true, `"isError":true`, true},
		{"sse stateless spaced", &fakeMCP{sse: true, stateless: true, spaced: true}, false, true, `"isError": true`, false},
		{"paginated", &fakeMCP{pageSize: 2}, true, false, `"isError":true`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.f
			res, err := runImport(t, f, MCPOptions{Args: args, Headers: map[string]string{"X-Tenant": "acme"}})
			if err != nil {
				t.Fatal(err)
			}
			if res.Server.Stateful != tc.stateful || res.Server.SSE != tc.sse || res.Server.Tools != 5 || res.Server.Name != "fake" {
				t.Fatalf("server %+v", res.Server)
			}
			want := "initialize,notifications/initialized,tools/call ping,tools/call echo,tools/call write"
			if got := strings.Join(mcpStepNames(res), ","); got != want {
				t.Fatalf("steps %s, want %s", got, want)
			}
			steps := res.Config.Scenario.Steps
			if !steps[0].Once || !steps[1].Once || steps[2].Once {
				t.Fatalf("once flags: %+v", steps[:3])
			}
			_, extracts := steps[0].Extract["session"]
			_, sends := steps[2].Headers["Mcp-Session-Id"]
			if extracts != tc.sessionInConfig || sends != tc.sessionInConfig {
				t.Fatalf("session: extract %v, header %v", extracts, sends)
			}
			if steps[2].Headers["MCP-Protocol-Version"] != "2025-06-18" || steps[0].Headers["MCP-Protocol-Version"] != "" {
				t.Fatalf("protocol headers %v / %v", steps[0].Headers, steps[2].Headers)
			}
			if res.Config.Headers["X-Tenant"] != "acme" || !strings.Contains(res.Config.Headers["Accept"], "text/event-stream") {
				t.Fatalf("headers %v", res.Config.Headers)
			}
			echo := steps[3]
			if echo.Body != `{"jsonrpc":"2.0","id":{{.RandInt}},"method":"tools/call","params":{"name":"echo","arguments":{"text":"hi {{randString 4}}"}}}` {
				t.Fatalf("echo body %s", echo.Body)
			}
			if len(echo.Check) != 3 || echo.Check[0].Status != "2xx" || echo.Check[2].NotContains != tc.isError {
				t.Fatalf("checks %+v", echo.Check)
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if !f.notified {
				t.Fatal("no notifications/initialized")
			}
			if tc.stateful && f.deletes != 1 {
				t.Fatalf("session closed %d times, want 1", f.deletes)
			}
			for _, h := range f.headers {
				if h.Get("X-Tenant") != "acme" {
					t.Fatal("the -H header was not sent at import")
				}
			}
			skipped := map[string]string{}
			for _, s := range res.Skipped {
				skipped[s.What] = s.Why
			}
			if !strings.Contains(skipped["tool add"], "needs arguments a, b") || !strings.Contains(skipped["tool delete_all"], "--include-destructive") {
				t.Fatalf("skipped %v", res.Skipped)
			}
			notes := strings.Join(res.Notes, "\n")
			if !strings.Contains(notes, "not marked read-only, called on every pick: write") {
				t.Fatalf("notes %q", notes)
			}
		})
	}
}

func TestImportMCPPicking(t *testing.T) {
	cases := []struct {
		name  string
		o     MCPOptions
		steps string
		err   string
	}{
		{"tools in flag order", MCPOptions{Tools: []string{"write", "ping"}}, "tools/call write,tools/call ping", ""},
		{"destructive on request", MCPOptions{Tools: []string{"delete_all"}, IncludeDestructive: true}, "tools/call delete_all", ""},
		{"destructive named but not allowed", MCPOptions{Tools: []string{"delete_all"}}, "", "no tool left to call"},
		{"unknown tool", MCPOptions{Tools: []string{"nope"}}, "", `the server has no tool "nope" (it has: ping, echo, add, delete_all, write)`},
		{"unknown weight", MCPOptions{Weights: map[string]int{"nope": 2}}, "", `--weight: the server has no tool "nope"`},
		{"step limit", MCPOptions{MaxSteps: 3}, "tools/call ping", ""},
		{"too few steps", MCPOptions{MaxSteps: 2}, "", "leaves no room for a tool"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := runImport(t, &fakeMCP{}, tc.o)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("err %v, want %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(mcpStepNames(res)[2:], ","); got != tc.steps {
				t.Fatalf("steps %s, want %s", got, tc.steps)
			}
		})
	}
}

func TestImportMCPWeightsAndArgs(t *testing.T) {
	args, err := ParseMCPArgs([]byte(`
add: {a: "{{randInt 1 100}}", b: "{{randInt 1 9}}", note: '{{randItem "x" "y"}}'}
echo: '{"text": "{{uuid}}"}'
ghost: {}
`))
	if err != nil {
		t.Fatal(err)
	}
	res, err := runImport(t, &fakeMCP{}, MCPOptions{Args: args, Weights: map[string]int{"add": 5}, Tools: []string{"add", "echo"}})
	if err != nil {
		t.Fatal(err)
	}
	steps := res.Config.Scenario.Steps
	add, echo := steps[2], steps[3]
	if add.Weight != 5 || echo.Weight != 1 {
		t.Fatalf("weights %d %d", add.Weight, echo.Weight)
	}
	// a and b are numbers in the schema: their templates go in unquoted.
	// note is not in the schema: a string, with the template's quotes kept.
	wantArgs := `"arguments":{"a":{{randInt 1 100}},"b":{{randInt 1 9}},"note":"{{randItem "x" "y"}}"}`
	if !strings.Contains(add.Body, wantArgs) {
		t.Fatalf("add body %s, want %s", add.Body, wantArgs)
	}
	if !strings.Contains(echo.Body, `"arguments":{"text": "{{uuid}}"}`) {
		t.Fatalf("echo body %s", echo.Body)
	}
	if !strings.Contains(strings.Join(res.Notes, "\n"), `arguments for "ghost", which the server does not list`) {
		t.Fatalf("notes %v", res.Notes)
	}
}

func TestParseMCPArgs(t *testing.T) {
	cases := []struct {
		in, err string
	}{
		{`{"echo": {"text": "a"}}`, ""},
		{"echo:\n  text: a\nping:\n", ""},
		{"echo: [1, 2]", "arguments must be an object"},
		{"echo: hello", "must be a JSON object"},
		{"echo: {a: [", "not JSON or YAML"},
	}
	for _, tc := range cases {
		_, err := ParseMCPArgs([]byte(tc.in))
		if (tc.err == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tc.err)) {
			t.Errorf("%q: err %v, want %q", tc.in, err, tc.err)
		}
	}
}

func TestImportMCPErrors(t *testing.T) {
	cases := []struct {
		name string
		f    *fakeMCP
		o    MCPOptions
		err  string
	}{
		{"unauthorized", &fakeMCP{status: 401}, MCPOptions{}, "initialize: HTTP 401: nope (pass the server's credentials with --bearer TOKEN"},
		{"not found", &fakeMCP{status: 404}, MCPOptions{}, "is this the MCP endpoint?"},
		{"html", &fakeMCP{contentType: "text/html"}, MCPOptions{}, `the response is "text/html", not application/json or text/event-stream`},
		{"rpc error", &fakeMCP{initErr: true}, MCPOptions{}, "JSON-RPC error -32602: unsupported version"},
		{"no tools capability", &fakeMCP{noTools: true}, MCPOptions{}, "does not offer tools"},
		{"no tools", &fakeMCP{tools: []map[string]any{}}, MCPOptions{}, "lists no tools"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.f
			_, err := runImport(t, f, tc.o)
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Fatalf("err %v, want %q", err, tc.err)
			}
		})
	}
	if _, err := ImportMCP(context.Background(), MCPOptions{URL: "stdio://x"}); err == nil || !strings.Contains(err.Error(), "not an http(s) URL") {
		t.Fatalf("err %v", err)
	}
}

func TestReadSSEStopsAtTheAnswer(t *testing.T) {
	c := &mcpClient{}
	body := "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":7,\n data: \"result\":{}}\n\n" // malformed on purpose: data line with a space
	if _, err := c.readSSE(strings.NewReader(body), 7); err == nil {
		t.Fatal("want an error for a broken event")
	}
	multi := "data: {\"jsonrpc\":\"2.0\",\ndata: \"id\":3,\"result\":{\"ok\":true}}\n\n"
	m, err := c.readSSE(strings.NewReader(multi), 3)
	if err != nil || string(m.Result) != `{"ok":true}` {
		t.Fatalf("multi-line data: %v %v", m, err)
	}
	if _, err := c.readSSE(strings.NewReader("data: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{}}\n\n"), 2); err == nil || !strings.Contains(err.Error(), "without an answer") {
		t.Fatalf("err %v", err)
	}
}
