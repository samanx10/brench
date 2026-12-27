package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"gopkg.in/yaml.v3"
)

// mcpTarget is a tiny stateful MCP server with two tools; it records the
// Authorization headers it saw.
func mcpTarget(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auth = append(auth, r.Header.Get("Authorization"))
		mu.Unlock()
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		var result any
		switch req.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "abc")
			result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "notes", "version": "2.0"}}
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
			return
		case "tools/list":
			result = map[string]any{"tools": []any{
				map[string]any{"name": "search", "inputSchema": map[string]any{"type": "object", "required": []string{"q"}}},
				map[string]any{"name": "recent", "inputSchema": map[string]any{"type": "object"}, "annotations": map[string]any{"readOnlyHint": true}},
			}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), auth...) }
}

func TestImportMCPWritesConfig(t *testing.T) {
	srv, auth := mcpTarget(t)
	dir := t.TempDir()
	args := filepath.Join(dir, "args.json")
	if err := os.WriteFile(args, []byte(`{"search": {"q": "load {{randInt 1 9}}"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a, out, errb, _ := testApp(t)
	code := a.Main([]string{"import", "mcp", srv.URL + "/mcp", "--allow-private", "--bearer", "s3cret-token", "--args", args, "--weight", "search=3"})
	if code != ExitOK {
		t.Fatalf("exit %d\n%s", code, errb)
	}
	for _, h := range auth() {
		if h != "Bearer s3cret-token" {
			t.Fatalf("import sent Authorization %q", h)
		}
	}
	text := out.String()
	if strings.Contains(text, "s3cret-token") || !strings.Contains(text, "Authorization: Bearer ${env:TOKEN}") {
		t.Fatalf("the token is not redacted:\n%s", text)
	}
	for _, want := range []string{
		"# Imported by brench import mcp from notes 2.0, protocol 2025-06-18: 2 of 2 tools, weighted mode.",
		"# The server is stateful: each virtual user opens its own session",
		"session: header:Mcp-Session-Id",
		"Mcp-Session-Id: '{{.Vars.session}}'",
		`"arguments":{"q":"load {{randInt 1 9}}"}`,
		"weight: 3",
		"name: notes",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in\n%s", want, text)
		}
	}
	if !strings.Contains(errb.String(), "note: not marked read-only, called on every pick: search") || !strings.Contains(errb.String(), "set TOKEN") {
		t.Fatalf("stderr %s", errb)
	}
	var cfg struct {
		Workers  int `yaml:"workers"`
		Scenario struct {
			Steps []struct {
				Name string `yaml:"name"`
				Once bool   `yaml:"once"`
			} `yaml:"steps"`
		} `yaml:"scenario"`
	}
	if err := yaml.Unmarshal(out.Bytes(), &cfg); err != nil || len(cfg.Scenario.Steps) != 4 || !cfg.Scenario.Steps[0].Once || cfg.Workers != defaultConcurrency {
		t.Fatalf("config %+v %v", cfg, err)
	}

	// --show-secrets keeps the token; -o writes the file.
	a, _, errb, _ = testApp(t)
	path := filepath.Join(dir, "mcp.yaml")
	if code := a.Main([]string{"import", "mcp", "--allow-private", "--show-secrets", "-H", "Authorization: Bearer s3cret-token", srv.URL + "/mcp", "--tools", "recent", "-o", path, "--name", "notes-load"}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, errb)
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), "Bearer s3cret-token") || strings.Contains(string(b), "tools/call search") || !strings.Contains(string(b), "name: notes-load") {
		t.Fatalf("file:\n%s", b)
	}
	if !strings.Contains(errb.String(), "wrote "+path+" (3 steps)") {
		t.Fatalf("stderr %s", errb)
	}
}

func TestImportMCPUsage(t *testing.T) {
	srv, _ := mcpTarget(t)
	cases := []struct {
		name string
		args []string
		code int
		want string
	}{
		{"no url", []string{"import", "mcp"}, ExitUsage, "want the server's URL"},
		{"stdio command", []string{"import", "mcp", "npx", "server"}, ExitUsage, "got 2 arguments"},
		{"not a url", []string{"import", "mcp", "./server.js"}, ExitUsage, "is not an http(s) URL"},
		{"private refused", []string{"import", "mcp", srv.URL + "/mcp"}, ExitUsage, "--allow-private"},
		{"bad weight", []string{"import", "mcp", srv.URL, "--weight", "search=0"}, ExitUsage, "want name=N"},
		{"bad header", []string{"import", "mcp", srv.URL, "-H", "nocolon"}, ExitUsage, "want 'Name: value'"},
		{"two auths", []string{"import", "mcp", srv.URL, "--allow-private", "--bearer", "x", "-H", "Authorization: Basic y"}, ExitUsage, "keep one"},
		{"max steps", []string{"import", "mcp", srv.URL, "--max-steps", "2"}, ExitUsage, "--max-steps must be between 3 and 20"},
		{"missing args file", []string{"import", "mcp", srv.URL, "--args", "nope.yaml"}, ExitUsage, "--args:"},
		{"unknown tool", []string{"import", "mcp", srv.URL + "/mcp", "--allow-private", "--tools", "nope"}, ExitRunFailed, `has no tool "nope" (it has: search, recent)`},
		{"typo", []string{"import", "mpc"}, ExitUsage, "did you mean 'brench import mcp'?"},
		{"help", []string{"import", "mcp", "--help"}, ExitOK, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, out, errb, _ := testApp(t)
			if code := a.Main(tc.args); code != tc.code || !strings.Contains(errb.String(), tc.want) {
				t.Fatalf("exit %d, want %d; stderr %q, want %q", code, tc.code, errb, tc.want)
			}
			if tc.name == "help" && !strings.Contains(out.String(), "brench import mcp <URL> [flags]") {
				t.Fatalf("help: %s", out)
			}
		})
	}
}

func TestImportHelpListsMCP(t *testing.T) {
	a, out, _, _ := testApp(t)
	if code := a.Main([]string{"help", "import"}); code != ExitOK {
		t.Fatal(code)
	}
	text := out.String()
	mcp, examples := strings.Index(text, "--include-destructive"), strings.Index(text, "Examples:")
	if !strings.Contains(text, "brench import mcp <URL> [flags]") || mcp < 0 || mcp > examples {
		t.Fatalf("help import:\n%s", text)
	}
}
