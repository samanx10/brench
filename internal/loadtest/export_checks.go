package loadtest

import "github.com/samanx10/brench/internal/models"

// LiveChecks returns the response check counts and the test-data use so far
// (the entries FinalResult.checks and .data will hold), cheaply enough to
// call once a second: it sums the shards' check counters only, unlike
// MetricsView. Both are nil for a run without checks or data; once the run
// has finished they are the final values.
func (e *Engine) LiveChecks() ([]models.CheckStat, []models.DataReport) {
	e.mu.Lock()
	final, started := e.final, e.startedAt != nil
	e.mu.Unlock()
	if final != nil {
		return final.Checks, final.Data
	}
	if !started || e.rec == nil || e.plan == nil {
		return nil, nil
	}
	var t totals
	for _, sh := range e.rec.shards {
		sh.mu.Lock()
		if t.checks == nil && len(sh.checks) > 0 {
			t.checks = make([]checkAcc, len(sh.checks))
		}
		for i := range sh.checks {
			t.checks[i].pass += sh.checks[i].pass
			t.checks[i].fail += sh.checks[i].fail
		}
		sh.mu.Unlock()
	}
	return t.checkStats(e.plan.checks), e.dataReports(e.measured())
}

// MergeCheckStats adds several agents' check counts check by check (by step
// and name), like the final merge of their partial results.
func MergeCheckStats(lists ...[]models.CheckStat) []models.CheckStat {
	parts := make([]*Partial, len(lists))
	for i, l := range lists {
		parts[i] = &Partial{Checks: l}
	}
	return mergeChecks(parts)
}

// MergeDataReports merges several agents' data reports source by source,
// like the final merge of their partial results.
func MergeDataReports(lists ...[]models.DataReport) []models.DataReport {
	parts := make([]*Partial, len(lists))
	for i, l := range lists {
		parts[i] = &Partial{Data: l}
	}
	return mergeDataReports(parts)
}
