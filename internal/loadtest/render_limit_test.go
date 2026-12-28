package loadtest

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// The body limit (MAX_BODY_BYTES) was checked on the template text only: a
// 40-byte loop rendered megabytes per request ({{range 1000000000}} through
// POST /api/tests or run_benchmark grew without bound). A render over the
// limit now stops, and the request fails with the reason instead of being
// sent.
func TestTemplateRenderIsBounded(t *testing.T) {
	var biggest atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := io.Copy(io.Discard, r.Body)
		if n > biggest.Load() {
			biggest.Store(n)
		}
	}))
	defer srv.Close()
	l := testLimits()
	for _, tc := range []struct {
		name string
		cfg  models.TestConfig
	}{
		{"body", models.TestConfig{URL: srv.URL, Method: "POST", Body: "{{range 600}}{{randString 4096}}{{end}}"}},
		{"url", models.TestConfig{URL: srv.URL + "/?q={{range 600}}{{randString 4096}}{{end}}"}},
		{"header", models.TestConfig{URL: srv.URL, Headers: map[string]string{"X-A": "{{range 600}}{{randString 4096}}{{end}}"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			biggest.Store(0)
			cfg := tc.cfg
			cfg.DurationSeconds, cfg.Workers, cfg.TimeoutSeconds = 1, 1, 5
			if err := ValidateConfig(cfg, l); err != nil {
				t.Fatalf("validate: %v", err)
			}
			fr := runEngine(t, cfg)
			if got := biggest.Load(); got > int64(l.MaxBodyBytes) {
				t.Errorf("a %d-byte body was sent, over the %d-byte limit", got, l.MaxBodyBytes)
			}
			if fr.Metrics.FailedRequests == 0 || fr.Metrics.FailedRequests != fr.Metrics.TotalRequests {
				t.Fatalf("requests %d failed %d: every request is over the limit", fr.Metrics.TotalRequests, fr.Metrics.FailedRequests)
			}
			found := false
			for k := range fr.Metrics.Errors {
				found = found || strings.Contains(k, "MAX_BODY_BYTES")
			}
			if !found {
				t.Errorf("errors %v do not name the limit", fr.Metrics.Errors)
			}
		})
	}
	// under the limit: sent as rendered
	biggest.Store(0)
	fr := runEngine(t, models.TestConfig{URL: srv.URL, Method: "POST", Body: "{{range 4}}{{randString 4096}}{{end}}", DurationSeconds: 1, Workers: 1, TimeoutSeconds: 5})
	if fr.Metrics.FailedRequests != 0 || biggest.Load() != 4*4096 {
		t.Errorf("16 KiB body: failed %d, sent %d bytes", fr.Metrics.FailedRequests, biggest.Load())
	}
}
