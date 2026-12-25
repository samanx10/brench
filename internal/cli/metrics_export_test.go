package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/samanx10/brench/internal/metrics"
	"github.com/samanx10/brench/internal/models"
)

// The export flags are CLI-only: no TestConfig field can carry a collector
// URL or a listen address, so the serve API, MCP and distributed agents can
// never be told to send a run's numbers somewhere.
func TestMetricsFlagsNotInTestConfig(t *testing.T) {
	for _, f := range configFields {
		l := strings.ToLower(f)
		for _, bad := range []string{"prometheus", "otlp", "influx", "metrics"} {
			if strings.Contains(l, bad) {
				t.Errorf("TestConfig has field %q: metric export must stay a CLI flag (refuse it in CheckRemoteConfig if it ever moves)", f)
			}
		}
	}
	// A config file that tries is refused as an unknown field.
	dir := t.TempDir()
	p := filepath.Join(dir, "c.yaml")
	os.WriteFile(p, []byte("url: http://127.0.0.1:1/\notlp: http://collector:4318\n"), 0o600)
	if _, err := LoadConfigFile(p); err == nil {
		t.Error("otlp: in a config file was accepted")
	}
}

func TestMetricsFlagErrors(t *testing.T) {
	srv := target(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--prometheus", "0.0.0.0:19431"}, "loopback only"},
		{[]string{"--prometheus", ":19431"}, "loopback only"},
		{[]string{"--metrics-linger", "5s"}, "needs --prometheus"},
		{[]string{"--otlp", "http://127.0.0.1:4318", "--metrics-linger", "5s"}, "--metrics-linger keeps"},
		{[]string{"--otlp", "collector:4318"}, "http:// or https://"},
		{[]string{"--influx", "http://u:secretpw@127.0.0.1:8086"}, "--metrics-header"},
		{[]string{"--prometheus", "127.0.0.1:19431", "--metrics-label", "run=x"}, "sets that label itself"},
		{[]string{"--prometheus", "127.0.0.1:19431", "--metrics-buckets", "10ms,1ms"}, "must increase"},
		{[]string{"--prometheus", "127.0.0.1:19431", "--metrics-interval", "5s"}, "apply to --otlp and --influx"},
		{[]string{"--otlp", "http://127.0.0.1:4318", "--metrics-interval", "100ms"}, "at least 1s"},
	} {
		a, _, errb, _ := testApp(t)
		args := append([]string{"run", srv.URL, "--allow-private", "-d", "1s"}, tc.args...)
		if code := a.Main(args); code != ExitUsage {
			t.Errorf("%v: exit %d, want %d\n%s", tc.args, code, ExitUsage, errb)
			continue
		}
		if !strings.Contains(errb.String(), tc.want) {
			t.Errorf("%v: stderr lacks %q:\n%s", tc.args, tc.want, errb)
		}
		if strings.Contains(errb.String(), "secretpw") {
			t.Errorf("%v: password echoed", tc.args)
		}
	}
	for _, cmd := range [][]string{
		{"vs", srv.URL, srv.URL + "/x", "--allow-private", "--prometheus", "127.0.0.1:19431"},
		{"gate", "--baseline-target", srv.URL, srv.URL, "--allow-private", "--otlp", "http://127.0.0.1:4318"},
	} {
		a, _, errb, _ := testApp(t)
		if code := a.Main(cmd); code != ExitUsage || !strings.Contains(errb.String(), "export one run") {
			t.Errorf("%s: exit %d\n%s", cmd[0], code, errb)
		}
	}
}

// A busy --prometheus port stops the run before any load is sent.
func TestPrometheusBusyPortStopsBeforeLoad(t *testing.T) {
	srv := target(t)
	c := metrics.NewCollector(func() metrics.Snapshot { return metrics.Snapshot{} }, metrics.Options{})
	busy, err := metrics.Listen("127.0.0.1:0", false, c)
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	addr := strings.TrimSuffix(strings.TrimPrefix(busy.URL(), "http://"), "/metrics")
	a, _, errb, _ := testApp(t)
	code := a.Main([]string{"run", srv.URL, "--allow-private", "-d", "1s", "--prometheus", addr})
	if code != ExitRunFailed || !strings.Contains(errb.String(), "--prometheus: cannot listen") || strings.Contains(errb.String(), "requests") {
		t.Fatalf("exit %d\n%s", code, errb)
	}
}

func TestReportPrometheusTextfile(t *testing.T) {
	dir := t.TempDir()
	fr := models.FinalResult{
		SchemaVersion: models.SchemaVersion,
		Test:          models.Test{ID: "x", Status: models.StatusCompleted, Config: models.TestConfig{URL: "http://example.com/", Name: "nightly", Executor: models.ExecutorConstantRate, RequestsPerSecond: 100, DurationSeconds: 10}},
		Metrics:       models.MetricsSnapshot{TotalRequests: 1000, SuccessfulRequests: 990, FailedRequests: 10, DroppedIterations: 3},
		Latency:       models.LatencyStats{Count: 1000, P50: 4, P90: 8, P99: 15, P999: 40, Max: 41},
		ServiceTime:   &models.LatencyStats{Count: 1000, P50: 3, P90: 6, P99: 12, P999: 30, Max: 31},
		StatusCodes:   map[int]int64{200: 990, 500: 10},
		DurationSec:   10, TargetRPS: 100,
	}
	data, _ := json.Marshal(fr)
	in := filepath.Join(dir, "run.json")
	os.WriteFile(in, data, 0o600)
	out := filepath.Join(dir, "brench.prom")
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"report", in, "--prometheus-textfile", out, "--metrics-label", "env=ci"}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, errb)
	}
	text, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	samples, _, err := metrics.ParseProm(string(text))
	if err != nil {
		t.Fatalf("%v\n%s", err, text)
	}
	for k, v := range map[string]float64{
		`brench_requests_total{env="ci",outcome="ok",protocol="http",run="nightly"}`:                   990,
		`brench_dropped_total{env="ci",protocol="http",run="nightly"}`:                                 3,
		`brench_responses_total{env="ci",protocol="http",run="nightly",status_class="5xx"}`:            10,
		`brench_latency_quantile_seconds{env="ci",protocol="http",quantile="0.99",run="nightly"}`:      0.015,
		`brench_service_time_quantile_seconds{env="ci",protocol="http",quantile="0.99",run="nightly"}`: 0.012,
		`brench_run_phase{env="ci",phase="done",protocol="http",run="nightly"}`:                        1,
	} {
		if samples[k] != v {
			t.Errorf("%s = %v, want %v", k, samples[k], v)
		}
	}
	// stdout works too; a comparison is refused.
	a, stdout, _, _ := testApp(t)
	if code := a.Main([]string{"report", in, "--prometheus-textfile", "-"}); code != ExitOK || !strings.Contains(stdout.String(), "# TYPE brench_requests_total counter") {
		t.Fatalf("stdout: exit %d\n%s", code, stdout)
	}
	a, _, _, _ = testApp(t)
	if code := a.Main([]string{"report", in, "--metrics-label", "a=b"}); code != ExitUsage {
		t.Errorf("--metrics-label alone: exit %d", code)
	}
}

// brench run --agents with --otlp: the controller pushes the merged view and
// its final push equals the merged result, with one series per agent label.
func TestDistRunPushesMergedMetrics(t *testing.T) {
	srv := target(t)
	a1, fp1 := tlsTestAgent(t, "127.0.0.1:0")
	a2, fp2 := tlsTestAgent(t, "127.0.0.1:0")
	var mu sync.Mutex
	var last []byte
	col := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		last = b
		mu.Unlock()
	}))
	defer col.Close()
	jsonPath := filepath.Join(t.TempDir(), "d.json")
	app, out, errb, _ := testApp(t)
	code := app.Main([]string{"run", srv.URL, "--allow-private", "--rate", "100", "-d", "2s",
		"--agents", a1 + "#" + fp1 + "," + a2 + "#" + fp2, "--agent-token", "t",
		"--otlp", col.URL, "--metrics-interval", "1s", "--json", jsonPath})
	if code != ExitOK {
		t.Fatalf("exit %d\n%s\n%s", code, out, errb)
	}
	var fr models.FinalResult
	b, _ := os.ReadFile(jsonPath)
	if err := json.Unmarshal(b, &fr); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	s := string(last)
	for _, want := range []string{
		`"name":"brench_requests"`,
		fmt.Sprintf(`"asInt":"%d"`, fr.Metrics.SuccessfulRequests),
		`"stringValue":"agent 1"`, `"stringValue":"agent 2"`,
		fmt.Sprintf(`"count":"%d"`, fr.Latency.Count),
	} {
		if !strings.Contains(s, want) {
			t.Errorf("final push lacks %s:\n%.3000s", want, s)
		}
	}
	_, p1, _ := net.SplitHostPort(a1)
	if strings.Contains(s, ":"+p1) {
		t.Error("an agent address reached the collector")
	}
}
