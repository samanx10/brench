package loadtest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// TestCountExcludesSetUps: -n counts iterations, and a virtual user's
// set-up (its once steps) is not one of them, in a closed loop as at a
// fixed rate. The closed loop used to count set-ups toward n (36
// iterations + 4 logins for -n 40) while a fixed rate ran 40 iterations
// plus the logins.
func TestCountExcludesSetUps(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	for _, rate := range []int{0, 50} {
		for _, mode := range []string{models.ScenarioSequence, ""} {
			cfg := models.TestConfig{DurationSeconds: 20, Workers: 4, MaxInFlight: 4, TimeoutSeconds: 5, RequestsPerSecond: rate,
				Scenario: &models.Scenario{Mode: mode, Steps: []models.Step{
					{Name: "login", URL: srv.URL + "/l", Once: true}, {Name: "a", URL: srv.URL + "/a"}, {Name: "b", URL: srv.URL + "/b"}}}}
			fr := runData(t, cfg, 40, nil)
			logins, a, b := fr.Steps[0].Requests, fr.Steps[1].Requests, fr.Steps[2].Requests
			iters := a + b
			if mode == models.ScenarioSequence {
				iters = a
				if a != b {
					t.Errorf("rate %d sequence: a %d, b %d", rate, a, b)
				}
			}
			if iters != 40 || logins < 1 || logins > 4 {
				t.Errorf("rate %d mode %q: %d iterations and %d set-ups, want 40 iterations plus the set-ups", rate, mode, iters, logins)
			}
		}
	}
}

// TestDroppedSlotsNamedIterations: in a sequence scenario a dropped slot is
// an iteration, and the omission verdict says so.
func TestDroppedSlotsNamedIterations(t *testing.T) {
	r := &models.OmissionReport{Verdict: "x. 5 scheduled requests were never sent because every sender was busy; raise maxInFlight or lower the rate."}
	seq := models.TestConfig{Scenario: &models.Scenario{Mode: models.ScenarioSequence, Steps: []models.Step{{URL: "a"}, {URL: "b"}}}}
	slotWording(r, seq)
	if !strings.Contains(r.Verdict, "5 scheduled iterations were never sent") {
		t.Fatal(r.Verdict)
	}
	r2 := &models.OmissionReport{Verdict: "5 scheduled requests were never sent"}
	slotWording(r2, models.TestConfig{})
	if r2.Verdict != "5 scheduled requests were never sent" {
		t.Fatal(r2.Verdict)
	}
}
