package insights

import (
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// workerRun is a closed run with worker stages 2 -> 8 workers over 12 s.
func workerRun(p50 func(w float64) float64, rps func(w float64) float64) models.FinalResult {
	r := closedRun()
	r.Test.Config.Workers = 8
	r.Intervals = nil
	for i := range 12 {
		w := 2.0
		if i >= 6 {
			w = 8
		}
		r.Intervals = append(r.Intervals, models.IntervalStat{T: float64(i + 1), Requests: int64(rps(w)), OK: int64(rps(w)),
			RPS: rps(w), P50Ms: p50(w), P95Ms: p50(w) * 1.2, P99Ms: p50(w) * 1.5, MaxMs: p50(w) * 2, Workers: w})
	}
	return r
}

func TestWorkersLatencyRose(t *testing.T) {
	// 4x the workers, throughput flat, p50 4x: the target queues the extra work.
	r := workerRun(func(w float64) float64 { return w }, func(float64) float64 { return 1000 })
	mustFind(t, Analyze(r), "workers", Warning, "Latency rose with worker count (p50 2.00 ms at ~2 workers to 8.00 ms at ~8)",
		"1,000 to 1,000 req/s", "4x more workers", "--rate 800")

	// Throughput kept up but latency still rose: info, add a stage.
	r = workerRun(func(w float64) float64 { return w }, func(w float64) float64 { return 500 * w })
	mustFind(t, Analyze(r), "workers", Info, "Latency rose with worker count", "Add a stage above 8 workers")

	// Throughput scaled, latency flat: the target absorbed it.
	r = workerRun(func(float64) float64 { return 2 }, func(w float64) float64 { return 500 * w })
	mustFind(t, Analyze(r), "workers", Info, "Throughput grew with workers (1,000 req/s at ~2 to 4,000 at ~8) and p50 held")
}

func TestWorkersNotWithoutStages(t *testing.T) {
	r := closedRun()
	mustNot(t, Analyze(r), "workers")
	// flat latency and throughput that did not grow: nothing to say
	r = workerRun(func(float64) float64 { return 2 }, func(float64) float64 { return 1000 })
	mustNot(t, Analyze(r), "workers")
}
