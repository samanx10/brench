package server

import (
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

// POST /api/llm keeps the server's limits: no level above MAX_WORKERS
// streams, and a sweep by request count (no duration to check up front)
// stops at MAX_DURATION. Before, both were unbounded (256 streams, up to
// 12 x 100,000 requests).
func TestLLMAPIKeepsServerLimits(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer slow.Close()
	cfg := config.Default()
	cfg.Limits = models.DefaultLimits()
	cfg.Limits.AllowPrivate = true
	cfg.Limits.MaxWorkers = 8
	cfg.Limits.MaxDurationSeconds = 1
	cfg.StorePath = filepath.Join(t.TempDir(), "runs.json")
	h := NewWithConfig(cfg, nil).Handler()

	code, b := do(t, h, http.MethodPost, "/api/llm", fmt.Sprintf(`{"baseUrl":%q,"model":"m","concurrency":[1,64],"requestsPerLevel":2}`, slow.URL+"/v1"))
	if code != http.StatusBadRequest || !strings.Contains(string(b), "MAX_WORKERS") {
		t.Fatalf("64 streams on an 8-worker server: %d %s", code, b)
	}

	start := time.Now()
	code, b = do(t, h, http.MethodPost, "/api/llm", fmt.Sprintf(`{"baseUrl":%q,"model":"m","concurrency":[1],"requestsPerLevel":100000,"promptSet":"short"}`, slow.URL+"/v1"))
	if code != http.StatusAccepted {
		t.Fatalf("create: %d %s", code, b)
	}
	var created struct{ ID string }
	_ = json.Unmarshal(b, &created)
	var run models.LLMRun
	for time.Since(start) < 20*time.Second {
		_, b = do(t, h, http.MethodGet, "/api/llm/"+created.ID, "")
		_ = json.Unmarshal(b, &run)
		if run.Status != "running" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if run.Status != "cancelled" || !strings.Contains(run.Error, "duration limit of 1s") {
		t.Fatalf("a -n sweep past MAX_DURATION: status %q error %q after %v", run.Status, run.Error, time.Since(start))
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("stopped after %v, want about 1 s", d)
	}
}
