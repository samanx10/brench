package insights

import (
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestShortRunSec(t *testing.T) {
	for d, want := range map[float64]string{0.004: "0.01 s", 0.013: "0.01 s", 0.5: "0.50 s", 0.996: "1 s", 2.34: "2.3 s", 9: "9 s"} {
		if got := shortRunSec(d); got != want {
			t.Errorf("shortRunSec(%v) = %q, want %q", d, got, want)
		}
	}
}

// The audit case: 20 req/s against a 1 ms endpoint, a 1.3 ms gap from timer
// lateness. That is not queueing, and lowering the rate would not help.
func TestJitterIsNotQueueing(t *testing.T) {
	r := openRun()
	r.Test.Config.RequestsPerSecond, r.TargetRPS, r.Throughput = 20, 20, 20
	r.Latency.P99, r.ServiceTime.P99 = 3.21, 1.88
	r.Omission.CorrectedP99Ms, r.Omission.ServiceP99Ms, r.Omission.MaxQueueDelayMs = 3.21, 1.88, 1.4
	rep := Analyze(r)
	mustFind(t, rep, "timer-jitter", Info, "Timer jitter: p99 3.21 ms from the schedule vs 1.88 ms service time")
	mustNot(t, rep, "queueing", "client-bottleneck")

	// The engine saw no backlog: never queueing, whatever the longest wait.
	r.Omission.MaxQueueDelayMs = 50
	r.Omission.Verdict = "p99 ... but " + "no request had to wait for a free sender" + ": the gap ..."
	mustNot(t, Analyze(r), "queueing")

	for _, tc := range []struct {
		delay, gap, rate float64
		verdict          string
		dropped          int64
		want             bool
	}{
		{1.4, 1.33, 20, "", 0, false}, // jitter: under a tenth of the 50 ms interval
		{30, 40, 20, "", 0, true},     // a real wait
		{1.5, 2, 1000, "", 0, false},  // under the 2 ms floor
		{3, 4, 1000, "", 0, true},     // over it, explains the gap
		{3, 40, 1000, "", 0, false},   // explains under half of the gap
		{0, 40, 1000, "", 5, true},    // drops always mean queueing
		{300, 400, 1000, "x " + "no request had to wait for a free sender", 0, false},
	} {
		om := &models.OmissionReport{MaxQueueDelayMs: tc.delay, DroppedIterations: tc.dropped, Verdict: tc.verdict}
		if got := Queued(om, tc.gap, tc.rate); got != tc.want {
			t.Errorf("Queued(delay %v, gap %v, rate %v) = %v, want %v", tc.delay, tc.gap, tc.rate, got, tc.want)
		}
	}
}

func TestLogsMomentOnlyForClusteredFailures(t *testing.T) {
	r := openRun()
	r.Metrics.FailedRequests = 3000
	r.StatusCodes = map[int]int64{200: 27000, 500: 3000}
	ok := false
	r.Samples = []models.Sample{{T: 0.1, Status: 500, OK: &ok}}
	for i := range r.Intervals {
		r.Intervals[i].Failed = 100 // 10% in every second: a flaky endpoint
	}
	f := mustFind(t, Analyze(r), "errors", Critical)
	if strings.Contains(f.Next, "around 0.1 s") {
		t.Fatalf("spread failures got a moment: %s", f.Next)
	}
	for i := range r.Intervals {
		r.Intervals[i].Failed = 0
	}
	for i := 10; i < 13; i++ {
		r.Intervals[i].Failed = 1000
	}
	r.Samples[0].T = 10.2
	if f := mustFind(t, Analyze(r), "errors", Critical); !strings.Contains(f.Next, "around 10.2 s") {
		t.Fatalf("clustered failures lost the moment: %s", f.Next)
	}
}

func TestSubMillisecondTailIsNotAStall(t *testing.T) {
	r := openRun()
	r.ServiceTime.P50, r.ServiceTime.P99 = 0.321, 11.2
	r.Latency.P99 = 11.3
	r.Phases.TTFB.P99 = 11
	rep := Analyze(r)
	mustFind(t, rep, "tail", Info, "Slow tail")
	mustNot(t, rep, "stall")
}

func TestShortRunAfterRequestCountSuggestsMoreRequests(t *testing.T) {
	r := models.FinalResult{DurationSec: 0.4, Throughput: 100, Test: models.Test{Status: models.StatusCompleted, Config: models.TestConfig{DurationSeconds: 3600}}}
	r.Metrics.TotalRequests, r.Metrics.SuccessfulRequests = 40, 40
	fs := ruleShortRun(newCtx(r, Extra{}))
	if len(fs) != 1 || !strings.Contains(fs[0].Next, "larger -n") {
		t.Fatalf("count run: %+v", fs)
	}
	r.Test.Config.DurationSeconds = 1
	r.DurationSec = 1
	if fs := ruleShortRun(newCtx(r, Extra{})); len(fs) != 1 || strings.Contains(fs[0].Next, "-n") {
		t.Fatalf("timed run: %+v", fs)
	}
}
