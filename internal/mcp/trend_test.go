package mcp

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/store"
)

// get_run and explain_result read the history: the latest of four runs
// that each got slower carries the trend finding.
func TestGetRunAndExplainReadTheTrend(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "runs.json")
	st, err := store.NewFileStore(path, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for i, p := range []float64{10, 11, 12, 15} {
		r := models.FinalResult{SchemaVersion: 2, Latency: models.LatencyStats{P50: p, P95: 1.5 * p, P99: 2 * p, Count: 10000},
			Throughput: 1000, SuccessRate: 100, Metrics: models.MetricsSnapshot{TotalRequests: 10000}}
		r.Test.ID, r.Test.Status = "mcp-run-"+string(rune('a'+i)), models.StatusCompleted
		r.Test.CreatedAt = time.Date(2026, 12, 10+i, 9, 0, 0, 0, time.UTC)
		r.Test.Config = models.TestConfig{Method: "GET", URL: "http://127.0.0.1:1/api", Workers: 10, DurationSeconds: 10}
		for k := 0; k < 10; k++ {
			j := 1 + float64(k%5-2)*0.01
			r.Intervals = append(r.Intervals, models.IntervalStat{T: float64(k + 1), Requests: 1000, RPS: 1000 * j, P50Ms: p * j, P95Ms: 1.5 * p * j, P99Ms: 2 * p * j})
		}
		if err := st.Save(r); err != nil {
			t.Fatal(err)
		}
	}
	c := startInProcess(t, Options{Limits: models.DefaultLimits(), StorePath: path})
	for _, tool := range []string{"get_run", "explain_result"} {
		r := c.tool(tool, map[string]any{"id": "mcp-run-d"})
		if r.IsError || !strings.Contains(string(r.Structured), "p99 has risen 3 runs in a row") {
			t.Errorf("%s: no trend finding: %s", tool, r.Structured)
		}
	}
	if r := c.tool("get_run", map[string]any{"id": "mcp-run-a"}); strings.Contains(string(r.Structured), "runs in a row") {
		t.Errorf("first run has a trend finding: %s", r.Structured)
	}
}

// The short ids brench history list prints (the last 8 digits of a CLI
// run's id, the first 8 characters otherwise) name a run here too; one that
// matches two runs is refused.
func TestGetRunTakesTheShortID(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "runs.json")
	st, err := store.NewFileStore(path, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"cli-1798443519613758100", "cli-1798443519999958100", "cli-1798443519612345678"} {
		r := models.FinalResult{SchemaVersion: 2, Throughput: 100, SuccessRate: 100, Metrics: models.MetricsSnapshot{TotalRequests: 100}}
		r.Test.ID, r.Test.Status = id, models.StatusCompleted
		r.Test.CreatedAt = time.Date(2026, 12, 10+i, 9, 0, 0, 0, time.UTC)
		r.Test.Config = models.TestConfig{Method: "GET", URL: "http://127.0.0.1:1/api", Workers: 10, DurationSeconds: 10}
		if err := st.Save(r); err != nil {
			t.Fatal(err)
		}
	}
	c := startInProcess(t, Options{Limits: models.DefaultLimits(), StorePath: path})
	for _, tool := range []string{"get_run", "explain_result"} {
		if r := c.tool(tool, map[string]any{"id": "12345678"}); r.IsError || !strings.Contains(string(r.Structured), "cli-1798443519612345678") {
			t.Errorf("%s by short id: %s", tool, r.Content[0].Text)
		}
	}
	if r := c.tool("get_run", map[string]any{"id": "13758100"}); r.IsError {
		t.Errorf("get_run by short id: %s", r.Content[0].Text)
	}
	if r := c.tool("get_run", map[string]any{"id": "99958100"}); r.IsError {
		t.Errorf("get_run by short id: %s", r.Content[0].Text)
	}
	if r := c.tool("get_run", map[string]any{"id": "nope1234"}); !r.IsError || !strings.Contains(r.Content[0].Text, "no run with id") {
		t.Errorf("unknown short id: %+v", r)
	}
}
