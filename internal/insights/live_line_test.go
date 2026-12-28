package insights

import (
	"testing"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/protowords"
)

func TestLiveStatus(t *testing.T) {
	if got := LiveStatus(Live{OpenModel: true, TargetRPS: 1000}); got != (LiveLine{}) {
		t.Errorf("no window yet: %+v", got)
	}
	steady := windows(3, func(int) models.IntervalStat { return models.IntervalStat{Requests: 1000, RPS: 1000, P50Ms: 1} })
	cases := []struct {
		name string
		l    Live
		want LiveLine
	}{
		{"planned", Live{Intervals: steady, OpenModel: true, TargetRPS: 1000, Total: 3000, P99Ms: 12.04},
			LiveLine{"planned", ToneOK, "Running at 1,000 req/s as planned; 99% of requests under 12.04 ms; no errors so far"}},
		{"planned with a few errors", Live{Intervals: steady, OpenModel: true, TargetRPS: 1000, Total: 3000, Failed: 3, P99Ms: 12},
			LiveLine{"planned", ToneInfo, "Running at 1,000 req/s as planned; 99% of requests under 12.00 ms; 0.1% failed so far"}},
		{"one slow window is not behind yet", Live{Intervals: append(steady[:2:2], models.IntervalStat{T: 3, Requests: 640, RPS: 640}), OpenModel: true, TargetRPS: 1000, Total: 2640, P99Ms: 3},
			LiveLine{"below", ToneInfo, "Running at 640 of 1,000 req/s; 99% of requests under 3.000 ms; no errors so far"}},
		{"behind", Live{Intervals: windows(3, func(int) models.IntervalStat { return models.IntervalStat{Requests: 640, RPS: 640, P50Ms: 1} }), OpenModel: true, TargetRPS: 1000},
			LiveLine{"rate", ToneWarn, "Below target: 640 of 1,000 req/s for 2 s; target or --max-in-flight too slow"}},
		{"failing", Live{Intervals: windows(2, func(int) models.IntervalStat { return models.IntervalStat{Requests: 100, RPS: 100, Failed: 50} }), StatusCodes: map[int]int64{503: 100}},
			LiveLine{"errors", ToneBad, "Requests failing: 50% failed in the last second (mostly HTTP 503)"}},
		{"closed loop, few requests: no percentile claim", Live{Intervals: steady[:1], Total: 40, P99Ms: 2},
			LiveLine{"running", ToneInfo, "Running at 1,000 req/s; no errors so far"}},
		{"gRPC words", Live{Intervals: steady, Total: 3000, P99Ms: 0.5, Words: protowords.Of(models.TestConfig{Protocol: models.ProtocolGRPC}, nil, nil)},
			LiveLine{"running", ToneInfo, "Running at 1,000 calls/s; 99% of calls under 0.500 ms; no errors so far"}},
		{"subscribe gaps", Live{Intervals: steady, Total: 3000, P99Ms: 20, Words: protowords.Of(models.TestConfig{Protocol: models.ProtocolWebSocket, WebSocket: &models.WebSocketConfig{Mode: models.WSModeSubscribe}}, nil, nil)},
			LiveLine{"running", ToneInfo, "Running at 1,000 msg/s; 99% of gaps under 20.00 ms; no errors so far"}},
		{"backlog: windows read the target, completions do not", Live{Intervals: steady, OpenModel: true, TargetRPS: 1000, Total: 3000, P99Ms: 4000, Completed: 93, Lag: 5},
			LiveLine{"behind", ToneWarn, "Falling behind: 93.0 of 1,000 req/s completed and the backlog is growing; the target may be saturated"}},
		{"catching up after a stall is not as planned yet", Live{Intervals: steady, OpenModel: true, TargetRPS: 1000, Total: 3000, P99Ms: 40, Completed: 1400, Lag: 4},
			LiveLine{"catchup", ToneInfo, "Catching up: 1,400 req/s against a target of 1,000 while a backlog clears; 99% of requests under 40.00 ms; no errors so far"}},
		{"completions shown when known", Live{Intervals: steady, OpenModel: true, TargetRPS: 1000, Total: 3000, P99Ms: 2, Completed: 990, Lag: 1.5},
			LiveLine{"planned", ToneOK, "Running at 990 req/s as planned; 99% of requests under 2.000 ms; no errors so far"}},
		{"errors beat the backlog", Live{Intervals: windows(2, func(int) models.IntervalStat { return models.IntervalStat{Requests: 100, RPS: 100, Failed: 50} }), OpenModel: true, TargetRPS: 1000, Completed: 10, Lag: 9},
			LiveLine{"errors", ToneBad, "Requests failing: 50% failed in the last second"}},
		{"paused by a live control: no target to miss", Live{Intervals: append(steady[:2:2], models.IntervalStat{T: 3, Requests: 8, RPS: 8}), OpenModel: true, Total: 2008, P99Ms: 3, Completed: 8, Paused: true},
			LiveLine{"paused", ToneInfo, "Paused: nothing is sent until you resume; no errors so far"}},
	}
	for _, c := range cases {
		if got := LiveStatus(c.l); got != c.want {
			t.Errorf("%s:\n got %+v\nwant %+v", c.name, got, c.want)
		}
	}
	// LiveHint is unchanged by the refactor and agrees with LiveStatus on problems.
	if h := LiveHint(cases[3].l); capFirst(h) != cases[3].want.Text {
		t.Errorf("LiveHint %q vs LiveStatus %q", h, cases[3].want.Text)
	}
}
