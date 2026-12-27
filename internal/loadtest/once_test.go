package loadtest

import (
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func onceScenario(url, mode string) *models.Scenario {
	return &models.Scenario{Mode: mode, Steps: []models.Step{
		{Name: "login", Method: "POST", URL: url + "/login", Once: true,
			Extract: map[string]string{"id": "data.id", "token": "data.token"}},
		{Name: "item", URL: url + "/item?id={{.Vars.id}}", Headers: map[string]string{"Authorization": "Bearer {{.Vars.token}}"}},
	}}
}

// A once step runs once per virtual user, before the others, and its
// extracted values stay for every later iteration, in both modes.
func TestOnceStepRunsOncePerVirtualUser(t *testing.T) {
	for _, mode := range []string{models.ScenarioWeighted, models.ScenarioSequence} {
		t.Run(mode, func(t *testing.T) {
			srv := newScenarioServer(t)
			cfg := models.TestConfig{
				URL: srv.URL, DurationSeconds: 1, Workers: 4, TimeoutSeconds: 5,
				Scenario: onceScenario(srv.URL, mode),
			}
			fr := runEngine(t, cfg)
			if srv.next.Load() != 4 {
				t.Fatalf("login ran %d times, want once per worker (4)", srv.next.Load())
			}
			if srv.bad.Load() != 0 || srv.good.Load() < 20 {
				t.Fatalf("items: %d good, %d bad: the once step's values did not stay", srv.good.Load(), srv.bad.Load())
			}
			if len(fr.Steps) != 2 || fr.Steps[0].Name != "login" || fr.Steps[0].Requests != 4 || fr.Steps[0].Failed != 0 {
				t.Fatalf("steps %+v", fr.Steps)
			}
			if fr.Steps[1].Requests != srv.good.Load() {
				t.Fatalf("item step counted %d, server saw %d", fr.Steps[1].Requests, srv.good.Load())
			}
		})
	}
}

// A set-up that fails runs again on the virtual user's next iteration.
func TestOnceStepRetriesAfterFailure(t *testing.T) {
	srv := newScenarioServer(t)
	cfg := models.TestConfig{
		URL: srv.URL, DurationSeconds: 1, Workers: 1, TimeoutSeconds: 5,
		Scenario: &models.Scenario{Steps: []models.Step{
			{Name: "broken", URL: srv.URL + "/missing", Once: true},
			{Name: "item", URL: srv.URL + "/item"},
		}},
	}
	fr := runEngine(t, cfg)
	if fr.Steps[0].Requests < 10 || fr.Steps[0].Failed != fr.Steps[0].Requests {
		t.Fatalf("a failing once step should run again every iteration: %+v", fr.Steps[0])
	}
	if fr.Steps[1].Requests != 0 {
		t.Fatalf("no item request should run before the set-up succeeds: %+v", fr.Steps[1])
	}
}

func TestOnceEveryStepRefused(t *testing.T) {
	cfg := models.TestConfig{
		URL: "https://example.com", DurationSeconds: 1, Workers: 1, TimeoutSeconds: 5,
		Scenario: &models.Scenario{Steps: []models.Step{{URL: "https://example.com/a", Once: true}}},
	}
	err := ValidateConfig(cfg, models.DefaultLimits())
	if err == nil || !strings.Contains(err.Error(), "once") {
		t.Fatalf("want a once error, got %v", err)
	}
}

// At a fixed rate, virtual users start only as the rate needs them, each
// sets up before its first arrival, and the set-up takes no arrival slot:
// against a fast target a handful of users carry the whole rate.
func TestOnceStepAtFixedRate(t *testing.T) {
	for _, mode := range []string{models.ScenarioWeighted, models.ScenarioSequence} {
		t.Run(mode, func(t *testing.T) {
			srv := newScenarioServer(t)
			cfg := models.TestConfig{
				URL: srv.URL, DurationSeconds: 2, RequestsPerSecond: 100, Workers: 50, TimeoutSeconds: 5,
				Scenario: onceScenario(srv.URL, mode),
			}
			fr := runEngine(t, cfg)
			logins := srv.next.Load()
			if logins < 1 || logins > 10 {
				t.Fatalf("login ran %d times at 100 req/s against a fast target, want a handful", logins)
			}
			if srv.bad.Load() != 0 {
				t.Fatalf("%d items without a valid login", srv.bad.Load())
			}
			login, item := fr.Steps[0], fr.Steps[1]
			if login.Name != "login" || login.Requests != logins || login.Failed != 0 {
				t.Fatalf("login step %+v, server saw %d", login, logins)
			}
			// every slot goes to the item step, sent or dropped
			if item.Requests+fr.Metrics.DroppedIterations != 200 {
				t.Fatalf("item %d + dropped %d, want the 200 slots", item.Requests, fr.Metrics.DroppedIterations)
			}
			if fr.Metrics.TotalRequests != item.Requests+login.Requests {
				t.Fatalf("total %d, steps %d + %d", fr.Metrics.TotalRequests, item.Requests, login.Requests)
			}
		})
	}
}
