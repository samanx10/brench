package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/config"
	"github.com/samanx10/brench/internal/models"
)

func llmTestServer(t *testing.T, allowPrivate bool, dir string) http.Handler {
	cfg := config.Default()
	cfg.Limits = models.DefaultLimits()
	cfg.Limits.AllowPrivate = allowPrivate
	cfg.StorePath = filepath.Join(dir, "runs.json")
	return NewWithConfig(cfg, nil).Handler()
}

func fakeStream() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, s := range []string{"a", "b", "c", "d"} {
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", s)
			w.(http.Flusher).Flush()
			time.Sleep(2 * time.Millisecond)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
}

func do(t *testing.T, h http.Handler, method, path, body string) (int, []byte) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rec.Code, rec.Body.Bytes()
}

func TestLLMAPILifecycle(t *testing.T) {
	target := fakeStream()
	defer target.Close()
	dir := t.TempDir()
	h := llmTestServer(t, true, dir)
	body := fmt.Sprintf(`{"baseUrl":%q,"model":"m","concurrency":[1,2],"requestsPerLevel":4,"promptSet":"short","name":"smoke"}`, target.URL+"/v1")
	code, b := do(t, h, http.MethodPost, "/api/llm", body)
	if code != http.StatusAccepted {
		t.Fatalf("create %d %s", code, b)
	}
	var created struct{ ID string }
	_ = json.Unmarshal(b, &created)
	if code, _ := do(t, h, http.MethodPost, "/api/llm", body); code != http.StatusConflict && code != http.StatusAccepted {
		t.Fatalf("second create %d", code)
	}
	var run models.LLMRun
	for i := 0; i < 100; i++ {
		_, b = do(t, h, http.MethodGet, "/api/llm/"+created.ID, "")
		_ = json.Unmarshal(b, &run)
		if run.Status != "running" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if run.Status != "completed" || len(run.Levels) != 2 || run.Levels[1].OutputTokens != 16 || run.Name != "smoke" {
		t.Fatalf("%s %+v", run.Status, run.Levels)
	}
	code, b = do(t, h, http.MethodGet, "/api/llm", "")
	if code != 200 || !bytes.Contains(b, []byte(created.ID)) {
		t.Fatalf("list %d %s", code, b)
	}
	// persisted: a new server on the same directory sees the run
	h2 := llmTestServer(t, true, dir)
	if code, _ := do(t, h2, http.MethodGet, "/api/llm/"+created.ID, ""); code != 200 {
		t.Fatalf("not persisted: %d", code)
	}
	if code, _ := do(t, h2, http.MethodGet, "/api/llm/nope", ""); code != 404 {
		t.Fatalf("missing run: %d", code)
	}
}

func TestLLMAPIRejects(t *testing.T) {
	h := llmTestServer(t, false, t.TempDir())
	for _, body := range []string{
		`{"baseUrl":"http://127.0.0.1:18139/v1","model":"m"}`,
		`{"baseUrl":"https://example.com/v1"}`,
		`{nope`,
	} {
		if code, b := do(t, h, http.MethodPost, "/api/llm", body); code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", body, code, b)
		}
	}
}
