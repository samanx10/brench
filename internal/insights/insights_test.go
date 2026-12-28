package insights

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// openRun is a healthy constant-rate run: 1,000 req/s for 30 s, steady
// per-second windows, service time close to corrected latency.
func openRun() models.FinalResult {
	var iv []models.IntervalStat
	for i := 0; i < 30; i++ {
		iv = append(iv, models.IntervalStat{T: float64(i + 1), Requests: 1000, RPS: 1000, OK: 1000, P50Ms: 1, P95Ms: 1.6, P99Ms: 2, MaxMs: 3, InFlight: 2})
	}
	lat := models.LatencyStats{Count: 30000, Min: 0.3, Avg: 1.1, P50: 1, P90: 1.4, P95: 1.6, P99: 2, P999: 2.8, Max: 3}
	st := lat
	st.P99 = 1.9
	return models.FinalResult{
		SchemaVersion: 2,
		Test: models.Test{ID: "t1", Status: models.StatusCompleted, Config: models.TestConfig{
			URL: "http://127.0.0.1:8080/", Method: "GET", DurationSeconds: 30, Workers: 10, RequestsPerSecond: 1000,
			TimeoutSeconds: 10, Executor: models.ExecutorConstantRate, MaxInFlight: 100}},
		Metrics:     models.MetricsSnapshot{TotalRequests: 30000, SuccessfulRequests: 30000},
		DurationSec: 30, SuccessRate: 100, Throughput: 1000, TargetRPS: 1000,
		Latency: lat, ServiceTime: &st,
		Omission: &models.OmissionReport{Executor: models.ExecutorConstantRate, Corrected: true, ServiceP99Ms: 1.9, CorrectedP99Ms: 2,
			HiddenP99Ms: 0.1, MaxQueueDelayMs: 0.2, Verdict: "No hidden queueing: ..."},
		Phases:      &models.PhaseStats{TTFB: models.LatencyStats{Count: 30000, P50: 0.9, P99: 1.8}, Connect: models.LatencyStats{Count: 12, P50: 0.3}, ConnReusePct: 99.9, NewConns: 12},
		StatusCodes: map[int]int64{200: 30000},
		Errors:      map[string]int64{},
		Intervals:   iv,
	}
}

// closedRun is a healthy closed-loop run with 20 connections for 30 s.
func closedRun() models.FinalResult {
	r := openRun()
	r.Test.Config.Executor = models.ExecutorClosed
	r.Test.Config.RequestsPerSecond = 0
	r.Test.Config.Workers = 20
	r.TargetRPS = 0
	r.ServiceTime = nil
	r.Omission = &models.OmissionReport{Executor: models.ExecutorClosed, ServiceP99Ms: 2, CorrectedP99Ms: 2}
	r.Throughput = 18000
	return r
}

func find(rep Report, id string) (Finding, bool) {
	for _, f := range rep.Findings {
		if f.ID == id {
			return f, true
		}
	}
	return Finding{}, false
}

func mustFind(t *testing.T, rep Report, id string, sev Severity, want ...string) Finding {
	t.Helper()
	f, ok := find(rep, id)
	if !ok {
		var ids []string
		for _, f := range rep.Findings {
			ids = append(ids, f.ID)
		}
		t.Fatalf("no %q finding; got %v", id, ids)
	}
	if f.Severity != sev {
		t.Errorf("%s: severity %v, want %v", id, f.Severity, sev)
	}
	all := f.Title + " | " + f.Detail + " | " + f.Next
	for _, w := range want {
		if !strings.Contains(all, w) {
			t.Errorf("%s: %q missing %q", id, all, w)
		}
	}
	return f
}

func mustNot(t *testing.T, rep Report, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if f, ok := find(rep, id); ok {
			t.Errorf("unexpected %q finding: %s", id, f.Title)
		}
	}
}

func TestHealthyOpenRun(t *testing.T) {
	rep := Analyze(openRun())
	if rep.Trust != TrustHigh {
		t.Errorf("trust %s (%s), want high", rep.Trust, rep.TrustWhy)
	}
	mustFind(t, rep, "healthy", Info, "No failures at 1,000 req/s and no hidden queueing")
	if len(rep.Findings) != 1 {
		t.Errorf("want only the healthy finding, got %+v", rep.Findings)
	}
	if rep.Verdict != "1,000 req/s at p99 2.00 ms with no failures." {
		t.Errorf("verdict %q", rep.Verdict)
	}
}

func TestErrors(t *testing.T) {
	r := openRun()
	r.Metrics.FailedRequests = 3000
	r.StatusCodes = map[int]int64{200: 27000, 503: 2500, 500: 500}
	r.Samples = []models.Sample{{T: 4.2, Status: 200}, {T: 7.5, Status: 503}, {T: 5.1, Status: 500}, {T: 9, Status: 503}}
	rep := Analyze(r)
	mustFind(t, rep, "errors", Critical, "10% of requests failed (mostly HTTP 503)", "2,500 x HTTP 503, 500 x HTTP 500",
		"first failure (HTTP 500) came 5.1 s into the run", "Check the target's logs around 5.1 s")
	if rep.Trust != TrustLow || rep.Findings[0].ID != "errors" {
		t.Errorf("trust %s, first %s", rep.Trust, rep.Findings[0].ID)
	}
	if !strings.HasPrefix(rep.Verdict, "10% of requests failed") {
		t.Errorf("verdict %q", rep.Verdict)
	}

	// a few failures are a warning, very few are info
	r.Metrics.FailedRequests = 600
	r.StatusCodes = map[int]int64{200: 29400, 429: 600}
	rep = Analyze(r)
	mustFind(t, rep, "errors", Warning, "2% of requests failed (all HTTP 429)", "rate-limiting")
	r.Metrics.FailedRequests = 3
	r.StatusCodes = map[int]int64{200: 29997}
	r.Errors = map[string]int64{"connection refused": 3}
	r.Samples = nil
	rep = Analyze(r)
	mustFind(t, rep, "errors", Info, "0.01% of requests failed (all connection refused)", "--max-dials-per-sec")
}

func TestFailureNextSteps(t *testing.T) {
	for _, c := range []struct {
		code int
		err  string
		want string
	}{
		{404, "", "URL path"}, {401, "", "Authorization"}, {400, "", "method, headers and body"},
		{0, "connection reset", "keep-alive"}, {0, "TLS failure", "certificate"}, {0, "DNS failure", "resolves"},
		{0, "blocked: private address", "--allow-private"}, {0, "cut off at end of run", "fell behind"},
		{0, "grpc Unavailable", "overloaded"}, {0, "network error: x", "logs"},
	} {
		r := openRun()
		r.Metrics.FailedRequests = 100
		if c.code > 0 {
			r.StatusCodes[c.code] = 100
		} else {
			r.Errors = map[string]int64{c.err: 100}
		}
		f, ok := find(Analyze(r), "errors")
		if !ok || !strings.Contains(f.Next, c.want) {
			t.Errorf("%d %q: next %q, want %q", c.code, c.err, f.Next, c.want)
		}
	}
}

func TestTimeouts(t *testing.T) {
	r := closedRun()
	r.Test.Config.TimeoutSeconds = 2
	r.Metrics.FailedRequests = 2000
	r.Errors = map[string]int64{"timeout": 2000}
	r.Samples = []models.Sample{{T: 0.01, Status: 0, Error: "timeout"}}
	rep := Analyze(r)
	mustFind(t, rep, "timeouts", Critical, "2,000 requests (6.7%) timed out after 2 s", "raise --timeout", "right at the start")
	mustNot(t, rep, "errors")
	r.Errors["timeout"], r.Metrics.FailedRequests = 1, 1
	mustFind(t, Analyze(r), "timeouts", Warning, "1 request (<0.01%) timed out")
}

func TestRateMissed(t *testing.T) {
	r := openRun()
	r.Throughput = 400
	r.Metrics.DroppedIterations = 18000
	r.Latency.Avg, r.ServiceTime.Avg = 25, 25
	rep := Analyze(r)
	mustFind(t, rep, "rate-missed", Critical, "Reached 400 of the 1,000 req/s target (40%)", "18,000 scheduled requests were dropped",
		"100 senders can finish about 4,000 req/s")
	f, _ := find(rep, "rate-missed")
	if !strings.Contains(f.Next, "Lower the rate (--rate 360)") {
		t.Errorf("enough senders: next %q should lower the rate", f.Next)
	}
	r.Test.Config.MaxInFlight = 10
	f = mustFind(t, Analyze(r), "rate-missed", Critical, "--max-in-flight 38")

	// no drops: the load generator could not send
	r = openRun()
	r.Throughput = 900
	mustFind(t, Analyze(r), "rate-missed", Warning, "brench itself could not send", "--agents")

	// a ramp lowers the expected average: 10 s ramp in 30 s -> 833 req/s expected
	r.Test.Config.RampUpSeconds = 10
	r.Throughput = 820
	mustNot(t, Analyze(r), "rate-missed")
}

func TestQueueingAndLateStarts(t *testing.T) {
	r := openRun()
	r.Latency.P99, r.Omission.CorrectedP99Ms, r.Omission.MaxQueueDelayMs = 480, 480, 470
	rep := Analyze(r)
	mustFind(t, rep, "queueing", Warning, "users waited p99 480 ms, the target answered in 1.90 ms", "try --rate 700")
	mustNot(t, rep, "client-bottleneck")

	r.Omission.MaxQueueDelayMs, r.Omission.LateStartsPct = 0.3, 22
	rep = Analyze(r)
	mustFind(t, rep, "client-bottleneck", Warning, "brench started requests late", "22% of requests started more than 1 ms late")
	mustNot(t, rep, "queueing")
	if rep.Trust != TrustMedium {
		t.Errorf("trust %s", rep.Trust)
	}

	// within 10%: nothing
	r = openRun()
	r.Latency.P99 = 2.05
	mustNot(t, Analyze(r), "queueing", "client-bottleneck")
}

func TestStallAndTail(t *testing.T) {
	r := openRun()
	r.ServiceTime.P50, r.ServiceTime.P99 = 2, 480
	r.Latency.P99 = 482
	r.Phases.TTFB.P99 = 478
	rep := Analyze(r)
	mustFind(t, rep, "stall", Warning, "The target stalled: service time p99 is 240x its p50 (480 ms vs 2.00 ms)")

	// first byte fast: the time was in the client
	r.Phases.TTFB.P99 = 3
	rep = Analyze(r)
	mustFind(t, rep, "client-bottleneck", Warning, "first byte p99 is only 3.00 ms")
	mustNot(t, rep, "stall")
	if rep.Trust != TrustLow {
		t.Errorf("trust %s", rep.Trust)
	}

	// 6x is an info tail; closed loop is never called a stall
	r = openRun()
	r.ServiceTime.P50, r.ServiceTime.P99 = 1, 6
	r.Phases.TTFB.P99 = 5.8
	mustFind(t, Analyze(r), "tail", Info, "Slow tail: service time p99 is 6.0x p50 (6.00 ms vs 1.00 ms)")
	c := closedRun()
	c.Latency.P50, c.Latency.P99 = 1, 30
	rep = Analyze(c)
	mustFind(t, rep, "tail", Warning, "30x p50", "closed loop")
	mustNot(t, rep, "stall")

	// too few samples: no tail reading
	c.Latency.Count = 50
	mustNot(t, Analyze(c), "tail")
}

func TestPeriodicSpikes(t *testing.T) {
	r := openRun()
	r.ServiceTime.P50, r.ServiceTime.P99 = 1, 400
	r.Phases.TTFB.P99 = 399
	for i := range r.Intervals {
		if i%5 == 2 {
			r.Intervals[i].P99Ms = 400
		}
	}
	mustFind(t, Analyze(r), "stall", Warning, "spikes about every 5 s")
}

func TestSaturation(t *testing.T) {
	r := closedRun()
	for i := range r.Intervals {
		r.Intervals[i].P50Ms = 1 + float64(i)*0.2 // 1 ms -> 6.8 ms
		r.Intervals[i].RPS = 18000 - float64(i)*100
	}
	rep := Analyze(r)
	mustFind(t, rep, "saturation", Warning, "Latency climbed (p50", "while throughput fell to", "--rate")

	// throughput rising with latency is not saturation
	for i := range r.Intervals {
		r.Intervals[i].RPS = 1000 + float64(i)*200
	}
	mustNot(t, Analyze(r), "saturation")

	o := openRun()
	for i := range o.Intervals {
		o.Intervals[i].P50Ms = 1 + float64(i)
	}
	mustFind(t, Analyze(o), "saturation", Warning, "stayed near 1,000 req/s", "Find the knee: rerun at --rate 500 and --rate 750")

	// a load changed during the run (live controls): thirds are different loads
	o.Segments = []models.LoadSegment{{Label: "rate 1000/s", Windows: 3}, {Label: "rate 500/s", Windows: 3}}
	mustNot(t, Analyze(o), "saturation")
}

func TestConnectionChurn(t *testing.T) {
	r := closedRun()
	r.Phases.NewConns, r.Phases.ConnReusePct, r.Phases.Connect.P50, r.Phases.TLS.P50 = 9000, 70, 0.4, 2.1
	mustFind(t, Analyze(r), "connection-churn", Warning, "9,000 new connections for 20 concurrent senders", "70.0%", "TLS p50 2.10 ms", "Connection: close")

	// open model: compared with the peak in flight, not max in flight
	o := openRun()
	o.Phases.NewConns = 7 // under ChurnMinConns
	mustNot(t, Analyze(o), "connection-churn")
}

func TestConnectionChurnOpenPeak(t *testing.T) {
	o := openRun()
	o.Phases.NewConns = 60 // peak in flight 2, so 60 > 4 x 2
	mustFind(t, Analyze(o), "connection-churn", Warning, "60 new connections for 2 concurrent senders")
}

func TestWarmup(t *testing.T) {
	r := openRun()
	r.Intervals[0].P50Ms, r.Intervals[0].P99Ms = 4, 30
	rep := Analyze(r)
	mustFind(t, rep, "warm-up", Info, "The first second was slower: p99 30.0 ms, then about 2.00 ms", "--warmup 5s")
	if rep.Trust != TrustMedium {
		t.Errorf("trust %s", rep.Trust)
	}
	// slowness that recurs later is not a warm-up
	r.Intervals[10].P99Ms = 29
	mustNot(t, Analyze(r), "warm-up")
	// a configured warmup turns the rule off
	r = openRun()
	r.Intervals[0].P99Ms = 30
	r.WarmupSec = 2
	mustNot(t, Analyze(r), "warm-up")
}

func TestSamplesAndShortRun(t *testing.T) {
	r := openRun()
	r.Latency.Count, r.Metrics.TotalRequests = 40, 40
	r.DurationSec = 2
	r.Intervals = r.Intervals[:2]
	rep := Analyze(r)
	mustFind(t, rep, "few-samples", Warning, "Only 40 requests: p99 is just the slowest one")
	mustFind(t, rep, "short-run", Info, "Short run: 2 s measured", "-d 30s")
	if rep.Trust != TrustLow || rep.TrustWhy != "too few samples" {
		t.Errorf("trust %s (%s)", rep.Trust, rep.TrustWhy)
	}
	r.Latency.Count = 500
	mustFind(t, Analyze(r), "few-samples", Info, "p99.9 is close to the max")
}

func TestClosedLoop(t *testing.T) {
	rep := Analyze(closedRun())
	mustFind(t, rep, "closed-loop", Info, "Each of the 20 connections", "--rate 12000")
	mustFind(t, rep, "healthy", Info, "No failures at 18,000 req/s")
	if f, _ := find(rep, "healthy"); strings.Contains(f.Title, "queueing") {
		t.Errorf("closed loop cannot claim no hidden queueing: %q", f.Title)
	}
	if rep.Next == "" || !strings.Contains(rep.Next, "--rate") {
		t.Errorf("next %q", rep.Next)
	}
}

func TestStatusRules(t *testing.T) {
	r := openRun()
	r.Test.Status, r.Test.Error = models.StatusFailed, "dial tcp: refused"
	rep := Analyze(r)
	mustFind(t, rep, "run-failed", Critical, "The run failed: dial tcp: refused", "brench doctor http://127.0.0.1:8080/")
	mustNot(t, rep, "healthy")

	r = openRun()
	r.Metrics.TotalRequests = 0
	rep = Analyze(r)
	mustFind(t, rep, "no-requests", Critical)
	if rep.Verdict != "No requests completed, so there is nothing to judge." || len(rep.Findings) != 1 {
		t.Errorf("verdict %q, findings %+v", rep.Verdict, rep.Findings)
	}

	r = openRun()
	r.Test.Status, r.DurationSec = models.StatusCancelled, 3.04
	rep = Analyze(r)
	mustFind(t, rep, "cancelled", Info, "Stopped early after 3 s")
	mustNot(t, rep, "short-run")

	r = openRun()
	r.Partial = true
	r.Environment = &models.Environment{Agents: []models.AgentEnv{{Label: "agent 1", Status: "completed"}, {Label: "agent 2", Status: models.StatusFailed}}}
	mustFind(t, Analyze(r), "partial", Warning, "1 of 2 load agents did not report")

	r = openRun()
	r.Assertions = &models.AssertionResult{Failures: []string{"p99 2.00 ms is above 1 ms"}}
	mustFind(t, Analyze(r), "assertions", Critical, "1 assertion failed: p99 2.00 ms is above 1 ms")

	r = openRun()
	r.SLO = &models.SLOResult{Pass: false, Spec: "p99<1ms,error-rate<1%", Checks: []models.SLOCheck{
		{Metric: "p99", Op: "<", Threshold: 1, Unit: "ms", Actual: 2.5, Measured: true},
		{Metric: "error-rate", Op: "<", Threshold: 1, Unit: "%", Actual: 0, Measured: true, Pass: true},
	}}
	rep = Analyze(r)
	mustFind(t, rep, "slo", Critical, "SLO missed: p99 2.50ms (want < 1ms)")
	if rep.Verdict != "SLO missed: p99 2.50ms (want < 1ms)." {
		t.Errorf("verdict = %q", rep.Verdict)
	}
	r.SLO.Pass, r.SLO.Checks[0].Pass = true, true
	mustNot(t, Analyze(r), "slo")

	r = openRun()
	mustNot(t, Analyze(r), "insecure-tls")
	r.Environment = &models.Environment{InsecureTLS: true}
	mustFind(t, Analyze(r), "insecure-tls", Info, "Certificate checks were off")
}

func TestClientCPU(t *testing.T) {
	mustNot(t, AnalyzeWith(openRun(), Extra{ClientCPUPct: 50}), "client-bottleneck")
	mustFind(t, AnalyzeWith(openRun(), Extra{ClientCPUPct: 97}), "client-bottleneck", Warning, "97% CPU")
	// Recorded in the result: the engine's environment.clientCpuPct.
	r := openRun()
	r.Environment = &models.Environment{ClientCPUPct: 85}
	mustNot(t, Analyze(r), "client-bottleneck")
	r.Environment.ClientCPUPct = 91.5
	f := mustFind(t, Analyze(r), "client-bottleneck", Warning, "brench itself was busy: 92% CPU", "a lower --rate", "--agents")
	if f.Trust != TrustMedium {
		t.Errorf("trust %v", f.Trust)
	}
	// A distributed run: the busiest agent.
	r.Environment = &models.Environment{Agents: []models.AgentEnv{{Label: "agent 1", ClientCPUPct: 40}, {Label: "agent 2", ClientCPUPct: 96}}}
	mustFind(t, Analyze(r), "client-bottleneck", Warning, "agent 2 was busy: 96% CPU")
	r.Environment.Agents[1].ClientCPUPct = 60
	mustNot(t, Analyze(r), "client-bottleneck")

	// Late starts and a busy CPU: the measured CPU explains it and wins,
	// ranked where the timing finding would have been.
	r = openRun()
	r.Latency.P99, r.Omission.CorrectedP99Ms, r.Omission.MaxQueueDelayMs, r.Omission.LateStartsPct = 480, 480, 0.3, 22
	late := mustFind(t, Analyze(r), "client-bottleneck", Warning, "brench started requests late")
	r.Environment = &models.Environment{ClientCPUPct: 99}
	rep := Analyze(r)
	f = mustFind(t, rep, "client-bottleneck", Warning, "brench itself was busy: 99% CPU")
	if f.score != late.score {
		t.Errorf("score %v, want the timing finding's %v", f.score, late.score)
	}
	n := 0
	for _, x := range rep.Findings {
		if x.ID == "client-bottleneck" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d client-bottleneck findings", n)
	}
}

func TestProtocolWords(t *testing.T) {
	r := openRun()
	r.Test.Config.Protocol = models.ProtocolGRPC
	r.Test.Config.URL = "127.0.0.1:9000"
	r.Metrics.FailedRequests = 3000
	r.StatusCodes = map[int]int64{}
	r.Errors = map[string]int64{"grpc Unavailable": 3000}
	rep := Analyze(r)
	f := mustFind(t, rep, "errors", Critical, "10% of calls failed (all grpc Unavailable)")
	if strings.Contains(f.Title+f.Detail, "request") {
		t.Errorf("gRPC finding speaks of requests: %+v", f)
	}
	r = openRun()
	r.Test.Config.Protocol = models.ProtocolWebSocket
	if v := Analyze(r).Verdict; v != "1,000 msg/s at p99 2.00 ms with no failures." {
		t.Errorf("ws verdict %q", v)
	}
}

func TestRankingAndTop(t *testing.T) {
	r := openRun()
	r.Metrics.FailedRequests = 3000
	r.StatusCodes[503] = 3000
	r.DurationSec = 5
	r.Throughput = 500
	rep := Analyze(r)
	for i := 1; i < len(rep.Findings); i++ {
		if rep.Findings[i].Severity > rep.Findings[i-1].Severity {
			t.Errorf("findings not ranked: %v before %v", rep.Findings[i-1].ID, rep.Findings[i].ID)
		}
	}
	if len(rep.Top(2)) != 2 || len(rep.Top(99)) != len(rep.Findings) {
		t.Errorf("Top")
	}
	if rep.Next != rep.Findings[0].Next {
		t.Errorf("next %q is not the top finding's", rep.Next)
	}
}

func TestReportJSON(t *testing.T) {
	r := openRun()
	r.Metrics.FailedRequests = 3000
	r.StatusCodes[503] = 3000
	b, err := json.Marshal(Analyze(r))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{`"severity":"critical"`, `"trust":"low"`, `"id":"errors"`, `"verdict":`} {
		if !strings.Contains(s, want) {
			t.Errorf("JSON %s missing %s", s, want)
		}
	}
	var back Report
	if err := json.Unmarshal(b, &back); err != nil || back.Findings[0].Severity != Critical {
		t.Errorf("round trip: %v %+v", err, back.Findings)
	}
}

// A fixed rate past what the target sustains: its queue grows, each second
// slower than the last with more in flight. The tail is that queue, not a
// stall. Measured shape: scripts/target /cap?ms=5&slots=8 a little past
// its 1,600 req/s, where early requests are fast and late ones queue.
func TestTargetQueueIsNotAStall(t *testing.T) {
	r := openRun()
	r.ServiceTime.P50, r.ServiceTime.P99 = 6, 240
	r.Latency.P99 = 250
	r.Phases.TTFB.P99 = 238
	for i := range r.Intervals {
		r.Intervals[i].P50Ms = 5 + 8*float64(i)
		r.Intervals[i].P99Ms = 10 + 9*float64(i)
		r.Intervals[i].InFlight = int64(8 + 2*i)
	}
	rep := Analyze(r)
	mustFind(t, rep, "target-queue", Warning, "The target queued requests: service time p99 is 40x its p50 (240 ms vs 6.00 ms) as its queue grew",
		"p50 rose from", "not a stall", "brench find")
	mustNot(t, rep, "stall")
	// A pause the target recovers from (flat seconds, same tail) stays a stall.
	mustFind(t, Analyze(withStall(openRun())), "stall", Warning, "The target stalled")
}

func withStall(r models.FinalResult) models.FinalResult {
	r.ServiceTime.P50, r.ServiceTime.P99 = 6, 240
	r.Latency.P99 = 250
	r.Phases.TTFB.P99 = 238
	return r
}
