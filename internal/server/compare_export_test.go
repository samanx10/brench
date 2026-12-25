package server

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/config"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/render"
)

func cmpExportFixture() models.Comparison {
	at := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	rounds := func(p99 ...float64) []models.RoundResult {
		var out []models.RoundResult
		for i, p := range p99 {
			out = append(out, models.RoundResult{Index: i + 1, StartedAt: at.Add(time.Duration(i) * 10 * time.Second), Throughput: 500, Latency: models.LatencyStats{P50: p / 2, P99: p}})
		}
		return out
	}
	a := "http://alice:pw-a@a.example/api?api_key=SECRET-A"
	return models.Comparison{SchemaVersion: 2, ID: "cmp-x1", Name: "node vs rust", Status: models.StatusCompleted, CreatedAt: at,
		Config: models.VsConfig{TargetA: a, TargetB: "https://b.example/api", LabelA: "node", LabelB: "rust", Rounds: 4, RoundSeconds: 10, Alpha: 0.05, MinChange: 0.05,
			Base: models.TestConfig{Method: "GET", Executor: models.ExecutorConstantRate, RequestsPerSecond: 500, Headers: map[string]string{"Authorization": "Bearer SECRET-H"}, Body: "SECRET-BODY"}},
		A: models.VsSide{Label: "node", Target: a, Rounds: rounds(20, 21, 22, 20),
			Result: models.FinalResult{Environment: &models.Environment{ClientCPUPct: 31}}},
		B: models.VsSide{Label: "rust", Target: "https://b.example/api", Rounds: rounds(10, 11, 10, 9),
			Result: models.FinalResult{Environment: &models.Environment{ClientCPUPct: 0.4}}},
		Metrics: []models.VsMetric{
			{Name: "p50", Unit: "ms", LowerIsBetter: true, A: 10.5, B: 5.1, Ratio: 0.49, CILow: 0.45, CIHigh: 0.52, P: 0.03, Significant: true, Better: "b", RoundsA: []float64{10, 10.5, 11, 10}, RoundsB: []float64{5, 5.5, 5, 4.5}},
			{Name: "p99", Unit: "ms", LowerIsBetter: true, A: 21, B: 10, Ratio: 0.48, CILow: 0.43, CIHigh: 0.52, P: 0.029, Significant: true, Better: "b", RoundsA: []float64{20, 21, 22, 20}, RoundsB: []float64{10, 11, 10, 9}},
			{Name: "throughput", Unit: "req/s", A: 500, B: 500, Ratio: 1, P: 0.9},
		},
		Verdict: "rust is 2.1x faster at p99", Winner: "b",
		Environment: &models.Environment{BrenchVersion: "v0.14.0", GoVersion: "go1.27.5", OS: "linux", Arch: "amd64", CPUs: 8, GOMAXPROCS: 8},
	}
}

// A comparison has an HTML report and a CSV (metrics and rounds), by id and
// posted back, through one renderer each; targets, headers and bodies are
// redacted, downloads are named after the comparison, other origins are
// refused.
func TestCompareReportAndCSV(t *testing.T) {
	cfg := config.Default()
	cfg.Limits = models.DefaultLimits()
	cfg.StorePath = filepath.Join(t.TempDir(), "runs.json")
	s := NewWithConfig(cfg, nil)
	if err := s.compares().store.Save(cmpExportFixture()); err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	post := func(path string, body []byte, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	one, _ := json.Marshal(cmpExportFixture())
	secrets := []string{"SECRET-A", "pw-a", "alice", "SECRET-H", "SECRET-BODY"}

	for name, w := range map[string]*httptest.ResponseRecorder{"get": get("/api/compare/cmp-x1/report.html?download=1"), "post": post("/api/report.html?download=1", one, "")} {
		body := w.Body.String()
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") || w.Header().Get("Content-Security-Policy") == "" ||
			w.Header().Get("Content-Disposition") != `attachment; filename="brench-vs-node-vs-rust.html"` {
			t.Fatalf("%s report: %d %v %s", name, w.Code, w.Header(), body)
		}
		for _, want := range []string{"node vs rust", "brench vs report", "Every metric", "Round by round", "<svg", "rust is 2.1× faster at p99",
			"a.example/api", "Authorization", "brench CPU · node", "31%", "brench CPU · rust", "&lt;1%", "0.49×", "cmp-x1"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s report lacks %q", name, want)
			}
		}
		for _, bad := range secrets {
			if strings.Contains(body, bad) {
				t.Errorf("%s report holds %q", name, bad)
			}
		}
		if strings.Contains(body, "<script") {
			t.Errorf("%s report has a script", name)
		}
	}

	var want bytes.Buffer
	if err := render.VsCSV(&want, cmpExportFixture(), render.CSVMetrics); err != nil {
		t.Fatal(err)
	}
	for name, w := range map[string]*httptest.ResponseRecorder{"get": get("/api/compare/cmp-x1/csv"), "post": post("/api/csv", one, "")} {
		if w.Code != 200 || w.Body.String() != want.String() || w.Header().Get("Content-Disposition") != `attachment; filename="brench-vs-node-vs-rust-metrics.csv"` {
			t.Fatalf("%s csv: %d %v\n%s", name, w.Code, w.Header(), w.Body.String())
		}
	}
	for name, w := range map[string]*httptest.ResponseRecorder{"get": get("/api/compare/cmp-x1/csv?kind=rounds"), "post": post("/api/csv?kind=rounds", one, "")} {
		rows, err := csv.NewReader(strings.NewReader(w.Body.String())).ReadAll()
		if w.Code != 200 || err != nil || len(rows) != 9 || strings.Join(rows[0], ",") != strings.Join(render.VsRoundsCSVHeader, ",") ||
			rows[1][0] != "a" || rows[1][1] != "node" || rows[5][0] != "b" || rows[8][9] != "9" {
			t.Fatalf("%s rounds csv: %d %v %v", name, w.Code, err, rows)
		}
	}
	if w := get("/api/compare/cmp-x1/csv?kind=windows"); w.Code != http.StatusBadRequest {
		t.Errorf("unknown kind: %d", w.Code)
	}
	if w := get("/api/compare/nope/report.html"); w.Code != http.StatusNotFound {
		t.Errorf("missing comparison: %d", w.Code)
	}
	empty := cmpExportFixture()
	empty.Metrics, empty.A.Rounds, empty.B.Rounds = nil, nil, nil
	eb, _ := json.Marshal(empty)
	// no metrics: posted back it is not recognised as a comparison and
	// fails as a run with no windows
	if w := post("/api/csv", eb, ""); w.Code == http.StatusOK {
		t.Errorf("empty comparison csv: %d", w.Code)
	}
	if w := post("/api/report.html", one, "http://evil.example"); w.Code != http.StatusForbidden {
		t.Errorf("cross-origin POST: %d", w.Code)
	}
}

// Downloads are named with one rule in Go and in the web UI: the same cases
// through safeFileName (csv.go) and safeFileName (web/js/util.js) under
// node, and the run, LLM and comparison names the menus give.
func TestFileNameRuleMatchesWeb(t *testing.T) {
	cases := []struct{ in, want string }{
		{"laptop sweep", "laptop-sweep"},
		{"  ", "run"},
		{"", "run"},
		{`a"b\c/d`, "a-b-c-d"},
		{"..hidden.", "hidden"},
		{"ü-name", "name"},
		{"a - b", "a---b"},
		{"emoji 🚀 run", "emoji-run"},
		{strings.Repeat("a", 70), strings.Repeat("a", 60)},
		{strings.Repeat("a", 59) + " tail", strings.Repeat("a", 59)},
		{"v1.2_final-run", "v1.2_final-run"},
		{"llama3.2:8b", "llama3.2-8b"},
		{"!!!", "run"},
	}
	ins := make([]string, len(cases))
	for i, c := range cases {
		ins[i] = c.in
	}
	ij, _ := json.Marshal(ins)
	cmp, _ := json.Marshal(models.Comparison{ID: "cmp-1", A: models.VsSide{Label: "node 18"}, Config: models.VsConfig{LabelB: "rust/axum"}, Metrics: []models.VsMetric{{Name: "p50"}}})
	llm, _ := json.Marshal(models.LLMRun{ID: "llm-9", Config: models.LLMConfig{Model: "llama3.2:8b"}, Levels: []models.LLMLevel{{Concurrency: 1}}})
	out := runWebModule(t, `globalThis.MutationObserver = class { observe() {} disconnect() {} };
const u = await import('./js/util.js');
const c = await import('./js/compare.js');
const l = await import('./js/llm.js');
console.log(JSON.stringify({ names: `+string(ij)+`.map(u.safeFileName), cmp: c.cmpExportItems(`+string(cmp)+`, true)[0].file, llm: l.llmExportItems(`+string(llm)+`, true)[0].file }));`)
	var web struct {
		Names    []string
		Cmp, LLM string
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &web); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for i, c := range cases {
		if got := safeFileName(c.in); got != c.want {
			t.Errorf("Go safeFileName(%q) = %q, want %q", c.in, got, c.want)
		}
		if web.Names[i] != c.want {
			t.Errorf("web safeFileName(%q) = %q, want %q", c.in, web.Names[i], c.want)
		}
	}
	var cm models.Comparison
	var lr models.LLMRun
	_ = json.Unmarshal(cmp, &cm)
	_ = json.Unmarshal(llm, &lr)
	if g := "brench-vs-" + compareFileName(cm) + ".html"; g != web.Cmp || g != "brench-vs-node-18-vs-rust-axum.html" {
		t.Errorf("comparison file: go %q, web %q", g, web.Cmp)
	}
	if g := "brench-llm-" + llmFileName(lr) + ".html"; g != web.LLM {
		t.Errorf("llm file: go %q, web %q", g, web.LLM)
	}
	fr := models.FinalResult{Test: models.Test{ID: "abc", Config: models.TestConfig{Name: "checkout api"}}}
	if runFileName(fr) != "checkout-api" || runFileName(models.FinalResult{Test: models.Test{ID: "abc"}}) != "abc" {
		t.Errorf("run names %q", runFileName(fr))
	}
}

// A WebSocket comparison's report speaks its protocol (msg/s, not req/s),
// like its poster and Markdown.
func TestCompareReportSpeaksTheProtocol(t *testing.T) {
	c := cmpExportFixture()
	c.Config.Base.Protocol = models.ProtocolWebSocket
	c.Config.Base.WebSocket = &models.WebSocketConfig{Mode: models.WSModeEcho}
	var b bytes.Buffer
	if err := RenderCompareReport(&b, c); err != nil {
		t.Fatal(err)
	}
	if s := b.String(); strings.Contains(s, "req/s") || !strings.Contains(s, "msg/s") {
		t.Errorf("ws comparison report units:\n%s", s)
	}
}
