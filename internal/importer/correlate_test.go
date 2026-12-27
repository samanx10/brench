package importer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"text/template"

	"github.com/samanx10/brench/internal/models"
)

// TestImportHARCorrelatedGolden imports a session recorded against
// scripts/sessionapp (go run ./scripts/sessionapp -record ...): CSRF hidden
// input, bearer token, user id, Location and two cookies.
func TestImportHARCorrelatedGolden(t *testing.T) {
	res, err := ImportHARWith(readFixture(t, "sessionapp.har"), HAROptions{})
	if err != nil {
		t.Fatal(err)
	}
	cfg := res.Config
	env := Secrets(&cfg, true)
	var b bytes.Buffer
	b.Write(render(t, cfg, env, res.Skipped))
	for _, c := range res.Correlations {
		fmt.Fprintf(&b, "# correlated %s\n", c)
	}
	golden(t, "sessionapp.golden.yaml", b.Bytes())
	if !cfg.Scenario.Cookies {
		t.Fatal("Set-Cookie was seen: cookies should be on")
	}
	if strings.Contains(b.String(), "Cookie:") {
		t.Fatalf("cookies the session set are left to the jar, not sent as recorded:\n%s", b.String())
	}
	if len(env) != 1 || env[0] != "PASSWORD" {
		t.Fatalf("only the password is a secret to set, got %v", env)
	}

	// Without correlation nothing is chained and the cookies stay as recorded.
	res, err = ImportHARWith(readFixture(t, "sessionapp.har"), HAROptions{NoCorrelate: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Correlations) != 0 || res.Config.Scenario.Cookies {
		t.Fatalf("--no-correlate: %+v", res.Correlations)
	}
	for _, st := range res.Config.Scenario.Steps {
		if len(st.Extract) > 0 || strings.Contains(st.URL+st.Body, "{{") {
			t.Fatalf("--no-correlate changed step %+v", st)
		}
	}

	// Weighted mode chains the same values with plain references: the
	// engine holds a step back until its values are set for that user.
	res, err = ImportHARWith(readFixture(t, "sessionapp.har"), HAROptions{Weighted: true})
	if err != nil || len(res.Correlations) == 0 || len(res.Notes) != 1 || !res.Config.Scenario.Cookies {
		t.Fatalf("weighted: %v %+v %v", err, res.Correlations, res.Notes)
	}
	cfg = res.Config
	env = Secrets(&cfg, true)
	b.Reset()
	b.Write(render(t, cfg, env, res.Skipped))
	for _, c := range res.Correlations {
		fmt.Fprintf(&b, "# correlated %s\n", c)
	}
	golden(t, "sessionapp.weighted.golden.yaml", b.Bytes())
	if len(env) != 1 || env[0] != "PASSWORD" {
		t.Fatalf("weighted: only the password is a secret to set, got %v", env)
	}
	for _, st := range cfg.Scenario.Steps {
		if a := st.Headers["Authorization"]; a != "" && a != "Bearer {{.Vars.access_token}}" {
			t.Fatalf("weighted auth %q", a)
		}
		if strings.Contains(st.URL+st.Body+st.Headers["X-Csrf-Token"], "(or ") {
			t.Fatalf("recorded fallback kept: %+v", st)
		}
	}
	if u := cfg.Scenario.Steps[3].URL; !strings.Contains(u, "/{{slice .Vars.location 1}}") || strings.Contains(u, "item_id") {
		t.Fatalf("weighted location URL %q", u)
	}
}

type fakeEntry struct {
	method, url, body string
	reqHeaders        map[string]string
	respHeaders       map[string]string
	respBody          string
}

func fakeHAR(t *testing.T, entries []fakeEntry) []byte {
	t.Helper()
	nv := func(m map[string]string) []map[string]string {
		var out []map[string]string
		for k, v := range m {
			out = append(out, map[string]string{"name": k, "value": v})
		}
		return out
	}
	var es []any
	for i, e := range entries {
		req := map[string]any{"method": e.method, "url": e.url, "headers": nv(e.reqHeaders)}
		if e.body != "" {
			req["postData"] = map[string]string{"mimeType": "application/json", "text": e.body}
		}
		es = append(es, map[string]any{
			"startedDateTime": fmt.Sprintf("2026-12-25T10:00:0%d.000Z", i), "time": 5, "_resourceType": "fetch",
			"request":  req,
			"response": map[string]any{"status": 200, "headers": nv(e.respHeaders), "content": map[string]string{"mimeType": "application/json", "text": e.respBody}},
		})
	}
	b, err := json.Marshal(map[string]any{"log": map[string]any{"entries": es}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func importSteps(t *testing.T, entries []fakeEntry) ([]models.Step, []Correlation) {
	t.Helper()
	res, err := ImportHARWith(fakeHAR(t, entries), HAROptions{NoThinkTime: true})
	if err != nil {
		t.Fatal(err)
	}
	return res.Config.Scenario.Steps, res.Correlations
}

func TestCorrelateIgnoresCommonValues(t *testing.T) {
	steps, corr := importSteps(t, []fakeEntry{
		{method: "GET", url: "https://api.example.com/a",
			respBody: `{"ok": true, "n": 42, "small": "abc", "status": "active", "type": "Bearer",
			  "ts": 1798000000, "ms": 1798000000000, "at": "2026-12-25T10:00:00Z", "ratio": 1234.5678,
			  "label": "some words here"}`},
		{method: "POST", url: "https://api.example.com/b?ok=true&n=42&ts=1798000000&s=active",
			body: `{"type":"Bearer","small":"abc","ms":1798000000000,"at":"2026-12-25T10:00:00Z","ratio":1234.5678,"label":"some words here"}`},
	})
	if len(corr) != 0 || len(steps[0].Extract) != 0 {
		t.Fatalf("false links: %v", corr)
	}
}

func TestCorrelateJSONArrayMetaAndBoundaries(t *testing.T) {
	steps, corr := importSteps(t, []fakeEntry{
		{method: "GET", url: "https://app.example.com/page",
			respBody: `<html><head><meta content="mc-123456789" name="csrf-token"></head></html>`},
		{method: "GET", url: "https://app.example.com/api/list",
			respBody: `{"data": {"items": [{"id": "it-998877"}, {"id": "it-112233"}]}}`},
		{method: "POST", url: "https://app.example.com/api/items/it-998877/copy?x=it-9988770",
			reqHeaders: map[string]string{"X-CSRF-Token": "mc-123456789"},
			body:       `{"source":"it-998877","also":"it-112233"}`},
	})
	if got := steps[0].Extract["csrf_token"]; got != `regex:content="([^"]*)"[^>]*?name="csrf-token"` {
		t.Fatalf("meta extractor %q (%v)", got, corr)
	}
	// Names are given in the order values are first replaced (longest, then
	// sorted): it-112233 before it-998877.
	if steps[1].Extract["items_id"] != "data.items.1.id" || steps[1].Extract["items_id_2"] != "data.items.0.id" {
		t.Fatalf("array paths %v", steps[1].Extract)
	}
	if want := "https://app.example.com/api/items/{{.Vars.items_id_2}}/copy?x=it-9988770"; steps[2].URL != want {
		t.Fatalf("URL %q, want %q (a longer value is not a match)", steps[2].URL, want)
	}
	if steps[2].Headers["X-CSRF-Token"] != "{{.Vars.csrf_token}}" || steps[2].Body != `{"source":"{{.Vars.items_id_2}}","also":"{{.Vars.items_id}}"}` {
		t.Fatalf("step 3 %+v", steps[2])
	}
}

func TestCorrelateSkipsClientValuesAndPrefersJSON(t *testing.T) {
	steps, corr := importSteps(t, []fakeEntry{
		// The client sent abc-client-1 first: the echo is not a server value.
		{method: "POST", url: "https://api.example.com/login", body: `{"device":"abc-client-1"}`,
			respHeaders: map[string]string{"X-Request-Token": "tok-55667788"},
			respBody:    `{"device":"abc-client-1","token":"tok-55667788"}`},
		{method: "GET", url: "https://api.example.com/me?device=abc-client-1",
			reqHeaders: map[string]string{"Authorization": "Bearer tok-55667788"}},
	})
	if len(corr) != 1 || corr[0].Spec != "token" || steps[1].URL != "https://api.example.com/me?device=abc-client-1" {
		t.Fatalf("got %v, url %s", corr, steps[1].URL)
	}
	if steps[1].Headers["Authorization"] != "Bearer {{.Vars.token}}" {
		t.Fatalf("auth %q", steps[1].Headers["Authorization"])
	}
	cfg := models.TestConfig{Scenario: &models.Scenario{Steps: steps}}
	if env := Secrets(&cfg, true); len(env) != 0 {
		t.Fatalf("a chained token is not a secret to set: %v", env)
	}
}

func TestCorrelateLocationAndFormBody(t *testing.T) {
	steps, corr := importSteps(t, []fakeEntry{
		{method: "POST", url: "https://api.example.com/orders",
			respHeaders: map[string]string{"Location": "/orders/ord-4711a", "Content-Type": "application/json"},
			respBody:    `{"note":"x"}`},
		{method: "GET", url: "https://api.example.com/orders/ord-4711a"},
		{method: "POST", url: "https://api.example.com/pay",
			reqHeaders: map[string]string{"Content-Type": "application/x-www-form-urlencoded"},
			body:       "next=%2Forders%2Ford-4711a&x=1"},
	})
	if steps[1].URL != "https://api.example.com/{{slice .Vars.location 1}}" || steps[1].Name != "GET /{location}" {
		t.Fatalf("location url %q name %q (%v)", steps[1].URL, steps[1].Name, corr)
	}
	if steps[2].Body != "next={{urlquery .Vars.location}}&x=1" {
		t.Fatalf("form body %q", steps[2].Body)
	}
}

// TestCorrelateAbsoluteLocation: a Location with the step's own origin
// becomes https://host/{{relpath .Vars.location}}; the same path on another
// host stays as recorded; a longer path is not a match.
func TestCorrelateAbsoluteLocation(t *testing.T) {
	steps, corr := importSteps(t, []fakeEntry{
		{method: "POST", url: "https://api.example.com/orders",
			respHeaders: map[string]string{"Location": "https://API.example.com/orders/ord-4711a"}, respBody: `{"note":"x"}`},
		{method: "GET", url: "https://api.example.com/orders/ord-4711a?expand=1"},
		{method: "GET", url: "https://api.example.com/orders/ord-4711a/lines"},
		{method: "GET", url: "https://api.example.com/orders/ord-4711ab"},
		{method: "GET", url: "https://mirror.example.com/orders/ord-4711a",
			reqHeaders: map[string]string{"Referer": "https://API.example.com/orders/ord-4711a"}},
	})
	want := []string{
		"https://api.example.com/orders",
		"https://api.example.com/{{relpath .Vars.location}}?expand=1",
		"https://api.example.com/{{relpath .Vars.location}}/lines",
		"https://api.example.com/orders/ord-4711ab",
		"https://mirror.example.com/orders/ord-4711a",
	}
	for i, w := range want {
		if steps[i].URL != w {
			t.Errorf("step %d URL %q, want %q", i+1, steps[i].URL, w)
		}
		if _, err := template.New("").Funcs(template.FuncMap{"relpath": func(any) string { return "" }}).Parse(steps[i].URL); err != nil {
			t.Errorf("%s: %v", steps[i].URL, err)
		}
	}
	if steps[4].Headers["Referer"] != "{{.Vars.location}}" {
		t.Errorf("a header takes the whole URL: Referer %q", steps[4].Headers["Referer"])
	}
	if steps[0].Extract["location"] != "header:Location" || steps[1].Name != "GET /{location}" {
		t.Fatalf("extract %v name %q (%v)", steps[0].Extract, steps[1].Name, corr)
	}
}

// TestCorrelateWeighted: weighted mode chains values with plain references
// (the engine defers a step until its values are set), and no recorded
// secret is kept.
func TestCorrelateWeighted(t *testing.T) {
	res, err := ImportHARWith(fakeHAR(t, []fakeEntry{
		{method: "POST", url: "https://api.example.com/login", respBody: `{"token":"tok-55667788","user":{"id":"u-123456"}}`},
		{method: "GET", url: "https://api.example.com/users/u-123456",
			reqHeaders: map[string]string{"Authorization": "Bearer tok-55667788"}},
		{method: "GET", url: "https://api.example.com/users/u-123456",
			reqHeaders: map[string]string{"Authorization": "Bearer tok-55667788"}},
	}), HAROptions{Weighted: true})
	if err != nil {
		t.Fatal(err)
	}
	steps := res.Config.Scenario.Steps
	if len(steps) != 2 || steps[1].Weight != 2 || len(res.Correlations) != 2 || len(res.Notes) != 1 {
		t.Fatalf("steps %+v corr %v notes %v", steps, res.Correlations, res.Notes)
	}
	if steps[1].URL != "https://api.example.com/users/{{.Vars.user_id}}" ||
		steps[1].Headers["Authorization"] != "Bearer {{.Vars.token}}" {
		t.Fatalf("step 2 %+v", steps[1])
	}
	cfg := res.Config
	if env := Secrets(&cfg, true); len(env) != 0 || cfg.Scenario.Steps[1].Headers["Authorization"] != "Bearer {{.Vars.token}}" {
		t.Fatalf("redacted: %v %q", env, cfg.Scenario.Steps[1].Headers["Authorization"])
	}
	for _, st := range cfg.Scenario.Steps {
		if _, err := template.New("").Parse(st.URL + st.Headers["Authorization"]); err != nil {
			t.Fatal(err)
		}
	}
}

// A value the recording sent unescaped in a URL (a base64 token with + and
// /) is inserted with raw: brench escapes URL template values by default,
// and the recording shows the server takes it as written.
func TestCorrelateUnescapedURLValueUsesRaw(t *testing.T) {
	steps, corr := importSteps(t, []fakeEntry{
		{method: "POST", url: "https://api.example.com/session",
			respHeaders: map[string]string{"Content-Type": "application/json"},
			respBody:    `{"ticket":"Zm9vYmFy+cXV4/YmF6"}`},
		{method: "GET", url: "https://api.example.com/view?t=Zm9vYmFy+cXV4/YmF6"},
		{method: "GET", url: "https://api.example.com/view?n=ord4711abc"},
	})
	if steps[1].URL != "https://api.example.com/view?t={{raw .Vars.ticket}}" {
		t.Fatalf("url %q (%v)", steps[1].URL, corr)
	}
}

// A server value that also appears in a later step's host or port (a tenant
// that names a subdomain, a port number) is linked only where it stands in
// the path or query: brench refuses a URL whose host comes from a template.
func TestCorrelateNeverTemplatesTheHost(t *testing.T) {
	steps, corr := importSteps(t, []fakeEntry{
		{method: "GET", url: "https://api.example.com/whoami",
			respHeaders: map[string]string{"Content-Type": "application/json"},
			respBody:    `{"tenant":"acme-tenant-77"}`},
		{method: "GET", url: "https://acme-tenant-77.example.com:18443/t/acme-tenant-77/orders?p=18443"},
	})
	want := "https://acme-tenant-77.example.com:18443/t/{{.Vars.tenant}}/orders?p=18443" // short numbers are never linked
	if steps[1].URL != want {
		t.Fatalf("url %q, want %q (%v)", steps[1].URL, want, corr)
	}
}
