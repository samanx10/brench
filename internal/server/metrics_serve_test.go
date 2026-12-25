package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/metrics"
)

// serve's /metrics publishes the families of brench run --prometheus
// (internal/metrics), with a test_id label, checks included.
func TestServeMetricsUseRunNames(t *testing.T) {
	target := quietTarget(t)
	s := newTestServer()
	defer stopAll(s)
	if w := httptest.NewRecorder(); true {
		s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		if strings.TrimSpace(w.Body.String()) != "# no active test" {
			t.Errorf("idle /metrics = %q", w.Body.String())
		}
	}
	w := post(s, "/api/tests", `{"name":"svc","url":"`+target.URL+`/","executor":"constant-rate","requestsPerSecond":50,"durationSeconds":1,"timeoutSeconds":5,"workers":5,"check":[{"status":"2xx"}]}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("POST /api/tests = %d %s", w.Code, w.Body.String())
	}
	var created struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	if created.ID == "" {
		t.Fatalf("no id in %s", w.Body.String())
	}
	deadline := time.Now().Add(10 * time.Second)
	var body string
	for time.Now().Before(deadline) {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		body = rec.Body.String()
		if strings.Contains(body, `phase="done"} 1`) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	samples, types, err := metrics.ParseProm(body)
	if err != nil {
		t.Fatalf("%v\n%s", err, body)
	}
	ok := samples[`brench_requests_total{outcome="ok",protocol="http",run="svc",test_id="`+created.ID+`"}`]
	pass := samples[`brench_checks_total{check="status is 2xx",outcome="pass",protocol="http",run="svc",test_id="`+created.ID+`"}`]
	if ok < 1 || pass != ok {
		t.Errorf("requests ok %v, checks passed %v: want the same, at least 1\n%s", ok, pass, body)
	}
	if types["brench_latency_seconds"] != "histogram" {
		t.Errorf("no latency histogram: %v", types)
	}
	for _, old := range []string{`status="success"`, "brench_rps", "brench_latency_ms"} {
		if strings.Contains(body, old) {
			t.Errorf("/metrics still has the old %s", old)
		}
	}
}
