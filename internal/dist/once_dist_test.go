package dist

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// TestDistOnceStepsAtFixedRate: two agents split a fixed rate; each sets
// its virtual users up with the once step before their first arrival, the
// set-ups take no slot, and a fast target needs only a few of them.
func TestDistOnceStepsAtFixedRate(t *testing.T) {
	var logins, items, bad atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			logins.Add(1)
			w.Write([]byte(`{"token": "t"}`))
		case "/item":
			items.Add(1)
			if r.Header.Get("Authorization") != "Bearer t" {
				bad.Add(1)
				w.WriteHeader(401)
			}
		}
	}))
	t.Cleanup(srv.Close)
	opts := AgentOptions{Limits: testLimits(true), Progress: 200 * time.Millisecond}
	eps := []Endpoint{pipeAgent(t, "a", opts), pipeAgent(t, "b", opts)}
	cfg := models.TestConfig{URL: srv.URL, Method: "GET", DurationSeconds: 2, RequestsPerSecond: 100, Workers: 40, TimeoutSeconds: 5,
		Scenario: &models.Scenario{Steps: []models.Step{
			{Name: "login", Method: "POST", URL: srv.URL + "/login", Once: true, Extract: map[string]string{"token": "token"}},
			{Name: "item", URL: srv.URL + "/item", Headers: map[string]string{"Authorization": "Bearer {{.Vars.token}}"}},
		}}}
	res, err := Run(context.Background(), "once", cfg, eps, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if n := logins.Load(); n < 2 || n > 12 {
		t.Fatalf("login ran %d times across two agents at 100 req/s, want a handful", n)
	}
	if bad.Load() != 0 {
		t.Fatalf("%d items without the token", bad.Load())
	}
	fr := res.Final
	if len(fr.Steps) != 2 || fr.Steps[0].Requests != logins.Load() {
		t.Fatalf("steps %+v, logins %d", fr.Steps, logins.Load())
	}
	if got := fr.Steps[1].Requests + fr.Metrics.DroppedIterations; got != 200 {
		t.Fatalf("item %d + dropped %d, want the 200 slots", fr.Steps[1].Requests, fr.Metrics.DroppedIterations)
	}
}
