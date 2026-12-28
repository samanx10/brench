package loadtest

import (
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestCheckTemplates(t *testing.T) {
	users := &DataSet{name: "users.csv", cols: []string{"name", "qty"}, rows: [][]string{{"alice", "1"}}}
	sets := DataSets{"users.csv": users}
	withData := func(c models.TestConfig) models.TestConfig {
		c.Data = &models.DataSource{File: "users.csv"}
		return c
	}
	steps := func(s ...models.Step) *models.Scenario { return &models.Scenario{Steps: s} }
	for _, tc := range []struct {
		name string
		cfg  models.TestConfig
		want string // "" = no error
	}{
		{"column ok", withData(models.TestConfig{URL: "http://x/u/{{.Data.name}}"}), ""},
		{"column typo", withData(models.TestConfig{URL: "http://x/u?n={{.Data.nam}}"}),
			`{{.Data.nam}} in the URL: users.csv has no column "nam" (columns: name, qty); did you mean {{.Data.name}}?`},
		{"column far off", withData(models.TestConfig{URL: "http://x/", Body: `{"e":"{{.Data.email}}"}`}),
			`{{.Data.email}} in the body: users.csv has no column "email" (columns: name, qty)`},
		{"no data", models.TestConfig{URL: "http://x/?u={{.Data.name}}"},
			`{{.Data.name}} in the URL: this run has no test data`},
		{"header", withData(models.TestConfig{URL: "http://x/", Headers: map[string]string{"x-user": "{{.Data.nam}}"}}),
			`{{.Data.nam}} in header X-User`},
		{"guarded data still checked", withData(models.TestConfig{URL: "http://x/", Body: `{{or .Data.nam "x"}}`}),
			`did you mean {{.Data.name}}?`},
		{"unclosed in URL", withData(models.TestConfig{URL: "http://x/?u={{.Data.name"}),
			`the URL has a template that does not parse (unclosed action): close every {{ with }}`},
		{"literal braces in JSON body", models.TestConfig{URL: "http://x/", Body: `{{"a": 1}}`}, ""},
		{"vars not extracted", models.TestConfig{URL: "http://x/", Scenario: steps(
			models.Step{URL: "http://x/login", Extract: map[string]string{"token": "token"}},
			models.Step{URL: "http://x/a", Headers: map[string]string{"Authorization": "Bearer {{.Vars.tokn}}"}})},
			`{{.Vars.tokn}} in header Authorization: no step extracts "tokn" (extracted: token); did you mean {{.Vars.token}}?`},
		{"vars none extracted", models.TestConfig{URL: "http://x/{{.Vars.id}}"},
			`no step extracts "id", so it would send "<no value>"`},
		{"vars guarded", models.TestConfig{URL: "http://x/", Body: `{{or .Vars.id "0"}}{{if .Vars.x}}y{{end}}`}, ""},
		{"vars extracted later", models.TestConfig{URL: "http://x/", Scenario: steps(
			models.Step{URL: "http://x/a/{{.Vars.id}}"},
			models.Step{URL: "http://x/b", Extract: map[string]string{"id": "id"}})}, ""},
		{"sequence: extracted later", models.TestConfig{URL: "http://x/", Scenario: &models.Scenario{Mode: models.ScenarioSequence, Steps: []models.Step{
			{Name: "item", URL: "http://x/a/{{.Vars.id}}"},
			{Name: "login", URL: "http://x/b", Extract: map[string]string{"id": "id"}}}}},
			`scenario step 0 (item): {{.Vars.id}} in the URL: no earlier step extracts "id" (step 1 (login) does, after this one; sequence mode starts each iteration with no values), so it would send "<no value>"`},
		{"sequence: extracted before", models.TestConfig{URL: "http://x/", Scenario: &models.Scenario{Mode: models.ScenarioSequence, Steps: []models.Step{
			{URL: "http://x/b", Extract: map[string]string{"id": "id"}},
			{URL: "http://x/a/{{.Vars.id}}"}}}}, ""},
		{"sequence: later once step", models.TestConfig{URL: "http://x/", Scenario: &models.Scenario{Mode: models.ScenarioSequence, Steps: []models.Step{
			{URL: "http://x/a/{{.Vars.id}}"},
			{URL: "http://x/b", Once: true, Extract: map[string]string{"id": "id"}}}}}, ""},
		{"weighted: own extract only", models.TestConfig{URL: "http://x/", Scenario: steps(
			models.Step{URL: "http://x/a/{{.Vars.id}}", Extract: map[string]string{"id": "id"}},
			models.Step{URL: "http://x/c"})},
			`only this step extracts "id", after its request`},
		{"once steps in order", models.TestConfig{URL: "http://x/", Scenario: steps(
			models.Step{Name: "a", URL: "http://x/a/{{.Vars.id}}", Once: true},
			models.Step{Name: "b", URL: "http://x/b", Once: true, Extract: map[string]string{"id": "id"}},
			models.Step{URL: "http://x/c/{{.Vars.id}}"})},
			`no earlier step extracts "id" (step 1 (b) does, but once steps run first, in order)`},
		{"step data", models.TestConfig{URL: "http://x/", Scenario: steps(
			models.Step{URL: "http://x/a/{{.Data.qty}}", Data: &models.DataSource{File: "users.csv"}})}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckTemplates(tc.cfg, sets)
			switch {
			case tc.want == "" && err != nil:
				t.Fatalf("unexpected error: %v", err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
				t.Fatalf("error %v\nwant it to contain %q", err, tc.want)
			}
		})
	}
}
