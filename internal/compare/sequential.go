package compare

import (
	"fmt"
	"math"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/stats"
)

// Sequential comparisons (brench vs --until-confident).
//
// The rounds run in batches of cfg.Rounds per side. After each batch ("a
// look") the p99 round values are tested; the comparison stops as soon as the
// answer is clear and otherwise runs another batch, up to cfg.MaxRounds.
//
// Looking at the data after every batch and stopping on the first p < alpha
// would call noise a difference far more often than alpha (five looks at 0.05
// give about 0.12-0.14). So each look gets only a share of alpha, from a
// Lan-DeMets alpha-spending function of the information fraction t = rounds
// done / MaxRounds:
//
//	alpha(t) = alpha * ln(1 + (e-1) * t)          (Pocock type)
//
// and look k tests at the increment alpha(t_k) - alpha(t_k-1). The increments
// add up to alpha, so by the union bound the chance that any look calls a
// difference when there is none is at most alpha, without the numerical
// integration exact group-sequential bounds need (the bound is conservative:
// the looks share data, so the real rate is lower).
//
// Pocock-type spending rather than O'Brien-Fleming: O'Brien-Fleming spends
// almost nothing early (about 0.00001 of 0.05 at t = 0.2), and a
// Mann–Whitney test over 6 rounds a side cannot go below p = 0.0022, so the
// first looks could never stop. Pocock-type spending gives the first look of
// five about 0.015, enough for 6 rounds to stop on a clear difference, at the
// cost of a slightly smaller share for the last look.
//
// The decision metric is p99, the headline: a difference stops the
// comparison when p99 is significant at the look's alpha (p below it, the
// median ratio moved by more than MinChange and its 95% CI excludes 1). An
// equivalence stop (TOST style) needs the bootstrap CI of the p99 median
// ratio at level 1 - 2 x the look's alpha to lie inside [1/(1+m), 1+m], m =
// MinChange: then no difference larger than MinChange is plausible.

// DefaultMaxRounds is the most rounds per side --until-confident runs when
// --max-rounds is not given (or --rounds, when that is larger).
const DefaultMaxRounds = 30

// SpendingPocock names the alpha-spending function in VsSequential.Spending.
const SpendingPocock = "pocock"

// Stop reasons (VsSequential.Stopped).
const (
	StopDifference  = "difference"
	StopEquivalent  = "equivalent"
	StopMaxRounds   = "max-rounds"
	StopInterrupted = "interrupted"
)

// decisionMetric is the metric a sequential comparison decides on.
const decisionMetric = "p99"

// Spend is the cumulative alpha a Pocock-type spending function allows by
// information fraction t (0..1): alpha * ln(1 + (e-1) t).
func Spend(alpha, t float64) float64 {
	t = math.Min(math.Max(t, 0), 1)
	return alpha * math.Log(1+(math.E-1)*t)
}

// Schedule returns the planned looks: one after every batch rounds per side,
// the last at maxRounds, each with its nominal alpha (the spending
// increment). The alphas add up to alpha.
func Schedule(batch, maxRounds int, alpha float64) []models.VsLook {
	if batch < 1 || maxRounds < 1 {
		return nil
	}
	var out []models.VsLook
	prev := 0.0
	for n := batch; ; n += batch {
		n = min(n, maxRounds)
		cum := Spend(alpha, float64(n)/float64(maxRounds))
		out = append(out, models.VsLook{Rounds: n, Alpha: cum - prev})
		prev = cum
		if n >= maxRounds {
			return out
		}
	}
}

// lookDecision is the outcome of one look at the p99 rounds.
type lookDecision struct {
	stop     string // StopDifference, StopEquivalent or "" (continue)
	p        float64
	equivLow float64 // equivalence CI of B/A (0 when not computed)
	equivHi  float64
}

// decide tests p99 round values a and b at one look with nominal alpha.
// iters is the bootstrap size (2000 in a real comparison; simulations use
// fewer).
func decide(a, b []float64, alpha, minChange float64, iters int) lookDecision {
	if len(a) < 3 || len(b) < 3 {
		return lookDecision{p: 1}
	}
	mw := stats.MannWhitney(a, b)
	d := lookDecision{p: mw.P}
	ma := stats.Median(a)
	if ma <= 0 {
		return d
	}
	if mw.P < alpha {
		// The same rule as Analyze: the median ratio must move by more
		// than minChange and its 95% CI must exclude 1.
		ci := stats.BootstrapMedianRatio(a, b, 0.95, iters, 1)
		if math.Abs(ci.Ratio-1) > minChange+1e-9 && (ci.Low > 1 || ci.High < 1) {
			d.stop = StopDifference
			return d
		}
	}
	if minChange <= 0 {
		return d
	}
	ci := stats.BootstrapMedianRatio(a, b, 1-2*alpha, iters, 2)
	d.equivLow, d.equivHi = ci.Low, ci.High
	if ci.Low > 0 && ci.Low >= 1/(1+minChange) && ci.High <= 1+minChange {
		d.stop = StopEquivalent
	}
	return d
}

// p99Rounds returns the p99 of each round.
func p99Rounds(rs []models.RoundResult) []float64 {
	out := make([]float64, len(rs))
	for i, r := range rs {
		out[i] = r.Latency.P99
	}
	return out
}

// lookAt is the index in sched of the look taken after n rounds per side,
// or -1 when n is not a planned look.
func lookAt(sched []models.VsLook, n int) int {
	for i, l := range sched {
		if l.Rounds == n {
			return i
		}
	}
	return -1
}

// seqState is a sequential comparison's progress, kept by the runner.
type seqState struct {
	sched    []models.VsLook
	looks    int // looks taken
	stopped  string
	last     lookDecision
	lastRnds int
}

// look evaluates the look after n rounds per side; it reports whether the
// comparison should stop. n must be a planned look.
func (s *seqState) look(a, b []models.RoundResult, n int, minChange float64) bool {
	i := lookAt(s.sched, n)
	if i < 0 {
		return false
	}
	s.looks = i + 1
	s.lastRnds = n
	if len(a) < n || len(b) < n {
		return false
	}
	ra, rb := p99Rounds(a), p99Rounds(b)
	s.last = decide(ra[:n], rb[:n], s.sched[i].Alpha, minChange, 2000)
	switch {
	case s.last.stop != "":
		s.stopped = s.last.stop
	case i == len(s.sched)-1:
		s.stopped = StopMaxRounds
	}
	return s.stopped != ""
}

// LookInfo describes one look as it happens, for a progress line.
type LookInfo struct {
	Look, Looks int     // 1-based look, looks planned
	Rounds      int     // rounds per side tested
	Alpha       float64 // this look's nominal alpha
	P           float64 // p99 Mann–Whitney p
	Stop        string  // StopDifference, StopEquivalent, StopMaxRounds or "" (continues)
	NextRounds  int     // rounds per side at the next look (0 after the last)
}

// Line is the progress line: "look 1 of 5 after 6 rounds: p99 p = 0.31,
// needs p < 0.015 to stop; next look at 12 rounds".
func (l LookInfo) Line() string {
	head := fmt.Sprintf("look %d of %d after %d rounds: p99 %s, needs p < %s", l.Look, l.Looks, l.Rounds, fmtP(l.P), fmtAlpha(l.Alpha))
	switch l.Stop {
	case StopDifference:
		return head + "; the difference is clear, stopping"
	case StopEquivalent:
		return head + "; within the margin either way, stopping"
	case StopMaxRounds:
		return head + "; that was the last look"
	}
	return head + fmt.Sprintf("; next look at %d rounds", l.NextRounds)
}

// info is the last look taken.
func (s *seqState) info() LookInfo {
	if s.looks == 0 {
		return LookInfo{}
	}
	l := LookInfo{Look: s.looks, Looks: len(s.sched), Rounds: s.lastRnds, Alpha: s.sched[s.looks-1].Alpha, P: s.last.p, Stop: s.stopped}
	if s.looks < len(s.sched) {
		l.NextRounds = s.sched[s.looks].Rounds
	}
	return l
}

// analysisAlpha is the alpha the final analysis uses: the nominal alpha of
// the last look taken, or, when the comparison stopped between looks
// (interrupted), of the next planned look, which then never happens. Either
// way no test spends more than its share.
func (s *seqState) analysisAlpha(rounds int) (alpha float64, look int) {
	if len(s.sched) == 0 {
		return 0, 0
	}
	if s.looks > 0 && rounds == s.lastRnds {
		return s.sched[s.looks-1].Alpha, s.looks
	}
	k := min(s.looks, len(s.sched)-1)
	return s.sched[k].Alpha, k + 1
}

// record builds the VsSequential block for a comparison with rounds rounds
// per side finished on both sides.
func (s *seqState) record(cfg models.VsConfig, rounds int, status string, p99 models.VsMetric) *models.VsSequential {
	alpha, look := s.analysisAlpha(rounds)
	q := &models.VsSequential{
		Batch: cfg.Rounds, MaxRounds: cfg.MaxRounds, RoundsUsed: rounds,
		Looks: s.looks, LooksPlanned: len(s.sched), Spending: SpendingPocock,
		NominalAlpha: round6(alpha), Stopped: s.stopped,
		Schedule: make([]models.VsLook, len(s.sched)),
	}
	for i, l := range s.sched {
		q.Schedule[i] = models.VsLook{Rounds: l.Rounds, Alpha: round6(l.Alpha)}
	}
	if s.stopped == StopEquivalent {
		q.CILow, q.CIHigh = round4(s.last.equivLow), round4(s.last.equivHi)
	}
	if s.stopped == "" && status != models.StatusRunning && status != models.StatusIdle {
		q.Stopped = StopInterrupted
	}
	q.Reason = seqReason(cfg, q, look, p99)
	return q
}

// seqReason is the stopping sentence.
func seqReason(cfg models.VsConfig, q *models.VsSequential, look int, p99 models.VsMetric) string {
	of := fmt.Sprintf("look %d of %d", q.Looks, q.LooksPlanned)
	switch q.Stopped {
	case StopDifference:
		return fmt.Sprintf("Stopped after %d rounds per side (%s): the p99 difference was clear (%s, below this look's alpha %s).",
			q.RoundsUsed, of, fmtP(p99.P), fmtAlpha(q.NominalAlpha))
	case StopEquivalent:
		return fmt.Sprintf("Stopped after %d rounds per side (%s): p99 is within %s either way (B/A %s CI %s–%s).",
			q.RoundsUsed, of, pct(cfg.MinChange), levelText(1-2*q.NominalAlpha), fmtX(q.CILow), fmtX(q.CIHigh))
	case StopMaxRounds:
		return fmt.Sprintf("Reached --max-rounds %d (%d looks) without a clear answer: any p99 difference is too small or too noisy to call; use longer rounds or a larger --max-rounds.",
			q.MaxRounds, q.LooksPlanned)
	case StopInterrupted:
		return fmt.Sprintf("Stopped by you after %d rounds per side (%d of %d looks taken); the rounds are tested as look %d at alpha %s.",
			q.RoundsUsed, q.Looks, q.LooksPlanned, look, fmtAlpha(q.NominalAlpha))
	}
	return fmt.Sprintf("Running: %d rounds per side so far, %d of %d looks taken.", q.RoundsUsed, q.Looks, q.LooksPlanned)
}

// seqVerdict is the verdict of a sequential comparison: the winner comes
// from the decision metric (p99) alone, tested at the look's alpha, so the
// chance of naming a winner when there is no difference stays at most
// alpha. Other metrics keep their own significance in the table.
func seqVerdict(a, b models.VsSide, ms []models.VsMetric, q *models.VsSequential, minChange float64) (winner, sentence string) {
	n := min(len(a.Rounds), len(b.Rounds))
	if n < 3 {
		_, s := Verdict(a, b, ms, q.NominalAlpha)
		return "", s + " " + q.Reason
	}
	if s := failureVerdict(a, b, ms); s != "" {
		return "", s + " " + q.Reason
	}
	label := map[string]string{"a": a.Label, "b": b.Label}
	m, ok := metricByName(ms, decisionMetric)
	if !ok {
		return "", q.Reason
	}
	if m.Significant {
		return m.Better, phrase(m, label) + "." + errorNote(ms, label) + " " + q.Reason
	}
	var s string
	if q.Stopped == StopEquivalent {
		s = fmt.Sprintf("No difference larger than %s between %s and %s at p99 (%s/%s %s).",
			pct(minChange), a.Label, b.Label, b.Label, a.Label, fmtX(m.Ratio))
	} else {
		s = fmt.Sprintf("No clear difference between %s and %s at p99 (%s/%s %s, 95%% CI %s–%s, %s).",
			a.Label, b.Label, b.Label, a.Label, fmtX(m.Ratio), fmtX(m.CILow), fmtX(m.CIHigh), fmtP(m.P))
	}
	for _, name := range []string{"throughput", "p50"} {
		if o, ok := metricByName(ms, name); ok && o.Significant {
			s += fmt.Sprintf(" %s differs (%s), but --until-confident decides on p99 alone.", displayName(name), phrase(o, label))
			break
		}
	}
	return "", s + errorNote(ms, label) + " " + q.Reason
}

func round6(v float64) float64 { return math.Round(v*1e6) / 1e6 }

// fmtAlpha prints a nominal alpha with two significant digits: 0.015, 0.0071.
func fmtAlpha(a float64) string {
	return fmt.Sprintf("%.2g", a)
}

// levelText prints a confidence level: "97%", "98.6%".
func levelText(l float64) string {
	return fmt.Sprintf("%.3g%%", l*100)
}

// SequentialNote warns when the first looks of cfg cannot stop on a
// difference: with few rounds a side the smallest Mann–Whitney p (MinP) is
// above the alpha those looks get. "" when every look can.
func SequentialNote(cfg models.VsConfig) string {
	if !cfg.UntilConfident {
		return ""
	}
	var blind []int
	sched := Schedule(cfg.Rounds, cfg.MaxRounds, cfg.Alpha)
	for _, l := range sched {
		if MinP(l.Rounds) >= l.Alpha {
			blind = append(blind, l.Rounds)
		}
	}
	if len(blind) == 0 {
		return ""
	}
	l := sched[0]
	if len(blind) == len(sched) {
		return fmt.Sprintf("--until-confident: no look can find a difference (with %d rounds a side the smallest p is %s, above the look's alpha %s); raise --rounds or --max-rounds",
			l.Rounds, fmtAlpha(MinP(l.Rounds)), fmtAlpha(l.Alpha))
	}
	return fmt.Sprintf("--until-confident: the first %d look(s) can only stop on \"no difference\" (with %d rounds a side the smallest p is %s, above the first look's alpha %s); --rounds 6 or more lets the first look stop on a clear difference",
		len(blind), l.Rounds, fmtAlpha(MinP(l.Rounds)), fmtAlpha(l.Alpha))
}
