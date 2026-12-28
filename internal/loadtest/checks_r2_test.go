package loadtest

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// TestCheckEqualsEmpty: --check json=PATH= (and equals: "" in a file) is
// an equals check against the empty string. It used to become an exists
// check, which passed on any value.
func TestCheckEqualsEmpty(t *testing.T) {
	c, err := ParseCheckFlag("json=name=")
	if err != nil {
		t.Fatal(err)
	}
	if c.Equals == nil || *c.Equals != "" {
		t.Fatalf("json=name= parsed as %+v: want equals \"\"", c)
	}
	cc, err := compileCheck(c)
	if err != nil {
		t.Fatal(err)
	}
	if cc.name != `json name is ""` {
		t.Errorf("name %q", cc.name)
	}
	for _, tc := range []struct {
		body string
		want bool
	}{{`{"name": ""}`, true}, {`{"name": "x"}`, false}, {`{}`, false}} {
		js := &jsonCache{}
		js.reset([]byte(tc.body))
		if got := cc.eval(&checkInput{status: 200, body: []byte(tc.body), json: js}); got != tc.want {
			t.Errorf("%s: passed %v, want %v", tc.body, got, tc.want)
		}
	}
	// Without "=" it is still an exists check.
	c, _ = ParseCheckFlag("json=name")
	if c.Equals != nil {
		t.Fatalf("json=name: equals %q", *c.Equals)
	}
	// A header check may want an empty value too.
	empty := models.Text("")
	if cc, err := compileCheck(models.Check{Header: "X-Empty", Equals: &empty}); err != nil || cc.name != `header X-Empty is ""` {
		t.Fatalf("%q %v", cc.name, err)
	}
	// equals "" on a body check is refused like any equals there.
	if _, err := compileCheck(models.Check{Contains: "a", Equals: &empty}); err == nil {
		t.Fatal("a body check with equals was accepted")
	}
}

// TestCheckTemplateRunTimeError: a check template that fails while it runs
// ({{index .Vars.ids 5}} on a shorter list) fails the check and is counted.
// It used to fall back to the raw text, so a notContains passed.
func TestCheckTemplateRunTimeError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"items": [{"id": "a1"}, {"id": "b2"}]}`)
	}))
	defer srv.Close()
	cfg := models.TestConfig{DurationSeconds: 20, Workers: 1, TimeoutSeconds: 5,
		Scenario: &models.Scenario{Mode: models.ScenarioSequence, Steps: []models.Step{
			{Name: "list", URL: srv.URL + "/list", Extract: map[string]string{"ids": "items.*.id"}},
			{Name: "get", URL: srv.URL + "/get", Check: []models.Check{
				{NotContains: "{{index .Vars.ids 5}}", Name: "out of range"},
				{NotContains: "{{index .Vars.ids 1}}x", Name: "in range"},
			}},
		}}}
	fr := runData(t, cfg, 3, nil)
	if len(fr.Checks) != 2 {
		t.Fatalf("checks %+v", fr.Checks)
	}
	bad, good := fr.Checks[0], fr.Checks[1]
	if bad.Passes != 0 || bad.Fails != 3 || bad.TemplateErrors != 3 {
		t.Errorf("out of range: %+v; want 0 passed, 3 failed, 3 template errors", bad)
	}
	if good.Passes != 3 || good.Fails != 0 || good.TemplateErrors != 0 {
		t.Errorf("in range: %+v", good)
	}
}

// TestCheckOnCutBody: a body longer than MaxResponseBodyBytes is read only
// up to the limit for checks and extract; a check that fails on such a body
// is counted as cut, so the report can say why.
func TestCheckOnCutBody(t *testing.T) {
	big := `{"pad": "` + strings.Repeat("x", 8000) + `", "id": 7}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/small" {
			fmt.Fprint(w, `{"id": 7}`)
			return
		}
		fmt.Fprint(w, big)
	}))
	defer srv.Close()
	for _, nethttp := range []bool{false, true} {
		cfg := models.TestConfig{DurationSeconds: 20, Workers: 1, TimeoutSeconds: 5,
			Scenario: &models.Scenario{Mode: models.ScenarioSequence, Steps: []models.Step{
				{Name: "big", URL: srv.URL + "/big", Check: []models.Check{{JSON: "id", Equals: ptrText("7")}, {Status: "200"}, {Contains: "xxx"}}},
				{Name: "small", URL: srv.URL + "/small", Check: []models.Check{{JSON: "id", Equals: ptrText("7")}}},
			}}}
		e := NewEngine("cut", cfg, cutLimits())
		e.SetMaxRequests(4)
		if nethttp {
			e.SetTransportOptions(TransportOptions{MaxConnsPerHost: 1} /* net/http path */)
		}
		if err := e.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		waitDone(t, e, 30*time.Second)
		fr := e.FinalResult()
		if len(fr.Checks) != 4 {
			t.Fatalf("checks %+v", fr.Checks)
		}
		j, st, body, small := fr.Checks[0], fr.Checks[1], fr.Checks[2], fr.Checks[3]
		if j.Fails != 4 || j.Cut != 4 {
			t.Errorf("nethttp=%v json on a cut body: %+v, want 4 failed, 4 cut", nethttp, j)
		}
		if st.Passes != 4 || st.Cut != 0 || body.Passes != 4 || body.Cut != 0 {
			t.Errorf("nethttp=%v status/body checks: %+v %+v", nethttp, st, body)
		}
		if small.Passes != 4 || small.Cut != 0 {
			t.Errorf("nethttp=%v small body: %+v", nethttp, small)
		}
	}
}

func cutLimits() models.Limits {
	l := testLimits()
	l.MaxResponseBodyBytes = 4096
	return l
}

func ptrText(s string) *models.Text { t := models.Text(s); return &t }
