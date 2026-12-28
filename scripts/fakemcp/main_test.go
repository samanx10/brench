package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/cli"
	"github.com/samanx10/brench/internal/models"
)

// post sends one JSON-RPC message with the usual client headers; extra
// headers are name, value pairs.
func post(t *testing.T, url, body string, extra ...string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(extra); i += 2 {
		req.Header.Set(extra[i], extra[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

const initBody = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`

func TestProtocolRules(t *testing.T) {
	s := New(Config{})
	srv := httptest.NewServer(s)
	defer srv.Close()
	u := srv.URL + "/mcp"
	init := post(t, u, initBody)
	sid := init.Header.Get("Mcp-Session-Id")
	if init.StatusCode != 200 || sid == "" {
		t.Fatalf("initialize: %d, session %q", init.StatusCode, sid)
	}
	call := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"add","arguments":{"a":2,"b":3}}}`
	cases := []struct {
		name   string
		body   string
		hdr    []string
		status int
		has    string
	}{
		{"no session", call, nil, 400, "missing Mcp-Session-Id"},
		{"unknown session", call, []string{"Mcp-Session-Id", "nope"}, 404, "unknown session"},
		{"bad protocol header", call, []string{"Mcp-Session-Id", sid, "MCP-Protocol-Version", "1999-01-01"}, 400, "unsupported MCP-Protocol-Version"},
		{"not JSON-RPC", `{"id":1,"method":"x"}`, []string{"Mcp-Session-Id", sid}, 400, "JSON-RPC 2.0"},
		{"notification", `{"jsonrpc":"2.0","method":"notifications/initialized"}`, []string{"Mcp-Session-Id", sid}, 202, ""},
		{"call", call, []string{"Mcp-Session-Id", sid, "MCP-Protocol-Version", "2025-06-18"}, 200, `"text":"5"`},
		{"fail tool", `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"fail","arguments":{}}}`, []string{"Mcp-Session-Id", sid}, 200, `"isError":true`},
		{"missing argument", `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"echo","arguments":{}}}`, []string{"Mcp-Session-Id", sid}, 200, `"code":-32602`},
		{"unknown method", `{"jsonrpc":"2.0","id":5,"method":"resources/list"}`, []string{"Mcp-Session-Id", sid}, 200, `"code":-32601`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := post(t, u, tc.body, tc.hdr...)
			b, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != tc.status || !strings.Contains(string(b), tc.has) {
				t.Fatalf("%d %s, want %d with %q", resp.StatusCode, b, tc.status, tc.has)
			}
		})
	}
	// Accept must list both types.
	req, _ := http.NewRequest(http.MethodPost, u, strings.NewReader(initBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusNotAcceptable {
		t.Fatalf("Accept without event-stream: %v %v", resp, err)
	}
	// DELETE ends the session; then it is unknown.
	req, _ = http.NewRequest(http.MethodDelete, u, nil)
	req.Header.Set("Mcp-Session-Id", sid)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE: %v %v", resp, err)
	}
	if resp := post(t, u, call, "Mcp-Session-Id", sid); resp.StatusCode != 404 {
		t.Fatalf("after DELETE: %d", resp.StatusCode)
	}
	if st := s.Stats(); st.Initialize != 1 || st.Calls["add"] != 1 || st.Calls["fail"] != 1 || st.Sessions != 0 {
		t.Fatalf("stats %+v", st)
	}
}

func TestSSEAndPages(t *testing.T) {
	srv := httptest.NewServer(New(Config{Stateless: true, SSE: true, PageSize: 2}))
	defer srv.Close()
	u := srv.URL + "/mcp"
	resp := post(t, u, initBody)
	if resp.Header.Get("Mcp-Session-Id") != "" || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("headers %v", resp.Header)
	}
	b, _ := io.ReadAll(resp.Body)
	if !strings.HasPrefix(string(b), "event: message\ndata: {") || !strings.HasSuffix(string(b), "}\n\n") {
		t.Fatalf("SSE body %q", b)
	}
	resp = post(t, u, `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{"cursor":"4"}}`)
	b, _ = io.ReadAll(resp.Body)
	if !strings.Contains(string(b), `"delete_all"`) || strings.Contains(string(b), "nextCursor") {
		t.Fatalf("last page %s", b)
	}
}

func brench(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := cli.New(cli.BuildInfo{Version: "test"}, &out, &errb).Main(args)
	return code, out.String(), errb.String()
}

// TestImportedConfigRuns is the end-to-end proof: brench import mcp writes
// a config from the server, and brench run with it opens one session per
// virtual user, then spreads calls over the tools by weight, and the
// checks catch the tool that reports isError (exit 1: a check failed on
// every response).
func TestImportedConfigRuns(t *testing.T) {
	if testing.Short() {
		t.Skip("runs load")
	}
	for _, cfg := range []Config{{}, {SSE: true}, {Stateless: true}} {
		name := "stateful"
		if cfg.SSE {
			name = "sse"
		} else if cfg.Stateless {
			name = "stateless"
		}
		t.Run(name, func(t *testing.T) {
			cfg.Slow = 5 * time.Millisecond
			s := New(cfg)
			srv := httptest.NewServer(s)
			defer srv.Close()
			dir := t.TempDir()
			args := filepath.Join(dir, "args.yaml")
			if err := os.WriteFile(args, []byte("echo: {text: \"hi {{randString 4}}\"}\nadd: {a: \"{{randInt 1 10}}\", b: 2}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			cfgPath := filepath.Join(dir, "mcp.yaml")
			code, out, errb := brench(t, "import", "mcp", srv.URL+"/mcp", "--allow-private", "--args", args, "--weight", "echo=4", "-o", cfgPath)
			if code != 0 {
				t.Fatalf("import: exit %d\n%s\n%s", code, out, errb)
			}
			if !strings.Contains(errb, "skipped tool delete_all: marked destructive") {
				t.Fatalf("stderr %s", errb)
			}
			imports := s.Stats().Initialize
			jsonPath := filepath.Join(dir, "out.json")
			const workers = 3
			code, out, errb = brench(t, "run", "-f", cfgPath, "-c", "3", "-d", "2s", "--allow-private", "--no-live", "-q", "--json", jsonPath)
			// the fail tool reports isError on every call, so its check fails
			// on every response: the run exits 1 and says which check
			if code != 1 || !strings.Contains(out+errb, "tools/call fail: no isError: true") {
				t.Fatalf("run: exit %d (want 1 naming the fail tool's check)\n%s\n%s", code, out, errb)
			}
			data, err := os.ReadFile(jsonPath)
			if err != nil {
				t.Fatal(err)
			}
			var res models.FinalResult
			if err := json.Unmarshal(data, &res); err != nil {
				t.Fatal(err)
			}
			steps := map[string]models.StepStats{}
			for _, st := range res.Steps {
				steps[st.Name] = st
			}
			if got := s.Stats().Initialize - imports; got != workers || steps["initialize"].Requests != workers || steps["notifications/initialized"].Requests != workers {
				t.Fatalf("initialize ran %d times at the server, steps %+v; want once per worker (%d)", got, steps, workers)
			}
			for _, n := range []string{"echo", "add", "slow", "fail"} {
				st := steps["tools/call "+n]
				if st.Requests == 0 || st.Failed != 0 {
					t.Fatalf("tools/call %s: %+v", n, st)
				}
				if int(st.Requests) != s.Stats().Calls[n] {
					t.Fatalf("tools/call %s: brench counted %d, the server %d", n, st.Requests, s.Stats().Calls[n])
				}
			}
			if _, ok := steps["tools/call delete_all"]; ok {
				t.Fatal("the destructive tool was called")
			}
			if e, a := steps["tools/call echo"].Requests, steps["tools/call add"].Requests; e < 2*a {
				t.Fatalf("echo has weight 4, add 1: %d vs %d calls", e, a)
			}
			for _, c := range res.Checks {
				want := c.Step == "tools/call fail" && c.Name == "no isError: true"
				if (c.Fails > 0) != want || c.Passes+c.Fails == 0 {
					t.Fatalf("check %s: %s passed %d, failed %d (checks %+v)", c.Step, c.Name, c.Passes, c.Fails, res.Checks)
				}
			}
			if st := s.Stats(); st.Rejected != 0 {
				t.Fatalf("the server refused %d requests", st.Rejected)
			}
		})
	}
}

// TestExpiredSessionsRenewed: a server that ends each session after a few
// tool calls answers 404; brench runs the set-up again for that user, once
// per expiry, and says how often.
func TestExpiredSessionsRenewed(t *testing.T) {
	if testing.Short() {
		t.Skip("runs load")
	}
	for _, sse := range []bool{false, true} {
		s := New(Config{ExpireAfter: 7, SSE: sse, Slow: time.Millisecond})
		srv := httptest.NewServer(s)
		dir := t.TempDir()
		args := filepath.Join(dir, "args.yaml")
		if err := os.WriteFile(args, []byte("echo: {text: hi}\nadd: {a: 1, b: 2}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cfgPath := filepath.Join(dir, "mcp.yaml")
		if code, out, errb := brench(t, "import", "mcp", srv.URL+"/mcp", "--allow-private", "--args", args, "--tools", "echo,add", "-o", cfgPath); code != 0 {
			t.Fatalf("import: exit %d\n%s\n%s", code, out, errb)
		}
		jsonPath := filepath.Join(dir, "out.json")
		_, out, errb := brench(t, "run", "-f", cfgPath, "-c", "2", "-d", "2s", "--allow-private", "--no-live", "--json", jsonPath)
		srv.Close()
		data, err := os.ReadFile(jsonPath)
		if err != nil {
			t.Fatalf("%v\n%s\n%s", err, out, errb)
		}
		var res models.FinalResult
		if err := json.Unmarshal(data, &res); err != nil {
			t.Fatal(err)
		}
		var renewals, notFound int64
		for _, st := range res.Steps {
			renewals += st.SessionRenewals
			notFound += st.StatusCodes[404]
		}
		st := s.Stats()
		if st.Expired == 0 || renewals == 0 {
			t.Fatalf("sse=%v: expired %d, renewals %d", sse, st.Expired, renewals)
		}
		// Each expiry is one 404 and one renewal (the run's last expiries may
		// fall after the measured window ends).
		if renewals != notFound || renewals > int64(st.Expired) || renewals < int64(st.Expired)-2 {
			t.Fatalf("sse=%v: server expired %d sessions, brench saw %d 404s and renewed %d", sse, st.Expired, notFound, renewals)
		}
		var calls int
		for _, n := range st.Calls {
			calls += n
		}
		if int64(calls) < 5*notFound {
			t.Fatalf("sse=%v: %d calls answered for %d 404s: the users kept expired sessions", sse, calls, notFound)
		}
		if !strings.Contains(out, "MCP session renewed") {
			t.Fatalf("sse=%v: the report does not say the sessions were renewed:\n%s", sse, out)
		}
	}
}
