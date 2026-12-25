package dist

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// 100 req/s over two agents, one reports: the merged result said target
// 100 against 50 measured, a "fell behind" that never happened.
func TestPartialMergeTargetIsTheReportingShares(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer ts.Close()
	full := models.TestConfig{URL: ts.URL, Method: "GET", Executor: models.ExecutorConstantRate, RequestsPerSecond: 100, Workers: 10, DurationSeconds: 2, TimeoutSeconds: 5}
	shares, err := SplitConfig(full, 2)
	if err != nil {
		t.Fatal(err)
	}
	eng := loadtest.NewEngine("a1", shares[0], testLimits(true))
	if err := eng.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	eng.Wait()
	now := time.Now()
	fr, err := loadtest.MergePartials(models.Test{ID: "x", Config: full, Status: models.StatusCompleted, StartedAt: &now, EndedAt: &now}, []*loadtest.Partial{eng.Partial()})
	if err != nil {
		t.Fatal(err)
	}
	if fr.TargetRPS != 50 || fr.Test.Config.RequestsPerSecond != 100 {
		t.Fatalf("targetRps %v (config %d), want the reporting share 50", fr.TargetRPS, fr.Test.Config.RequestsPerSecond)
	}
}
