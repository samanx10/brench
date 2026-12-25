package metrics

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/dist"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

func histOf(ds ...time.Duration) *loadtest.Histogram {
	var h loadtest.Histogram
	for _, d := range ds {
		h.Record(d)
	}
	return &h
}

func sampleSnapshot() Snapshot {
	lat := histOf(2*time.Millisecond, 3*time.Millisecond, 40*time.Millisecond, 2*time.Second)
	return Snapshot{
		Time: time.Unix(1700000000, 0), Phase: "measure", Elapsed: 3, Executor: models.ExecutorConstantRate,
		OK: 3, Failed: 1, StatusCodes: map[int]int64{200: 3, 503: 1}, Errors: map[string]int64{"HTTP 503": 1, `odd "kind"` + "\n": 0},
		InFlight: 2, HasWorkers: true, ActiveWorkers: 5,
		ConstantRate: true, TargetRPS: 100, Scheduled: 5, HasScheduled: true, Backlog: 1,
		Latency: lat, Service: histOf(time.Millisecond, time.Millisecond, 30*time.Millisecond, time.Second),
		Window: &models.IntervalStat{T: 3, RPS: 2, P50Ms: 3, P95Ms: 40, P99Ms: 40},
		Stream: &models.StreamStats{Kind: models.GRPCServerStream, Streams: 4, Messages: 40, FirstMessage: &models.LatencyStats{Count: 4, P50: 1, P90: 2, P99: 3, P999: 3, Max: 3}, Gap: &models.LatencyStats{Count: 36, P50: 1, P99: 2, Max: 2}},
		Steps:  []StepSnapshot{{Name: "login", OK: 2, Latency: histOf(time.Millisecond)}, {Name: "list", OK: 1, Failed: 1, Skipped: 2, Latency: histOf(5 * time.Millisecond)}},
		Agents: []AgentSnapshot{{Label: "agent 1", Up: true, Requests: 2}, {Label: "agent 2", Requests: 2}},
	}
}

func TestPromOutputIsValidAndComplete(t *testing.T) {
	s := sampleSnapshot()
	c := NewCollector(func() Snapshot { return s }, Options{Run: "checkout", Protocol: "http", Labels: []Label{{"env", "dev"}}, Version: "v1"})
	fams, _ := c.Collect()
	var buf bytes.Buffer
	if err := WriteProm(&buf, fams); err != nil {
		t.Fatal(err)
	}
	samples, types, err := ParseProm(buf.String())
	if err != nil {
		t.Fatalf("%v\n%s", err, buf.String())
	}
	base := `env="dev",protocol="http",run="checkout"`
	key := func(name string, ls ...string) string {
		var all []string
		for _, l := range ls {
			all = append(all, strings.Split(l, ",")...)
		}
		sort.Strings(all)
		return name + "{" + strings.Join(all, ",") + "}"
	}
	want := map[string]float64{
		key("brench_requests_total", base, `outcome="ok"`):                          3,
		key("brench_requests_total", base, `outcome="failed"`):                      1,
		key("brench_responses_total", base, `status_class="5xx"`):                   1,
		key("brench_latency_seconds_bucket", base, `le="0.0025"`):                   1,
		key("brench_latency_seconds_bucket", base, `le="0.05"`):                     3,
		key("brench_latency_seconds_bucket", base, `le="+Inf"`):                     4,
		key("brench_latency_seconds_count", base):                                   4,
		key("brench_scheduled_total", base):                                         5,
		key("brench_target_rate", base):                                             100,
		key("brench_run_phase", base, `phase="measure"`):                            1,
		key("brench_run_phase", base, `phase="done"`):                               0,
		key("brench_streams_total", base):                                           4,
		key("brench_step_requests_total", base, `outcome="failed"`, `step="list"`):  1,
		key("brench_step_skipped_total", base, `step="list"`):                       2,
		key("brench_agent_up", base, `agent="agent 2"`):                             0,
		key("brench_window_latency_seconds", base, `quantile="0.99"`):               0.04,
		key("brench_stream_first_message_quantile_seconds", base, `quantile="0.5"`): 0.001,
	}
	for k, v := range want {
		got, ok := samples[k]
		if !ok {
			t.Errorf("missing %s", k)
			continue
		}
		if got != v {
			t.Errorf("%s = %v, want %v", k, got, v)
		}
	}
	if q := samples[key("brench_latency_quantile_seconds", base, `quantile="0.999"`)]; q < 1.99 || q > 2.01 {
		t.Errorf("p99.9 %v, want about 2 s (the slowest request)", q)
	}
	if types["brench_latency_seconds"] != "histogram" || types["brench_requests_total"] != "counter" || types["brench_in_flight"] != "gauge" {
		t.Errorf("types %v", types)
	}
	// An error kind with quotes and a newline is escaped, not broken.
	if !strings.Contains(buf.String(), `kind="odd \"kind\"\n"`) {
		t.Errorf("label not escaped:\n%s", buf.String())
	}
	if regexp.MustCompile(`(?m)^[^#].* \d+ \d+$`).MatchString(buf.String()) {
		t.Error("a sample carries a timestamp")
	}
}

func TestParsePromRejectsBrokenOutput(t *testing.T) {
	for name, text := range map[string]string{
		"no TYPE":        "# HELP a x\na 1\n",
		"not cumulative": "# HELP h x\n# TYPE h histogram\nh_bucket{le=\"1\"} 5\nh_bucket{le=\"2\"} 4\nh_bucket{le=\"+Inf\"} 5\nh_sum 1\nh_count 5\n",
		"no +Inf":        "# HELP h x\n# TYPE h histogram\nh_bucket{le=\"1\"} 5\nh_sum 1\nh_count 5\n",
		"inf != count":   "# HELP h x\n# TYPE h histogram\nh_bucket{le=\"+Inf\"} 5\nh_sum 1\nh_count 6\n",
		"split family":   "# HELP a x\n# TYPE a gauge\na 1\n# HELP b x\n# TYPE b gauge\nb 1\na{x=\"1\"} 2\n",
		"timestamp":      "# HELP a x\n# TYPE a gauge\na 1 1700000000\n",
		"bad escape":     "# HELP a x\n# TYPE a gauge\na{x=\"\\q\"} 1\n",
		"neg counter":    "# HELP a x\n# TYPE a counter\na -1\n",
	} {
		if _, _, err := ParseProm(text); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// A counter or bucket that would go down (a distributed agent dropping out
// of the final merge) stays at its high-water mark; buckets stay cumulative.
func TestCollectorKeepsCountersMonotonic(t *testing.T) {
	var n atomic.Int64
	n.Store(10)
	snap := func() Snapshot {
		k := n.Load()
		h := &loadtest.Histogram{}
		for i := int64(0); i < k; i++ {
			h.Record(time.Duration(i+1) * time.Millisecond)
		}
		return Snapshot{Time: time.Now(), Phase: "measure", OK: k, Latency: h, Service: h}
	}
	c := NewCollector(snap, Options{Protocol: "http"})
	read := func() map[string]float64 {
		fams, _ := c.Collect()
		var b bytes.Buffer
		WriteProm(&b, fams)
		s, _, err := ParseProm(b.String())
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	first := read()
	n.Store(4)
	second := read()
	for k, v := range first {
		if strings.Contains(k, "_total") || strings.Contains(k, "_bucket") || strings.HasSuffix(strings.SplitN(k, "{", 2)[0], "_count") {
			if second[k] < v {
				t.Errorf("%s went down: %v -> %v", k, v, second[k])
			}
		}
	}
	if g := second[`brench_in_flight{protocol="http"}`]; g != 0 {
		t.Errorf("gauge %v", g)
	}
}

func TestFreezePublishesTheFinalSnapshot(t *testing.T) {
	calls := 0
	c := NewCollector(func() Snapshot { calls++; return Snapshot{Phase: "measure"} }, Options{})
	c.Collect()
	c.Freeze(Snapshot{Phase: "done", Done: true, OK: 7, Time: time.Unix(1700000000, 0)})
	fams, _ := c.Collect()
	var b bytes.Buffer
	WriteProm(&b, fams)
	if calls != 1 || !strings.Contains(b.String(), `brench_run_phase{phase="done"} 1`) || !strings.Contains(b.String(), `brench_requests_total{outcome="ok"} 7`) ||
		!strings.Contains(b.String(), "brench_run_end_timestamp_seconds 1.7e+09") {
		t.Fatalf("calls %d:\n%s", calls, b.String())
	}
}

// otlpCollector is a local OTLP/HTTP receiver that checks every request
// against the JSON mapping of ExportMetricsServiceRequest.
type otlpCollector struct {
	t    *testing.T
	mu   sync.Mutex
	reqs []map[string]any
	hdrs []http.Header
}

func (o *otlpCollector) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != "/v1/metrics" || r.Header.Get("Content-Type") != "application/json" {
		o.t.Errorf("request %s %s %q", r.Method, r.URL.Path, r.Header.Get("Content-Type"))
		http.Error(w, "bad", 400)
		return
	}
	body, _ := io.ReadAll(r.Body)
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		o.t.Errorf("not JSON: %v", err)
	}
	o.mu.Lock()
	o.reqs = append(o.reqs, m)
	o.hdrs = append(o.hdrs, r.Header.Clone())
	o.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.Write([]byte(`{}`))
}

var digits = regexp.MustCompile(`^[0-9]+$`)

// checkOTLP validates the structure of one export request and returns the
// metrics by name.
func checkOTLP(t *testing.T, req map[string]any) map[string]map[string]any {
	t.Helper()
	get := func(m any, k string) any {
		mm, ok := m.(map[string]any)
		if !ok {
			t.Fatalf("not an object where %q was expected: %v", k, m)
		}
		return mm[k]
	}
	arr := func(v any, what string) []any {
		a, ok := v.([]any)
		if !ok || len(a) == 0 {
			t.Fatalf("%s: want a non-empty array, got %v", what, v)
		}
		return a
	}
	isIntString := func(v any, what string) int64 {
		s, ok := v.(string)
		if !ok || !digits.MatchString(s) {
			t.Fatalf("%s: 64-bit integers are JSON strings, got %#v", what, v)
		}
		n, _ := strconv.ParseInt(s, 10, 64)
		return n
	}
	rm := arr(get(req, "resourceMetrics"), "resourceMetrics")[0]
	attrs := arr(get(get(rm, "resource"), "attributes"), "resource.attributes")
	foundService := false
	for _, a := range attrs {
		if get(a, "key") == "service.name" && get(get(a, "value"), "stringValue") == "brench" {
			foundService = true
		}
	}
	if !foundService {
		t.Error("no service.name=brench resource attribute")
	}
	sm := arr(get(rm, "scopeMetrics"), "scopeMetrics")[0]
	if get(get(sm, "scope"), "name") == "" {
		t.Error("scope has no name")
	}
	out := map[string]map[string]any{}
	for _, m := range arr(get(sm, "metrics"), "metrics") {
		mm := m.(map[string]any)
		name, _ := mm["name"].(string)
		kinds := 0
		for _, k := range []string{"gauge", "sum", "histogram", "summary"} {
			if _, ok := mm[k]; ok {
				kinds++
			}
		}
		if kinds != 1 {
			t.Fatalf("%s: %d data kinds, want exactly one", name, kinds)
		}
		if s, ok := mm["sum"]; ok {
			if get(s, "aggregationTemporality") != json.Number("2") || get(s, "isMonotonic") != true {
				t.Errorf("%s: sum must be cumulative and monotonic: %v", name, s)
			}
			for _, p := range arr(get(s, "dataPoints"), name) {
				isIntString(get(p, "asInt"), name+".asInt")
				isIntString(get(p, "timeUnixNano"), name+".timeUnixNano")
				isIntString(get(p, "startTimeUnixNano"), name+".startTimeUnixNano")
			}
		}
		if g, ok := mm["gauge"]; ok {
			for _, p := range arr(get(g, "dataPoints"), name) {
				if _, ok := get(p, "asDouble").(json.Number); !ok {
					t.Errorf("%s: gauge point without asDouble", name)
				}
				isIntString(get(p, "timeUnixNano"), name+".timeUnixNano")
			}
		}
		if h, ok := mm["histogram"]; ok {
			if get(h, "aggregationTemporality") != json.Number("2") {
				t.Errorf("%s: histogram not cumulative", name)
			}
			for _, p := range arr(get(h, "dataPoints"), name) {
				count := isIntString(get(p, "count"), name+".count")
				bounds := arr(get(p, "explicitBounds"), name+".explicitBounds")
				bc := arr(get(p, "bucketCounts"), name+".bucketCounts")
				if len(bc) != len(bounds)+1 {
					t.Errorf("%s: %d bucket counts for %d bounds, want bounds+1", name, len(bc), len(bounds))
				}
				var sum int64
				for i, c := range bc {
					sum += isIntString(c, name+".bucketCounts["+strconv.Itoa(i)+"]")
				}
				if sum != count {
					t.Errorf("%s: bucket counts add up to %d, count is %d", name, sum, count)
				}
				prev := -1.0
				for _, b := range bounds {
					f, _ := b.(json.Number).Float64()
					if f <= prev {
						t.Errorf("%s: bounds not increasing", name)
					}
					prev = f
				}
			}
		}
		out[name] = mm
	}
	return out
}

func TestOTLPPushMatchesTheSpecShape(t *testing.T) {
	col := &otlpCollector{t: t}
	srv := httptest.NewServer(col)
	defer srv.Close()
	s := sampleSnapshot()
	c := NewCollector(func() Snapshot { return s }, Options{Protocol: "grpc", Version: "v1"})
	u, err := CheckPushURL("--otlp", FormatOTLP, srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	p := NewPusher(c, FormatOTLP, u, map[string]string{"Authorization": "Bearer x"}, time.Second, "v1")
	if err := p.PushOnce(); err != nil {
		t.Fatal(err)
	}
	if len(col.reqs) != 1 || col.hdrs[0].Get("Authorization") != "Bearer x" {
		t.Fatalf("%d requests, headers %v", len(col.reqs), col.hdrs)
	}
	ms := checkOTLP(t, col.reqs[0])
	for _, name := range []string{"brench_requests", "brench_latency_seconds", "brench_service_time_seconds", "brench_in_flight", "brench_latency_quantile_seconds", "brench_stream_messages"} {
		if _, ok := ms[name]; !ok {
			t.Errorf("missing metric %s (have %d)", name, len(ms))
		}
	}
	h := ms["brench_latency_seconds"]["histogram"].(map[string]any)["dataPoints"].([]any)[0].(map[string]any)
	if h["count"] != "4" {
		t.Errorf("latency count %v", h["count"])
	}
}

func TestPusherRunsAndReportsFailures(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			http.Error(w, "nope", http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()
	c := NewCollector(func() Snapshot { return Snapshot{Time: time.Now()} }, Options{})
	p := NewPusher(c, FormatInflux, srv.URL+"/write?db=x", nil, 20*time.Millisecond, "v")
	p.Run()
	time.Sleep(150 * time.Millisecond)
	failed, total, last := p.Stop()
	if failed != 1 || total < 3 || last == nil || !strings.Contains(last.Error(), "503") {
		t.Fatalf("failed %d of %d, last %v", failed, total, last)
	}
	if strings.Contains(last.Error(), "db=x") {
		t.Errorf("error leaks the query string: %v", last)
	}
	f2, t2, _ := p.Stop() // idempotent
	if f2 != failed || t2 != total {
		t.Fatal("second Stop pushed again")
	}
}

func TestInfluxLineProtocol(t *testing.T) {
	s := sampleSnapshot()
	c := NewCollector(func() Snapshot { return s }, Options{Run: "a b,c", Protocol: "http"})
	fams, ts := c.Collect()
	out := string(EncodeInflux(fams, ts))
	line := regexp.MustCompile(`^[a-z_]+(,[^ =,]+(\\[ ,=])*=([^ ,\\]|\\.)+)* value=(-?[0-9.e+-]+i?) [0-9]+$`)
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if !line.MatchString(l) {
			t.Errorf("bad line: %q", l)
		}
	}
	for _, want := range []string{
		`brench_requests_total,run=a\ b\,c,protocol=http,outcome=ok value=3i 1700000000000000000`,
		`brench_latency_seconds_bucket,run=a\ b\,c,protocol=http,le=+Inf value=4i`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
}

func TestCheckPushURL(t *testing.T) {
	for _, tc := range []struct {
		f        Format
		in, want string
		bad      bool
	}{
		{FormatOTLP, "http://collector:4318", "http://collector:4318/v1/metrics", false},
		{FormatOTLP, "https://otel.example.com/custom/path", "https://otel.example.com/custom/path", false},
		{FormatInflux, "http://127.0.0.1:8086", "http://127.0.0.1:8086/api/v2/write?precision=ns", false},
		{FormatInflux, "http://127.0.0.1:8086/write?db=b&precision=s", "http://127.0.0.1:8086/write?db=b&precision=s", false},
		{FormatOTLP, "collector:4318", "", true},
		{FormatOTLP, "ftp://x", "", true},
		{FormatOTLP, "http://user:pw@x:4318", "", true},
	} {
		got, err := CheckPushURL("--x", tc.f, tc.in)
		if tc.bad != (err != nil) || (!tc.bad && got != tc.want) {
			t.Errorf("%s: got %q, %v", tc.in, got, err)
		}
		if err != nil && strings.Contains(err.Error(), "pw") {
			t.Errorf("error leaks a password: %v", err)
		}
	}
}

func TestParseLabelsAndBuckets(t *testing.T) {
	ls, err := ParseLabels([]string{"team=core", "env=dev"})
	if err != nil || len(ls) != 2 || ls[0].Name != "env" {
		t.Fatalf("%v %v", ls, err)
	}
	for _, bad := range [][]string{{"x"}, {"9a=b"}, {"run=x"}, {"__x=y"}, {"a=1", "a=2"}, {"le=1"}} {
		if _, err := ParseLabels(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	b, err := ParseBuckets("1ms, 10ms,0.1,1s")
	if err != nil || len(b) != 4 || b[0] != 0.001 || b[2] != 0.1 {
		t.Fatalf("%v %v", b, err)
	}
	for _, bad := range []string{"", "10ms,1ms", "0", "x", "1ms,1ms"} {
		if _, err := ParseBuckets(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestListenRefusesPublicWithoutFlag(t *testing.T) {
	c := NewCollector(func() Snapshot { return Snapshot{} }, Options{})
	for _, addr := range []string{"0.0.0.0:0", ":0", "192.0.2.1:9464"} {
		if _, err := Listen(addr, false, c); err == nil {
			t.Errorf("%s: listened without --prometheus-public", addr)
		}
	}
	if NormalizeAddr("9464") != "127.0.0.1:9464" {
		t.Error(NormalizeAddr("9464"))
	}
	s, err := Listen("127.0.0.1:0", false, c)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	resp, err := http.Get(s.URL())
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.Header.Get("Content-Type") != PromContentType || !strings.Contains(string(body), "brench_requests_total") {
		t.Fatalf("%q %s", resp.Header.Get("Content-Type"), body)
	}
	req, _ := http.NewRequest(http.MethodPost, s.URL(), nil)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 405 {
		t.Fatalf("POST: %v %v", resp, err)
	}
}

func TestTextfileIsWrittenAtomically(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "brench.prom")
	fr := models.FinalResult{
		Test:        models.Test{Config: models.TestConfig{Name: "smoke", Executor: models.ExecutorClosed}},
		Metrics:     models.MetricsSnapshot{SuccessfulRequests: 90, FailedRequests: 10},
		Latency:     models.LatencyStats{Count: 100, P50: 5, P90: 9, P99: 20, P999: 30, Max: 31},
		DurationSec: 10, StatusCodes: map[int]int64{200: 90, 500: 10},
	}
	s := FromResult(fr)
	c := NewCollector(func() Snapshot { return s }, Options{Run: "smoke", Protocol: "http"})
	fams, _ := c.Collect()
	if err := WriteTextfile(path, fams); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	samples, _, err := ParseProm(string(data))
	if err != nil {
		t.Fatal(err)
	}
	if samples[`brench_requests_total{outcome="failed",protocol="http",run="smoke"}`] != 10 ||
		samples[`brench_latency_quantile_seconds{protocol="http",quantile="0.99",run="smoke"}`] != 0.02 ||
		samples[`brench_service_time_quantile_seconds{protocol="http",quantile="0.5",run="smoke"}`] != 0.005 {
		t.Fatalf("%s", data)
	}
	if strings.Contains(string(data), "_bucket") {
		t.Error("a saved result has no HDR histogram: no buckets should be invented")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("temporary file left behind: %v", entries)
	}
}

// A distributed run with two in-process agents: the controller's view adds
// the agents up, buckets come from the merged histograms, and the final
// snapshot equals the merged result.
func TestDistributedMergedMetrics(t *testing.T) {
	if testing.Short() {
		t.Skip("runs load for a few seconds")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }))
	defer srv.Close()
	limits := models.DefaultLimits()
	limits.AllowPrivate = true
	var eps []dist.Endpoint
	for _, name := range []string{"a", "b"} {
		ctrl, agent := net.Pipe()
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = dist.Serve(ctx, agent, dist.AgentOptions{Limits: limits, Progress: 200 * time.Millisecond})
			agent.Close()
		}()
		t.Cleanup(func() { cancel(); agent.Close(); <-done })
		eps = append(eps, dist.Endpoint{Name: name, RW: ctrl})
	}
	cfg := models.TestConfig{URL: srv.URL, Method: "GET", Executor: models.ExecutorConstantRate, RequestsPerSecond: 200, DurationSeconds: 2, TimeoutSeconds: 5, Workers: 20}
	var last atomic.Pointer[Snapshot]
	c := NewCollector(func() Snapshot {
		if s := last.Load(); s != nil {
			return *s
		}
		return Snapshot{Phase: "connecting"}
	}, Options{Protocol: "http"})
	ps, err := Listen("127.0.0.1:0", false, c)
	if err != nil {
		t.Fatal(err)
	}
	defer ps.Close()
	var sawAgents, scrapes atomic.Int64
	var prevOK float64
	res, err := dist.Run(context.Background(), "d", cfg, eps, dist.Options{LiveEvery: 200 * time.Millisecond, OnLive: func(l dist.Live) {
		s := FromDist(l, cfg.Executor)
		last.Store(&s)
		resp, err := http.Get(ps.URL())
		if err != nil {
			t.Error(err)
			return
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		samples, _, err := ParseProm(string(body))
		if err != nil {
			t.Errorf("%v\n%s", err, body)
			return
		}
		scrapes.Add(1)
		ok := samples[`brench_requests_total{outcome="ok",protocol="http"}`]
		if ok < prevOK {
			t.Errorf("requests went down: %v -> %v", prevOK, ok)
		}
		prevOK = ok
		if _, has := samples[`brench_agent_up{agent="agent 2",protocol="http"}`]; has {
			sawAgents.Add(1)
		}
		// An agent reads its counters and histograms one after the other, so
		// live they can differ by the requests that finished in between.
		if n := samples[`brench_latency_seconds_count{protocol="http"}`]; ok > 0 && (n < ok*0.9 || n > ok*1.1+5) {
			t.Errorf("histogram count %v, ok requests %v (no failures expected)", n, ok)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	if scrapes.Load() == 0 || sawAgents.Load() == 0 {
		t.Fatalf("scrapes %d, with agents %d", scrapes.Load(), sawAgents.Load())
	}
	final := FinalDist(res, *last.Load())
	c.Freeze(final)
	fams, _ := c.Collect()
	var b bytes.Buffer
	WriteProm(&b, fams)
	samples, _, err := ParseProm(b.String())
	if err != nil {
		t.Fatal(err)
	}
	fr := res.Final
	if got := samples[`brench_requests_total{outcome="ok",protocol="http"}`]; got != float64(fr.Metrics.SuccessfulRequests) || got < 300 {
		t.Errorf("final ok %v, result %d", got, fr.Metrics.SuccessfulRequests)
	}
	if got := samples[`brench_latency_seconds_count{protocol="http"}`]; got != float64(fr.Latency.Count) {
		t.Errorf("final histogram count %v, result %d", got, fr.Latency.Count)
	}
	if got := samples[`brench_latency_quantile_seconds{protocol="http",quantile="0.99"}`]; got*1e3 < fr.Latency.P99*0.99 || got*1e3 > fr.Latency.P99*1.01 {
		t.Errorf("final p99 %v s, result %v ms", got, fr.Latency.P99)
	}
	if samples[`brench_run_phase{phase="done",protocol="http"}`] != 1 {
		t.Error("final phase is not done")
	}
}

func TestChecksAndDataFamilies(t *testing.T) {
	s := sampleSnapshot()
	s.Checks = []models.CheckStat{{Name: "status is 2xx", Passes: 9, Fails: 1}, {Step: "login", Name: "json token exists", Passes: 4}}
	s.Data = []models.DataReport{{Source: "users.csv", Mode: models.DataUnique, Rows: 8, Used: 8, Exhausted: true}, {Step: "list", Source: "inline", Mode: models.DataRandom, Rows: 3}}
	c := NewCollector(func() Snapshot { return s }, Options{Protocol: "http"})
	fams, ts := c.Collect()
	var buf bytes.Buffer
	if err := WriteProm(&buf, fams); err != nil {
		t.Fatal(err)
	}
	samples, types, err := ParseProm(buf.String())
	if err != nil {
		t.Fatalf("%v\n%s", err, buf.String())
	}
	for k, v := range map[string]float64{
		`brench_checks_total{check="status is 2xx",outcome="fail",protocol="http"}`:                  1,
		`brench_checks_total{check="status is 2xx",outcome="pass",protocol="http"}`:                  9,
		`brench_checks_total{check="json token exists",outcome="pass",protocol="http",step="login"}`: 4,
		`brench_checks_total{check="json token exists",outcome="fail",protocol="http",step="login"}`: 0,
		`brench_data_rows{protocol="http",source="users.csv"}`:                                       8,
		`brench_data_rows_used_total{protocol="http",source="users.csv"}`:                            8,
		`brench_data_exhausted{protocol="http",source="users.csv"}`:                                  1,
		`brench_data_exhausted{protocol="http",source="inline",step="list"}`:                         0,
	} {
		if got, ok := samples[k]; !ok || got != v {
			t.Errorf("%s = %v (present %v), want %v\n%s", k, got, ok, v, buf.String())
		}
	}
	if types["brench_checks_total"] != "counter" || types["brench_data_exhausted"] != "gauge" {
		t.Errorf("types %v", types)
	}
	if out := string(EncodeInflux(fams, ts)); !strings.Contains(out, `brench_checks_total,protocol=http,check=status\ is\ 2xx,outcome=fail value=1i`) {
		t.Errorf("influx has no check line:\n%s", out)
	}
	body, err := EncodeOTLP(fams, "v1", ts.Add(-time.Second), ts)
	if err != nil || !strings.Contains(string(body), `"brench_checks"`) {
		t.Errorf("otlp has no brench_checks sum (err %v)", err)
	}
	// From a saved result too (brench report --prometheus-textfile).
	fr := models.FinalResult{Checks: s.Checks, Data: s.Data}
	if r := FromResult(fr); len(r.Checks) != 2 || len(r.Data) != 2 {
		t.Errorf("FromResult dropped checks/data: %+v %+v", r.Checks, r.Data)
	}
}

// A distributed run's live checks and data (dist.Live from agents with
// livechecks1) reach the exported families while the run goes.
func TestFromDistCarriesLiveChecks(t *testing.T) {
	l := dist.Live{Phase: "measure", Requests: 10, Checks: []models.CheckStat{{Name: "status is 200", Passes: 7, Fails: 3}},
		Data: []models.DataReport{{Source: "users.csv", Mode: models.DataSequential, Rows: 4, Used: 10}}}
	s := FromDist(l, models.ExecutorClosed)
	fams, _ := NewCollector(func() Snapshot { return s }, Options{Protocol: "http"}).Collect()
	var buf bytes.Buffer
	if err := WriteProm(&buf, fams); err != nil {
		t.Fatal(err)
	}
	samples, _, err := ParseProm(buf.String())
	if err != nil {
		t.Fatal(err)
	}
	if samples[`brench_checks_total{check="status is 200",outcome="fail",protocol="http"}`] != 3 || samples[`brench_data_rows_used_total{protocol="http",source="users.csv"}`] != 10 {
		t.Errorf("live dist checks not exported:\n%s", buf.String())
	}
}
