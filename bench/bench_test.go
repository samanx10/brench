package bench

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func okServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestRunClosedLoopCount(t *testing.T) {
	srv := okServer(t)
	res, err := Run(context.Background(), Options{URL: srv.URL, Requests: 200, Concurrency: 4, AllowPrivate: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusCompleted || res.Executor != "closed" {
		t.Fatalf("status %q executor %q, want completed closed", res.Status, res.Executor)
	}
	if res.Requests != 200 || res.Succeeded != 200 || res.Failed != 0 || res.ErrorRate != 0 {
		t.Fatalf("got %d requests, %d ok, %d failed, %.2f%%; want 200/200/0/0", res.Requests, res.Succeeded, res.Failed, res.ErrorRate)
	}
	if res.StatusCodes[200] != 200 {
		t.Fatalf("status codes %v, want 200 x 200", res.StatusCodes)
	}
	l := res.Latency
	if l.P50 <= 0 || l.P50 > l.P99 || l.P99 > l.Max || l.Min > l.P50 {
		t.Fatalf("latency out of order: %+v", l)
	}
	if res.CorrectedForCO || res.ServiceTime != nil || res.TargetRPS != 0 {
		t.Fatalf("closed loop reported open-loop fields: %+v", res)
	}
	if res.RPS <= 0 {
		t.Fatalf("rps %v, want > 0", res.RPS)
	}
	if !strings.Contains(res.String(), "200 requests in ") {
		t.Fatalf("String() = %q", res.String())
	}
}

func TestRunOpenLoop(t *testing.T) {
	srv := okServer(t)
	res, err := Run(context.Background(), Options{URL: srv.URL, Rate: 100, Requests: 50, AllowPrivate: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Executor != "constant-rate" || !res.CorrectedForCO || res.ServiceTime == nil {
		t.Fatalf("executor %q corrected %v service %v: want an open-loop, corrected result", res.Executor, res.CorrectedForCO, res.ServiceTime)
	}
	if res.Requests != 50 || res.TargetRPS != 100 {
		t.Fatalf("requests %d target %v, want 50 at 100", res.Requests, res.TargetRPS)
	}
	if res.Duration > 2*time.Second {
		t.Fatalf("duration %v: 50 requests at 100/s should take about half a second", res.Duration)
	}
}

func TestRunJSONIsTheReport(t *testing.T) {
	srv := okServer(t)
	res, err := Run(context.Background(), Options{
		URL: srv.URL + "/x?token=s3cret", Method: "POST", Body: `{"password":"hunter2"}`,
		Headers:  map[string]string{"Authorization": "Bearer abc", "X-Trace": "keep"},
		Requests: 20, AllowPrivate: true, Name: "json",
	})
	if err != nil {
		t.Fatal(err)
	}
	b, err := res.JSON()
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"hunter2", "Bearer abc", "s3cret"} {
		if strings.Contains(string(b), secret) {
			t.Errorf("report leaks %q", secret)
		}
	}
	var doc struct {
		SchemaVersion int `json:"schemaVersion"`
		Test          struct {
			Status string `json:"status"`
			Config struct {
				Name    string            `json:"name"`
				Headers map[string]string `json:"headers"`
			} `json:"config"`
		} `json:"test"`
		Latency struct {
			P99 float64 `json:"p99"`
		} `json:"latency"`
		Metrics struct {
			TotalRequests int64 `json:"totalRequests"`
		} `json:"metrics"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.SchemaVersion != 2 || doc.Test.Status != "completed" || doc.Metrics.TotalRequests != 20 || doc.Test.Config.Name != "json" {
		t.Fatalf("report: %+v", doc)
	}
	if doc.Test.Config.Headers["X-Trace"] != "keep" {
		t.Errorf("a plain header was changed: %v", doc.Test.Config.Headers)
	}
	if got := time.Duration(doc.Latency.P99 * float64(time.Millisecond)); absDur(got-res.Latency.P99) > time.Microsecond {
		t.Errorf("JSON p99 %v, Result p99 %v", got, res.Latency.P99)
	}
}

func absDur(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

func TestRunSLOAndChecks(t *testing.T) {
	srv := okServer(t)
	res, err := Run(context.Background(), Options{
		URL: srv.URL, Requests: 30, AllowPrivate: true,
		Checks: []string{"status=200", "json=ok"},
		SLO:    "p99<10s, errors<1%",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.SLO == nil || !res.SLO.Pass || len(res.SLO.Checks) != 2 {
		t.Fatalf("SLO %+v, want two passing checks", res.SLO)
	}
	if res.SLO.Spec != "p99<10000ms,error-rate<1%" && !strings.Contains(res.SLO.Spec, "error-rate") {
		t.Errorf("spec not normalised: %q", res.SLO.Spec)
	}
	if len(res.Checks) != 2 || res.Checks[0].Passes != 30 || res.Checks[0].Fails != 0 {
		t.Fatalf("checks %+v", res.Checks)
	}
	s, err := res.EvaluateSLO("p99<1ns")
	if err != nil {
		t.Fatal(err)
	}
	if s.Pass || len(s.Failed()) != 1 || !strings.Contains(s.Failed()[0].Text, "want < ") {
		t.Fatalf("p99<1ns: %+v", s)
	}
	if _, err := res.EvaluateSLO("p100<5ms"); err == nil {
		t.Fatal("bad metric: want an error")
	}
}

func TestRunFailedCheckFailsRequests(t *testing.T) {
	srv := okServer(t)
	res, err := Run(context.Background(), Options{URL: srv.URL, Requests: 10, AllowPrivate: true, Checks: []string{"status=201"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Failed != 0 || res.Checks[0].Fails != 10 {
		t.Fatalf("failed %d checks %+v: want 10 failed checks on 10 ok requests", res.Failed, res.Checks)
	}
	if pct, ok := res.ChecksPassRate(); !ok || pct != 0 {
		t.Fatalf("ChecksPassRate = %v, %v", pct, ok)
	}
	if s, _ := res.EvaluateSLO("checks>99%"); s.Pass {
		t.Fatal("checks>99% passed with every check failing")
	}
}

func TestRunCancel(t *testing.T) {
	var n atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		time.Sleep(5 * time.Millisecond)
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	start := time.Now()
	res, err := Run(ctx, Options{URL: srv.URL, Duration: 30 * time.Second, AllowPrivate: true, Concurrency: 2})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v, want context.DeadlineExceeded", err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("cancel took %v", took)
	}
	if res == nil || res.Status != StatusCancelled || res.Requests == 0 {
		t.Fatalf("result %v, want a cancelled partial result", res)
	}
}

func TestRunNotStartedOnDoneContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := Run(ctx, Options{URL: "http://127.0.0.1:1", AllowPrivate: true})
	if res != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, %v; want nil, context.Canceled", res, err)
	}
}

func TestOptionsErrors(t *testing.T) {
	cases := []struct {
		name string
		o    Options
		want string
	}{
		{"no url", Options{}, "URL is required"},
		{"private", Options{URL: "http://127.0.0.1:9/"}, "Options.AllowPrivate"},
		{"scheme", Options{URL: "ftp://example.com"}, "scheme"},
		{"negative rate", Options{URL: "http://127.0.0.1/", Rate: -1, AllowPrivate: true}, "Rate is -1"},
		{"negative concurrency", Options{URL: "http://127.0.0.1/", Concurrency: -2, AllowPrivate: true}, "Concurrency is -2"},
		{"negative requests", Options{URL: "http://127.0.0.1/", Requests: -2, AllowPrivate: true}, "Requests is -2"},
		{"negative duration", Options{URL: "http://127.0.0.1/", Duration: -time.Second, AllowPrivate: true}, "must not be negative"},
		{"bad check", Options{URL: "http://127.0.0.1/", Checks: []string{"status"}, AllowPrivate: true}, "Checks:"},
		{"bad slo", Options{URL: "http://127.0.0.1/", SLO: "p99<<5", AllowPrivate: true}, "slo"},
		{"count too long", Options{URL: "http://127.0.0.1/", Rate: 10, Requests: 100, Duration: 2 * time.Second, AllowPrivate: true}, "raise Duration"},
		{"timeout", Options{URL: "http://127.0.0.1/", Timeout: 2 * time.Minute, AllowPrivate: true}, "timeout"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := Run(context.Background(), c.o)
			if err == nil || res != nil {
				t.Fatalf("got %v, %v; want an error", res, err)
			}
			if !strings.Contains(err.Error(), c.want) || !strings.HasPrefix(err.Error(), "bench: ") {
				t.Fatalf("error %q, want it to start with bench: and contain %q", err, c.want)
			}
		})
	}
}

func TestTestConfigDurations(t *testing.T) {
	cases := []struct {
		name string
		o    Options
		secs int
	}{
		{"default", Options{}, 10},
		{"rounded up", Options{Duration: 1500 * time.Millisecond}, 2},
		{"count closed", Options{Requests: 5}, 60},
		{"count open", Options{Requests: 250, Rate: 100}, 3},
		{"count open fits", Options{Requests: 100, Rate: 100, Duration: 5 * time.Second}, 5},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.o.URL = "http://127.0.0.1/"
			c.o.AllowPrivate = true
			cfg, _, err := c.o.testConfig()
			if err != nil {
				t.Fatal(err)
			}
			if cfg.DurationSeconds != c.secs {
				t.Fatalf("durationSeconds %d, want %d", cfg.DurationSeconds, c.secs)
			}
		})
	}
}

func TestParseSLO(t *testing.T) {
	if s, err := ParseSLO("p99 < 50ms, errors<1%"); err != nil || !strings.Contains(s, "p99<50ms") {
		t.Fatalf("ParseSLO = %q, %v", s, err)
	}
	for _, bad := range []string{"", "  ", "latency>>3", "p99<fast"} {
		if _, err := ParseSLO(bad); err == nil {
			t.Errorf("ParseSLO(%q): want an error", bad)
		}
	}
}

func TestFormatLatency(t *testing.T) {
	cases := map[time.Duration]string{
		0:                        "0ms",
		850 * time.Microsecond:   "850us",
		4120 * time.Microsecond:  "4.12ms",
		4 * time.Millisecond:     "4ms",
		61200 * time.Microsecond: "61.2ms",
		1250 * time.Millisecond:  "1.25s",
	}
	for d, want := range cases {
		if got := FormatLatency(d); got != want {
			t.Errorf("FormatLatency(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestTopErrors(t *testing.T) {
	r := &Result{Errors: map[string]int64{"timeout": 3, "HTTP 503": 7, "connection reset": 3}}
	got := strings.Join(r.TopErrors(2), "|")
	if got != "7 x HTTP 503|3 x connection reset" {
		t.Fatalf("TopErrors = %q", got)
	}
}

func TestCompare(t *testing.T) {
	if testing.Short() {
		t.Skip("8s comparison")
	}
	fast := okServer(t)
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(50 * time.Millisecond)
	}))
	defer slow.Close()
	c, err := Compare(context.Background(), CompareOptions{
		A: fast.URL, B: slow.URL, LabelA: "fast", LabelB: "slow",
		Load:   Options{Rate: 50, AllowPrivate: true},
		Rounds: 4, Round: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	p50, ok := c.Metric("p50")
	if c.Status != StatusCompleted || !ok || !p50.Significant || p50.Better != "a" || p50.B <= p50.A {
		t.Fatalf("status %q p50 %+v verdict %q: want A significantly faster at p50", c.Status, p50, c.Verdict)
	}
	if len(c.Regressions()) == 0 || c.A.Requests == 0 || c.B.Requests == 0 {
		t.Fatalf("regressions %v A %v B %v", c.Regressions(), c.A, c.B)
	}
	b, err := c.JSON()
	if err != nil || !strings.Contains(string(b), `"winner": "a"`) {
		t.Fatalf("JSON: %v\n%.300s", err, b)
	}
}

func TestCompareErrors(t *testing.T) {
	cases := []struct {
		o    CompareOptions
		want string
	}{
		{CompareOptions{A: "http://example.com"}, "two targets"},
		{CompareOptions{A: "http://127.0.0.1:1", B: "http://127.0.0.1:2"}, "AllowPrivate"},
		{CompareOptions{A: "http://127.0.0.1:1", B: "http://127.0.0.1:2", Load: Options{AllowPrivate: true}, Rounds: 1000}, "--rounds"},
		{CompareOptions{A: "http://127.0.0.1:1", B: "http://127.0.0.1:2", Round: -time.Second}, "negative"},
	}
	for _, c := range cases {
		if _, err := Compare(context.Background(), c.o); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Compare(%+v) error %v, want %q", c.o, err, c.want)
		}
	}
}
