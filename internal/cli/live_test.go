package cli

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/dist"
	"github.com/samanx10/brench/internal/llm"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/tui"
)

// ttyApp is a test app whose stdout and/or stderr count as terminals.
func ttyApp(t *testing.T, stdoutTTY, stderrTTY bool, env map[string]string) (*App, *bytes.Buffer, *bytes.Buffer, func()) {
	a, out, errb, interrupt := testApp(t)
	a.isTTY = func(w io.Writer) bool {
		return (w == io.Writer(out) && stdoutTTY) || (w == io.Writer(errb) && stderrTTY)
	}
	a.getenv = func(k string) string { return env[k] }
	return a, out, errb, interrupt
}

func TestLiveChoice(t *testing.T) {
	cases := []struct {
		name                          string
		stdoutTTY, stderrTTY          bool
		env                           map[string]string
		live, noLive, quiet, toStdout bool
		want                          bool
	}{
		{"interactive terminal: on by default", true, true, nil, false, false, false, false, true},
		{"--no-live wins", true, true, nil, true, true, false, false, false},
		{"--quiet", true, true, nil, false, false, true, false, false},
		{"stdout piped: off by default", false, true, nil, false, false, false, false, false},
		{"stdout piped but --live", false, true, nil, true, false, false, false, true},
		{"--json - to stdout: off by default", true, true, nil, false, false, false, true, false},
		{"stderr not a terminal: never", true, false, nil, true, false, false, false, false},
		{"TERM=dumb: never", true, true, map[string]string{"TERM": "dumb"}, true, false, false, false, false},
		{"NO_COLOR: off by default", true, true, map[string]string{"NO_COLOR": "1"}, false, false, false, false, false},
		{"NO_COLOR with --live: monochrome dashboard", true, true, map[string]string{"NO_COLOR": "1"}, true, false, false, false, true},
		{"60 columns: too narrow, even with --live", true, true, map[string]string{"COLUMNS": "60"}, true, false, false, false, false},
		{"61 columns: fits", true, true, map[string]string{"COLUMNS": "61"}, true, false, false, false, true},
	}
	for _, c := range cases {
		a, _, _, _ := ttyApp(t, c.stdoutTTY, c.stderrTTY, c.env)
		caps, got := a.liveChoice(c.live, c.noLive, c.quiet, c.toStdout)
		if got != c.want {
			t.Errorf("%s: live = %v, want %v", c.name, got, c.want)
		}
		if got && c.env["NO_COLOR"] != "" && caps.Color {
			t.Errorf("%s: colour must be off with NO_COLOR", c.name)
		}
	}
}

func TestRunLiveDashboardThenReport(t *testing.T) {
	srv := target(t)
	a, out, errb, _ := ttyApp(t, true, true, map[string]string{"COLUMNS": "100"})
	code := a.Main([]string{"run", srv.URL, "--rate", "200", "-d", "3s", "--allow-private"})
	if code != ExitOK {
		t.Fatalf("exit %d\n%s\n%s", code, out, errb)
	}
	e := errb.String()
	for _, want := range []string{"\x1b[?25l", "● live", "corrected", "service", "backlog", "req /s", "\x1b[?25h"} {
		if !strings.Contains(e, want) {
			t.Errorf("dashboard missing %q", want)
		}
	}
	if strings.Contains(e, "Stopping…") {
		t.Error("the dashboard must not print the plain stopping line")
	}
	// The cursor comes back before the report, and the report is on stdout.
	if strings.LastIndex(e, "\x1b[?25h") < strings.LastIndex(e, "● live") {
		t.Error("cursor not restored after the last frame")
	}
	assertContains(t, out.String(), "Verdict", "Latency", "Coordinated omission")
	for _, l := range strings.FieldsFunc(tui.StripANSI(e), func(r rune) bool { return r == '\n' || r == '\r' }) {
		if width(l) > 100 {
			t.Errorf("dashboard line wider than the terminal: %q", l)
		}
	}
}

func TestRunLiveInterruptStillReports(t *testing.T) {
	srv := target(t)
	a, out, errb, interrupt := ttyApp(t, true, true, nil)
	go func() {
		time.Sleep(700 * time.Millisecond)
		interrupt()
	}()
	code := a.Main([]string{"run", srv.URL, "-c", "1", "-d", "30s", "--allow-private"})
	if code != ExitInterrupted {
		t.Fatalf("exit %d, want %d\n%s", code, ExitInterrupted, errb)
	}
	if !strings.Contains(errb.String(), "● stopping") {
		t.Error("dashboard did not show the stopping state")
	}
	assertContains(t, out.String(), "cancelled (Ctrl-C)", "Latency")
}

func TestRunLiveNotATerminalFallsBack(t *testing.T) {
	srv := target(t)
	a, out, errb, _ := testApp(t) // nothing is a terminal
	code := a.Main([]string{"run", srv.URL, "-c", "1", "-d", "1s", "--allow-private", "--live"})
	if code != ExitOK {
		t.Fatalf("exit %d\n%s", code, errb)
	}
	if strings.Contains(errb.String()+out.String(), "\x1b") {
		t.Errorf("escape codes without a terminal:\n%q", errb.String())
	}
	assertContains(t, errb.String(), "brench: GET "+srv.URL)
	assertContains(t, out.String(), "Latency")
}

func TestRunFrameFromLiveView(t *testing.T) {
	cfg := models.TestConfig{URL: "http://x/", Method: "GET", Executor: models.ExecutorConstantRate, RequestsPerSecond: 100, MaxInFlight: 5, DurationSeconds: 10, WarmupSeconds: 2}
	v := loadtest.LiveView{
		Snapshot: models.MetricsSnapshot{Phase: "measure", TotalRequests: 300, RequestsPerSecond: 99, P99LatencyMs: 40, Interval: &models.IntervalStat{RPS: 100}},
		Service:  models.LatencyStats{P99: 2},
		Backlog:  7, TargetRPS: 100,
	}
	f := runFrame(cfg, v, 5)
	if !f.OpenModel || f.Backlog != 7 || f.CurrentRPS != 100 || f.Service.P99 != 2 || f.Corrected.P99 != 40 || f.MaxInFlight != 5 {
		t.Errorf("frame %+v", f)
	}
	if !strings.Contains(f.Load, "fixed rate 100 req/s") || !strings.Contains(f.Load, "10 s measured") {
		t.Errorf("load %q", f.Load)
	}
	cfg.Executor, cfg.Workers = models.ExecutorClosed, 8
	f = runFrame(cfg, v, 5)
	if f.OpenModel || f.Service != f.Corrected || f.MaxInFlight != 8 {
		t.Errorf("closed frame must show one latency: %+v", f)
	}
}

func TestVsLiveDashboard(t *testing.T) {
	a1, b1 := target(t), target(t)
	a, out, errb, _ := ttyApp(t, true, true, nil)
	code := a.Main([]string{"vs", a1.URL, b1.URL, "--allow-private", "-c", "2", "--rounds", "3", "--round", "1s", "--label-a", "old", "--label-b", "new"})
	if code != ExitOK {
		t.Fatalf("exit %d\n%s\n%s", code, out, errb)
	}
	e := errb.String()
	for _, want := range []string{"brench vs", "● round", "median of", "old", "new", "B/A", "\x1b[?25h"} {
		if !strings.Contains(e, want) {
			t.Errorf("vs dashboard missing %q", want)
		}
	}
	if strings.Contains(e, "  round 1/2  ") {
		t.Error("plain round lines printed while the dashboard was on")
	}
	if !strings.Contains(out.String(), "old") {
		t.Errorf("final vs report missing:\n%s", out)
	}
}

func TestLLMLiveDashboard(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, s := range []string{"a", "b", "c"} {
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", s)
			w.(http.Flusher).Flush()
			time.Sleep(20 * time.Millisecond)
		}
		fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":3}}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()
	a, out, errb, _ := ttyApp(t, true, true, nil)
	code := a.Main([]string{"llm", "--base-url", srv.URL + "/v1", "--model", "m", "--allow-private", "-c", "1,2", "-n", "8"})
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	e := errb.String()
	for _, want := range []string{"brench llm", "● level", "TTFT p50", "tok/s by level", "\x1b[?25h"} {
		if !strings.Contains(e, want) {
			t.Errorf("llm dashboard missing %q", want)
		}
	}
	if strings.Contains(e, "requests done") {
		t.Error("plain progress printed while the dashboard was on")
	}
	if out.Len() == 0 {
		t.Error("no final report")
	}
}

func TestLLMDashboardLevels(t *testing.T) {
	d := &llmDashboard{cfg: models.LLMConfig{Model: "m", Concurrency: []int{1, 4}, RequestsPerLevel: 2}, levels: make([]llmAcc, 2), started: time.Now().Add(-2 * time.Second)}
	d.levels[0].state, d.levels[0].start, d.levels[1].state = "running", d.started, "queued"
	d.observe(0, llm.Sample{OK: true, TTFT: 100 * time.Millisecond, OutputTokens: 50})
	d.observe(0, llm.Sample{OK: false})
	f := d.frame(time.Now())
	if l := f.Levels[0]; l.State != "running" || l.Done != 2 || l.Failed != 1 || l.TTFTP50 < 99 || l.TTFTP50 > 101 || l.TokPerSec < 20 || l.TokPerSec > 30 {
		t.Errorf("level 0 %+v", l)
	}
	if f.Levels[1].State != "queued" {
		t.Errorf("level 1 %+v", f.Levels[1])
	}
	d.observe(1, llm.Sample{OK: true, TTFT: 200 * time.Millisecond, OutputTokens: 10})
	f = d.frame(time.Now())
	if f.Levels[0].State != "done" || f.Levels[1].State != "running" || f.Levels[1].Done != 1 {
		t.Errorf("after level 1 started: %+v", f.Levels)
	}
}

func TestRateMeter(t *testing.T) {
	var m rateMeter
	t0 := time.Now()
	if _, ok := m.add(t0, 0); ok {
		t.Fatal("rate with no history")
	}
	for i := 1; i <= 20; i++ { // 100 requests every 125 ms = 800 req/s
		r, ok := m.add(t0.Add(time.Duration(i)*125*time.Millisecond), int64(i*100))
		if i >= 4 && (!ok || r < 790 || r > 810) {
			t.Fatalf("tick %d: rate %v ok %v", i, r, ok)
		}
	}
	if len(m.pts) > 10 {
		t.Errorf("kept %d points, want about one second", len(m.pts))
	}
}

func TestRunFrameCarriesStream(t *testing.T) {
	cfg := models.TestConfig{Protocol: models.ProtocolGRPC, URL: "127.0.0.1:1", Executor: models.ExecutorClosed, Workers: 2, DurationSeconds: 5}
	st := &models.StreamStats{Kind: models.GRPCServerStream, Streams: 3, Messages: 12}
	f := runFrame(cfg, loadtest.LiveView{Stream: st}, 1)
	if f.Stream != st {
		t.Fatalf("frame stream %+v", f.Stream)
	}
}

// A bidi --stream-rate run is sent to agents as workers only; once they
// report their resolved schedule the dashboard shows a fixed-rate run with
// each agent's target, not a closed loop with no target.
func TestDistFrameShowsResolvedStreamSchedule(t *testing.T) {
	cfg := models.TestConfig{Protocol: models.ProtocolGRPC, URL: "127.0.0.1:1", Workers: 4, DurationSeconds: 5,
		GRPC: &models.GRPCConfig{Method: "p.S/Chat", StreamRate: 10}}
	l := dist.Live{Phase: "measure", TargetRPS: 40, Agents: []dist.AgentLive{
		{Label: "agent 1", Status: "measure", RPS: 20, Target: 20},
		{Label: "agent 2", Status: "measure", RPS: 20, Target: 20},
	}}
	f := distFrame(cfg, l, time.Now())
	if !f.OpenModel || f.TargetRPS != 40 || f.MaxInFlight != 4 || !strings.Contains(f.Load, "fixed rate 40") {
		t.Fatalf("frame open %v target %v in flight %d load %q", f.OpenModel, f.TargetRPS, f.MaxInFlight, f.Load)
	}
	if out := tui.StripANSI(tui.RenderRun(f, tui.Options{Width: 80})); !strings.Contains(out, "20.0 / 20.0") {
		t.Fatalf("agent rows lack the resolved target:\n%s", out)
	}
	f = distFrame(cfg, dist.Live{Phase: "measure"}, time.Now())
	if f.OpenModel {
		t.Fatal("before the agents report a schedule the run is closed-loop")
	}
}

// `--agents` streaming runs show the same stream rows as a single-process
// run, from the agents' merged stream counters.
func TestDistFrameShowsStreamRows(t *testing.T) {
	cfg := models.TestConfig{Protocol: models.ProtocolGRPC, URL: "127.0.0.1:1", Workers: 4, DurationSeconds: 5,
		GRPC: &models.GRPCConfig{Method: "p.S/Stream"}}
	gap := &models.LatencyStats{Count: 40, P50: 5.1, P99: 6.2, P999: 6.9}
	l := dist.Live{Phase: "measure", Requests: 20,
		Stream: &models.StreamStats{Kind: models.GRPCServerStream, Streams: 20, Messages: 60, MessagesPerSecond: 30, FirstMessage: gap, Gap: gap},
		Agents: []dist.AgentLive{{Label: "agent 1", Status: "measure"}, {Label: "agent 2", Status: "measure"}}}
	f := distFrame(cfg, l, time.Now())
	if f.Stream != l.Stream || f.Words.Mode != models.GRPCServerStream {
		t.Fatalf("frame stream %+v words %+v", f.Stream, f.Words)
	}
	out := tui.StripANSI(tui.RenderRun(f, tui.Options{Width: 100}))
	for _, want := range []string{"streams", "messages", "msg/s", "first msg", "gap", "calls/s"} {
		if !strings.Contains(out, want) {
			t.Fatalf("dist dashboard lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "req/s") {
		t.Fatalf("gRPC agent table says req/s:\n%s", out)
	}
	if f = distFrame(cfg, dist.Live{Phase: "measure"}, time.Now()); f.Stream != nil {
		t.Fatal("no stream counters, no stream rows")
	}
}

// The distributed dashboard's target follows the agents' live target, which
// follows --ramp: 1 s into a 4 s ramp to 100/s two agents ask for 25/s, and
// the frame must not show 100/s (a ramping run "falling behind").
func TestDistFrameTargetFollowsRamp(t *testing.T) {
	cfg := models.TestConfig{URL: "http://127.0.0.1:1/", Method: "GET", Workers: 10, DurationSeconds: 10,
		Executor: models.ExecutorConstantRate, RequestsPerSecond: 100, RampUpSeconds: 4, MaxInFlight: 100}
	start := time.Now().Add(-time.Second)
	l := dist.Live{Phase: "measure", StartAt: start, TargetRPS: 25, RPS: 24, Agents: []dist.AgentLive{
		{Label: "agent 1", Status: "measure", RPS: 12, Target: 12.5},
		{Label: "agent 2", Status: "measure", RPS: 12, Target: 12.5},
	}}
	if f := distFrame(cfg, l, time.Now()); f.TargetRPS != 25 {
		t.Fatalf("target %v 1 s into the ramp, want 25 (the agents' live target)", f.TargetRPS)
	}
	l.TargetRPS = 0
	if f := distFrame(cfg, l, time.Now()); f.TargetRPS != 0 {
		t.Fatalf("target %v at the start of a ramp, want none shown", f.TargetRPS)
	}
	cfg.RampUpSeconds = 0
	if f := distFrame(cfg, dist.Live{Phase: "starting"}, time.Now()); f.TargetRPS != 100 {
		t.Fatalf("target %v before the agents report, want the configured 100", f.TargetRPS)
	}
}
