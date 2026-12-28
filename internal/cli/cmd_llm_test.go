package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func llmApp(env map[string]string) (*App, *bytes.Buffer, *bytes.Buffer) {
	var out, errb bytes.Buffer
	a := New(BuildInfo{}, &out, &errb)
	a.getenv = func(k string) string { return env[k] }
	a.isTTY = func(io.Writer) bool { return false }
	return a, &out, &errb
}

func TestLLMCommand(t *testing.T) {
	// The sweep runs at concurrency 2, so the handler runs on two goroutines.
	var mu sync.Mutex
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auth = r.Header.Get("Authorization")
		mu.Unlock()
		for _, s := range []string{"a", "b", "c"} {
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", s)
		}
		fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":3}}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()

	shareDir := filepath.Join(t.TempDir(), "share")
	a, out, errb := llmApp(map[string]string{"K": "sk-hidden"})
	code := a.Main([]string{"llm", "--base-url", srv.URL + "/v1", "--model", "m", "--allow-private", "-c", "1,2", "-n", "4", "--api-key-env", "K", "--json", "-", "--share-dir", shareDir})
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	mu.Lock()
	gotAuth := auth
	mu.Unlock()
	if gotAuth != "Bearer sk-hidden" {
		t.Fatalf("auth %q", gotAuth)
	}
	if strings.Contains(out.String()+errb.String(), "sk-hidden") {
		t.Fatal("API key printed")
	}
	var run models.LLMRun
	if err := json.Unmarshal(out.Bytes(), &run); err != nil {
		t.Fatalf("stdout is not JSON: %v", err)
	}
	if len(run.Levels) != 2 || run.Levels[1].Requests != 4 || run.Levels[1].OutputTokens != 12 || run.Levels[1].Chunks != 12 || run.Levels[1].WallSeconds <= 0 || run.ID == "" {
		t.Fatalf("%+v", run.Levels)
	}
	if !strings.Contains(errb.String(), "TTFT p50") {
		t.Fatal("human report should go to stderr when --json -")
	}
	for _, name := range shareFiles {
		b, err := os.ReadFile(filepath.Join(shareDir, name))
		if err != nil || len(b) == 0 || strings.Contains(string(b), "sk-hidden") {
			t.Errorf("--share-dir %s: %v (%d bytes)", name, err, len(b))
		}
	}
	if b, _ := os.ReadFile(filepath.Join(shareDir, "poster.svg")); !strings.Contains(string(b), "<svg") {
		t.Error("poster.svg is not an SVG")
	}
}

// llm writes CSV and the HTML report like run does: -o FORMAT to stdout,
// -o FILE by extension, --html/--csv PATH; the endpoint's login never.
func TestLLMCommandCSVAndHTML(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\ndata: {\"choices\":[],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":1}}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()
	base := strings.Replace(srv.URL, "http://", "http://user:pw-hidden@", 1) + "/v1"
	dir := t.TempDir()
	a, out, errb := llmApp(nil)
	code := a.Main([]string{"llm", "--base-url", base, "--model", "m", "--allow-private", "-c", "1,2", "-n", "2", "--name", "my sweep",
		"-o", "csv", "--html", filepath.Join(dir, "r.html"), "--json", filepath.Join(dir, "r.json")})
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "concurrency,requests,failed,ttft_p50_ms") || !strings.HasPrefix(lines[1], "1,2,0,") || !strings.HasPrefix(lines[2], "2,2,0,") {
		t.Fatalf("stdout csv:\n%s", out)
	}
	if !strings.Contains(errb.String(), "TTFT p50") {
		t.Error("human report should go to stderr with -o csv")
	}
	page, _ := os.ReadFile(filepath.Join(dir, "r.html"))
	js, _ := os.ReadFile(filepath.Join(dir, "r.json"))
	if !strings.Contains(string(page), "brench llm report") || !strings.Contains(string(page), "my sweep") || !strings.Contains(string(page), "Per concurrency level") {
		t.Errorf("html report:\n%.300s", page)
	}
	if strings.Contains(string(page)+string(js), "pw-hidden") {
		t.Error("the endpoint's password reached a written report")
	}
	// -o FILE.csv by extension
	a, _, errb = llmApp(nil)
	if code := a.Main([]string{"llm", "--base-url", srv.URL + "/v1", "--model", "m", "--allow-private", "-n", "1", "-o", filepath.Join(dir, "levels.csv")}); code != ExitOK {
		t.Fatalf("-o FILE.csv: exit %d %s", code, errb)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "levels.csv")); !strings.HasPrefix(string(b), "concurrency,") {
		t.Errorf("levels.csv: %s", b)
	}
	for _, args := range [][]string{{"-o", "x.pdf"}, {"-o", "csv", "--json", "-"}} {
		a, _, errb := llmApp(nil)
		if code := a.Main(append([]string{"llm", "--base-url", srv.URL + "/v1", "--model", "m", "--allow-private", "-n", "1"}, args...)); code != ExitUsage {
			t.Errorf("%v: exit %d %s", args, code, errb)
		}
	}
}

func TestLLMCommandUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"llm", "--model", "m"},
		{"llm", "--base-url", "http://127.0.0.1:1/v1", "--model", "m"},
		{"llm", "--base-url", "https://example.com/v1", "--model", "m", "-c", "1,x"},
		{"llm", "--base-url", "https://example.com/v1", "--model", "m", "--api-key-env", "MISSING"},
	} {
		a, _, errb := llmApp(nil)
		if code := a.Main(args); code != ExitUsage {
			t.Errorf("%v: exit %d (%s)", args, code, errb)
		}
	}
	a, out, _ := llmApp(nil)
	if a.Main([]string{"help", "llm"}) != ExitOK || !strings.Contains(out.String(), "--api-key-env") {
		t.Fatal("help llm")
	}
}

// The terminal header shows the base URL as written files do: without the
// login or a key in the query (a terminal gets shared and recorded too).
func TestLLMTerminalHeaderRedactsTheBaseURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()
	base := strings.Replace(srv.URL, "http://", "http://user:pw-hidden@", 1) + "/v1?api_key=key-hidden"
	a, out, errb := llmApp(nil)
	if code := a.Main([]string{"llm", "--base-url", base, "--model", "m", "--allow-private", "-n", "1"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	text := out.String() + errb.String()
	if !strings.Contains(text, "brench llm  http://redacted@") || !strings.Contains(text, "api_key=redacted") {
		t.Errorf("header does not show the redacted base URL:\n%s", text)
	}
	if strings.Contains(text, "pw-hidden") || strings.Contains(text, "key-hidden") {
		t.Errorf("the base URL's login or key reached the terminal:\n%s", text)
	}
}

// Every request of the sweep failed (nothing listening): brench llm said
// so and exited 0, so a script read it as a pass.
func TestLLMEveryRequestFailedExits1(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	a, out, errb, _ := testApp(t)
	code := a.Main([]string{"llm", "--base-url", "http://" + addr + "/v1", "--model", "m", "--allow-private", "-c", "1", "-n", "2", "--no-live"})
	if code != ExitAssertions || !strings.Contains(out.String()+errb.String(), "Every request failed") {
		t.Fatalf("exit %d, want %d\n%s\n%s", code, ExitAssertions, out, errb)
	}
}
