package compare

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

func cmpAt(id string, at time.Time) models.Comparison {
	return models.Comparison{ID: id, CreatedAt: at, Status: models.StatusCompleted, Verdict: "v " + id}
}

func TestStorePersistsEvictsAndPaginates(t *testing.T) {
	dir := t.TempDir()
	if StorePathFor("") != "" {
		t.Fatal("no run store path must mean memory only")
	}
	path := StorePathFor(filepath.Join(dir, "sub", "history.json"))
	if filepath.Base(path) != "compares.json" || filepath.Dir(path) != filepath.Join(dir, "sub") {
		t.Fatalf("store path %q", path)
	}
	s, err := OpenStore(path, 3)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i, id := range []string{"a", "b", "c", "d"} {
		if err := s.Save(cmpAt(id, t0.Add(time.Duration(i)*time.Minute))); err != nil {
			t.Fatal(err)
		}
	}
	// max 3: the oldest ("a") is evicted, newest first.
	list, total := s.List(0, 0)
	if total != 3 || len(list) != 3 || list[0].ID != "d" || list[2].ID != "b" {
		t.Fatalf("list %v total %d", ids(list), total)
	}
	if _, ok := s.Get("a"); ok {
		t.Fatal("evicted comparison still readable")
	}
	if page, total := s.List(1, 1); total != 3 || len(page) != 1 || page[0].ID != "c" {
		t.Fatalf("page %v", ids(page))
	}
	if page, _ := s.List(5, 10); page == nil || len(page) != 0 {
		t.Fatalf("offset past the end must give an empty, non-nil list: %v", page)
	}

	// Reopen from disk: the same three survive.
	s2, err := OpenStore(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := s2.List(0, 0); len(got) != 3 || got[0].ID != "d" {
		t.Fatalf("reloaded %v", ids(got))
	}
	if err := s2.Delete("c"); err != nil {
		t.Fatal(err)
	}
	if err := s2.Delete("missing"); err != nil {
		t.Fatal(err)
	}
	s3, _ := OpenStore(path, 0)
	if got, _ := s3.List(0, 0); len(got) != 2 {
		t.Fatalf("after delete %v", ids(got))
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatal("temp file left behind")
	}
}

func TestStoreSkipsDamagedEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "compares.json")
	raw := `{"schemaVersion":2,"comparisons":[{"id":"ok","status":"completed"},{"id":""},"garbage",{"id":"ok2"}]}`
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := OpenStore(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, n := s.List(0, 0); n != 2 {
		t.Fatalf("kept %d entries, want 2", n)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenStore(path, 0); err == nil || !strings.Contains(err.Error(), "compares.json") {
		t.Fatalf("corrupt file error should name the file: %v", err)
	}
	// Missing file and memory-only stores open empty.
	if s, err := OpenStore(filepath.Join(t.TempDir(), "none.json"), 0); err != nil || s == nil {
		t.Fatal(err)
	}
	mem, _ := OpenStore("", 0)
	if err := mem.Save(cmpAt("m", time.Now())); err != nil {
		t.Fatal(err)
	}
	if _, ok := mem.Get("m"); !ok {
		t.Fatal("memory store lost the comparison")
	}
}

func ids(cs []models.Comparison) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.ID)
	}
	return out
}

func TestRedactStripsSecretsEverywhere(t *testing.T) {
	headers := map[string]string{
		"Authorization": "Bearer abc", "X-Api-Key": "k", "Cookie": "s=1", "X-Session-Id": "z",
		"Accept": "application/json", "X-Request-Signature": "sig",
	}
	cfg := models.TestConfig{Headers: headers, Body: `{"password":"hunter2"}`}
	c := models.Comparison{Config: models.VsConfig{Base: cfg}}
	c.A.Result.Test.Config = cfg
	c.B.Result.Test.Config = cfg
	r := Redact(c)
	for _, tc := range []models.TestConfig{r.Config.Base, r.A.Result.Test.Config, r.B.Result.Test.Config} {
		for k, v := range tc.Headers {
			if k != "Accept" && v != "[redacted]" {
				t.Errorf("header %s leaked: %q", k, v)
			}
		}
		if tc.Headers["Accept"] != "application/json" {
			t.Error("a harmless header was redacted")
		}
		if strings.Contains(tc.Body, "hunter2") || tc.Body != "[redacted: 22 bytes]" {
			t.Errorf("body leaked: %q", tc.Body)
		}
	}
	// The caller's map is not modified.
	if headers["Authorization"] != "Bearer abc" {
		t.Fatal("Redact modified the input headers")
	}
	empty := Redact(models.Comparison{})
	if empty.Config.Base.Headers != nil || empty.Config.Base.Body != "" {
		t.Fatal("empty config must stay empty")
	}
}

func TestFormatHelpers(t *testing.T) {
	for _, c := range []struct {
		got, want string
	}{
		{fmtX(0), "n/a"}, {fmtX(math.NaN()), "n/a"}, {fmtX(math.Inf(1)), "n/a"},
		{fmtX(12.4), "12x"}, {fmtX(2.94), "2.9x"}, {fmtX(1.071), "1.07x"},
		{fmtP(0.0004), "p < 0.001"}, {fmtP(0.0261), "p = 0.026"},
		{pText(0.0001), "<0.001"}, {pText(0.5), "0.50"}, {pText(0.0531), "0.053"},
		{fmtValue(123.4, "ms"), "123 ms"}, {fmtValue(12.34, "ms"), "12.3 ms"}, {fmtValue(1.234, "ms"), "1.23 ms"},
		{fmtValue(0.1234, "ms"), "0.123 ms"}, {fmtValue(12345.6, "req/s"), "12,346/s"}, {fmtValue(99.94, "req/s"), "99.9/s"},
		{fmtValue(1.5, "%"), "1.50%"}, {fmtValue(3, "widgets"), "3 widgets"},
		{commas(-1234567), "-1,234,567"}, {commas(999), "999"}, {commas(1000), "1,000"},
		{clip("héllo wörld", 6), "héllo…"}, {clip("short", 10), "short"},
		{pct(0.05), "5%"}, {pct(0.125), "12.5%"},
		{ciText(models.VsMetric{}), "n/a"}, {ciText(models.VsMetric{Ratio: 1.5, CILow: 1.2, CIHigh: 1.9}), "1.20x–1.90x"},
		{displayName("p999"), "p99.9"}, {displayName("p50"), "p50"},
		{trimFloat(1.005, 1), "1.0"},
		{roundVal(nil, 0, func(models.RoundResult) string { return "x" }), "-"},
		{QuietLine(models.Comparison{Verdict: "B is slower", Status: "completed"}), "brench vs: B is slower [completed]"},
	} {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
	if inv(0) != 0 || inv(4) != 0.25 {
		t.Error("inv")
	}
	if b := bar(0.001, 100, 10); !strings.HasPrefix(b, "█") {
		t.Errorf("a non-zero value must show at least one block: %q", b)
	}
	if b := bar(0, 0, 4); b != "░░░░" {
		t.Errorf("zero top: %q", b)
	}
}

func TestMethodDescribesLoad(t *testing.T) {
	cases := []struct {
		base models.TestConfig
		want string
	}{
		{models.TestConfig{RequestsPerSecond: 2000}, "fixed rate 2,000 req/s"},
		{models.TestConfig{Executor: models.ExecutorClosed, Workers: 8, RequestsPerSecond: 50}, "8 connections, throttled to 50 req/s"},
		{models.TestConfig{Workers: 4}, "4 connections (closed loop)"},
	}
	for _, c := range cases {
		got := Method(models.VsConfig{Base: c.base, Rounds: 6, RoundSeconds: 10})
		if !strings.HasPrefix(got, c.want) || !strings.Contains(got, "6 rounds x 10s per side") {
			t.Errorf("Method = %q, want prefix %q", got, c.want)
		}
	}
	if got := Method(models.VsConfig{Base: models.TestConfig{Workers: 1, WarmupSeconds: 3}}); !strings.HasSuffix(got, "3s warmup per side") {
		t.Errorf("warmup missing: %q", got)
	}
}

func TestErrorNoteNamesWorseSide(t *testing.T) {
	label := map[string]string{"a": "old", "b": "new"}
	ms := []models.VsMetric{{Name: "errorRate", Significant: true, Better: "a", A: 0.5, B: 4.25}}
	if got := errorNote(ms, label); got != " new failed more requests (4.25% vs 0.50%)." {
		t.Fatalf("note %q", got)
	}
	ms[0].Better = "b"
	if got := errorNote(ms, label); got != " old failed more requests (0.50% vs 4.25%)." {
		t.Fatalf("note %q", got)
	}
	ms[0].Significant = false
	if errorNote(ms, label) != "" || errorNote(nil, label) != "" {
		t.Fatal("no note without a significant error-rate difference")
	}
}

func TestNormalizeDefaultsAndSideConfig(t *testing.T) {
	cfg := models.VsConfig{TargetA: " http://a ", TargetB: "http://b", LabelA: "  ",
		Base: models.TestConfig{URL: "http://x", Headers: map[string]string{"H": "1"}, WarmupSeconds: 2,
			Assertions: &models.Assertions{}}}
	Normalize(&cfg)
	if cfg.Rounds != DefaultRounds || cfg.RoundSeconds != DefaultRoundSeconds || cfg.Alpha != DefaultAlpha ||
		cfg.MinChange != DefaultMinChange || cfg.LabelA != "A" || cfg.LabelB != "B" || cfg.TargetA != "http://a" ||
		cfg.Base.URL != "" || cfg.Base.Assertions != nil || cfg.Base.DurationSeconds != DefaultRoundSeconds {
		t.Fatalf("normalized %+v", cfg)
	}
	sc := sideConfig(cfg, "http://a", "A", false)
	sc.Headers["H"] = "changed"
	if cfg.Base.Headers["H"] != "1" {
		t.Fatal("side config shares the header map with the base config")
	}
	if sc.WarmupSeconds != 0 || sideConfig(cfg, "http://a", "A", true).WarmupSeconds != 2 {
		t.Fatal("warmup only on the first run of each side")
	}
	if TotalSeconds(cfg) != 2*(DefaultRounds*DefaultRoundSeconds+2) {
		t.Fatalf("total %d", TotalSeconds(cfg))
	}
}
