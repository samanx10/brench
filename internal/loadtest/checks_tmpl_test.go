package loadtest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// TestNotContainsTemplateRenders: notContains: "{{.Data.word}}" used to be
// compared as written, so it passed on a body holding the word.
func TestNotContainsTemplateRenders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"q": %q}`, r.URL.Query().Get("q"))
	}))
	defer srv.Close()
	no := false
	cfg := models.TestConfig{URL: srv.URL + "/?q={{.Data.word}}", DurationSeconds: 20, Workers: 1, TimeoutSeconds: 5,
		Data: &models.DataSource{Rows: []map[string]string{{"word": "secret"}}},
		Check: []models.Check{
			{NotContains: "{{.Data.word}}"},
			{JSON: "q", NotContains: "{{.Data.word}}"},
			{Contains: "{{.Data.word}}", NotContains: "nope"},
			{JSON: "q", Exists: &no, Name: "control"},
		}}
	fr := runData(t, cfg, 3, nil)
	want := []int64{0, 0, 3, 0}
	for i, c := range fr.Checks {
		if c.Passes != want[i] || c.Passes+c.Fails != 3 {
			t.Errorf("%s: %d passed, %d failed; want %d passed", c.Name, c.Passes, c.Fails, want[i])
		}
	}
}

// TestCheckTemplateTypoRefusedAtPlanTime: a typo in a check's template is
// refused before the run, like one in the URL, headers or body.
func TestCheckTemplateTypoRefusedAtPlanTime(t *testing.T) {
	for _, c := range []models.Check{{NotContains: "{{.Data.emial}}"}, {Contains: "{{.Data.emial}}"}, {JSON: "a", Equals: ptrText("{{.Data.emial}}")}} {
		cfg := models.TestConfig{URL: "http://127.0.0.1:1/", Workers: 1, DurationSeconds: 1,
			Data:  &models.DataSource{Rows: []map[string]string{{"email": "a@x"}}},
			Check: []models.Check{c}}
		_, err := newPlan(cfg)
		if err == nil || !strings.Contains(err.Error(), "did you mean {{.Data.email}}") {
			t.Fatalf("%+v: err = %v", c, err)
		}
	}
	cfg := models.TestConfig{Workers: 1, DurationSeconds: 1, Scenario: &models.Scenario{Mode: models.ScenarioSequence, Steps: []models.Step{
		{URL: "http://127.0.0.1:1/a", Extract: map[string]string{"id": "id"}, Check: []models.Check{{JSON: "id", Equals: ptrText("{{.Vars.id}}")}}},
	}}}
	if _, err := newPlan(cfg); err != nil {
		t.Fatalf("a check on the value its own response extracts: %v", err)
	}
}
