package compare

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

func TestScheduleSpendsAlpha(t *testing.T) {
	cases := []struct {
		batch, max, looks int
	}{
		{6, 30, 5}, {6, 6, 1}, {4, 10, 3}, {5, 100, 20}, {10, 25, 3},
	}
	for _, c := range cases {
		s := Schedule(c.batch, c.max, 0.05)
		if len(s) != c.looks {
			t.Fatalf("Schedule(%d,%d): %d looks, want %d", c.batch, c.max, len(s), c.looks)
		}
		sum := 0.0
		for i, l := range s {
			if l.Alpha <= 0 {
				t.Fatalf("Schedule(%d,%d) look %d alpha %g", c.batch, c.max, i+1, l.Alpha)
			}
			sum += l.Alpha
		}
		if s[len(s)-1].Rounds != c.max {
			t.Fatalf("last look at %d rounds, want %d", s[len(s)-1].Rounds, c.max)
		}
		if math.Abs(sum-0.05) > 1e-12 {
			t.Fatalf("Schedule(%d,%d): alphas add up to %g, want 0.05", c.batch, c.max, sum)
		}
	}
	// The first of five looks gets about 0.015: 6 rounds (smallest p
	// 0.0022) can stop on a clear difference.
	s := Schedule(6, 30, 0.05)
	if a := s[0].Alpha; a < 0.014 || a > 0.016 || MinP(6) >= a {
		t.Fatalf("first look alpha %g (min p with 6 rounds %g)", a, MinP(6))
	}
}

// simRound draws one round's p99 (ms): log-normal noise around base, a heavy
// tail now and then (a GC pause or a noisy neighbour lands in a round), and
// values on a 0.01 ms grid so ties happen, like real HDR values.
func simRound(rng *rand.Rand, base, sigma float64) float64 {
	v := base * math.Exp(sigma*rng.NormFloat64())
	if rng.Float64() < 0.1 {
		v *= 1 + 0.5/math.Pow(1-rng.Float64(), 0.7) // Pareto-ish spike
	}
	return math.Round(v*100) / 100
}

type simOutcome struct {
	difference, equivalent, maxed int
	rounds                        int // sum of rounds per side used
}

// simulate runs trials sequential comparisons on drawn rounds. alphaAt
// gives each look's alpha (the spending schedule, or a fixed alpha for
// naive peeking); equiv turns equivalence stops on.
func simulate(seed uint64, trials, batch, maxRounds int, baseA, baseB, sigma, minChange float64, alphaAt func(look int, sched []models.VsLook) float64, iters int) simOutcome {
	rng := rand.New(rand.NewPCG(seed, seed*7+1))
	sched := Schedule(batch, maxRounds, 0.05)
	var out simOutcome
	a := make([]float64, maxRounds)
	b := make([]float64, maxRounds)
	for range trials {
		for i := range maxRounds {
			a[i] = simRound(rng, baseA, sigma)
			b[i] = simRound(rng, baseB, sigma)
		}
		stopped := false
		for k, l := range sched {
			d := decide(a[:l.Rounds], b[:l.Rounds], alphaAt(k, sched), minChange, iters)
			switch d.stop {
			case StopDifference:
				out.difference++
			case StopEquivalent:
				out.equivalent++
			}
			if d.stop != "" {
				out.rounds += l.Rounds
				stopped = true
				break
			}
		}
		if !stopped {
			out.maxed++
			out.rounds += maxRounds
		}
	}
	return out
}

func spending(k int, sched []models.VsLook) float64 { return sched[k].Alpha }
func naive(int, []models.VsLook) float64            { return 0.05 }

// TestSequentialFalsePositiveRate is the guarantee: with no difference
// between A and B, --until-confident names a difference in at most alpha of
// comparisons although it looks after every batch; looking as often at the
// full alpha does not.
func TestSequentialFalsePositiveRate(t *testing.T) {
	trials := 4000
	if testing.Short() {
		trials = 1500
	}
	// minChange 0 is the worst case: no equivalence stops end a trial
	// early and any ratio away from 1 may count.
	for _, sigma := range []float64{0.05, 0.3} {
		seq := simulate(11, trials, 6, 30, 10, 10, sigma, 0, spending, 200)
		peek := simulate(11, trials, 6, 30, 10, 10, sigma, 0, naive, 200)
		fpr := float64(seq.difference) / float64(trials)
		naiveFPR := float64(peek.difference) / float64(trials)
		// alpha + 2.5 binomial standard errors
		tol := 0.05 + 2.5*math.Sqrt(0.05*0.95/float64(trials))
		t.Logf("sigma %.2f: false positives %d/%d = %.4f with spending, %.4f peeking at 0.05", sigma, seq.difference, trials, fpr, naiveFPR)
		if fpr > tol {
			t.Errorf("sigma %.2f: false-positive rate %.4f with alpha spending, want <= 0.05 (tolerance %.4f)", sigma, fpr, tol)
		}
		if naiveFPR < 0.08 {
			t.Errorf("sigma %.2f: naive peeking gave %.4f; the simulation should show it inflates the rate well above 0.05", sigma, naiveFPR)
		}
	}
}

// With the default 5% equivalence margin, the rate of naming a difference
// stays at most alpha and no-difference comparisons often stop early as
// "equivalent".
func TestSequentialNullWithMargin(t *testing.T) {
	trials := 800
	if testing.Short() {
		trials = 300
	}
	o := simulate(21, trials, 6, 30, 10, 10, 0.03, 0.05, spending, 300)
	fpr := float64(o.difference) / float64(trials)
	t.Logf("null, sigma 0.03, margin 5%%: difference %d, equivalent %d, max-rounds %d of %d; mean rounds %.1f", o.difference, o.equivalent, o.maxed, trials, float64(o.rounds)/float64(trials))
	if fpr > 0.05+2.5*math.Sqrt(0.05*0.95/float64(trials)) {
		t.Errorf("false-positive rate %.4f, want <= 0.05", fpr)
	}
	if o.equivalent < trials/2 {
		t.Errorf("only %d of %d identical comparisons stopped as equivalent", o.equivalent, trials)
	}
	if mean := float64(o.rounds) / float64(trials); mean >= 30 {
		t.Errorf("mean rounds %.1f: equivalence never stopped early", mean)
	}
}

// A real difference larger than the margin is rarely called equivalent.
func TestSequentialEquivalenceNotClaimedForRealDifference(t *testing.T) {
	trials := 600
	if testing.Short() {
		trials = 200
	}
	o := simulate(31, trials, 6, 30, 10, 11.5, 0.1, 0.05, spending, 300)
	rate := float64(o.equivalent) / float64(trials)
	t.Logf("15%% slower B, margin 5%%: equivalent %d, difference %d, max-rounds %d of %d", o.equivalent, o.difference, o.maxed, trials)
	if rate > 0.05 {
		t.Errorf("a 15%% difference was called equivalent in %.3f of comparisons", rate)
	}
}

// A clear difference stops at an early look most of the time.
func TestSequentialPowerStopsEarly(t *testing.T) {
	trials := 400
	if testing.Short() {
		trials = 150
	}
	o := simulate(41, trials, 6, 30, 10, 12.5, 0.1, 0.05, spending, 300)
	mean := float64(o.rounds) / float64(trials)
	t.Logf("25%% slower B, sigma 0.1: difference %d of %d, mean rounds %.1f of 30", o.difference, trials, mean)
	if o.difference < trials*9/10 {
		t.Errorf("found the difference in %d of %d comparisons", o.difference, trials)
	}
	if mean > 15 {
		t.Errorf("mean rounds %.1f: a clear difference should stop at an early look", mean)
	}
}

func TestAnalysisAlpha(t *testing.T) {
	s := &seqState{sched: Schedule(6, 30, 0.05)}
	// Before any look: an interrupted comparison counts as look 1.
	if a, k := s.analysisAlpha(4); k != 1 || a != s.sched[0].Alpha {
		t.Fatalf("no look: alpha %g look %d", a, k)
	}
	s.looks, s.lastRnds = 2, 12
	if a, k := s.analysisAlpha(12); k != 2 || a != s.sched[1].Alpha {
		t.Fatalf("at look 2: alpha %g look %d", a, k)
	}
	// Interrupted after look 2 with 15 rounds: tested as look 3.
	if a, k := s.analysisAlpha(15); k != 3 || a != s.sched[2].Alpha {
		t.Fatalf("between looks: alpha %g look %d", a, k)
	}
}

// fakeEngine finishes at once with a chosen p99, so a runner test can drive
// a whole sequential comparison without load.
type fakeEngine struct {
	p99  float64
	stop bool
}

func (f *fakeEngine) Start(context.Context) error { return nil }
func (f *fakeEngine) Stop()                       { f.stop = true }
func (f *fakeEngine) Wait()                       {}
func (f *fakeEngine) Status() string              { return models.StatusCompleted }
func (f *fakeEngine) Error() string               { return "" }
func (f *fakeEngine) MetricsSnapshot() models.MetricsSnapshot {
	return models.MetricsSnapshot{}
}
func (f *fakeEngine) FinalResult() models.FinalResult {
	l := models.LatencyStats{P50: f.p99 / 2, P95: f.p99 * 0.9, P99: f.p99, P999: f.p99 * 1.2}
	return models.FinalResult{
		Metrics:     models.MetricsSnapshot{TotalRequests: 1000, SuccessfulRequests: 1000},
		SuccessRate: 100, Throughput: 100, Latency: l, DurationSec: 1,
	}
}
func (f *fakeEngine) Histograms() (latency, service *loadtest.Histogram) { return nil, nil }

// runSeq runs a sequential comparison whose rounds have p99 = pa(round) on
// A and pb(round) on B (round is 1-based). stopAfter > 0 stops the runner
// once that many side-rounds finished.
func runSeq(t *testing.T, cfg models.VsConfig, pa, pb func(int) float64, stopAfter int) models.Comparison {
	t.Helper()
	cfg.TargetA, cfg.TargetB = "http://127.0.0.1:1/", "http://127.0.0.1:2/"
	cfg.LabelA, cfg.LabelB = "old", "new"
	cfg.RoundSeconds = 1
	cfg.UntilConfident = true
	cfg.Base = models.TestConfig{Method: "GET", Workers: 1, TimeoutSeconds: 1}
	r, err := New("vs-seq", cfg, testLimits())
	if err != nil {
		t.Fatal(err)
	}
	r.newEng = func(id string, c models.TestConfig, _ models.Limits) engine {
		var round int
		var side string
		fmt.Sscanf(id[strings.LastIndex(id, "-r")+2:], "%d%s", &round, &side)
		if side == "a" {
			return &fakeEngine{p99: pa(round)}
		}
		return &fakeEngine{p99: pb(round)}
	}
	steps := 0
	r.OnRunEnd(func(string, int, models.FinalResult) {
		steps++
		if stopAfter > 0 && steps == stopAfter {
			r.Stop()
		}
	})
	r.Start(context.Background())
	r.Wait()
	return r.Result()
}

func jitter(base float64, seed uint64) func(int) float64 {
	return func(i int) float64 {
		rng := rand.New(rand.NewPCG(seed, uint64(i)))
		return math.Round(base*math.Exp(0.02*rng.NormFloat64())*100) / 100
	}
}

func TestRunnerStopsOnClearDifference(t *testing.T) {
	c := runSeq(t, models.VsConfig{Rounds: 6}, jitter(10, 1), jitter(20, 2), 0)
	q := c.Sequential
	if q == nil || q.Stopped != StopDifference || q.RoundsUsed != 6 || q.Looks != 1 || q.LooksPlanned != 5 || q.MaxRounds != 30 {
		t.Fatalf("sequential %+v", q)
	}
	if c.Winner != "a" || len(c.A.Rounds) != 6 || len(c.B.Rounds) != 6 {
		t.Fatalf("winner %q, rounds %d/%d", c.Winner, len(c.A.Rounds), len(c.B.Rounds))
	}
	for _, want := range []string{"old is 2.0", "faster than new at p99", "Stopped after 6 rounds per side (look 1 of 5)", "below this look's alpha 0.015"} {
		if !strings.Contains(c.Verdict, want) {
			t.Errorf("verdict %q lacks %q", c.Verdict, want)
		}
	}
	if q.NominalAlpha != round6(Schedule(6, 30, 0.05)[0].Alpha) {
		t.Errorf("nominal alpha %g", q.NominalAlpha)
	}
}

func TestRunnerStopsOnEquivalence(t *testing.T) {
	c := runSeq(t, models.VsConfig{Rounds: 6}, jitter(10, 3), jitter(10, 4), 0)
	q := c.Sequential
	if q == nil || q.Stopped != StopEquivalent || q.RoundsUsed >= 30 || c.Winner != "" {
		t.Fatalf("winner %q, sequential %+v", c.Winner, q)
	}
	if q.CILow < 1/1.05 || q.CIHigh > 1.05 {
		t.Fatalf("equivalence CI %g-%g outside the 5%% margin", q.CILow, q.CIHigh)
	}
	if !strings.Contains(c.Verdict, "No difference larger than 5%") || !strings.Contains(c.Verdict, "within 5% either way") {
		t.Errorf("verdict %q", c.Verdict)
	}
}

func TestRunnerReachesMaxRounds(t *testing.T) {
	// Wild rounds that never separate: B alternates far above and below A.
	pa := func(int) float64 { return 10 }
	pb := func(i int) float64 {
		if i%2 == 0 {
			return 14
		}
		return 7
	}
	c := runSeq(t, models.VsConfig{Rounds: 4, MaxRounds: 10}, pa, pb, 0)
	q := c.Sequential
	if q == nil || q.Stopped != StopMaxRounds || q.RoundsUsed != 10 || q.Looks != 3 || c.Winner != "" {
		t.Fatalf("winner %q, sequential %+v", c.Winner, q)
	}
	if !strings.Contains(c.Verdict, "Reached --max-rounds 10 (3 looks)") {
		t.Errorf("verdict %q", c.Verdict)
	}
}

func TestRunnerInterruptedBetweenLooks(t *testing.T) {
	pb := func(i int) float64 { // never separates, never within the margin
		if i%2 == 0 {
			return 14
		}
		return 7
	}
	c := runSeq(t, models.VsConfig{Rounds: 6}, func(int) float64 { return 10 }, pb, 16) // 8 rounds a side
	q := c.Sequential
	if q == nil || q.Stopped != StopInterrupted || q.RoundsUsed != 8 || q.Looks != 1 {
		t.Fatalf("sequential %+v (status %s)", q, c.Status)
	}
	if q.NominalAlpha != round6(Schedule(6, 30, 0.05)[1].Alpha) {
		t.Errorf("interrupted analysis alpha %g, want look 2's", q.NominalAlpha)
	}
	if !strings.Contains(q.Reason, "tested as look 2") {
		t.Errorf("reason %q", q.Reason)
	}
}

func TestValidateUntilConfident(t *testing.T) {
	base := func() models.VsConfig {
		return models.VsConfig{
			Base:    models.TestConfig{Method: "GET", Workers: 1, TimeoutSeconds: 1},
			TargetA: "http://127.0.0.1:1/", TargetB: "http://127.0.0.1:2/",
		}
	}
	cases := []struct {
		name string
		mod  func(*models.VsConfig)
		want string
	}{
		{"max without flag", func(c *models.VsConfig) { c.MaxRounds = 20 }, "--max-rounds needs --until-confident"},
		{"max below rounds", func(c *models.VsConfig) { c.UntilConfident, c.Rounds, c.MaxRounds = true, 8, 6 }, "--max-rounds 6 is out of range: use 8-100"},
		{"max too high", func(c *models.VsConfig) { c.UntilConfident, c.MaxRounds = true, 101 }, "out of range"},
		{"defaults", func(c *models.VsConfig) { c.UntilConfident = true }, ""},
	}
	for _, tc := range cases {
		cfg := base()
		tc.mod(&cfg)
		Normalize(&cfg)
		err := Validate(cfg, testLimits())
		if tc.want == "" {
			if err != nil || cfg.MaxRounds != DefaultMaxRounds {
				t.Errorf("%s: err %v, max %d", tc.name, err, cfg.MaxRounds)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err %v, want %q", tc.name, err, tc.want)
		}
	}
	// --rounds above the default max raises the default max.
	cfg := base()
	cfg.UntilConfident, cfg.Rounds = true, 40
	Normalize(&cfg)
	if cfg.MaxRounds != 40 {
		t.Errorf("max rounds %d with --rounds 40", cfg.MaxRounds)
	}
	if got := TotalSeconds(models.VsConfig{Rounds: 6, MaxRounds: 30, UntilConfident: true, RoundSeconds: 10}); got != 600 {
		t.Errorf("TotalSeconds %d, want the most it can run (600)", got)
	}
}

func TestRenderSequential(t *testing.T) {
	c := runSeq(t, models.VsConfig{Rounds: 6}, jitter(10, 1), jitter(20, 2), 0)
	var text, md strings.Builder
	RenderText(&text, c, TextOptions{Width: 100})
	if err := WriteMarkdown(&md, c); err != nil {
		t.Fatal(err)
	}
	for name, out := range map[string]string{"text": text.String(), "md": md.String()} {
		for _, want := range []string{"1 of 5 (6 of up to 30 rounds per side)", "alpha 0.015", "up to 30 rounds x 1s per side", "a look every 6 rounds"} {
			if !strings.Contains(out, want) {
				t.Errorf("%s lacks %q:\n%s", name, want, out)
			}
		}
	}
	if !strings.Contains(md.String(), "A difference counts when p < 0.01477") {
		t.Errorf("markdown names the wrong alpha:\n%s", md.String())
	}
	// A fixed comparison has no Looks line.
	c.Sequential, c.Config.UntilConfident = nil, false
	text.Reset()
	RenderText(&text, c, TextOptions{Width: 100})
	if strings.Contains(text.String(), "Looks") {
		t.Errorf("fixed comparison shows looks:\n%s", text.String())
	}
}

func TestSequentialNote(t *testing.T) {
	cases := []struct {
		rounds, max int
		want        string
	}{
		{6, 30, ""},
		{4, 12, "the first 1 look(s) can only stop"},
		{3, 3, "no look can find a difference"},
	}
	for _, c := range cases {
		got := SequentialNote(models.VsConfig{UntilConfident: true, Rounds: c.rounds, MaxRounds: c.max, Alpha: 0.05})
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("rounds %d max %d: %q, want %q", c.rounds, c.max, got, c.want)
		}
	}
	if SequentialNote(models.VsConfig{Rounds: 2, Alpha: 0.05}) != "" {
		t.Error("note without --until-confident")
	}
}
