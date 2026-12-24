package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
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
