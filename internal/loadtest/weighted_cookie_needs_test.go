package loadtest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// TestWeightedStepWaitsForItsCookies: a weighted step that needs only a
// cookie (needsCookies) waits until another step has put it in the virtual
// user's jar. Before, a cookie-only step picked first went out without the
// cookie and failed with 401 (Sprint 9 remaining item).
func TestWeightedStepWaitsForItsCookies(t *testing.T) {
	var bad, good atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "s1", Path: "/"})
		case "/welcome":
			if c, err := r.Cookie("sid"); err != nil || c.Value != "s1" {
				bad.Add(1)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			good.Add(1)
		}
	}))
	t.Cleanup(srv.Close)
	cfg := models.TestConfig{
		URL: srv.URL, DurationSeconds: 1, Workers: 4, TimeoutSeconds: 5,
		Scenario: &models.Scenario{Mode: models.ScenarioWeighted, Cookies: true, Steps: []models.Step{
			{Name: "login", Method: "POST", URL: srv.URL + "/login", Weight: 1},
			{Name: "welcome", URL: srv.URL + "/welcome", Weight: 50, NeedsCookies: []string{"sid"}},
		}},
	}
	fr := runEngine(t, cfg)
	if bad.Load() != 0 || good.Load() == 0 {
		t.Fatalf("server saw %d good and %d cookie-less welcome requests", good.Load(), bad.Load())
	}
	if w := fr.Steps[1]; w.Failed != 0 || w.Skipped == 0 {
		t.Fatalf("welcome step %+v: want no failures and skipped picks before login", w)
	}
}

func TestNeedsCookiesPlan(t *testing.T) {
	steps := []models.Step{{URL: "http://x/login"}, {URL: "http://x/a", NeedsCookies: []string{"sid", " sid ", ""}}}
	if _, err := newPlan(models.TestConfig{URL: "http://x/", Scenario: &models.Scenario{Steps: steps}}); err == nil || !strings.Contains(err.Error(), "cookies: true") {
		t.Fatalf("needsCookies without a jar: %v", err)
	}
	p, err := newPlan(models.TestConfig{URL: "http://x/", Scenario: &models.Scenario{Cookies: true, Steps: steps}})
	if err != nil || !p.deferring || len(p.steps[1].needCookies) != 1 {
		t.Fatalf("plan %+v err %v", p, err)
	}
	if p.ready(1, nil, nil) || !p.ready(1, nil, map[string]bool{"sid": true}) {
		t.Fatal("ready must follow the jar's cookie names")
	}
	// Sequence mode runs in order and ignores it (no jar error either).
	p, err = newPlan(models.TestConfig{URL: "http://x/", Scenario: &models.Scenario{Mode: models.ScenarioSequence, Steps: steps}})
	if err != nil || p.deferring {
		t.Fatalf("sequence: %v deferring %v", err, p != nil && p.deferring)
	}
}

// A cookie the server deletes no longer counts as held.
func TestStoreCookiesTracksDeletes(t *testing.T) {
	s := &sender{}
	s.resetJar()
	u, _ := http.NewRequest("GET", "http://x/", nil)
	s.storeCookies(u.URL, []*http.Cookie{{Name: "sid", Value: "1"}})
	if !s.jarNames["sid"] {
		t.Fatal("sid not held")
	}
	s.storeCookies(u.URL, []*http.Cookie{{Name: "sid", Value: "", MaxAge: -1}})
	if s.jarNames["sid"] {
		t.Fatal("deleted sid still held")
	}
	s.storeCookies(u.URL, []*http.Cookie{{Name: "sid", Value: "2"}})
	s.resetJar()
	if s.jarNames["sid"] {
		t.Fatal("a fresh jar holds nothing")
	}
}
