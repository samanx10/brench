package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// waitStatus polls path until its "status" is not running.
func waitStatus(t *testing.T, h http.Handler, path string) string {
	t.Helper()
	var got struct{ Status string }
	for i := 0; i < 200; i++ {
		_, b := do(t, h, http.MethodGet, path, "")
		_ = json.Unmarshal(b, &got)
		if got.Status != "running" && got.Status != "starting" && got.Status != "stopping" {
			return got.Status
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s still %s", path, got.Status)
	return ""
}

// Stopping something that has already finished answers how it ended, not
// "stopping" (LLM runs, find searches), and a run saved by an earlier
// server is still found (it was 404 "test not found").
func TestStopAfterFinishSaysHowItEnded(t *testing.T) {
	if testing.Short() {
		t.Skip("real runs")
	}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) }))
	defer target.Close()
	llmTarget := fakeStream()
	defer llmTarget.Close()
	dir := t.TempDir()
	h := llmTestServer(t, true, dir)

	start := func(path, body string) string {
		code, b := do(t, h, http.MethodPost, path, body)
		if code != http.StatusAccepted && code != http.StatusCreated {
			t.Fatalf("%s: %d %s", path, code, b)
		}
		var c struct{ ID string }
		_ = json.Unmarshal(b, &c)
		return c.ID
	}
	stop := func(h http.Handler, path string) (int, string) {
		code, b := do(t, h, http.MethodPost, path, "")
		var got struct{ Status string }
		_ = json.Unmarshal(b, &got)
		return code, got.Status
	}

	llmID := start("/api/llm", fmt.Sprintf(`{"baseUrl":%q,"model":"m","concurrency":[1],"requestsPerLevel":2}`, llmTarget.URL+"/v1"))
	if st := waitStatus(t, h, "/api/llm/"+llmID); st != "completed" {
		t.Fatalf("llm run %s", st)
	}
	if code, st := stop(h, "/api/llm/"+llmID+"/stop"); code != http.StatusOK || st != "completed" {
		t.Errorf("stop a finished LLM run: %d %q, want 200 completed", code, st)
	}

	findID := start("/api/find", fmt.Sprintf(`{"url":%q,"slo":"p99<5s","start":10,"max":20,"stepSeconds":1,"warmupSeconds":0,"maxSteps":3}`, target.URL))
	st := waitStatus(t, h, "/api/find/"+findID)
	if code, got := stop(h, "/api/find/"+findID+"/stop"); code != http.StatusOK || got != st {
		t.Errorf("stop a finished search: %d %q, want 200 %q", code, got, st)
	}

	runID := start("/api/tests", fmt.Sprintf(`{"url":%q,"durationSeconds":1,"workers":1}`, target.URL))
	if st := waitStatus(t, h, "/api/tests/"+runID); st != "completed" {
		t.Fatalf("run %s", st)
	}
	time.Sleep(200 * time.Millisecond) // saved by persistEngine
	h2 := llmTestServer(t, true, dir)  // restarted: the run is in the store only
	if code, st := stop(h2, "/api/tests/"+runID+"/stop"); code != http.StatusOK || st != "completed" {
		t.Errorf("stop a saved run after a restart: %d %q, want 200 completed", code, st)
	}
}
