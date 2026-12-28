package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
	share "github.com/samanx10/brench/internal/render"
)

// testApp returns an App with captured output, an empty environment and a
// controllable interrupt channel.
func testApp(t *testing.T) (*App, *bytes.Buffer, *bytes.Buffer, func()) {
	t.Helper()
	var out, errb bytes.Buffer
	a := New(BuildInfo{Version: "v0.0.0-test", GoVersion: "go1.x", OS: "testos", Arch: "testarch"}, &out, &errb)
	a.getenv = func(string) string { return "" }
	a.isTTY = func(io.Writer) bool { return false }
	var mu sync.Mutex
	var subs []chan<- os.Signal
	a.notify = func(c chan<- os.Signal) { mu.Lock(); subs = append(subs, c); mu.Unlock() }
	a.stop = func(chan<- os.Signal) {}
	interrupt := func() {
		mu.Lock()
		defer mu.Unlock()
		for _, c := range subs {
			c <- os.Interrupt
		}
	}
	return a, &out, &errb, interrupt
}

func target(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("hello, brench"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestMainNoArgsPrintsHelp(t *testing.T) {
	a, out, _, _ := testApp(t)
	if code := a.Main(nil); code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	// Plain brench is a short start (TestFirstRunIsShort); brench help has the usage.
	if !strings.Contains(out.String(), "brench quickstart") || !strings.Contains(out.String(), "brench help") {
		t.Fatalf("first-run text missing:\n%s", out)
	}
}

func TestMainHelpTopics(t *testing.T) {
	for _, args := range [][]string{{"help", "run"}, {"run", "--help"}, {"help", "serve"}, {"serve", "-h"}, {"--help"}} {
		a, out, _, _ := testApp(t)
		if code := a.Main(args); code != ExitOK {
			t.Fatalf("%v: exit %d", args, code)
		}
		if out.Len() == 0 {
			t.Fatalf("%v: no output", args)
		}
	}
	a, _, _, _ := testApp(t)
	if code := a.Main([]string{"help", "nope"}); code != ExitUsage {
		t.Fatalf("help nope: exit %d", code)
	}
}

func TestMainVersion(t *testing.T) {
	for _, arg := range []string{"version", "--version"} {
		a, out, _, _ := testApp(t)
		if code := a.Main([]string{arg}); code != ExitOK {
			t.Fatalf("exit %d", code)
		}
		if !strings.HasPrefix(out.String(), "brench v0.0.0-test (") || !strings.Contains(out.String(), "testos/testarch") {
			t.Fatalf("version line %q", out)
		}
	}
}

func TestMainUnknownCommand(t *testing.T) {
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"example.com"}); code != ExitUsage {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(errb.String(), "brench https://example.com") {
		t.Fatalf("missing scheme hint: %s", errb)
	}
}

func TestMainUsageErrors(t *testing.T) {
	cases := map[string][]string{
		"no url":         {"run", "-c", "2"},
		"unknown flag":   {"run", "https://example.com", "--bogus"},
		"two urls":       {"run", "https://a.example", "https://b.example"},
		"no scheme":      {"run", "example.com"},
		"bad duration":   {"run", "https://example.com", "-d", "soon"},
		"rate needed":    {"run", "https://example.com", "--executor", "constant-rate"},
		"bad executor":   {"run", "https://example.com", "--executor", "turbo"},
		"bad header":     {"run", "https://example.com", "-H", "nocolon"},
		"private":        {"run", "http://127.0.0.1:1/"},
		"two stdouts":    {"run", "http://127.0.0.1:1/", "--allow-private", "--json", "-", "--md", "-"},
		"missing config": {"run", "-f", "does-not-exist.yaml"},
	}
	for name, args := range cases {
		a, _, errb, _ := testApp(t)
		if code := a.Main(args); code != ExitUsage {
			t.Errorf("%s: exit %d, want %d (stderr: %s)", name, code, ExitUsage, errb)
		}
	}
	a, _, errb, _ := testApp(t)
	a.Main([]string{"run", "http://127.0.0.1:1/"})
	if !strings.Contains(errb.String(), "--allow-private") {
		t.Errorf("private target error should suggest --allow-private: %s", errb)
	}
}

func TestParseRunArgsOrderAndAliases(t *testing.T) {
	o, err := parseRunArgs([]string{"-c", "5", "https://example.com", "--rps", "100", "-H", "A: b", "-H", "C:d", "-d", "1m", "--workers", "7"})
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, _, err := o.testConfig(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.URL != "https://example.com" || cfg.Workers != 7 || cfg.RequestsPerSecond != 100 || cfg.DurationSeconds != 60 {
		t.Fatalf("cfg %+v", cfg)
	}
	if cfg.Headers["A"] != "b" || cfg.Headers["C"] != "d" {
		t.Fatalf("headers %v", cfg.Headers)
	}
	if effectiveExecutor(cfg) != models.ExecutorConstantRate {
		t.Fatalf("rate should imply constant-rate")
	}
}

func TestTestConfigDefaults(t *testing.T) {
	o, err := parseRunArgs([]string{"https://example.com"})
	if err != nil {
		t.Fatal(err)
	}
	cfg, limits, _, err := o.testConfig(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Method != "GET" || cfg.Workers != defaultConcurrency || cfg.DurationSeconds != 10 || cfg.TimeoutSeconds != 10 {
		t.Fatalf("defaults %+v", cfg)
	}
	if limits.AllowPrivate {
		t.Fatal("private must be blocked by default")
	}
	if effectiveExecutor(cfg) != models.ExecutorClosed {
		t.Fatal("no rate should be closed")
	}
}

func TestTestConfigV2Fields(t *testing.T) {
	o, err := parseRunArgs([]string{"https://example.com", "-r", "500", "--warmup", "2s", "--ramp", "3", "--timeout", "1500ms",
		"--max-in-flight", "64", "--executor", "constant-rate", "--name", "smoke", "-m", "post", "-b", "{}", "--allow-private"})
	if err != nil {
		t.Fatal(err)
	}
	cfg, limits, notes, err := o.testConfig(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.WarmupSeconds != 2 || cfg.RampUpSeconds != 3 || cfg.TimeoutSeconds != 2 || cfg.MaxInFlight != 64 ||
		cfg.Executor != "constant-rate" || cfg.Name != "smoke" || cfg.Method != "POST" || cfg.Body != "{}" {
		t.Fatalf("cfg %+v", cfg)
	}
	if !limits.AllowPrivate {
		t.Fatal("--allow-private ignored")
	}
	_ = notes
}

func TestConstantRateDefaultMaxInFlight(t *testing.T) {
	o, _ := parseRunArgs([]string{"https://example.com", "--rate", "100"})
	cfg, _, _, err := o.testConfig(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxInFlight != defaultMaxInFlight {
		t.Fatalf("maxInFlight %d", cfg.MaxInFlight)
	}
	o, _ = parseRunArgs([]string{"https://example.com", "--rate", "100", "-c", "20"})
	cfg, _, _, _ = o.testConfig(func(string) string { return "" })
	if cfg.MaxInFlight != 0 || cfg.Workers != 20 {
		t.Fatalf("explicit -c must size max in flight via workers: %+v", cfg)
	}
}

func TestEnvLimits(t *testing.T) {
	env := map[string]string{"ALLOW_PRIVATE": "true", "MAX_WORKERS": "5"}
	o, _ := parseRunArgs([]string{"http://127.0.0.1:1/"})
	_, limits, _, err := o.testConfig(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if !limits.AllowPrivate || limits.MaxWorkers != 5 {
		t.Fatalf("limits %+v", limits)
	}
}

func TestParseSeconds(t *testing.T) {
	cases := map[string]int{"10": 10, "10s": 10, "1m30s": 90, "1500ms": 2, "0": 0, "1.5": 2, "0.2": 1}
	for in, want := range cases {
		got, _, err := parseSeconds(in)
		if err != nil || got != want {
			t.Errorf("%s: got %d %v want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"-1", "-2s", "abc", "-1.5", "NaN", "Inf", "1e400"} {
		if _, _, err := parseSeconds(in); err == nil {
			t.Errorf("%s: want error", in)
		}
	}
}

func TestConfigFileFlagsOverride(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cfg.yaml")
	os.WriteFile(path, []byte("url: https://a.example\nmethod: POST\nworkers: 3\ndurationSeconds: 2\nrequestsPerSecond: 50\n"), 0o644)
	o, err := parseRunArgs([]string{"-f", path, "https://b.example", "-c", "9"})
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, _, err := o.testConfig(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.URL != "https://b.example" || cfg.Workers != 9 || cfg.Method != "POST" || cfg.DurationSeconds != 2 || cfg.RequestsPerSecond != 50 {
		t.Fatalf("cfg %+v", cfg)
	}
}

func TestLoadConfigFileJSONAndStrict(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "cfg.json")
	os.WriteFile(good, []byte(`{"url":"https://a.example","workers":2,"durationSeconds":1,"executor":"closed","warmupSeconds":1}`), 0o644)
	cfg, err := LoadConfigFile(good)
	if err != nil || cfg.Workers != 2 || cfg.WarmupSeconds != 1 {
		t.Fatalf("cfg %+v err %v", cfg, err)
	}
	for name, body := range map[string]string{"typo.yaml": "url: https://a.example\nworker: 2\n", "typo.json": `{"url":"https://a.example","worker":2}`} {
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte(body), 0o644)
		if _, err := LoadConfigFile(p); err == nil || !strings.Contains(err.Error(), "worker") {
			t.Errorf("%s: want unknown field error, got %v", name, err)
		}
	}
}

func TestRunLocalTarget(t *testing.T) {
	srv := target(t)
	dir := t.TempDir()
	jsonPath, junitPath, mdPath := filepath.Join(dir, "out.json"), filepath.Join(dir, "out.xml"), filepath.Join(dir, "out.md")
	a, out, errb, _ := testApp(t)
	code := a.Main([]string{srv.URL, "-c", "2", "-d", "1s", "--allow-private", "-H", "Authorization: Bearer s3cret",
		"--json", jsonPath, "--junit", junitPath, "--md", mdPath})
	if code != ExitOK {
		t.Fatalf("exit %d\nstdout: %s\nstderr: %s", code, out, errb)
	}
	data, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatal(err)
	}
	var res models.FinalResult
	if err := json.Unmarshal(data, &res); err != nil {
		t.Fatal(err)
	}
	if res.Metrics.TotalRequests == 0 {
		t.Fatal("no requests recorded")
	}
	if strings.Contains(string(data), "s3cret") || res.Test.Config.Headers["Authorization"] != redacted {
		t.Fatal("auth header leaked into JSON report")
	}
	for _, p := range []string{junitPath, mdPath} {
		if b, err := os.ReadFile(p); err != nil || len(b) == 0 {
			t.Fatalf("%s: %v", p, err)
		}
	}
	if out.Len() == 0 {
		t.Fatal("no terminal report")
	}
}

func TestRunStdoutOutputMovesReportToStderr(t *testing.T) {
	srv := target(t)
	a, out, errb, _ := testApp(t)
	if code := a.Main([]string{"run", srv.URL, "-c", "1", "-d", "1s", "--allow-private", "--json", "-"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	var res models.FinalResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("stdout is not just JSON: %v\n%s", err, out)
	}
	if errb.Len() == 0 {
		t.Fatal("human report should be on stderr")
	}
}

func TestRunAssertionFailureExit1(t *testing.T) {
	srv := target(t)
	path := filepath.Join(t.TempDir(), "cfg.yaml")
	os.WriteFile(path, []byte("assertions:\n  maxP99Ms: 0.000001\n"), 0o644)
	a, out, errb, _ := testApp(t)
	code := a.Main([]string{"run", srv.URL, "-f", path, "-c", "1", "-d", "1s", "--allow-private", "--quiet"})
	if code != ExitAssertions {
		t.Fatalf("exit %d, want %d\n%s\n%s", code, ExitAssertions, out, errb)
	}
}

func TestRunInterruptStillReports(t *testing.T) {
	srv := target(t)
	jsonPath := filepath.Join(t.TempDir(), "out.json")
	a, out, errb, interrupt := testApp(t)
	go func() {
		time.Sleep(700 * time.Millisecond)
		interrupt()
	}()
	start := time.Now()
	code := a.Main([]string{"run", srv.URL, "-c", "1", "-d", "30s", "--allow-private", "--json", jsonPath})
	if code != ExitInterrupted {
		t.Fatalf("exit %d, want %d\n%s\n%s", code, ExitInterrupted, out, errb)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatal("Ctrl-C did not stop the run promptly")
	}
	if _, err := os.Stat(jsonPath); err != nil {
		t.Fatal("interrupted run must still write --json")
	}
	if out.Len() == 0 {
		t.Fatal("interrupted run must still print the report")
	}
}

func TestRedactResult(t *testing.T) {
	r := models.FinalResult{Test: models.Test{Config: models.TestConfig{
		Headers:  map[string]string{"Authorization": "Bearer x", "X-Api-Key": "k", "Accept": "json"},
		Body:     "password=hunter2",
		Scenario: &models.Scenario{Steps: []models.Step{{Headers: map[string]string{"Cookie": "c"}, Body: "b"}}},
	}}}
	s := redactResult(r)
	h := s.Test.Config.Headers
	if h["Authorization"] != redacted || h["X-Api-Key"] != redacted || h["Accept"] != "json" {
		t.Fatalf("headers %v", h)
	}
	if strings.Contains(s.Test.Config.Body, "hunter2") || s.Test.Config.Scenario.Steps[0].Headers["Cookie"] != redacted {
		t.Fatalf("not redacted: %+v", s.Test.Config)
	}
	if r.Test.Config.Headers["Authorization"] != "Bearer x" || r.Test.Config.Scenario.Steps[0].Body != "b" {
		t.Fatal("redactResult must not modify its input")
	}
}

func TestWriteJUnit(t *testing.T) {
	var b bytes.Buffer
	res := models.FinalResult{
		Test:        models.Test{Config: models.TestConfig{Method: "GET", URL: "https://example.com"}, Status: models.StatusCompleted},
		DurationSec: 1.5,
		Assertions:  &models.AssertionResult{Passed: false, Failures: []string{"p95 100 > 10"}},
	}
	if err := WriteJUnit(&b, res); err != nil {
		t.Fatal(err)
	}
	s := b.String()
	if !strings.HasPrefix(s, "<?xml") || !strings.Contains(s, `failures="1"`) || !strings.Contains(s, "p95 100 &gt; 10") {
		t.Fatalf("junit:\n%s", s)
	}
}

func TestNormalizeMatchesServer(t *testing.T) {
	cfg := models.TestConfig{Method: "post", Headers: map[string]string{"Host": "x", " Accept ": "a"},
		Scenario: &models.Scenario{Steps: []models.Step{{URL: "https://a.example", Headers: map[string]string{"Connection": "close"}}}}}
	normalize(&cfg)
	st := cfg.Scenario.Steps[0]
	if cfg.Method != "POST" || cfg.Headers["Accept"] != "a" || len(cfg.Headers) != 1 || st.Method != "GET" || st.Weight != 1 || len(st.Headers) != 0 {
		t.Fatalf("normalize: %+v %+v", cfg, st)
	}
}

// TestMaxDialsPerSecReachesTheConfig: the flag lands in TestConfig, so vs,
// the interleaved gate and distributed agents get it too (0 = no limit is
// -1 in the config, where 0 means the default).
func TestMaxDialsPerSecReachesTheConfig(t *testing.T) {
	for _, c := range []struct {
		args []string
		want int
	}{
		{[]string{"http://example.com/"}, 0},
		{[]string{"http://example.com/", "--max-dials-per-sec", "0"}, -1},
		{[]string{"http://example.com/", "--max-dials-per-sec", "200"}, 200},
	} {
		o, err := parseRunArgs(c.args)
		if err != nil {
			t.Fatal(err)
		}
		cfg, _, _, err := o.testConfig(func(string) string { return "" })
		if err != nil {
			t.Fatal(err)
		}
		if cfg.MaxDialsPerSec != c.want {
			t.Errorf("%v: maxDialsPerSec %d, want %d", c.args, cfg.MaxDialsPerSec, c.want)
		}
	}
	o, err := parseRunArgs([]string{"http://example.com/", "--max-dials-per-sec", "-3"})
	if err == nil {
		_, _, _, err = o.testConfig(func(string) string { return "" })
	}
	if err == nil {
		t.Fatal("negative --max-dials-per-sec accepted")
	}
}

// WebSocket messages, gRPC request data and metadata are hidden like bodies
// and headers in --json, --share-dir and share uploads; a protoset keeps
// only its file name.
func TestRedactProtocolConfigs(t *testing.T) {
	ws := models.FinalResult{Test: models.Test{Config: models.TestConfig{Protocol: models.ProtocolWebSocket, URL: "wss://example.com/s",
		Headers:   map[string]string{"Authorization": "Bearer wstoken"},
		WebSocket: &models.WebSocketConfig{Message: `{"token":"s3cret-msg"}`, Expect: "s3cret-expect"}}}}
	g := models.FinalResult{Test: models.Test{Config: models.TestConfig{Protocol: models.ProtocolGRPC, URL: "example.com:443",
		Headers: map[string]string{"authorization": "Bearer grpctoken", "x-api-key": "grpckey"},
		GRPC:    &models.GRPCConfig{Method: "a.B/C", Data: `{"password":"s3cret-data"}`, Protoset: `C:\Users\someone\api.protoset`}}}}
	pf := models.FinalResult{Test: models.Test{Config: models.TestConfig{Protocol: models.ProtocolGRPC, URL: "example.com:443",
		GRPC: &models.GRPCConfig{Method: "a.B/C", ProtoFiles: []string{`C:\Users\someone\api\svc.proto`, "/home/someone/x.proto"},
			ImportPaths: []string{"/home/someone/protos"}, DescriptorSet: []byte("someone-descriptor")}}}}
	for _, r := range []models.FinalResult{ws, g, pf} {
		out := redactResult(r)
		b, _ := json.Marshal(out)
		d, _ := shareBody(share.Doc{Kind: share.KindRun, Run: &r})
		for _, secret := range []string{"wstoken", "s3cret", "grpctoken", "grpckey", "someone"} {
			if strings.Contains(string(b), secret) || strings.Contains(string(d), secret) {
				t.Errorf("%q leaked:\njson %s\nshare %s", secret, b, d)
			}
		}
	}
	if p := redactResult(g).Test.Config.GRPC.Protoset; p != "api.protoset" {
		t.Errorf("protoset = %q", p)
	}
	pg := redactResult(pf).Test.Config.GRPC
	if strings.Join(pg.ProtoFiles, ",") != "svc.proto,x.proto" || pg.ImportPaths != nil || pg.DescriptorSet != nil {
		t.Errorf("proto sources not reduced to names: %+v", pg)
	}
	if len(pf.Test.Config.GRPC.ImportPaths) != 1 || len(pf.Test.Config.GRPC.DescriptorSet) == 0 {
		t.Fatal("redactResult must not modify its input (proto sources)")
	}
	if ws.Test.Config.WebSocket.Message == "" || g.Test.Config.GRPC.Data == "" || !strings.Contains(g.Test.Config.GRPC.Protoset, "someone") {
		t.Fatal("redactResult must not modify its input")
	}
}
