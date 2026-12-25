package main

import (
	"bytes"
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
	"time"

	"github.com/samanx10/brench/internal/cli"
	"github.com/samanx10/brench/internal/metrics"
	"github.com/samanx10/brench/internal/models"
)

func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	return addr
}

// TestPrometheusScrapeDuringRealRun scrapes /metrics while brench runs
// against this target, checks every scrape is valid exposition format with
// monotonic counters, and that the scrape during --metrics-linger equals
// the JSON result. An OTLP collector on loopback receives the pushes.
func TestPrometheusScrapeDuringRealRun(t *testing.T) {
	if testing.Short() {
		t.Skip("runs load for a few seconds")
	}
	srv := httptest.NewServer(newHandler(time.Now()))
	defer srv.Close()

	var mu sync.Mutex
	var pushes []map[string]any
	col := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var m map[string]any
		if r.URL.Path != "/v1/metrics" || json.Unmarshal(body, &m) != nil {
			t.Errorf("bad push %s: %.200s", r.URL.Path, body)
		}
		mu.Lock()
		pushes = append(pushes, m)
		mu.Unlock()
	}))
	defer col.Close()

	addr := freePort(t)
	jsonPath := filepath.Join(t.TempDir(), "run.json")
	var out, errb bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- cli.New(cli.BuildInfo{Version: "test"}, &out, &errb).Main([]string{
			srv.URL + "/sleep?ms=2", "--allow-private", "--rate", "200", "-d", "3s", "--warmup", "1s", "-q", "--name", "e2e",
			"--prometheus", addr, "--metrics-linger", "2s", "--metrics-label", "team=perf",
			"--otlp", col.URL, "--metrics-interval", "1s", "--json", jsonPath,
		})
	}()

	url := "http://" + addr + "/metrics"
	okKey := `brench_requests_total{outcome="ok",protocol="http",run="e2e",team="perf"}`
	countKey := `brench_latency_seconds_count{protocol="http",run="e2e",team="perf"}`
	doneKey := `brench_run_phase{phase="done",protocol="http",run="e2e",team="perf"}`
	prev := map[string]float64{}
	var final map[string]float64
	scrapes := 0
	var code int
loop:
	for {
		select {
		case code = <-done:
			break loop
		case <-time.After(200 * time.Millisecond):
		}
		resp, err := http.Get(url)
		if err != nil {
			continue // not up yet, or closed after the linger
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		samples, types, err := metrics.ParseProm(string(body))
		if err != nil {
			t.Fatalf("scrape %d: %v\n%s", scrapes, err, body)
		}
		scrapes++
		for k, v := range samples {
			fam := strings.SplitN(k, "{", 2)[0]
			base := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(fam, "_bucket"), "_count"), "_sum")
			if (types[fam] == "counter" || types[base] == "histogram") && !strings.HasSuffix(fam, "_sum") && v < prev[k] {
				t.Errorf("%s went down: %v -> %v", k, prev[k], v)
			}
			prev[k] = v
		}
		if samples[doneKey] == 1 {
			final = samples
		}
	}
	if code != cli.ExitOK {
		t.Fatalf("exit %d\n%s", code, errb.String())
	}
	if scrapes < 5 || final == nil {
		t.Fatalf("%d scrapes, final scrape seen %v\n%s", scrapes, final != nil, errb.String())
	}
	data, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatal(err)
	}
	var fr models.FinalResult
	if err := json.Unmarshal(data, &fr); err != nil {
		t.Fatal(err)
	}
	if got := final[okKey]; got != float64(fr.Metrics.SuccessfulRequests) || got < 500 {
		t.Errorf("final scrape ok %v, result %d", got, fr.Metrics.SuccessfulRequests)
	}
	if got := final[countKey]; got != float64(fr.Latency.Count) {
		t.Errorf("histogram count %v, result %d", got, fr.Latency.Count)
	}
	p99 := final[`brench_latency_quantile_seconds{protocol="http",quantile="0.99",run="e2e",team="perf"}`]
	if d := p99*1e3 - fr.Latency.P99; d > 0.01 || d < -0.01 {
		t.Errorf("p99 %v s, result %v ms", p99, fr.Latency.P99)
	}
	sched := final[`brench_scheduled_total{protocol="http",run="e2e",team="perf"}`]
	if sched != float64(fr.Metrics.TotalRequests+fr.Metrics.DroppedIterations) {
		t.Errorf("scheduled %v, sent %d + dropped %d", sched, fr.Metrics.TotalRequests, fr.Metrics.DroppedIterations)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(pushes) < 2 {
		t.Fatalf("%d OTLP pushes", len(pushes))
	}
	last, _ := json.Marshal(pushes[len(pushes)-1])
	want := fmt.Sprintf(`"asInt":"%d"`, fr.Metrics.SuccessfulRequests)
	if !strings.Contains(string(last), `"name":"brench_requests"`) || !strings.Contains(string(last), want) {
		t.Errorf("final OTLP push lacks %s:\n%.2000s", want, last)
	}
	if !strings.Contains(errb.String(), "metrics: Prometheus endpoint on http://"+addr+"/metrics") {
		t.Errorf("stderr:\n%s", errb.String())
	}
}
