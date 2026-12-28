// Package trend reads a target's run history as a series: is the service
// getting slower over time?
//
// Runs are grouped by target (protocol, method and URL, with credentials
// redacted) and, within a target, by load shape (the load model, rate,
// workers and duration: the same key brench run --baseline uses to say
// whether two runs measured the same thing). Only runs of the latest run's
// shape are compared; the others are listed and named, never mixed in.
//
// Each step between neighbouring comparable runs is the whole-run change of
// the metric (the number the reports show) and, where both runs have enough
// per-second windows, the existing baseline test (Mann-Whitney over the
// windows, Holm-adjusted; medium confidence, because the runs were measured
// at different times). A streak is a run of steps in one direction past a
// small floor; the reading never calls a step significant unless the test
// says so.
//
// Everything here is a pure function of the runs given: no clock, no I/O.
package trend

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/baseline"
	"github.com/samanx10/brench/internal/gate"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/stats"
)

// Metric names a trend can follow.
const (
	P50    = "p50"
	P95    = "p95"
	P99    = "p99"
	RPS    = "rps"
	Errors = "errors"
)

// Metrics are the metrics in display order.
var Metrics = []string{P50, P95, P99, RPS, Errors}

// Kind and Version identify a trend document (brench history trend -o json,
// GET /api/trends?target=...).
const (
	Kind    = "brench.trend"
	Version = 1
)

// DefaultLast is how many runs of a target a trend shows by default.
const DefaultLast = 20

// MaxLast caps --last and the API's last parameter.
const MaxLast = 500

// StepFloor is the smallest change a step counts as a move: 1% for latency
// and throughput. Smaller changes are "flat" and end a streak.
const StepFloor = 0.01

// ErrorStepFloor is the same floor for the error rate, in percentage points.
const ErrorStepFloor = 0.01

// Step directions.
const (
	DirWorse  = "worse"
	DirBetter = "better"
	DirFlat   = "flat"
)

// ParseMetric reads a metric name or alias: p50 (median), p95, p99, rps
// (throughput), errors (error-rate).
func ParseMetric(s string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "p99":
		return P99, nil
	case "p50", "median":
		return P50, nil
	case "p95":
		return P95, nil
	case "rps", "throughput", "req/s":
		return RPS, nil
	case "errors", "error-rate", "errorrate", "error_rate":
		return Errors, nil
	}
	return "", fmt.Errorf("unknown metric %q: use p50, p95, p99, rps or errors", s)
}

// Target is the group key of a run: protocol (when not HTTP), method and
// URL with credentials redacted. A scenario uses its first step's URL and
// says it is a scenario.
func Target(r models.FinalResult) string {
	c := r.Test.Config
	u, m := c.URL, c.Method
	scen := ""
	if c.Scenario != nil && len(c.Scenario.Steps) > 0 {
		if u == "" {
			u, m = c.Scenario.Steps[0].URL, c.Scenario.Steps[0].Method
		}
		scen = fmt.Sprintf(" (scenario, %d steps)", len(c.Scenario.Steps))
	}
	u = loadtest.RedactURL(u)
	switch c.Protocol {
	case models.ProtocolWebSocket:
		return "websocket " + u + scen
	case models.ProtocolGRPC:
		meth := ""
		if c.GRPC != nil {
			meth = " " + c.GRPC.Method
		}
		return "grpc " + u + meth
	}
	if m == "" {
		m = "GET"
	}
	return strings.ToUpper(m) + " " + u + scen
}

// Shape is a run's load shape in words: "constant rate 200/s, 10 workers,
// 30s", or "closed loop, 10 workers, 500 requests" for a -n run. Two runs of one target are compared only when their shapes match.
func Shape(r models.FinalResult) string {
	c := r.Test.Config
	s := gate.LoadText(c) + ", " + gate.LengthText(c)
	if len(c.Stages) > 0 {
		s += fmt.Sprintf(", %d stages", len(c.Stages))
	}
	return s
}

// usable reports whether a run has final numbers a trend can read.
func usable(r models.FinalResult) bool {
	return r.Test.Status == models.StatusCompleted && r.Metrics.TotalRequests > 0
}

// Group is one target in the history.
type Group struct {
	Target string    `json:"target"`
	Name   string    `json:"name,omitempty"` // the latest run's name
	Runs   int       `json:"runs"`           // completed runs
	Shapes int       `json:"shapes"`         // distinct load shapes among them
	Latest time.Time `json:"latest"`
	// LatestID is the newest run of the target.
	LatestID string `json:"latestId"`
}

// Groups lists the targets of the completed runs, the most recently run first.
func Groups(runs []models.FinalResult) []Group {
	by := map[string]*Group{}
	shapes := map[string]map[string]bool{}
	for _, r := range runs {
		if !usable(r) {
			continue
		}
		t := Target(r)
		g := by[t]
		if g == nil {
			g = &Group{Target: t}
			by[t] = g
			shapes[t] = map[string]bool{}
		}
		g.Runs++
		shapes[t][Shape(r)] = true
		if r.Test.CreatedAt.After(g.Latest) || g.LatestID == "" {
			g.Latest, g.LatestID, g.Name = r.Test.CreatedAt, r.Test.ID, r.Test.Config.Name
		}
	}
	out := make([]Group, 0, len(by))
	for t, g := range by {
		g.Shapes = len(shapes[t])
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Latest.Equal(out[j].Latest) {
			return out[i].Latest.After(out[j].Latest)
		}
		return out[i].Target < out[j].Target
	})
	return out
}

// Point is one run in a trend.
type Point struct {
	ID        string    `json:"id"`
	Name      string    `json:"name,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	Value     float64   `json:"value"`
	Shape     string    `json:"shape"`
	// Comparable: the run has the trend's shape (the latest run's). Other
	// runs are listed but take no part in the deltas or the reading.
	Comparable bool `json:"comparable"`
	// Change is the step from the previous comparable run: a fraction
	// (0.12 = +12%) for latency and throughput, percentage points for
	// errors. Absent on the first comparable run and on other shapes.
	Change *float64 `json:"change,omitempty"`
	// Direction is the step's direction past the floor: worse, better, flat.
	Direction string `json:"direction,omitempty"`
	// Status is the baseline test of the step: worse or better (significant),
	// unchanged (tested, not significant) or untested (too few windows).
	Status string `json:"status,omitempty"`
	// P is the step's Holm-adjusted p-value when it was tested.
	P *float64 `json:"p,omitempty"`
}

// Trend is a target's runs as a series of one metric.
type Trend struct {
	Kind          string  `json:"kind"`
	Version       int     `json:"version"`
	Target        string  `json:"target"`
	Name          string  `json:"name,omitempty"`
	Metric        string  `json:"metric"`
	Unit          string  `json:"unit"`
	LowerIsBetter bool    `json:"lowerIsBetter"`
	Shape         string  `json:"shape"`
	Points        []Point `json:"points"` // oldest first
	// Comparable is how many points have the trend's shape.
	Comparable int `json:"comparable"`
	// OtherShapes names the load shapes of the listed runs that differ.
	OtherShapes []string `json:"otherShapes,omitempty"`
	// Streak is how many steps in a row, ending at the latest run, went in
	// StreakDirection (worse or better); 0 when the last step was flat.
	Streak          int    `json:"streak"`
	StreakDirection string `json:"streakDirection,omitempty"`
	// Since is the run the streak started from, and SinceChange the change
	// from it to the latest run (fraction, or points for errors).
	Since       *time.Time `json:"since,omitempty"`
	SinceID     string     `json:"sinceId,omitempty"`
	SinceChange *float64   `json:"sinceChange,omitempty"`
	// Reading is the trend in plain English.
	Reading string   `json:"reading"`
	Notes   []string `json:"notes,omitempty"`
}

// Selector picks the runs of one target.
type Selector struct {
	Target string // a target as Target writes it, or its URL alone; "" with Name
	Name   string // the runs' name (--name); the latest such run's target is used
}

// ErrNoRuns means the selector matched no completed run.
var ErrNoRuns = errors.New("no completed runs match")

// Options tune Build.
type Options struct {
	Metric string // default P99
	Last   int    // default DefaultLast, at most MaxLast
	// Tests: run the baseline test on each step (default on; the insights
	// rule tests only the last step).
	SkipTests bool
}

// Match reports whether run r belongs to the target sel names.
func Match(r models.FinalResult, target string) bool {
	if target == "" {
		return false
	}
	t := Target(r)
	if t == target {
		return true
	}
	want := noUser(loadtest.RedactURL(strings.TrimSpace(target)))
	if noUser(t) == want {
		return true
	}
	_, u, _ := strings.Cut(t, " ")
	u, _, _ = strings.Cut(u, " ")
	return noUser(u) == want
}

// noUser drops a URL's userinfo, so a target typed without the login
// matches runs whose login was redacted.
func noUser(s string) string {
	i := strings.Index(s, "://")
	if i < 0 {
		return s
	}
	rest := s[i+3:]
	end := strings.IndexAny(rest, "/?# ")
	if end < 0 {
		end = len(rest)
	}
	if at := strings.LastIndex(rest[:end], "@"); at >= 0 {
		return s[:i+3] + rest[at+1:]
	}
	return s
}

// Select returns the completed runs of the target sel names, oldest first,
// and the target.
func Select(runs []models.FinalResult, sel Selector) ([]models.FinalResult, string, error) {
	var picked []models.FinalResult
	target := ""
	if sel.Target == "" && sel.Name != "" {
		var latest models.FinalResult
		for _, r := range runs {
			if usable(r) && r.Test.Config.Name == sel.Name && (latest.Test.ID == "" || r.Test.CreatedAt.After(latest.Test.CreatedAt)) {
				latest = r
			}
		}
		if latest.Test.ID == "" {
			return nil, "", fmt.Errorf("%w the name %q", ErrNoRuns, sel.Name)
		}
		target = Target(latest)
	}
	for _, r := range runs {
		if !usable(r) {
			continue
		}
		if sel.Name != "" && r.Test.Config.Name != sel.Name {
			continue
		}
		if target != "" {
			if Target(r) != target {
				continue
			}
		} else if !Match(r, sel.Target) {
			continue
		}
		picked = append(picked, r)
	}
	if len(picked) == 0 {
		return nil, "", fmt.Errorf("%w %q", ErrNoRuns, sel.Target)
	}
	sort.SliceStable(picked, func(i, j int) bool { return picked[i].Test.CreatedAt.Before(picked[j].Test.CreatedAt) })
	if target == "" {
		target = Target(picked[len(picked)-1])
		// a bare URL can match several methods: keep the latest run's target
		kept := picked[:0]
		for _, r := range picked {
			if Target(r) == target {
				kept = append(kept, r)
			}
		}
		picked = kept
	}
	return picked, target, nil
}

// Build reads the runs of the target sel names as a trend of one metric.
func Build(runs []models.FinalResult, sel Selector, o Options) (Trend, error) {
	picked, target, err := Select(runs, sel)
	if err != nil {
		return Trend{}, err
	}
	return Of(picked, target, o)
}

// Of builds a trend from one target's completed runs, oldest first.
func Of(runs []models.FinalResult, target string, o Options) (Trend, error) {
	metric, err := ParseMetric(o.Metric)
	if err != nil {
		return Trend{}, err
	}
	last := o.Last
	if last <= 0 {
		last = DefaultLast
	}
	last = min(last, MaxLast)
	if len(runs) == 0 {
		return Trend{}, fmt.Errorf("%w %q", ErrNoRuns, target)
	}
	if len(runs) > last {
		runs = runs[len(runs)-last:]
	}
	latest := runs[len(runs)-1]
	t := Trend{Kind: Kind, Version: Version, Target: target, Name: latest.Test.Config.Name,
		Metric: metric, Unit: Unit(metric), LowerIsBetter: metric != RPS, Shape: Shape(latest)}
	other := map[string]bool{}
	var prev *models.FinalResult
	for i := range runs {
		r := runs[i]
		p := Point{ID: r.Test.ID, Name: r.Test.Config.Name, CreatedAt: r.Test.CreatedAt, Value: Value(metric, r), Shape: Shape(r)}
		p.Comparable = p.Shape == t.Shape
		if !p.Comparable {
			if !other[p.Shape] {
				other[p.Shape] = true
				t.OtherShapes = append(t.OtherShapes, p.Shape)
			}
			t.Points = append(t.Points, p)
			continue
		}
		t.Comparable++
		if prev != nil {
			ch := change(metric, Value(metric, *prev), p.Value)
			p.Change = &ch
			p.Direction = direction(metric, ch)
			if !o.SkipTests || i == len(runs)-1 {
				p.Status, p.P = test(metric, *prev, r)
			}
		}
		t.Points = append(t.Points, p)
		prev = &runs[i]
	}
	t.streak()
	t.Reading = t.read()
	if n := len(t.Points) - t.Comparable; n > 0 {
		t.Notes = append(t.Notes, fmt.Sprintf("%d of %d runs used a different load (%s) from the latest (%s): they are listed, not compared.",
			n, len(t.Points), strings.Join(t.OtherShapes, "; "), t.Shape))
	}
	if t.Comparable > 1 {
		t.Notes = append(t.Notes, "Each step is tested over the per-second windows of two runs measured at different times (Mann-Whitney, Holm-adjusted): medium confidence at best. brench gate --baseline-target measures two builds in alternating rounds.")
	}
	return t, nil
}

// Unit is a metric's unit.
func Unit(metric string) string {
	switch metric {
	case RPS:
		return "req/s"
	case Errors:
		return "%"
	}
	return "ms"
}

// Value is a run's whole-run value of a metric (the number its report shows).
func Value(metric string, r models.FinalResult) float64 {
	var v float64
	switch metric {
	case P50:
		v = r.Latency.P50
	case P95:
		v = r.Latency.P95
	case P99:
		v = r.Latency.P99
	case RPS:
		v = r.Throughput
	case Errors:
		if r.Metrics.TotalRequests > 0 {
			v = 100 * float64(r.Metrics.FailedRequests) / float64(r.Metrics.TotalRequests)
		}
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

// change is cur/prev - 1, or the difference in points for errors.
func change(metric string, prev, cur float64) float64 {
	if metric == Errors {
		return cur - prev
	}
	if prev == 0 {
		return 0
	}
	return cur/prev - 1
}

// worsening is a change in the bad direction (positive = worse).
func worsening(metric string, ch float64) float64 {
	if metric == RPS {
		return -ch
	}
	return ch
}

func direction(metric string, ch float64) string {
	floor := StepFloor
	if metric == Errors {
		floor = ErrorStepFloor
	}
	w := worsening(metric, ch)
	switch {
	case w > floor:
		return DirWorse
	case w < -floor:
		return DirBetter
	}
	return DirFlat
}

// baselineName maps a trend metric to internal/baseline's.
func baselineName(metric string) string {
	if metric == Errors {
		return baseline.ErrorRate
	}
	return metric
}

// test runs the baseline comparison of cur against prev and returns the
// metric's status and adjusted p-value.
func test(metric string, prev, cur models.FinalResult) (string, *float64) {
	cmp := baseline.Compare([]models.FinalResult{prev}, cur, baseline.Options{})
	for _, m := range cmp.Metrics {
		if m.Name == baselineName(metric) {
			if m.PAdjusted == nil {
				return baseline.StatusUntested, nil
			}
			p := *m.PAdjusted
			return m.Status, &p
		}
	}
	return baseline.StatusUntested, nil
}

// streak counts the steps in one direction that end at the latest run.
func (t *Trend) streak() {
	var steps []int // indexes of comparable points with a change
	for i, p := range t.Points {
		if p.Comparable && p.Change != nil {
			steps = append(steps, i)
		}
	}
	if len(steps) == 0 {
		return
	}
	dir := t.Points[steps[len(steps)-1]].Direction
	if dir == DirFlat {
		return
	}
	n := 0
	for k := len(steps) - 1; k >= 0 && t.Points[steps[k]].Direction == dir; k-- {
		n++
	}
	t.Streak, t.StreakDirection = n, dir
	// the run before the first step of the streak
	first := steps[len(steps)-n]
	var from *Point
	for i := first - 1; i >= 0; i-- {
		if t.Points[i].Comparable {
			from = &t.Points[i]
			break
		}
	}
	if from == nil {
		return
	}
	last := t.Points[len(t.Points)-1]
	ch := change(t.Metric, from.Value, last.Value)
	at := from.CreatedAt
	t.Since, t.SinceID, t.SinceChange = &at, from.ID, &ch
}

// latestPoint is the latest comparable point (always the last point).
func (t *Trend) latestPoint() Point { return t.Points[len(t.Points)-1] }

// metricName is the metric in a sentence.
func metricName(metric string) string {
	switch metric {
	case RPS:
		return "Throughput"
	case Errors:
		return "The error rate"
	}
	return metric
}

// verb is the past participle of a move in a direction for a metric.
func verb(metric, dir string) string {
	up := (metric == RPS) == (dir == DirBetter)
	if up {
		return "risen"
	}
	return "fallen"
}

// ChangeText writes a change: "+18%", "-3.2%", "+0.40 pp".
func ChangeText(metric string, ch float64) string {
	if metric == Errors {
		return fmt.Sprintf("%+.2f pp", ch)
	}
	if math.Abs(ch) < 0.1 {
		return fmt.Sprintf("%+.1f%%", ch*100)
	}
	return fmt.Sprintf("%+.0f%%", ch*100)
}

// ValueText writes a metric value with its unit.
func ValueText(metric string, v float64) string {
	switch metric {
	case RPS:
		return fmt.Sprintf("%.1f req/s", v)
	case Errors:
		return fmt.Sprintf("%.2f%%", v)
	}
	switch {
	case v >= 100:
		return fmt.Sprintf("%.0f ms", v)
	case v >= 10:
		return fmt.Sprintf("%.1f ms", v)
	}
	return fmt.Sprintf("%.2f ms", v)
}

// DateText writes a run's date as "12 Dec", with the year when it is not
// the year of ref, or as "16:19" on ref's own day.
func DateText(t, ref time.Time) string {
	if t.YearDay() == ref.YearDay() && t.Year() == ref.Year() {
		return t.Format("15:04") // the same day as the latest run
	}
	if t.Year() != ref.Year() {
		return t.Format("2 Jan 2006")
	}
	return t.Format("2 Jan")
}

// TestText is a step's test result in words.
func TestText(p Point) string {
	switch {
	case p.Change == nil:
		return ""
	case p.Status == "" || p.Status == baseline.StatusUntested || p.P == nil:
		return "not tested"
	case p.Status == baseline.StatusWorse || p.Status == baseline.StatusBetter || p.Status == baseline.StatusRegression:
		return "significant, " + PText(*p.P)
	}
	return "noise, " + PText(*p.P)
}

// PText writes a p-value: "p = 0.012", "p < 0.001".
func PText(p float64) string {
	s := stats.FormatP(p)
	if strings.HasPrefix(s, "<") {
		return "p " + s
	}
	return "p = " + s
}

// lastTest is the clause about the latest step's test.
func lastTest(metric string, p Point) string {
	switch {
	case p.Status == "" || p.Status == baseline.StatusUntested || p.P == nil:
		return fmt.Sprintf("the last change was not tested (a run needs %d or more per-second windows with requests), so it may be noise", baseline.MinWindows)
	case p.Status == baseline.StatusWorse || p.Status == baseline.StatusRegression:
		what := "slowdown"
		if metric == Errors {
			what = "rise in errors"
		}
		return fmt.Sprintf("the last change was a real %s (%s, medium confidence)", what, PText(*p.P))
	case p.Status == baseline.StatusBetter:
		return fmt.Sprintf("the last change was a real improvement (%s, medium confidence)", PText(*p.P))
	}
	return fmt.Sprintf("the last change is within run-to-run noise (%s)", PText(*p.P))
}

// read writes the trend in plain English.
func (t *Trend) read() string {
	name := metricName(t.Metric)
	if t.Comparable < 2 {
		s := fmt.Sprintf("Only one run with this load (%s), so there is no trend yet: run the same benchmark again.", t.Shape)
		if len(t.OtherShapes) > 0 {
			s = fmt.Sprintf("Only one run with the latest load (%s); the others used a different load, so there is no trend yet: run the same benchmark again.", t.Shape)
		}
		return s
	}
	last := t.latestPoint()
	if t.Streak == 0 {
		var vals []float64
		for _, p := range t.Points {
			if p.Comparable {
				vals = append(vals, p.Value)
			}
		}
		lo, hi := vals[0], vals[0]
		for _, v := range vals {
			lo, hi = math.Min(lo, v), math.Max(hi, v)
		}
		return fmt.Sprintf("%s held steady in the last run (%s); over %d comparable runs it ranged from %s to %s.",
			name, ChangeText(t.Metric, *last.Change), len(vals), ValueText(t.Metric, lo), ValueText(t.Metric, hi))
	}
	head := t.Headline()
	s := head + ": " + lastTest(t.Metric, last) + "."
	if t.StreakDirection == DirWorse && t.Streak >= 3 && !anySignificant(t) {
		s += " No single step is significant, but a steady drift is worth a closer look."
	}
	return s
}

// Headline is the streak in words ("p99 has risen 3 runs in a row, +18%
// since 12 Dec"), or "" when the last step was flat or there is none.
func (t *Trend) Headline() string {
	if t.Streak == 0 || len(t.Points) == 0 {
		return ""
	}
	name := metricName(t.Metric)
	last := t.latestPoint()
	since := ""
	if t.Since != nil && t.SinceChange != nil {
		since = fmt.Sprintf(", %s since %s", ChangeText(t.Metric, *t.SinceChange), DateText(*t.Since, last.CreatedAt))
	}
	v := verb(t.Metric, t.StreakDirection)
	if t.Streak == 1 {
		past := map[string]string{"risen": "rose", "fallen": "fell"}[v]
		return fmt.Sprintf("%s %s in the last run%s", name, past, since)
	}
	return fmt.Sprintf("%s has %s %d runs in a row%s", name, v, t.Streak, since)
}

// LastSignificant reports whether the latest step was a significant worsening.
func (t *Trend) LastSignificant() bool {
	if len(t.Points) == 0 {
		return false
	}
	st := t.latestPoint().Status
	return st == baseline.StatusWorse || st == baseline.StatusRegression
}

func anySignificant(t *Trend) bool {
	n := 0
	for i := len(t.Points) - 1; i >= 0 && n < t.Streak; i-- {
		p := t.Points[i]
		if !p.Comparable || p.Change == nil {
			continue
		}
		n++
		if p.Status == baseline.StatusWorse || p.Status == baseline.StatusRegression {
			return true
		}
	}
	return false
}

// ShortID is the 8 characters of a run id that tell runs apart: the start of
// a server id (a UUID), the end of a CLI one ("cli-" and the start time in
// nanoseconds, whose first digits stay the same for days). The web UI's
// shortRunId (web/js/trendmodel.js) is the same rule.
func ShortID(id string) string {
	if len(id) <= 8 {
		return id
	}
	if strings.HasPrefix(id, "cli-") {
		return id[len(id)-8:]
	}
	return id[:8]
}
