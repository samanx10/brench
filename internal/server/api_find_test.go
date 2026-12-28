package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/find"
)

func TestFindAPIRefuses(t *testing.T) {
	h := llmTestServer(t, true, t.TempDir())
	cases := []struct{ body, want string }{
		{`{"slo":"p99<1s"}`, "url is required"},
		{`{"url":"http://127.0.0.1:1/"}`, "slo is required"},
		{`{"url":"http://127.0.0.1:1/","slo":"rps>10"}`, "find sets the rate"},
		{`{"url":"http://127.0.0.1:1/","slo":"p99<1s","start":500,"max":100}`, "max 100 is below start 500"},
		{`{"url":"http://127.0.0.1:1/","slo":"p99<1s","max":999999}`, "over this server's rate limit"},
		{`{"url":"http://127.0.0.1:1/","slo":"p99<1s","maxSteps":2}`, "maxSteps must be 3-50"},
		{`{"url":"http://127.0.0.1:1/","slo":"p99<1s","protocol":"websocket"}`, "find measures HTTP targets"},
		{`{"url":"http://127.0.0.1:1/","slo":"p99<1s","stages":[{"durationSeconds":1,"target":10}]}`, "drop the stages"},
		{`not json`, "invalid JSON"},
	}
	for _, tc := range cases {
		code, b := do(t, h, http.MethodPost, "/api/find", tc.body)
		if code != http.StatusBadRequest || !strings.Contains(string(b), tc.want) {
			t.Errorf("%s: %d %s, want 400 with %q", tc.body, code, b, tc.want)
		}
	}
	// private targets need --allow-private, like POST /api/tests
	h = llmTestServer(t, false, t.TempDir())
	if code, b := do(t, h, http.MethodPost, "/api/find", `{"url":"http://127.0.0.1:1/","slo":"p99<1s"}`); code != http.StatusBadRequest || !strings.Contains(strings.ToLower(string(b)), "private") {
		t.Errorf("private target: %d %s", code, b)
	}
	if code, _ := do(t, h, http.MethodGet, "/api/find/nope", ""); code != http.StatusNotFound {
		t.Errorf("unknown id: %d", code)
	}
}

// A search runs in the background: steps appear while it runs, a test
// cannot start meanwhile, and the result (the same JSON as brench find -o
// json) is kept in find-runs.json without the URL's token.
func TestFindAPILifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip("runs several 1 s steps")
	}
	var mu sync.Mutex
	var seen []time.Time
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		now := time.Now()
		seen = append(seen, now)
		for len(seen) > 0 && now.Sub(seen[0]) > time.Second {
			seen = seen[1:]
		}
		slow := len(seen) > 120
		mu.Unlock()
		if slow {
			time.Sleep(300 * time.Millisecond)
		}
		w.Write([]byte("ok"))
	}))
	defer target.Close()
	dir := t.TempDir()
	h := llmTestServer(t, true, dir)
	body := fmt.Sprintf(`{"url":%q,"headers":{"Authorization":"Bearer secret"},"slo":"p99<150ms","start":40,"max":400,"stepSeconds":1,"warmupSeconds":1,"precision":0.2,"name":"knee"}`, target.URL+"/?token=secret")
	code, b := do(t, h, http.MethodPost, "/api/find", body)
	if code != http.StatusAccepted {
		t.Fatalf("create %d %s", code, b)
	}
	var created struct{ ID string }
	_ = json.Unmarshal(b, &created)
	if code, b := do(t, h, http.MethodPost, "/api/tests", fmt.Sprintf(`{"url":%q,"durationSeconds":1}`, target.URL)); code != http.StatusConflict || !strings.Contains(string(b), "a find search is running") {
		t.Errorf("a test during a search: %d %s", code, b)
	}
	if code, b := do(t, h, http.MethodPost, "/api/find", body); code != http.StatusConflict {
		t.Errorf("a second search: %d %s", code, b)
	}
	var run FindRun
	sawSteps := false
	for i := 0; i < 600; i++ {
		_, b := do(t, h, http.MethodGet, "/api/find/"+created.ID, "")
		run = FindRun{}
		if err := json.Unmarshal(b, &run); err != nil {
			t.Fatal(err)
		}
		if run.Status == "running" && len(run.Result.Steps) > 0 && run.Rate > 0 {
			sawSteps = true
		}
		if run.Status != "running" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if run.Status != find.StatusFound || run.Result.Sustains < 20 || run.Result.Sustains > 160 || run.Name != "knee" {
		t.Fatalf("status %s sustains %d steps %+v", run.Status, run.Result.Sustains, run.Result.Steps)
	}
	if !sawSteps {
		t.Error("no steps while the search ran")
	}
	if run.Result.Verdict == "" || len(run.Result.Caveats) == 0 || run.Result.StepSeconds != 1 || run.Result.WarmupSec != 1 {
		t.Errorf("result %+v", run.Result)
	}
	_, list := do(t, h, http.MethodGet, "/api/find", "")
	stored, err := os.ReadFile(filepath.Join(dir, "find-runs.json"))
	if err != nil {
		t.Fatal(err)
	}
	for name, s := range map[string]string{"list": string(list), "store": string(stored)} {
		if !strings.Contains(s, created.ID) || strings.Contains(s, "secret") {
			t.Errorf("%s: missing the search or leaks the token:\n%.400s", name, s)
		}
	}
	// the slot is free again, and a new server reads the store back
	if code, b := do(t, h, http.MethodPost, "/api/tests", fmt.Sprintf(`{"url":%q,"durationSeconds":1}`, target.URL)); code != http.StatusCreated {
		t.Errorf("a test after the search: %d %s", code, b)
	}
	h2 := llmTestServer(t, true, dir)
	if code, b := do(t, h2, http.MethodGet, "/api/find/"+created.ID, ""); code != http.StatusOK || !strings.Contains(string(b), `"sustainsRps"`) {
		t.Errorf("reloaded: %d %.200s", code, b)
	}
}

// Stop ends a running search: its status is cancelled.
func TestFindAPIStop(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }))
	defer target.Close()
	h := llmTestServer(t, true, t.TempDir())
	code, b := do(t, h, http.MethodPost, "/api/find", fmt.Sprintf(`{"url":%q,"slo":"p99<1s","start":10,"stepSeconds":30,"warmupSeconds":0}`, target.URL))
	if code != http.StatusAccepted {
		t.Fatalf("create %d %s", code, b)
	}
	var created struct{ ID string }
	_ = json.Unmarshal(b, &created)
	time.Sleep(300 * time.Millisecond)
	if code, _ := do(t, h, http.MethodPost, "/api/find/"+created.ID+"/stop", ""); code != http.StatusAccepted {
		t.Fatalf("stop %d", code)
	}
	var run FindRun
	for i := 0; i < 100; i++ {
		_, b := do(t, h, http.MethodGet, "/api/find/"+created.ID, "")
		_ = json.Unmarshal(b, &run)
		if run.Status != "running" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if run.Status != find.StatusCancelled {
		t.Fatalf("status %s after stop", run.Status)
	}
}
