package insights

import (
	"fmt"
	"sort"
	"strings"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/trend"
)

// TrendMinSteps is the shortest worsening streak, ending at this run, that
// the trend rule reports: this run and the one before it each got worse
// than the run before them (three comparable runs).
const TrendMinSteps = 2

// TrendWindow is how many of the target's runs, this one included, the
// trend rule reads.
const TrendWindow = 10

// trendMetrics are the metrics the trend rule follows, in priority order:
// p99 is what users feel at the tail, then the median, throughput and
// errors. The finding names one metric; brench history trend --metric
// shows any of them.
var trendMetrics = []string{trend.P99, trend.P50, trend.RPS, trend.Errors}

// ruleTrend reads this run against the earlier runs of the same target and
// load shape (Extra.History): does it continue a worsening streak? Only the
// last step is tested (the baseline test over per-second windows); a
// streak whose last step is significant is a warning, one within noise or
// untested is info and says so.
func ruleTrend(c *ctx) []Finding {
	if len(c.x.History) == 0 || c.r.Test.Status != models.StatusCompleted || c.total == 0 {
		return nil
	}
	target := trend.Target(c.r)
	runs := []models.FinalResult{}
	for _, h := range c.x.History {
		if h.Test.ID == c.r.Test.ID || h.Test.Status != models.StatusCompleted || h.Metrics.TotalRequests == 0 {
			continue
		}
		if !h.Test.CreatedAt.Before(c.r.Test.CreatedAt) || trend.Target(h) != target {
			continue
		}
		runs = append(runs, h)
	}
	if len(runs) < TrendMinSteps {
		return nil
	}
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].Test.CreatedAt.Before(runs[j].Test.CreatedAt) })
	runs = append(runs, c.r)
	var best *trend.Trend
	for _, m := range trendMetrics {
		tr, err := trend.Of(runs, target, trend.Options{Metric: m, Last: TrendWindow, SkipTests: true})
		if err != nil || tr.StreakDirection != trend.DirWorse || tr.Streak < TrendMinSteps {
			continue
		}
		// trendMetrics is in priority order (p99 first): a later metric wins
		// only when its last step is significant and the earlier one's is not.
		if best == nil || (tr.LastSignificant() && !best.LastSignificant()) {
			t := tr
			best = &t
		}
	}
	if best == nil {
		return nil
	}
	sev := Info
	if best.LastSignificant() {
		sev = Warning
	}
	return one(Finding{ID: "trend", Severity: sev, score: float64(best.Streak),
		Title:  best.Headline(),
		Detail: best.Reading + fmt.Sprintf(" Read from %d earlier runs of this target with the same load (%s).", best.Comparable-1, best.Shape),
		Next:   fmt.Sprintf("brench history trend %s --metric %s shows every run; brench gate --baseline-target confirms a slowdown in alternating rounds.", trendURL(target), best.Metric)})
}

// trendURL is the URL part of a target ("GET http://x/ (scenario...)"),
// for a command line.
func trendURL(target string) string {
	_, u, ok := strings.Cut(target, " ")
	if !ok {
		return target
	}
	u, _, _ = strings.Cut(u, " ")
	return u
}
