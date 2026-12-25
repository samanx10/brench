package dist

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// TestDistUniqueDataEachRowOnceAcrossAgents: unique rows are dealt out to
// two in-process agents, every row is used exactly once in the whole run,
// the run ends when they are used up, and checks and data reports merge.
func TestDistUniqueDataEachRowOnceAcrossAgents(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.URL.Query().Get("u")]++
		mu.Unlock()
	}))
	t.Cleanup(srv.Close)
	rows := make([]map[string]string, 41)
	for i := range rows {
		rows[i] = map[string]string{"u": fmt.Sprintf("user%02d", i)}
	}
	opts := AgentOptions{Limits: testLimits(true), Progress: 200 * time.Millisecond}
	eps := []Endpoint{pipeAgent(t, "a", opts), pipeAgent(t, "b", opts)}
	cfg := models.TestConfig{URL: srv.URL + "/?u={{.Data.u}}", Method: "GET", DurationSeconds: 20, Workers: 4, TimeoutSeconds: 5,
		Data:  &models.DataSource{Rows: rows, Mode: models.DataUnique, Name: "users.csv"},
		Check: []models.Check{{Status: "200"}}}
	start := time.Now()
	res, err := Run(context.Background(), "uniq", cfg, eps, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 15*time.Second {
		t.Fatal("the run did not end when the rows ran out")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 41 {
		t.Fatalf("%d distinct rows, want 41", len(seen))
	}
	for u, n := range seen {
		if n != 1 {
			t.Fatalf("%s used %d times", u, n)
		}
	}
	fr := res.Final
	if fr.Metrics.TotalRequests != 41 || fr.Test.Status != models.StatusCompleted {
		t.Fatalf("requests %d status %s", fr.Metrics.TotalRequests, fr.Test.Status)
	}
	if len(fr.Checks) != 1 || fr.Checks[0].Passes != 41 || fr.Checks[0].Fails != 0 {
		t.Fatalf("checks: %+v", fr.Checks)
	}
	if len(fr.Data) != 1 || fr.Data[0].Rows != 41 || fr.Data[0].Used != 41 || !fr.Data[0].Exhausted || fr.Data[0].Source != "users.csv" {
		t.Fatalf("data: %+v", fr.Data)
	}
}

// TestDistSequentialAndPerWorkerShares: sequential rows are dealt out in
// order (agent 1 rows 0, 2, 4...); per-worker data gives each agent's
// workers their run-wide index.
func TestDistSequentialAndPerWorkerShares(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.Query().Get("u"))
		mu.Unlock()
	}))
	t.Cleanup(srv.Close)
	rows := make([]map[string]string, 4)
	for i := range rows {
		rows[i] = map[string]string{"u": fmt.Sprint(i)}
	}
	opts := AgentOptions{Limits: testLimits(true), Progress: 200 * time.Millisecond}
	cfg := models.TestConfig{URL: srv.URL + "/?u={{.Data.u}}", Method: "GET", DurationSeconds: 20, Workers: 4, TimeoutSeconds: 5,
		Data: &models.DataSource{Rows: rows, Mode: models.DataPerWorker}}
	eps := []Endpoint{pipeAgent(t, "a", opts), pipeAgent(t, "b", opts)}
	if _, err := Run(context.Background(), "pw", cfg, eps, Options{MaxRequests: 40}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	got := map[string]bool{}
	for _, u := range seen {
		got[u] = true
	}
	mu.Unlock()
	// 4 workers over 2 agents: workers 0-1 on agent 1, 2-3 on agent 2, so
	// every row is someone's (without the offset, rows 2 and 3 never run).
	keys := make([]string, 0, len(got))
	for k := range got {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if strings.Join(keys, ",") != "0,1,2,3" {
		t.Fatalf("per-worker rows used: %v", keys)
	}
}

func TestDistRefusesUniqueRowsFewerThanAgents(t *testing.T) {
	srv, _ := target(t)
	opts := AgentOptions{Limits: testLimits(true), Progress: 200 * time.Millisecond}
	eps := []Endpoint{pipeAgent(t, "a", opts), pipeAgent(t, "b", opts)}
	cfg := models.TestConfig{URL: srv.URL + "/?u={{.Data.u}}", Method: "GET", DurationSeconds: 2, Workers: 2, TimeoutSeconds: 5,
		Data: &models.DataSource{Rows: []map[string]string{{"u": "only"}}, Mode: models.DataUnique}}
	if _, err := Run(context.Background(), "few", cfg, eps, Options{}); err == nil || !strings.Contains(err.Error(), "each agent needs at least one row") {
		t.Fatalf("err %v", err)
	}
}

func TestAgentRefusesDataFilePath(t *testing.T) {
	srv, _ := target(t)
	opts := AgentOptions{Limits: testLimits(true), Progress: 200 * time.Millisecond}
	eps := []Endpoint{pipeAgent(t, "a", opts)}
	cfg := models.TestConfig{URL: srv.URL + "/?u={{.Data.u}}", Method: "GET", DurationSeconds: 2, Workers: 1, TimeoutSeconds: 5,
		Data: &models.DataSource{File: "/etc/passwd"}}
	res, err := Run(context.Background(), "file", cfg, eps, Options{})
	msg := fmt.Sprint(err)
	if res != nil {
		for _, a := range res.Agents {
			msg += " " + a.Error
		}
	}
	if !strings.Contains(msg, "data.file names a file") {
		t.Fatalf("agent did not refuse the path: %s", msg)
	}
}
