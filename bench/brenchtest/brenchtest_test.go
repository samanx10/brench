package brenchtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samanx10/brench/bench"
)

// fakeTB records what a helper reports instead of failing the real test.
type fakeTB struct {
	testing.TB // nil: any method not below panics
	mu         sync.Mutex
	name       string
	errs       []string
	logs       []string
	fatal      bool
	skipped    bool
	cleanups   []func()
}

func (f *fakeTB) Helper()      {}
func (f *fakeTB) Name() string { return f.name }
func (f *fakeTB) Errorf(format string, a ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.errs = append(f.errs, fmt.Sprintf(format, a...))
}
func (f *fakeTB) Fatalf(format string, a ...any) {
	f.Errorf(format, a...)
	f.mu.Lock()
	f.fatal = true
	f.mu.Unlock()
	runtime.Goexit()
}
func (f *fakeTB) Skip(args ...any) {
	f.mu.Lock()
	f.skipped = true
	f.mu.Unlock()
	runtime.Goexit()
}
func (f *fakeTB) Log(args ...any) { f.Logf("%s", fmt.Sprint(args...)) }
func (f *fakeTB) Logf(format string, a ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logs = append(f.logs, fmt.Sprintf(format, a...))
}
func (f *fakeTB) Failed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.errs) > 0
}
func (f *fakeTB) Cleanup(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cleanups = append(f.cleanups, fn)
}

// run calls fn on a goroutine (so Fatalf can Goexit), then the cleanups.
func (f *fakeTB) run(fn func(tb testing.TB)) {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		fn(f)
	}()
	wg.Wait()
	for i := len(f.cleanups) - 1; i >= 0; i-- {
		f.cleanups[i]()
	}
}

func (f *fakeTB) message() string { return strings.Join(f.errs, "\n") }

func sample() *bench.Result {
	return &bench.Result{
		Status: bench.StatusCompleted, Executor: "constant-rate", Duration: 3 * time.Second,
		Requests: 1500, Succeeded: 1497, Failed: 3, ErrorRate: 0.2, RPS: 500, TargetRPS: 500,
		Latency: bench.Latency{
			Min: time.Millisecond, Mean: 3 * time.Millisecond, P50: 2 * time.Millisecond, P90: 4 * time.Millisecond,
			P95: 5 * time.Millisecond, P99: 61200 * time.Microsecond, P999: 80 * time.Millisecond, Max: 95 * time.Millisecond,
		},
		CorrectedForCO: true,
		StatusCodes:    map[int]int64{200: 1497, 503: 3},
		Errors:         map[string]int64{"HTTP 503": 3},
	}
}

func TestAssertions(t *testing.T) {
	cases := []struct {
		name  string
		check func(tb testing.TB, r *bench.Result) bool
		pass  bool
		want  []string
	}{
		{"p99 ok", func(tb testing.TB, r *bench.Result) bool { return AssertP99Below(tb, r, 100*time.Millisecond) }, true, nil},
		{"p99 fail", func(tb testing.TB, r *bench.Result) bool { return AssertP99Below(tb, r, 20*time.Millisecond) }, false,
			[]string{"brench: p99 is 61.2ms, want below 20ms", "run:     1500 requests in 3s, 500.0 req/s, open loop at 500 req/s (queueing counted), 3 errors", "latency: p50 2ms  p90 4ms  p99 61.2ms  p99.9 80ms  max 95ms", "errors:  3 x HTTP 503"}},
		{"p95 ok", func(tb testing.TB, r *bench.Result) bool { return AssertLatencyBelow(tb, r, "p95", 6*time.Millisecond) }, true, nil},
		{"max fail", func(tb testing.TB, r *bench.Result) bool {
			return AssertLatencyBelow(tb, r, "max", 10*time.Millisecond)
		}, false, []string{"max is 95ms, want below 10ms"}},
		{"bad stat", func(tb testing.TB, r *bench.Result) bool { return AssertLatencyBelow(tb, r, "p42", time.Second) }, false, []string{`unknown latency statistic "p42"`}},
		{"limit equal fails", func(tb testing.TB, r *bench.Result) bool { return AssertLatencyBelow(tb, r, "p50", 2*time.Millisecond) }, false, []string{"p50 is 2ms, want below 2ms"}},
		{"errors ok", func(tb testing.TB, r *bench.Result) bool { return AssertErrorRateBelow(tb, r, 1) }, true, nil},
		{"errors fail", func(tb testing.TB, r *bench.Result) bool { return AssertErrorRateBelow(tb, r, 0.1) }, false, []string{"error rate is 0.2%, want below 0.1%"}},
		{"no errors fail", AssertNoErrors, false, []string{"3 of 1500 requests failed (0.2%), want none"}},
		{"rps ok", func(tb testing.TB, r *bench.Result) bool { return AssertRPSAtLeast(tb, r, 500) }, true, nil},
		{"rps fail", func(tb testing.TB, r *bench.Result) bool { return AssertRPSAtLeast(tb, r, 900) }, false, []string{"throughput is 500.0 req/s, want at least 900"}},
		{"nil result", func(tb testing.TB, _ *bench.Result) bool { return AssertNoErrors(tb, nil) }, false, []string{"the result is nil"}},
		{"no checks", AssertChecksPass, false, []string{"has no response checks"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeTB{name: c.name}
			var got bool
			f.run(func(tb testing.TB) { got = c.check(tb, sample()) })
			if got != c.pass || f.Failed() == c.pass {
				t.Fatalf("returned %v, failed %v, want pass=%v\n%s", got, f.Failed(), c.pass, f.message())
			}
			for _, w := range c.want {
				if !strings.Contains(f.message(), w) {
					t.Errorf("message lacks %q:\n%s", w, f.message())
				}
			}
		})
	}
}

func TestHints(t *testing.T) {
	r := sample()
	r.TargetRPS, r.CorrectedForCO = 0, false
	r.Requests = 300
	r.ClientCPU = 97
	r.Dropped = 4
	r.Status = bench.StatusCancelled
	r.Errors["timeout"] = 2
	f := &fakeTB{}
	f.run(func(tb testing.TB) { AssertP99Below(tb, r, time.Millisecond) })
	for _, w := range []string{"closed loop", "only 300 requests", "97% busy", "4 arrivals were dropped", "timeouts count", "cut short", "[cancelled]"} {
		if !strings.Contains(f.message(), w) {
			t.Errorf("hints lack %q:\n%s", w, f.message())
		}
	}
	if RaceEnabled != strings.Contains(f.message(), "-race") {
		t.Errorf("race hint shown = %v, RaceEnabled = %v", !RaceEnabled, RaceEnabled)
	}
	t.Setenv(ReportDirEnv, t.TempDir())
	if strings.Contains(failure("x", r, "latency"), ReportDirEnv) {
		t.Errorf("the %s hint shows while it is set", ReportDirEnv)
	}
}

func TestAssertChecksPass(t *testing.T) {
	r := sample()
	r.Checks = []bench.CheckResult{{Name: "status is 200", Passes: 1497, Fails: 3}, {Name: "body has ok", Passes: 1500}}
	f := &fakeTB{}
	f.run(func(tb testing.TB) { AssertChecksPass(tb, r) })
	if !strings.Contains(f.message(), `"status is 200" failed 3 of 1500`) || strings.Contains(f.message(), "body has ok") {
		t.Fatalf("message:\n%s", f.message())
	}
	r.Checks[0] = bench.CheckResult{Name: "status is 200", Passes: 1500}
	f = &fakeTB{}
	f.run(func(tb testing.TB) { AssertChecksPass(tb, r) })
	if f.Failed() {
		t.Fatalf("all checks passed but: %s", f.message())
	}
}

func TestAssertNoRegression(t *testing.T) {
	c := &bench.Comparison{
		Verdict: "A is 1.5x faster at p99",
		A:       sample(), B: sample(),
		Metrics: []bench.ComparedMetric{
			{Name: "p50", Unit: "ms", A: 2, B: 2.1, Ratio: 1.05},
			{Name: "p99", Unit: "ms", A: 40, B: 61.2, Ratio: 1.53, CILow: 1.4, CIHigh: 1.7, P: 0.002, Significant: true, Better: "a"},
		},
	}
	f := &fakeTB{}
	f.run(func(tb testing.TB) { AssertNoRegression(tb, c, "p50") })
	if f.Failed() {
		t.Fatalf("p50 did not regress: %s", f.message())
	}
	f = &fakeTB{}
	f.run(func(tb testing.TB) { AssertNoRegression(tb, c) })
	if !strings.Contains(f.message(), "p99: 40 -> 61.2 ms (x1.53, 95% CI 1.40-1.70, p=0.002)") {
		t.Fatalf("message:\n%s", f.message())
	}
	f = &fakeTB{}
	f.run(func(tb testing.TB) { AssertNoRegression(tb, c, "p77") })
	if !strings.Contains(f.message(), `no metric "p77": use one of p50, p99`) {
		t.Fatalf("message:\n%s", f.message())
	}
}

func hello(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/items" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"items":[1,2,3]}`))
}

func TestRunHandler(t *testing.T) {
	res := Run(t, http.HandlerFunc(hello), Path("items"), Requests(100), Concurrency(4), Check("status=200", "json=items"))
	if res.Requests != 100 || res.Failed != 0 {
		t.Fatalf("result %v", res)
	}
	AssertNoErrors(t, res)
	AssertChecksPass(t, res)
	RequireSLO(t, res, "p99<5s,errors<1%,checks>99%")
}

func TestRunTLSAndServer(t *testing.T) {
	res := Run(t, http.HandlerFunc(hello), TLS(), Path("/items"), Requests(20))
	if res.Failed != 0 || res.StatusCodes[200] != 20 {
		t.Fatalf("TLS handler: %v %v", res, res.Errors)
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(hello))
	defer srv.Close()
	res = Run(t, srv, Path("/items"), Rate(100), Requests(30))
	if res.Failed != 0 || res.Requests != 30 || !res.CorrectedForCO {
		t.Fatalf("TLS server: %v %v", res, res.Errors)
	}
	res = Run(t, srv.URL+"/nope", Requests(5), With(func(o *bench.Options) { o.TLSConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig }))
	if res.StatusCodes[404] != 5 {
		t.Fatalf("URL with options: %v", res.StatusCodes)
	}
}

func TestRequireSLOStops(t *testing.T) {
	res := Run(t, http.HandlerFunc(hello), Path("/items"), Requests(20))
	f := &fakeTB{}
	reached := false
	f.run(func(tb testing.TB) {
		RequireSLO(tb, res, "p99<1ns")
		reached = true
	})
	if !f.fatal || reached || !strings.Contains(f.message(), "SLO p99<0.000001ms failed") && !strings.Contains(f.message(), "SLO p99<") {
		t.Fatalf("fatal %v reached %v:\n%s", f.fatal, reached, f.message())
	}
	f = &fakeTB{}
	f.run(func(tb testing.TB) { AssertSLO(tb, res, "p99 << 3") })
	if !strings.Contains(f.message(), "brench: slo:") {
		t.Fatalf("bad spec message: %s", f.message())
	}
}

func TestRunFailsTheTest(t *testing.T) {
	cases := []struct {
		name   string
		target any
		opts   []Option
		want   string
	}{
		{"nil", nil, nil, "the target is nil"},
		{"type", 42, nil, "cannot load-test a int"},
		{"private", "http://10.1.2.3:1/", []Option{Requests(1)}, "Options.AllowPrivate"},
		{"bad check", http.HandlerFunc(hello), []Option{Check("nonsense")}, "Checks:"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeTB{name: c.name}
			f.run(func(tb testing.TB) { Run(tb, c.target, c.opts...) })
			if !f.fatal || !strings.Contains(f.message(), c.want) {
				t.Fatalf("fatal %v, message %q, want %q", f.fatal, f.message(), c.want)
			}
		})
	}
}

func TestKeepReport(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "reports")
	t.Setenv(ReportDirEnv, dir)
	res := Run(t, http.HandlerFunc(hello), Path("/items"), Requests(10))
	f := &fakeTB{name: "TestSlow/sub case"}
	f.run(func(tb testing.TB) {
		keepReport(tb, res)
		AssertP99Below(tb, res, time.Nanosecond)
	})
	files, _ := filepath.Glob(filepath.Join(dir, "TestSlow_sub_case-*.json"))
	if len(files) != 1 {
		t.Fatalf("report files %v, logs %v", files, f.logs)
	}
	b, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil || doc["schemaVersion"] != float64(2) {
		t.Fatalf("report: %v %.200s", err, b)
	}
	if len(f.logs) != 1 || !strings.Contains(f.logs[0], "report written to") {
		t.Fatalf("logs %v", f.logs)
	}
	// A passing test writes nothing.
	g := &fakeTB{name: "TestFine"}
	g.run(func(tb testing.TB) { keepReport(tb, res) })
	if files, _ := filepath.Glob(filepath.Join(dir, "TestFine-*.json")); len(files) != 0 {
		t.Fatalf("a passing test wrote %v", files)
	}
}

func TestShorten(t *testing.T) {
	cases := []struct {
		name         string
		in           bench.Options
		dur          time.Duration
		requests     int64
		warmup       time.Duration
		noteExpected bool
	}{
		{"default", bench.Options{}, time.Second, 0, 0, true},
		{"long", bench.Options{Duration: 30 * time.Second, Warmup: 5 * time.Second}, time.Second, 0, 0, true},
		{"already short", bench.Options{Duration: time.Second}, time.Second, 0, 0, false},
		{"count closed", bench.Options{Requests: 100000}, time.Second, 100000, 0, true},
		{"count open", bench.Options{Requests: 5000, Rate: 500}, 0, 500, 0, true},
		{"small count open", bench.Options{Requests: 50, Rate: 500}, 0, 50, 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := &config{opts: c.in}
			note := cfg.shorten()
			o := cfg.opts
			if o.Duration != c.dur || o.Requests != c.requests || o.Warmup != c.warmup || (note != "") != c.noteExpected {
				t.Fatalf("got duration %v requests %d warmup %v note %q", o.Duration, o.Requests, o.Warmup, note)
			}
		})
	}
}

func TestHelpers(t *testing.T) {
	for in, want := range map[string]bool{
		"http://127.0.0.1:80/": true, "http://localhost/x": true, "https://[::1]:8443": true,
		"http://10.0.0.1/": false, "https://example.com": false, "::bad": false,
	} {
		if got := isLoopbackURL(in); got != want {
			t.Errorf("isLoopbackURL(%q) = %v", in, got)
		}
	}
	for _, c := range [][3]string{
		{"http://h:1", "", "http://h:1"},
		{"http://h:1", "items", "http://h:1/items"},
		{"http://h:1/", "/items", "http://h:1/items"},
		{"http://h:1", "?q=1", "http://h:1?q=1"},
	} {
		if got := joinPath(c[0], c[1]); got != c[2] {
			t.Errorf("joinPath(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
	if got := reportName("TestA/b c:d"); got != "TestA_b_c_d" {
		t.Errorf("reportName = %q", got)
	}
}

func TestCompareHandlers(t *testing.T) {
	if testing.Short() {
		t.Skip("4s comparison")
	}
	fast := http.HandlerFunc(hello)
	slow := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(50 * time.Millisecond)
		hello(w, r)
	})
	c := Compare(t, fast, slow, Path("/items"), Rate(50), Rounds(4), Labels("main", "branch"))
	f := &fakeTB{}
	f.run(func(tb testing.TB) { AssertNoRegression(tb, c, "p50") })
	if !f.Failed() || !strings.Contains(f.message(), "p50:") {
		t.Fatalf("a 50ms slower handler passed: %s\n%s", c.Verdict, f.message())
	}
	AssertNoRegression(t, Compare(t, fast, fast, Path("/items"), Rate(50), Rounds(4)), "errorRate")
}
