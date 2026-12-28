package loadtest

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// TestRequestsRecordedInConfig: a -n run records its count in the config
// (history groups by it instead of the 3600 s cap), and a config that
// carries a count (a rerun of a stored run) sends that many.
func TestRequestsRecordedInConfig(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer srv.Close()
	cfg := models.TestConfig{URL: srv.URL, DurationSeconds: 3600, Workers: 2, TimeoutSeconds: 5}
	fr := runData(t, cfg, 7, nil)
	if fr.Test.Config.Requests != 7 || fr.Metrics.TotalRequests != 7 {
		t.Fatalf("-n 7: config requests %d, total %d", fr.Test.Config.Requests, fr.Metrics.TotalRequests)
	}
	rerun := fr.Test.Config
	rerun.Requests = 4
	hits.Store(0)
	fr = runData(t, rerun, 0, nil)
	if fr.Metrics.TotalRequests != 4 || hits.Load() != 4 || fr.Test.Config.Requests != 4 {
		t.Fatalf("stored count 4: total %d, server saw %d, config %d", fr.Metrics.TotalRequests, hits.Load(), fr.Test.Config.Requests)
	}
	// A timed run records none.
	timed := runData(t, models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 1, TimeoutSeconds: 5}, 0, nil)
	if timed.Test.Config.Requests != 0 {
		t.Fatalf("timed run: requests %d", timed.Test.Config.Requests)
	}
	bad := cfg
	bad.Requests = -1
	if err := ValidateConfig(bad, testLimits()); err == nil {
		t.Fatal("requests -1 accepted")
	}
}
