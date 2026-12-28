package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/compare"
	"github.com/samanx10/brench/internal/gate"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/mcp"
	"github.com/samanx10/brench/internal/models"
)

func TestMCPBackendsRegistered(t *testing.T) {
	o := mcp.Options{StorePath: filepath.Join(t.TempDir(), "runs.json")}
	for _, f := range mcpBackends {
		f(&o)
	}
	if o.Comparer == nil || o.LLM == nil || o.RegressionChecker == nil {
		t.Fatalf("backends not wired: %+v", o)
	}
	if c := o.Comparer.(mcpComparer); c.storePath != filepath.Join(filepath.Dir(o.StorePath), "compares.json") {
		t.Errorf("comparison store %q", c.storePath)
	}
}

func TestMCPGateUsesGateRules(t *testing.T) {
	run := func(p99 float64) models.FinalResult {
		return models.FinalResult{Latency: models.LatencyStats{Count: 100, P50: p99 / 2, P95: p99, P99: p99}, Throughput: 100, SuccessRate: 100}
	}
	res, passed, err := mcpGate{}.CheckRegression(context.Background(), mcp.RegressionRequest{Baseline: run(10), Current: run(20), MaxRegressionPct: 5})
	if err != nil {
		t.Fatal(err)
	}
	rep := res.(gate.Report)
	if rep.Options.MaxRegression != 0.05 {
		t.Errorf("max regression %v", rep.Options.MaxRegression)
	}
	// One run per side can never be significant: the gate passes and warns.
	if !passed || len(rep.Warnings) == 0 {
		t.Errorf("passed=%v warnings=%v", passed, rep.Warnings)
	}
}

func TestAppendLLMRunKeepsHistory(t *testing.T) {
	p := filepath.Join(t.TempDir(), "llm-runs.json")
	for _, id := range []string{"llm-1", "llm-2"} {
		if err := appendLLMRun(p, models.LLMRun{ID: id, Status: models.StatusCompleted}); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(p)
	var runs []models.LLMRun
	if err := json.Unmarshal(b, &runs); err != nil || len(runs) != 2 || runs[1].ID != "llm-2" {
		t.Fatalf("runs %v %+v", err, runs)
	}
	if err := os.WriteFile(p, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := appendLLMRun(p, models.LLMRun{ID: "llm-3"}); err == nil {
		t.Fatal("a damaged history was overwritten")
	}
}

func TestMCPComparerRunsSavesAndCancels(t *testing.T) {
	if testing.Short() {
		t.Skip("real comparison")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) }))
	defer srv.Close()
	dir := t.TempDir()
	c := mcpComparer{version: "v9.9.9", storePath: filepath.Join(dir, "compares.json")}
	lim := models.DefaultLimits()
	lim.AllowPrivate = true
	cfg := models.VsConfig{Base: models.TestConfig{Method: "GET", Workers: 1, TimeoutSeconds: 5,
		Headers: map[string]string{"Authorization": "Bearer secret"}},
		TargetA: srv.URL + "/a", TargetB: srv.URL + "/b", Rounds: 1, RoundSeconds: 1}
	res, err := c.Compare(context.Background(), cfg, lim)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != models.StatusCompleted || res.A.Result.Metrics.TotalRequests == 0 {
		t.Fatalf("comparison %s: %+v", res.Status, res.A.Result.Metrics)
	}
	if res.Environment == nil || res.Environment.BrenchVersion != "v9.9.9" {
		t.Errorf("environment %+v", res.Environment)
	}
	if v := res.Config.Base.Headers["Authorization"]; v == "Bearer secret" {
		t.Error("auth header not redacted")
	}
	st, err := compare.OpenStore(c.storePath, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := st.Get(res.ID); !ok {
		t.Error("comparison not saved")
	}

	// A cancelled context stops the comparison quickly.
	ctx, cancel := context.WithCancel(context.Background())
	cfg.Rounds, cfg.RoundSeconds = 3, 10
	go func() { time.Sleep(300 * time.Millisecond); cancel() }()
	start := time.Now()
	res, err = c.Compare(ctx, cfg, lim)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != models.StatusCancelled || time.Since(start) > 5*time.Second {
		t.Errorf("cancel: status %s after %s", res.Status, time.Since(start))
	}
}

func TestStampEngineVersion(t *testing.T) {
	old := loadtest.Version
	t.Cleanup(func() { loadtest.Version = old })
	stampEngineVersion("dev")
	if loadtest.Version != old {
		t.Fatal("dev overwrote the build-info version")
	}
	stampEngineVersion("v1.2.3")
	if loadtest.Version != "v1.2.3" || loadtest.Environment().BrenchVersion != "v1.2.3" {
		t.Fatalf("version %q", loadtest.Environment().BrenchVersion)
	}
}

func TestAppendLLMRunRedactsTheBaseURL(t *testing.T) {
	p := filepath.Join(t.TempDir(), "llm-runs.json")
	if err := appendLLMRun(p, models.LLMRun{ID: "llm-1", Config: models.LLMConfig{BaseURL: "http://u:sekrit@127.0.0.1:11434/v1?api_key=sekrit"}}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if bytes.Contains(b, []byte("sekrit")) || !bytes.Contains(b, []byte("127.0.0.1:11434")) {
		t.Fatalf("llm-runs.json: %s", b)
	}
}

// ALLOW_LOOPBACK in brench mcp's environment (with the call's allowPrivate)
// lets benchmark_llm reach a model server on this machine, as it does
// run_benchmark and compare_targets.
func TestMCPLLMAllowsLoopbackOnly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\ndata: [DONE]\n\n"))
	}))
	defer srv.Close()
	lim := models.DefaultLimits()
	lim.AllowLoopback = true
	l := mcpLLM{getenv: func(string) string { return "" }}
	cfg := models.LLMConfig{BaseURL: srv.URL + "/v1", Model: "m", Concurrency: []int{1}, RequestsPerLevel: 1, TimeoutSeconds: 5}
	run, err := l.BenchmarkLLM(context.Background(), cfg, lim)
	if err != nil {
		t.Fatalf("loopback LLM refused under ALLOW_LOOPBACK: %v", err)
	}
	if run.Status != models.StatusCompleted || len(run.Levels) != 1 || run.Levels[0].Requests != 1 {
		t.Fatalf("run %s: %+v", run.Status, run.Levels)
	}
	lim.AllowLoopback = false
	if _, err := l.BenchmarkLLM(context.Background(), cfg, lim); err == nil {
		t.Fatal("loopback LLM allowed with no server key")
	}
}
