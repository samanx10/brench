package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/protowords"
)

func TestRenderRunGolden(t *testing.T) {
	frames := map[string]RunFrame{"stall": stallFrame(), "closed": closedFrame(), "warmup": warmupFrame(), "dist": distFrame(), "connecting": connectingFrame(), "stream": streamFrame(), "behind": behindFrame(), "failing": failingFrame()}
	for name, f := range frames {
		for _, w := range []int{60, 80, 120} {
			for _, color := range []bool{false, true} {
				suffix := "plain"
				if color {
					suffix = "color"
				}
				file := fmt.Sprintf("run-%s-%d.%s.txt", name, w, suffix)
				got := RenderRun(f, Options{Width: w, Color: color})
				checkWidth(t, file, got, w)
				if !color && strings.Contains(got, "\x1b") {
					t.Errorf("%s: escape code in plain frame", file)
				}
				if color && StripANSI(got) != RenderRun(f, Options{Width: w}) {
					t.Errorf("%s: colour changes the text, not only its style", file)
				}
				golden(t, file, got+"\n")
			}
		}
	}
}

func TestRenderRunContent(t *testing.T) {
	got := squash(RenderRun(stallFrame(), Options{Width: 80}))
	for _, want := range []string{
		"● live", "62%", "6s / 10s", "4s left",
		"1,000 req/s · target 1,000", "in flight 10 / 10", "backlog 212 waiting",
		"corrected", "0.412 ms", "482 ms", "499 ms", "service", "0.909 ms",
		"queueing adds 481 ms to p99",
		"p99 /s", "req /s", "spread", "errors none",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("frame missing %q\n%s", want, got)
		}
	}
	closed := squash(RenderRun(closedFrame(), Options{Width: 80}))
	for _, want := range []string{"closed loop: queueing is hidden", "connection reset 250", "HTTP 503 1,000", "timeout 40", "1,290 (0.3%)"} {
		if !strings.Contains(closed, want) {
			t.Errorf("closed frame missing %q\n%s", want, closed)
		}
	}
	if strings.Contains(closed, "backlog") || strings.Contains(closed, "corrected") {
		t.Errorf("closed-loop frame must not claim corrected latency or a backlog\n%s", closed)
	}
}

func TestRenderRunAgents(t *testing.T) {
	for _, w := range []int{60, 80, 120} {
		got := squash(RenderRun(distFrame(), Options{Width: w}))
		for _, want := range []string{"agents status req/s errors", "agent 1", "measure 500 / 500", "agent 2", "498 / 500 7", "-312.6 ms", "agent 3", "failed agent refused the config", "2 of 3 agents running", "exact over all agents"} {
			if !strings.Contains(got, want) {
				t.Errorf("width %d: dist frame missing %q\n%s", w, want, got)
			}
		}
		if w == 120 && (!strings.Contains(got, "127.0.0.1:18311") || !strings.Contains(got, "482 ms")) {
			t.Errorf("wide dist frame should show addresses and per-agent p99\n%s", got)
		}
	}
	got := RenderRun(connectingFrame(), Options{Width: 80})
	if !strings.Contains(got, "● connecting") || !strings.Contains(got, "connecting to agents") {
		t.Errorf("connecting frame:\n%s", got)
	}
	// The skewed clock is drawn as a warning in colour.
	if c := RenderRun(distFrame(), Options{Width: 80, Color: true}); !strings.Contains(c, "\x1b[33m-312.6 ms") {
		t.Errorf("skewed clock not highlighted")
	}
}

func TestRenderRunHeightAndNarrow(t *testing.T) {
	got := RenderRun(stallFrame(), Options{Width: 30, Height: 10})
	if n := strings.Count(got, "\n") + 1; n != 9 {
		t.Errorf("frame has %d lines, want 9 (Height-1)", n)
	}
	checkWidth(t, "narrow", got, MinWidth)
	wide := RenderRun(stallFrame(), Options{Width: 400})
	checkWidth(t, "wide", wide, MaxWidth)
}

func TestRenderRunStoppingAndDone(t *testing.T) {
	f := stallFrame()
	f.Stopping = true
	if got := RenderRun(f, Options{}); !strings.Contains(got, "● stopping") || !strings.Contains(got, "Ctrl-C again") {
		t.Errorf("stopping frame:\n%s", got)
	}
	f.Done = true
	if got := RenderRun(f, Options{}); !strings.Contains(got, "■ done") {
		t.Errorf("done frame:\n%s", got)
	}
}

// squash collapses runs of spaces so content checks do not depend on column padding.
func squash(s string) string {
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	return s
}

// After a stall a constant-rate run completes its backlog faster than the
// target. The readout must not present that as a send rate above the target.
func TestRateReadoutAfterStall(t *testing.T) {
	p := pen{}
	for _, c := range []struct {
		f           RunFrame
		label, want string
	}{
		{RunFrame{OpenModel: true, TargetRPS: 1000, CurrentRPS: 1267}, "completed", "1,267 req/s · target 1,000 catching up"},
		{RunFrame{OpenModel: true, TargetRPS: 1000, CurrentRPS: 1000}, "completed", "1,000 req/s · target 1,000"},
		{RunFrame{OpenModel: true, TargetRPS: 1000, CurrentRPS: 400}, "completed", "400.0 req/s · target 1,000"},
		{RunFrame{OpenModel: true, TargetRPS: 1000, CurrentRPS: 1267, Phase: "warmup"}, "completed", "- req/s · target 1,000"},
		{RunFrame{CurrentRPS: 1267}, "rate", "1,267 req/s"},
	} {
		label, got := rateReadout(c.f, p)
		if label != c.label || got != c.want {
			t.Errorf("rateReadout(%+v) = %q %q, want %q %q", c.f, label, got, c.label, c.want)
		}
		if strings.Contains(got, " / ") {
			t.Errorf("readout %q reads as completed/target", got)
		}
	}
}

func TestRenderRunStreamRows(t *testing.T) {
	for _, w := range []int{60, 80, 120} {
		got := squash(RenderRun(streamFrame(), Options{Width: w}))
		for _, want := range []string{"streams 3,620", "messages 72,400 received", "msg/s 24,180", "first msg", "0.420 ms", "1.90 ms", "gap", "0.280 ms", "0.810 ms"} {
			if !strings.Contains(got, want) {
				t.Errorf("width %d: frame missing %q\n%s", w, want, got)
			}
		}
		if strings.Contains(got, "after close") {
			t.Errorf("server streaming has no half-close row\n%s", got)
		}
	}
	f := streamFrame()
	f.Stream = &models.StreamStats{Kind: models.GRPCClientStream, Streams: 40, Messages: 400, MessagesPerSecond: 80,
		AfterClose: &models.LatencyStats{Count: 40, P50: 1.5, P99: 2.5, P999: 2.5}}
	f.StreamRate = 0
	got := squash(RenderRun(f, Options{Width: 80}))
	for _, want := range []string{"messages 400 sent", "msg/s 80", "after close", "half-close to the reply"} {
		if !strings.Contains(got, want) {
			t.Errorf("client-streaming frame missing %q\n%s", want, got)
		}
	}
	if strings.Contains(squash(RenderRun(closedFrame(), Options{Width: 80})), "msg/s") {
		t.Error("a frame without a stream must not show stream rows")
	}
}

// WebSocket and gRPC frames use the protocol's words in the rate cell, the
// closed-loop latency hint and the per-second rows, not HTTP's.
func TestRunFrameSpeaksTheProtocol(t *testing.T) {
	cases := []struct {
		cfg  models.TestConfig
		want []string
	}{
		{models.TestConfig{Protocol: models.ProtocolWebSocket}, []string{"98,400 msg/s", "message sent to reply", "messages 376,400", "peak 141,800 msg/s"}},
		{models.TestConfig{Protocol: models.ProtocolWebSocket, WebSocket: &models.WebSocketConfig{Mode: models.WSModeSubscribe}}, []string{"98,400 msg/s", "gap since the previous message"}},
		{models.TestConfig{Protocol: models.ProtocolGRPC}, []string{"98,400 calls/s", "call sent to reply", "calls 376,400"}},
	}
	for _, c := range cases {
		f := closedFrame()
		f.Words = protowords.Of(c.cfg, nil, nil)
		got := squash(RenderRun(f, Options{Width: 120}))
		for _, w := range c.want {
			if !strings.Contains(got, squash(w)) {
				t.Errorf("%s: frame lacks %q:\n%s", f.Words.Label, w, got)
			}
		}
		for _, bad := range []string{"req/s", "req /s", "request sent to response", "requests"} {
			if strings.Contains(got, bad) {
				t.Errorf("%s: frame says %q", f.Words.Label, bad)
			}
		}
	}
	// bidi on a fixed schedule: open-model rows count round trips
	f := closedFrame()
	f.OpenModel, f.TargetRPS, f.Backlog = true, 1000, 12
	f.Words = protowords.Of(models.TestConfig{Protocol: models.ProtocolGRPC}, nil, &models.StreamStats{Kind: models.GRPCBidi})
	got := squash(RenderRun(f, Options{Width: 120}))
	if !strings.Contains(got, "round trips/s") || strings.Contains(got, "req/s") {
		t.Errorf("bidi frame:\n%s", got)
	}
}

func TestRunFrameLiveHint(t *testing.T) {
	for _, c := range []struct {
		name string
		f    RunFrame
		want string
	}{
		{"behind", behindFrame(), "▲ below target: 398 of 2,000 req/s for 2 s"},
		{"failing", failingFrame(), "▲ errors rising: 31% failed in the last second (mostly HTTP 503)"},
	} {
		for _, w := range []int{60, 80, 120} {
			got := RenderRun(c.f, Options{Width: w})
			lines := strings.Split(got, "\n")
			last := strings.TrimSpace(lines[len(lines)-1])
			if !strings.HasPrefix(last, "▲") {
				t.Errorf("%s at %d: hint not on the last line: %q", c.name, w, last)
			}
			if w == 120 && !strings.Contains(last, c.want) {
				t.Errorf("%s: last line %q, want %q", c.name, last, c.want)
			}
			// same height as the frame without a hint: the hint replaces the footer
			quiet := c.f
			quiet.Intervals = nil
			if a, b := len(lines), len(strings.Split(RenderRun(quiet, Options{Width: w}), "\n")); a > b+5 {
				t.Errorf("%s: hint frame has %d lines, quiet frame %d", c.name, a, b)
			}
		}
		// no hint once the run is done or stopping
		done := c.f
		done.Done = true
		if strings.Contains(RenderRun(done, Options{Width: 120}), "▲ below") || strings.Contains(RenderRun(done, Options{Width: 120}), "▲ errors") {
			t.Errorf("%s: hint shown on a finished frame", c.name)
		}
	}
	// the stall frame (target reached, no errors) has no hint
	if got := RenderRun(stallFrame(), Options{Width: 80}); strings.Contains(got, "▲ below") || strings.Contains(got, "▲ errors") || strings.Contains(got, "▲ latency") {
		t.Errorf("stall frame shows a hint:\n%s", got)
	}
}

// Response checks and test data so far get one line above the errors (in a
// distributed run they arrive live from agents with livechecks1); a run
// without either keeps its frame unchanged.
func TestRenderRunChecksLine(t *testing.T) {
	f := distFrame()
	f.Checks = []models.CheckStat{{Name: "status is 200", Passes: 1990, Fails: 10}, {Step: "login", Name: "json token exists", Passes: 500}}
	f.Data = []models.DataReport{{Source: "users.csv", Mode: models.DataSequential, Rows: 500, Used: 120}}
	f.ChecksPartial = true
	for _, w := range []int{60, 80, 120} {
		lines := strings.Split(RenderRun(f, Options{Width: w}), "\n")
		var line string
		for i, l := range lines {
			if strings.HasPrefix(strings.TrimSpace(l), "checks") {
				line = l
				if i+1 >= len(lines) || !strings.HasPrefix(strings.TrimSpace(lines[i+1]), "errors") {
					t.Errorf("width %d: checks line not above the errors", w)
				}
			}
			if n := len([]rune(l)); n > w {
				t.Errorf("width %d: line of %d columns: %q", w, n, l)
			}
		}
		if !strings.Contains(line, "99.6% passed · 10 of 2,500 failed") {
			t.Errorf("width %d: checks line %q", w, line)
		}
		if w == 120 && (!strings.Contains(line, "failing: status is 200 · data users.csv 120 of 500 rows used · some agent")) {
			t.Errorf("wide checks line %q", line)
		}
	}
	f.Checks = []models.CheckStat{{Name: "ok", Passes: 3}}
	f.Data, f.ChecksPartial = []models.DataReport{{Source: "u.csv", Exhausted: true}}, false
	if got := RenderRun(f, Options{Width: 100}); !strings.Contains(got, "checks  all 3 passed · data u.csv ran out") {
		t.Errorf("all passed:\n%s", got)
	}
	f.Checks = []models.CheckStat{{Name: "ok", Passes: 999999, Fails: 1}}
	if got := RenderRun(f, Options{Width: 100}); !strings.Contains(got, "99.9% passed") {
		t.Errorf("a failure must not round up to 100%%:\n%s", got)
	}
	if strings.Contains(RenderRun(distFrame(), Options{Width: 100}), "checks  ") {
		t.Error("a run without checks got a checks line")
	}
}
