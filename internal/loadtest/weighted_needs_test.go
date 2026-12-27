package loadtest

import (
	"math/rand/v2"
	"reflect"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// TestWeightedStepWaitsForItsValues: in weighted mode a step that uses a
// value another step extracts is not sent before that step has run on the
// virtual user: a ready step runs instead and the pick counts as skipped.
// Before, the item step went out with "<no value>" and failed with 401.
func TestWeightedStepWaitsForItsValues(t *testing.T) {
	srv := newScenarioServer(t)
	cfg := models.TestConfig{
		URL: srv.URL, DurationSeconds: 1, Workers: 4, TimeoutSeconds: 5,
		Scenario: &models.Scenario{Mode: models.ScenarioWeighted, Steps: []models.Step{
			{Name: "login", Method: "POST", URL: srv.URL + "/login", Body: `{}`, Weight: 1,
				Extract: map[string]string{"id": "data.id", "token": "data.token"}},
			{Name: "item", URL: srv.URL + "/item?id={{.Vars.id}}", Weight: 50,
				Headers: map[string]string{"Authorization": "Bearer {{.Vars.token}}"}},
		}},
	}
	fr := runEngine(t, cfg)
	if srv.bad.Load() != 0 || srv.good.Load() == 0 {
		t.Fatalf("server saw %d good and %d bad item requests", srv.good.Load(), srv.bad.Load())
	}
	login, item := fr.Steps[0], fr.Steps[1]
	if item.Failed != 0 || item.Requests == 0 || login.Requests == 0 {
		t.Fatalf("steps %+v", fr.Steps)
	}
	if item.Skipped == 0 || login.Skipped != 0 {
		t.Fatalf("the item step is picked before login on each user's first iteration: skipped %d / %d", login.Skipped, item.Skipped)
	}
	if fr.Steps[0].Requests+fr.Steps[1].Requests != fr.Metrics.TotalRequests {
		t.Fatalf("skipped picks are not requests: %d + %d != %d", login.Requests, item.Requests, fr.Metrics.TotalRequests)
	}
}

func TestPlanNeeds(t *testing.T) {
	p, err := newPlanSteps(models.TestConfig{URL: "http://x/", Scenario: &models.Scenario{Steps: []models.Step{
		{URL: "http://x/login", Extract: map[string]string{"token": "token", "next": "next"}},
		{URL: "http://x/a/{{.Vars.token}}?n={{urlquery .Vars.user}}"},                              // user: nobody extracts it
		{URL: "http://x/b/{{(or .Vars.token `rec`)}}", Body: `{{if .Vars.token}}x{{end}}`},         // guarded: no need
		{URL: "http://x/c", Headers: map[string]string{"X-T": "{{slice .Vars.token 1}}"}},          // header template
		{URL: "http://x/page/{{.Vars.next}}", Extract: map[string]string{"next": "next"}},          // its own value
		{URL: "http://x/d", Body: `{"t":"{{with .Vars.next}}{{.}}{{end}}","u":"{{.Vars.token}}"}`}, // with guards next only
	}}})
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{nil, {"token"}, nil, {"token"}, nil, {"token"}}
	for i, st := range p.steps {
		if !reflect.DeepEqual(st.needs, want[i]) {
			t.Errorf("step %d needs %v, want %v", i, st.needs, want[i])
		}
	}
	if !p.deferring {
		t.Fatal("deferring should be on")
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for range 100 {
		if i := p.pickReady(rng, 1, map[string]any{}, nil); !p.ready(i, map[string]any{}, nil) {
			t.Fatalf("picked step %d, not ready", i)
		}
	}
	if i := p.pickReady(rng, 1, map[string]any{"token": "t"}, nil); i != 1 {
		t.Fatalf("a ready pick stays: %d", i)
	}

	// Sequence mode runs steps in order: no needs.
	p, _ = newPlan(models.TestConfig{URL: "http://x/", Scenario: &models.Scenario{Mode: models.ScenarioSequence, Steps: []models.Step{
		{URL: "http://x/login", Extract: map[string]string{"token": "token"}},
		{URL: "http://x/a/{{.Vars.token}}"},
	}}})
	if p.deferring || p.steps[1].needs != nil {
		t.Fatal("sequence mode has no needs")
	}

	// A cycle: nothing is ready, the pick is sent as before.
	p, _ = newPlan(models.TestConfig{URL: "http://x/", Scenario: &models.Scenario{Steps: []models.Step{
		{URL: "http://x/a/{{.Vars.b}}", Extract: map[string]string{"a": "a"}},
		{URL: "http://x/b/{{.Vars.a}}", Extract: map[string]string{"b": "b"}},
	}}})
	if i := p.pickReady(rng, 1, map[string]any{}, nil); i != 1 {
		t.Fatalf("cycle: %d", i)
	}
}
