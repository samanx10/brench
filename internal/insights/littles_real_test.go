package insights_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/insights"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// The closed-loop littles-law warning on a real run: a fast local server
// answers 256 KiB, and a regex check on every body keeps each worker busy
// inside brench (checks run after the response is timed) for longer than
// the request itself. Throughput x mean latency is then far below the
// workers; on the maintainer's Windows box 115.8 req/s x 9.97 ms = 1.15 of
// 8 workers, 14%, and the finding read "Workers waited on the target only
// 14% of the time".
func TestLittlesLawFiresOnARealClosedRun(t *testing.T) {
	if testing.Short() {
		t.Skip("a 3 s run")
	}
	body := []byte(strings.Repeat("abcdefghijklmnopqrstuvwxyz", 256*1024/26))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(body) }))
	defer srv.Close()
	limits := models.DefaultLimits()
	limits.AllowPrivate = true
	cfg := models.TestConfig{URL: srv.URL, Method: "GET", Workers: 4, DurationSeconds: 3, TimeoutSeconds: 10,
		Check: []models.Check{{Matches: `(x+y|z+w|.)+$`}}}
	eng := loadtest.NewEngine("littles-real", cfg, limits)
	if err := eng.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	eng.Wait()
	fr := eng.FinalResult()
	inflight := fr.Throughput * fr.Latency.Avg / 1000
	busy := inflight / float64(cfg.Workers)
	var got *insights.Finding
	for _, f := range insights.Analyze(fr).Findings {
		if f.ID == "littles-law" {
			got = &f
		}
	}
	t.Logf("%d requests, %.1f req/s x %.2f ms = %.2f in flight of %d workers (%.0f%%)", fr.Metrics.TotalRequests, fr.Throughput, fr.Latency.Avg, inflight, cfg.Workers, 100*busy)
	if fr.Metrics.TotalRequests < insights.MinSamplesP99 {
		t.Skipf("only %d requests: too few for the rule on this machine", fr.Metrics.TotalRequests)
	}
	if busy >= insights.LittleBusyMin {
		t.Fatalf("workers were busy %.0f%% of the time: the check did not keep brench busy, the test setup is wrong", 100*busy)
	}
	if got == nil || got.Severity != insights.Warning || !strings.Contains(got.Title, "brench set the pace") {
		t.Fatalf("littles-law did not fire: %+v", insights.Analyze(fr).Findings)
	}
}
