package insights

import (
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/stats"
)

func withTail(r models.FinalResult, tail, typ models.PhaseShare) models.FinalResult {
	ph := *r.Phases
	ph.Tail = &models.TailCause{FromMs: tail.LatencyMs * 0.8, Tail: tail, Typical: typ}
	r.Phases = &ph
	return r
}

func TestTailCause(t *testing.T) {
	typ := models.PhaseShare{Requests: 6000, LatencyMs: 1, TTFBMs: 0.8, TransferMs: 0.1, OtherMs: 0.1}
	cases := []struct {
		name string
		tail models.PhaseShare
		want []string
	}{
		{"server wait", models.PhaseShare{Requests: 300, Failed: 2, LatencyMs: 41, TTFBMs: 40.8, TransferMs: 0.1, OtherMs: 0.1},
			[]string{"Where the p99 went: server wait, 100% of the slowest 1%'s extra 40.0 ms", "The slowest 300 requests (32.8 ms and up) averaged 41.0 ms, typical ones (p40-p60) 1.00 ms",
				"server wait (time to first byte) +40.0 ms", "2 of the slowest failed", "profile or trace it"}},
		{"queue", models.PhaseShare{Requests: 300, LatencyMs: 21, QueueMs: 15, TTFBMs: 5.8, TransferMs: 0.1, OtherMs: 0.1},
			[]string{"Where the p99 went: queued before sending, 75% of the slowest 1%'s extra 20.0 ms", "waiting to be sent (queued behind the schedule) +15.0 ms",
				"server wait (time to first byte) +5.00 ms", "--rate 800", "brench find"}},
		{"connections", models.PhaseShare{Requests: 300, NewConns: 300, LatencyMs: 11, DNSMs: 1, ConnectMs: 4, TLSMs: 5, TTFBMs: 0.8, TransferMs: 0.1, OtherMs: 0.1},
			[]string{"new connections, 100%", "new connections (DNS, connect, TLS) +10.0 ms", "100% of the slowest opened a new connection, 0% of typical ones", "--warmup 5s"}},
		{"transfer", models.PhaseShare{Requests: 300, LatencyMs: 6, TTFBMs: 0.8, TransferMs: 5.1, OtherMs: 0.1}, []string{"reading the body", "Reading the body was slow"}},
		{"other", models.PhaseShare{Requests: 300, LatencyMs: 6, TTFBMs: 0.8, TransferMs: 0.1, OtherMs: 5.1}, []string{"before the request was written", "--max-conns"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mustFind(t, Analyze(withTail(openRun(), tc.tail, typ)), "tail-cause", Info, tc.want...)
		})
	}
	busy := withTail(openRun(), cases[0].tail, typ)
	busy.Environment = &models.Environment{ClientCPUPct: 79}
	mustFind(t, Analyze(busy), "tail-cause", Info, "brench used 79% of its CPU, so part of that may be brench reading the response late")
	// The slowest close to typical: nothing to explain.
	near := models.PhaseShare{Requests: 300, LatencyMs: 1.3, TTFBMs: 1.1, TransferMs: 0.1, OtherMs: 0.1}
	mustNot(t, Analyze(withTail(openRun(), near, typ)), "tail-cause")
	// No tail reading (older result): no finding.
	mustNot(t, Analyze(openRun()), "tail-cause")
	if got := TailCause(withTail(openRun(), cases[0].tail, typ)); got != "Where the p99 went: server wait, 100% of the slowest 1%'s extra 40.0 ms" {
		t.Errorf("TailCause = %q", got)
	}
}

func TestLittlesLawClosed(t *testing.T) {
	r := closedRun()
	r.Test.Config.Workers = 64
	r.Environment = &models.Environment{ClientCPUPct: 97}
	mustFind(t, Analyze(r), "littles-law", Warning, "Workers waited on the target only 31% of the time: brench set the pace",
		"18,000 req/s x 1.10 ms = 19.8 on average, but 64 workers ran", "brench used 97%", "--rate 12000")
	if rep := Analyze(r); rep.Trust != TrustMedium {
		t.Errorf("trust %v, want medium", rep.Trust)
	}

	// Busy workers: consistent.
	mustNot(t, Analyze(closedRun()), "littles-law")
	// A capped closed loop, think time and worker stages pace the workers on purpose.
	capped := closedRun()
	capped.Test.Config.Workers, capped.Test.Config.RequestsPerSecond = 64, 18000
	mustNot(t, Analyze(capped), "littles-law")
	think := closedRun()
	think.Test.Config.Workers = 64
	think.Test.Config.Scenario = &models.Scenario{Steps: []models.Step{{Method: "GET", URL: "http://x/", ThinkTimeMs: 100}}}
	mustNot(t, Analyze(think), "littles-law")
	staged := closedRun()
	staged.Test.Config.Workers = 64
	staged.Test.Config.Stages = []models.Stage{{DurationSeconds: 30, Workers: 64}}
	mustNot(t, Analyze(staged), "littles-law")

	// A ramp that reaches into the measured window starts the workers one
	// by one: 40 workers over the whole 30 s run about 20.5 on average, and
	// 19.8 in flight keeps those busy. Counting all 40 read as "brench set
	// the pace" on an idle client.
	ramped := closedRun()
	ramped.Test.Config.Workers, ramped.Test.Config.RampUpSeconds = 40, 30
	mustNot(t, Analyze(ramped), "littles-law")
	// The last 15 s of a 45 s ramp in the window: 43 workers run from the
	// start, the other 21 join during the first half: about 59 on average.
	half := closedRun()
	half.Test.Config.Workers, half.Test.Config.RampUpSeconds, half.Test.Config.WarmupSeconds = 64, 45, 30
	mustFind(t, Analyze(half), "littles-law", Warning, "only 34% of the time", "but 59 workers ran on average (--ramp)")
	// Live controls changed the workers: no single count to hold it to.
	controlled := closedRun()
	controlled.Test.Config.Workers = 64
	controlled.Segments = []models.LoadSegment{{Label: "workers 64", Windows: 10}, {Label: "workers 20", Windows: 19}}
	mustNot(t, Analyze(controlled), "littles-law")
}

func TestLittlesLawOpen(t *testing.T) {
	r := openRun()
	st := *r.ServiceTime
	st.Avg = 90
	r.ServiceTime = &st
	mustFind(t, Analyze(r), "littles-law", Info, "Close to the in-flight cap: about 90 of 100 requests in flight", "1,000 req/s x 90.0 ms = 90", "--max-in-flight 180")
	// Dropped requests are the rate-missed finding's to explain.
	r.Metrics.DroppedIterations = 5
	mustNot(t, Analyze(r), "littles-law")
	mustNot(t, Analyze(openRun()), "littles-law")
}

// stagedRun is a closed run whose worker stages step 1..12 with
// throughput from a USL curve (or from rps).
func stagedRun(rps func(n float64) float64) models.FinalResult {
	r := closedRun()
	r.Test.Config.Workers = 12
	r.Test.Config.Stages = []models.Stage{{DurationSeconds: 24, Workers: 12}}
	r.Intervals = nil
	for i := range 24 {
		n := float64(i/2 + 1)
		x := rps(n)
		r.Intervals = append(r.Intervals, models.IntervalStat{T: float64(i + 1), Requests: int64(x), OK: int64(x), RPS: x, P50Ms: 1, P99Ms: 2, Workers: n})
	}
	return r
}

func TestCapacityModel(t *testing.T) {
	peak := stats.USL{Lambda: 1000, Sigma: 0.05, Kappa: 0.02}
	f := mustFind(t, Analyze(stagedRun(peak.Throughput)), "capacity", Info, "Capacity model: throughput peaks near 7 in flight at about",
		"Universal Scalability Law fit over 12 load levels (R² 1.00)", "contention σ = 0.050", "up to 12 in flight", "Keep concurrency below about 7")
	_ = f
	// A hard knee measured well past the fitted peak, throughput flat: a
	// ceiling, not a fall-off.
	// (worker stages 1..32 against scripts/target /cap?ms=5&slots=8, measured)
	measured := [][2]float64{{1, 177}, {1, 171}, {1, 174}, {2, 348}, {2, 356}, {2, 346}, {3, 531}, {3.5, 625}, {4, 712}, {5.25, 876},
		{6.5, 981}, {7.75, 1269}, {9.88, 1451}, {12.5, 1456}, {15.13, 1453}, {19.19, 1454}, {24.5, 1458}, {29.81, 1464}}
	var pts []stats.USLPoint
	for _, m := range measured {
		pts = append(pts, stats.USLPoint{N: m[0], X: m[1]})
	}
	ceil, ok := CapacityFinding(pts, "")
	if !ok || !strings.Contains(ceil.Title, "throughput stops growing near") || !strings.Contains(ceil.Detail, "read it as a ceiling") {
		t.Fatalf("knee: %+v %v", ceil, ok)
	}
	amdahl := stats.USL{Lambda: 1000, Sigma: 0.2}
	mustFind(t, Analyze(stagedRun(amdahl.Throughput)), "capacity", Info, "Capacity model: throughput levels off toward about 5,000 req/s", "brench find")

	// Linear scaling: no contention measured, nothing to predict.
	mustNot(t, Analyze(stagedRun(func(n float64) float64 { return 1000 * n })), "capacity")
	// A poor fit is never shown.
	noise := []float64{100, 3000, 200, 2500, 50, 4000, 300, 100, 3500, 20, 2000, 900}
	mustNot(t, Analyze(stagedRun(func(n float64) float64 { return noise[int(n)-1] })), "capacity")
	// No changing load: no capacity reading.
	mustNot(t, Analyze(closedRun()), "capacity")
}

func TestCapacityFindingNext(t *testing.T) {
	peak := stats.USL{Lambda: 100, Sigma: 0.05, Kappa: 0.01}
	var pts []stats.USLPoint
	for _, n := range []float64{1, 2, 4, 6, 8, 12, 16} {
		pts = append(pts, stats.USLPoint{N: n, X: peak.Throughput(n)})
	}
	f, ok := CapacityFinding(pts, "custom next")
	if !ok || f.Next != "custom next" || f.ID != "capacity" {
		t.Fatalf("finding %+v ok %v", f, ok)
	}
	if _, ok := CapacityFinding(pts[:5], ""); ok {
		t.Fatal("a capacity finding from 5 levels")
	}
}

// A sequence scenario's --rate counts iterations, and each sends every
// step: 3 steps at 40 iterations/s are 120 req/s. Rates read from the run
// are in iterations, or a 100/s run that reached 40 would look on target
// (120 req/s) and be told to try --rate 84.
func TestRateSuggestionsCountIterations(t *testing.T) {
	r := openRun()
	r.Test.Config.RequestsPerSecond, r.TargetRPS = 100, 100
	r.Test.Config.Scenario = &models.Scenario{Mode: models.ScenarioSequence, Steps: []models.Step{
		{Name: "login", Method: "GET", URL: "http://x/l", Once: true},
		{Name: "a", Method: "GET", URL: "http://x/a"}, {Name: "b", Method: "GET", URL: "http://x/b"}, {Name: "c", Method: "GET", URL: "http://x/c"}}}
	r.Steps = []models.StepStats{{Name: "login", Requests: 4}, {Name: "a", Requests: 1200}, {Name: "b", Requests: 1200}, {Name: "c", Requests: 1200}}
	r.Metrics.TotalRequests, r.Metrics.SuccessfulRequests, r.Metrics.DroppedIterations = 3604, 3604, 1800
	r.Latency.Count, r.Throughput = 3604, 120.13
	r.Latency.P99, r.Omission.CorrectedP99Ms = 900, 900
	if got := RateThroughput(r); got < 39.9 || got > 40.1 {
		t.Fatalf("RateThroughput = %v, want 40 iterations/s", got)
	}
	mustFind(t, Analyze(r), "rate-missed", Critical, "Reached 40.0 of the 100 iterations/s target (40%)", "(--rate 35)", "1,800 scheduled iterations were dropped")
	mustFind(t, Analyze(r), "queueing", Warning, "(try --rate 27)")

	// Closed loop: the --rate it suggests is in iterations too.
	c := closedRun()
	c.Test.Config.Scenario = r.Test.Config.Scenario
	c.Steps = r.Steps
	c.Metrics.TotalRequests, c.Throughput = 3604, 120.13
	mustFind(t, Analyze(c), "closed-loop", Info, "--rate 27 (about 70% of the 40.0 iterations/s reached)")
	// A plain run is unchanged.
	if got := RateThroughput(closedRun()); got != 18000 {
		t.Fatalf("RateThroughput of a plain run = %v", got)
	}
}

// A closed-loop -c N --ramp run records no scheduled workers per second:
// the capacity model reads the requests in flight instead (every worker
// waits on its request). Before, every point had N = 0 and the model was
// never fitted on a --ramp run, whatever the data.
func TestCapacityClosedRamp(t *testing.T) {
	usl := stats.USL{Lambda: 50, Sigma: 0.08, Kappa: 0.001}
	r := closedRun()
	r.Test.Config.Workers = 24
	r.Test.Config.RampUpSeconds = 16
	r.Intervals = nil
	for i := range 18 {
		n := min(float64(i+2), 24)
		x := usl.Throughput(n)
		r.Intervals = append(r.Intervals, models.IntervalStat{T: float64(i + 1), Requests: int64(x), OK: int64(x), RPS: x, P50Ms: 20, P99Ms: 40, InFlight: int64(n)})
	}
	mustFind(t, Analyze(r), "capacity", Info, "Capacity model", "load levels")

	// Measured: -c 24 --ramp 16s -d 18s against scripts/target
	// /cap?ms=20&slots=8 on a busy shared machine: two seconds dipped (282,
	// 297 req/s), the fit stays under R² 0.95 and nothing is claimed.
	measured := [][2]float64{{2, 55}, {3, 105}, {5, 184}, {6, 237}, {8, 331}, {9, 370}, {11, 345}, {13, 282}, {14, 362}, {16, 345},
		{17, 354}, {19, 377}, {20, 354}, {21, 297}, {23, 370}, {24, 354}, {24, 336}, {24, 369}}
	r.Intervals = nil
	var pts []stats.USLPoint
	for i, m := range measured {
		r.Intervals = append(r.Intervals, models.IntervalStat{T: float64(i + 1), Requests: int64(m[1]), OK: int64(m[1]), RPS: m[1], P50Ms: 20, P99Ms: 40, InFlight: int64(m[0])})
		pts = append(pts, stats.USLPoint{N: m[0], X: m[1]})
	}
	if u, ok := stats.FitUSL(pts); !ok || u.R2 >= CapacityMinR2 {
		t.Fatalf("measured fit %+v %v: expected a poor fit", u, ok)
	}
	mustNot(t, Analyze(r), "capacity")
}

// An open-loop find sweep where every step reached its rate, with one
// queue hiccup (83.7 in flight at 9,000 req/s): the fit put a "peak" near
// 29 in flight at about 14,537 req/s, a throughput never measured, and
// said past it the system gets slower. No measured fall-off, no peak.
func TestCapacityNeedsAMeasuredFallOff(t *testing.T) {
	pts := func(data [][2]float64) []stats.USLPoint {
		var out []stats.USLPoint
		for _, d := range data {
			out = append(out, stats.USLPoint{N: d[0], X: d[1]})
		}
		return out
	}
	hiccup := pts([][2]float64{{0.5, 500}, {1, 1000}, {2.1, 2000}, {4.3, 4000}, {6.6, 6000}, {9, 8000}, {83.7, 9000}, {11.4, 10000}})
	if u, ok := stats.FitUSL(hiccup); !ok || u.PeakX < 14000 {
		t.Fatalf("fit %+v: the case needs a peak projected past the data", u)
	}
	if f, ok := CapacityFinding(hiccup, ""); ok {
		t.Fatalf("a capacity finding from one noisy level: %s", f.Title)
	}
	// Two steps past the knee fell: that is measured, and named.
	overload := pts([][2]float64{{1, 1000}, {2, 2000}, {4, 3700}, {6, 5000}, {9, 6000}, {14, 6400}, {24, 5700}, {40, 4800}})
	f, ok := CapacityFinding(overload, "")
	if !ok || !strings.Contains(f.Title, "throughput peaks near") {
		t.Fatalf("overload: %+v %v", f, ok)
	}
}
