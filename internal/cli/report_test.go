package cli

import (
	"bytes"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/tui"
)

func render(r models.FinalResult, o ReportOptions) string {
	var b bytes.Buffer
	RenderReport(&b, r, o)
	return b.String()
}

func assertContains(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("report missing %q\n%s", w, out)
		}
	}
}

func assertPlain(t *testing.T, out string) {
	t.Helper()
	if strings.Contains(out, "\x1b[") {
		t.Errorf("ANSI escape in plain output:\n%q", out)
	}
	for _, l := range strings.Split(out, "\n") {
		if width(l) > 80 {
			t.Errorf("line wider than 80 columns (%d): %q", width(l), l)
		}
	}
}

func TestReportConstantRateFull(t *testing.T) {
	out := render(fixtureConstantRate(), ReportOptions{})
	assertPlain(t, out)
	assertContains(t, out,
		"checkout API", "fixed rate 1,000 req/s (open model)", "max 1,000 in flight", "10 s measured", "2 s warmup not counted",
		"10,000", "999.6 req/s", "99.85%", "15 failed", "Dropped",
		"from each request's scheduled send time", "p99.9", "508 ms", "471 ms", "service", "3.20 ms",
		"Distribution", "█", "Per second", "▁", "errors",
		"Where the time went", "DNS", "×12", "99.9% of requests reused one",
		"Responses", "503", "server error", "none", "timeout",
		"Coordinated omission", "Service time p99 (send to response) = 3.20 ms", "p99 = 471 ms", "468 ms of that p99", "147x worse",
		"Assertions", "✗ 1 failed", "p99 471.00ms > max 200.00ms",
		"brench v0.2.0", "darwin/arm64", "10 CPUs",
	)
	if strings.Contains(out, "secret-token") {
		t.Error("report must not print header values")
	}
}

func TestReportClosedScenario(t *testing.T) {
	out := render(fixtureClosedScenario(), ReportOptions{})
	assertPlain(t, out)
	assertContains(t, out, "login-create-fetch (2 steps)", "20 connections (closed loop)", "service time: request sent to response",
		"Steps", "login", "fetch", "closed-loop run", "--rate 23 shows it", "✓ all passed")
	for _, absent := range []string{"Distribution", "Per second", "Where the time went", "Dropped"} {
		if strings.Contains(out, absent) {
			t.Errorf("section %q should be skipped when its data is missing", absent)
		}
	}
}

func TestReportSchema1(t *testing.T) {
	out := render(fixtureSchema1(), ReportOptions{})
	assertPlain(t, out)
	assertContains(t, out, "GET https://example.com", "cancelled", "500", "p99", "9.00 ms", "not measured in this report", "closed-loop run")
}

func TestReportEmptyFailedRun(t *testing.T) {
	out := render(fixtureEmpty(), ReportOptions{})
	assertPlain(t, out)
	assertContains(t, out, "failed: dial tcp: connection refused", "0 in 0 s")
	if strings.Contains(out, "Latency") {
		t.Error("no latency section without requests")
	}
}

func TestReportInterrupted(t *testing.T) {
	r := fixtureClosedScenario()
	r.Test.Status = models.StatusCancelled
	out := render(r, ReportOptions{Interrupted: true})
	assertContains(t, out, "cancelled (Ctrl-C)")
}

func TestReportColor(t *testing.T) {
	out := render(fixtureConstantRate(), ReportOptions{Color: true})
	if !strings.Contains(out, "\x1b[") {
		t.Fatal("colour requested but no ANSI codes")
	}
	// Green is reserved for passed assertions.
	if strings.Contains(out, "\x1b[32m") {
		t.Error("nothing may be green when assertions failed")
	}
	if !strings.Contains(render(fixtureClosedScenario(), ReportOptions{Color: true}), "\x1b[32m✓ all passed") {
		t.Error("passed assertions should be green")
	}
}

func TestReportFewRequestsWarnsOnTail(t *testing.T) {
	r := fixtureSchema1()
	r.Latency.Count = 50
	r.Latency.P999 = 12
	out := render(r, ReportOptions{})
	assertContains(t, out, "needs 100+ requests", "needs 1,000+ requests")
}

func TestCompactHistogram(t *testing.T) {
	b := []models.HistogramBucket{{LeMs: 1, Count: 0}, {LeMs: 2, Count: 5}, {LeMs: 4, Count: 0}, {LeMs: 8, Count: 3}, {LeMs: 16, Count: 0}}
	rows := compactHistogram(b, 10)
	if len(rows) != 3 || rows[0].lo != 1 || rows[0].hi != 2 || rows[2].hi != 8 {
		t.Fatalf("rows %+v", rows)
	}
	many := make([]models.HistogramBucket, 90)
	var total int64
	for i := range many {
		many[i] = models.HistogramBucket{LeMs: float64(i + 1), Count: int64(i % 7)}
		total += int64(i % 7)
	}
	rows = compactHistogram(many, 10)
	var sum int64
	for _, r := range rows {
		sum += r.count
	}
	if len(rows) != 10 || sum != total {
		t.Fatalf("got %d rows, sum %d want %d", len(rows), sum, total)
	}
	if compactHistogram(nil, 10) != nil {
		t.Fatal("empty histogram should give no rows")
	}
}

func TestFormatters(t *testing.T) {
	cases := map[float64]string{0.4123: "0.412 ms", 4.123: "4.12 ms", 41.23: "41.2 ms", 412.3: "412 ms", 4123: "4.12 s", 0: "0 ms"}
	for in, want := range cases {
		if got := fmtMs(in); got != want {
			t.Errorf("fmtMs(%v) = %q want %q", in, got, want)
		}
	}
	if fmtInt(1234567) != "1,234,567" || fmtInt(12) != "12" || fmtInt(-1000) != "-1,000" {
		t.Error("fmtInt")
	}
	if fmtRate(12345.67) != "12,346" || fmtRate(999.94) != "999.9" || fmtRate(0.96) != "1.0" {
		t.Errorf("fmtRate %s %s", fmtRate(12345.67), fmtRate(0.96))
	}
	if s := sparkline([]float64{0, 1, 2, 4, 8}); s != "▁▂▃▄█" && width(s) != 5 {
		t.Errorf("sparkline %q", s)
	}
	if got := shrink([]float64{1, 2, 3, 4, 5, 6}, 3, maxOf); len(got) != 3 || got[2] != 6 {
		t.Errorf("shrink %v", got)
	}
}

func TestQuietLine(t *testing.T) {
	l := quietLine(fixtureConstantRate())
	if strings.Contains(l, "\n") {
		t.Fatal("quiet line must be one line")
	}
	assertContains(t, l, "checkout API completed", "10,000 requests", "p99 471 ms", "p99.9 508 ms", "assertions FAILED")
}

func TestProgressPlainLines(t *testing.T) {
	a, _, errb, _ := testApp(t)
	cfg := models.TestConfig{URL: "https://example.com", Method: "GET", Workers: 5, DurationSeconds: 10}
	p := a.newProgress(cfg, false, false, timeNowForTest())
	p.start()
	p.update(models.MetricsSnapshot{TotalRequests: 1234, FailedRequests: 2, Interval: &models.IntervalStat{RPS: 250, P99Ms: 4.2}})
	p.clear()
	out := errb.String()
	assertPlain(t, out)
	assertContains(t, out, "Ctrl-C to stop", "250.0 req/s", "p99 4.20 ms", "2 errors", "1,234 requests")
	if strings.Contains(out, "\r") {
		t.Error("non-TTY progress must not use carriage returns")
	}
}

// TestPrintFixtures prints every fixture report: BRENCH_PRINT=1 go test -run TestPrintFixtures -v ./internal/cli
func TestPrintFixtures(t *testing.T) {
	if os.Getenv("BRENCH_PRINT") == "" {
		t.Skip("set BRENCH_PRINT=1 to print the fixture reports")
	}
	color := os.Getenv("BRENCH_PRINT") == "color"
	for _, r := range []models.FinalResult{fixtureConstantRate(), fixtureClosedScenario(), fixtureSchema1(), fixtureEmpty()} {
		RenderReport(os.Stdout, r, ReportOptions{Color: color})
	}
}

func TestReportConstantRateWithoutOmissionMakesNoClaim(t *testing.T) {
	r := fixtureConstantRate()
	r.Omission = nil
	out := render(r, ReportOptions{})
	if strings.Contains(out, "scheduled send time") || strings.Contains(out, "Coordinated omission") {
		t.Errorf("must not claim corrected latency without an omission report:\n%s", out)
	}
}

// TestProgressLineFitsNarrowTerminals: the in-place line never runs past the
// terminal's last usable column, so "\r" redraws cannot wrap and stack.
func TestProgressLineFitsNarrowTerminals(t *testing.T) {
	snap := models.MetricsSnapshot{TotalRequests: 1234, FailedRequests: 2, InFlight: 7, DroppedIterations: 3, Interval: &models.IntervalStat{RPS: 2500, P99Ms: 4.2}}
	for _, cols := range []int{20, 30, 40, 50, 80, 200} {
		a, _, errb, _ := ttyApp(t, true, true, map[string]string{"COLUMNS": strconv.Itoa(cols)})
		cfg := models.TestConfig{URL: "https://example.com", Method: "GET", Workers: 5, DurationSeconds: 10, RequestsPerSecond: 2500}
		p := a.newProgress(cfg, false, false, timeNowForTest())
		p.update(snap)
		out := errb.String()
		line := out[strings.LastIndex(out, "\x1b[2K")+len("\x1b[2K"):]
		if w := tui.VisibleWidth(line); w > cols-1 {
			t.Errorf("%d columns: line is %d wide: %q", cols, w, tui.StripANSI(line))
		}
		if cols >= 200 && !strings.Contains(tui.StripANSI(line), "dropped") {
			t.Errorf("%d columns: wide line lost its stats: %q", cols, tui.StripANSI(line))
		}
	}
}

// The plain progress line uses the run's rate unit.
func TestProgressLineSpeaksTheProtocol(t *testing.T) {
	a, _, errb, _ := ttyApp(t, true, true, map[string]string{"COLUMNS": "120"})
	cfg := models.TestConfig{Protocol: models.ProtocolWebSocket, URL: "ws://h/", Workers: 5, DurationSeconds: 10, RequestsPerSecond: 200}
	p := a.newProgress(cfg, false, false, timeNowForTest())
	p.update(models.MetricsSnapshot{TotalRequests: 10, Interval: &models.IntervalStat{RPS: 200, P99Ms: 4}})
	if out := tui.StripANSI(errb.String()); !strings.Contains(out, "200.0 msg/s") || strings.Contains(out, "req/s") {
		t.Errorf("progress line: %q", out)
	}
}

func TestReportPercentileHintsUseProtocolWords(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*models.FinalResult)
		want   []string
	}{
		{"ws echo", func(r *models.FinalResult) {
			r.Test.Config.Protocol = models.ProtocolWebSocket
		}, []string{"half of messages were faster", "the single slowest message", "messages that took up to each time", "from each message's scheduled send time"}},
		{"ws subscribe", func(r *models.FinalResult) {
			r.Test.Config.Protocol = models.ProtocolWebSocket
			r.Test.Config.WebSocket = &models.WebSocketConfig{Mode: models.WSModeSubscribe}
		}, []string{"half of gaps were shorter", "the longest gap", "gap since the previous message"}},
		{"ws connect", func(r *models.FinalResult) {
			r.Test.Config.Protocol = models.ProtocolWebSocket
			r.Test.Config.WebSocket = &models.WebSocketConfig{Mode: models.WSModeConnect}
		}, []string{"half of handshakes were faster"}},
		{"grpc unary", func(r *models.FinalResult) {
			r.Test.Config.Protocol = models.ProtocolGRPC
		}, []string{"half of calls were faster", "the single slowest call", "(send to reply)", "behind slow calls", "calls started late"}},
		{"grpc server stream", func(r *models.FinalResult) {
			r.Test.Config.Protocol = models.ProtocolGRPC
			r.Stream = &models.StreamStats{Kind: models.GRPCServerStream, Streams: 10, Messages: 40}
		}, []string{"half of calls were faster", "Calls ", "calls/s"}}, // one stream is one call
		{"grpc bidi", func(r *models.FinalResult) {
			r.Test.Config.Protocol = models.ProtocolGRPC
			r.Stream = &models.StreamStats{Kind: models.GRPCBidi, Streams: 2, Messages: 40}
		}, []string{"half of round trips were faster", "Round trips", "round trips/s"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := fixtureConstantRate()
			r.Test.Config.URL = "ws://127.0.0.1:18090/ws"
			c.mutate(&r)
			out := render(r, ReportOptions{})
			assertPlain(t, out)
			assertContains(t, out, c.want...)
			if strings.Contains(out, "half of requests") || strings.Contains(out, "slowest request") || strings.Contains(out, "req/s") ||
				strings.Contains(out, "requests queued") || strings.Contains(out, "requests started late") {
				t.Errorf("request wording in a %s report:\n%s", c.name, out)
			}
			if regexp.MustCompile(`(Round trips|Handshakes)\S`).MatchString(out) {
				t.Errorf("a long totals label runs into its number:\n%s", out)
			}
			if q := quietLine(r); strings.Contains(q, "req/s") || strings.Contains(q, " requests in ") {
				t.Errorf("request wording in a %s quiet line: %s", c.name, q)
			}
		})
	}
	r := fixtureSchema1()
	r.Test.Config.Protocol = models.ProtocolGRPC
	r.Latency.Count = 50
	r.Latency.P999 = 12
	assertContains(t, render(r, ReportOptions{}), "needs 100+ calls", "needs 1,000+ calls")
}

// A closed-loop report suggests a rate a beginner can paste, below what
// the run reached, not "--rate N".
func TestClosedLoopSuggestsARate(t *testing.T) {
	r := fixtureClosedScenario()
	r.Throughput = 2847
	var b strings.Builder
	RenderReport(&b, r, ReportOptions{})
	want := "rerun at a fixed rate: --rate 990 (about 70% of the 1,424 iterations/s reached)" // a 2-step sequence: --rate counts iterations
	if !strings.Contains(strings.Join(strings.Fields(b.String()), " "), want) {
		t.Fatalf("no concrete rate in:\n%s", b.String())
	}
	// nor does a run of a handful of requests (-n 1: one request over a
	// millisecond is no rate the target sustained)
	few := r
	few.Metrics.TotalRequests, few.Metrics.SuccessfulRequests, few.Latency.Count = 1, 1, 1
	b.Reset()
	RenderReport(&b, few, ReportOptions{})
	if strings.Contains(b.String(), "about 70%") || strings.Contains(b.String(), "shows it") {
		t.Errorf("a one-request run suggests a rate:\n%s", b.String())
	}
	// a run that mostly failed gets no rate to rerun at
	r.Metrics.FailedRequests = r.Metrics.TotalRequests
	b.Reset()
	RenderReport(&b, r, ReportOptions{})
	if strings.Contains(b.String(), "about 70%") {
		t.Errorf("a failed run suggests a rate:\n%s", b.String())
	}
}
