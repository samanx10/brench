package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// An LLM base URL's login and key are used for the sweep but never kept:
// not in the API's answers, not in llm-runs.json, and runs saved before the
// fix are redacted when the server loads them.
func TestLLMHistoryRedactsTheBaseURL(t *testing.T) {
	target := fakeStream()
	defer target.Close()
	dir := t.TempDir()
	old, _ := json.Marshal([]models.LLMRun{llmExportRun()}) // u:sekrit@ and ?api_key=sekrit
	if err := os.WriteFile(filepath.Join(dir, "llm-runs.json"), old, 0o600); err != nil {
		t.Fatal(err)
	}
	h := llmTestServer(t, true, dir)
	base := strings.Replace(target.URL, "http://", "http://u:sekrit@", 1) + "/v1"
	code, b := do(t, h, http.MethodPost, "/api/llm", fmt.Sprintf(`{"baseUrl":%q,"model":"m","concurrency":[1],"requestsPerLevel":2,"promptSet":"short"}`, base))
	if code != http.StatusAccepted {
		t.Fatalf("create %d %s", code, b)
	}
	var created struct{ ID string }
	_ = json.Unmarshal(b, &created)
	var run models.LLMRun
	for i := 0; i < 100; i++ {
		_, b = do(t, h, http.MethodGet, "/api/llm/"+created.ID, "")
		if bytes.Contains(b, []byte("sekrit")) {
			t.Fatalf("running run shows the login: %s", b)
		}
		_ = json.Unmarshal(b, &run)
		if run.Status != "running" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if run.Status != "completed" || len(run.Levels) != 1 || run.Levels[0].Failed != 0 {
		t.Fatalf("the sweep did not run with the real URL: %s %+v", run.Status, run.Levels)
	}
	for _, p := range []string{"/api/llm/" + created.ID, "/api/llm/llm-x1", "/api/llm"} {
		if _, b := do(t, h, http.MethodGet, p, ""); bytes.Contains(b, []byte("sekrit")) {
			t.Errorf("%s holds the login or key: %s", p, b)
		}
	}
	saved, _ := os.ReadFile(filepath.Join(dir, "llm-runs.json"))
	if bytes.Contains(saved, []byte("sekrit")) || !bytes.Contains(saved, []byte(created.ID)) {
		t.Fatalf("llm-runs.json: %s", saved)
	}
}
