package importer

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

type redirEntry struct {
	method, url, body string
	status            int
	location          string // Location header of the response
	setCookie         string
	reqCookie         string
	respBody          string
}

func redirHAR(t *testing.T, entries []redirEntry) []byte {
	t.Helper()
	var es []any
	for i, e := range entries {
		req := map[string]any{"method": e.method, "url": e.url, "headers": []map[string]string{}}
		if e.reqCookie != "" {
			req["headers"] = []map[string]string{{"name": "Cookie", "value": e.reqCookie}}
		}
		if e.body != "" {
			req["postData"] = map[string]string{"mimeType": "application/json", "text": e.body}
		}
		var hs []map[string]string
		if e.location != "" {
			hs = append(hs, map[string]string{"name": "Location", "value": e.location})
		}
		if e.setCookie != "" {
			hs = append(hs, map[string]string{"name": "Set-Cookie", "value": e.setCookie})
		}
		status := e.status
		if status == 0 {
			status = 200
		}
		es = append(es, map[string]any{
			"startedDateTime": fmt.Sprintf("2026-12-25T10:00:%02d.000Z", i), "time": 5, "_resourceType": "fetch",
			"request":  req,
			"response": map[string]any{"status": status, "headers": hs, "content": map[string]string{"mimeType": "application/json", "text": e.respBody}},
		})
	}
	b, err := json.Marshal(map[string]any{"log": map[string]any{"entries": es}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func importRedir(t *testing.T, o HAROptions, entries ...redirEntry) HARResult {
	t.Helper()
	o.NoThinkTime = true
	res, err := ImportHARWith(redirHAR(t, entries), o)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func stepNames(steps []models.Step) []string {
	out := make([]string, len(steps))
	for i, s := range steps {
		out[i] = s.Method + " " + s.Name
	}
	return out
}

// TestHARFoldsRedirects: a recorded 3xx and the request the browser made to
// follow it become one step (the replay client follows the redirect), only
// when the follow-up really is the request a redirect of that status makes.
func TestHARFoldsRedirects(t *testing.T) {
	const h = "https://app.example.com"
	cases := []struct {
		name    string
		entries []redirEntry
		want    []string // "METHOD name" of each step
		folded  bool
	}{
		{"303 GET to a relative Location", []redirEntry{
			{method: "GET", url: h + "/welcome", status: 303, location: "/home"},
			{method: "GET", url: h + "/home"},
		}, []string{"GET GET /welcome -> /home"}, true},
		{"302 after POST becomes GET", []redirEntry{
			{method: "POST", url: h + "/login", body: `{"u":"a"}`, status: 302, location: h + "/dash?tab=1"},
			{method: "GET", url: h + "/dash?tab=1"},
		}, []string{"POST POST /login -> /dash"}, true},
		{"307 keeps method and body", []redirEntry{
			{method: "POST", url: h + "/v1/orders", body: `{"n":1}`, status: 307, location: "/v2/orders"},
			{method: "POST", url: h + "/v2/orders", body: `{"n":1}`},
		}, []string{"POST POST /v1/orders -> /v2/orders"}, true},
		{"307 with another body is not the follow-up", []redirEntry{
			{method: "POST", url: h + "/v1/orders", body: `{"n":1}`, status: 307, location: "/v2/orders"},
			{method: "POST", url: h + "/v2/orders", body: `{"n":2}`},
		}, []string{"POST POST /v1/orders", "POST POST /{location}"}, false}, // the Location is chained
		{"301 after PUT: the client sends GET, the browser kept PUT", []redirEntry{
			{method: "PUT", url: h + "/a", body: `{}`, status: 301, location: "/b"},
			{method: "PUT", url: h + "/b", body: `{}`},
		}, []string{"PUT PUT /a", "PUT PUT /b"}, false},
		{"303 after POST is GET, not POST", []redirEntry{
			{method: "POST", url: h + "/form", body: `{}`, status: 303, location: "/done"},
			{method: "POST", url: h + "/done", body: `{}`},
		}, []string{"POST POST /form", "POST POST /done"}, false},
		{"another URL is not the follow-up", []redirEntry{
			{method: "GET", url: h + "/welcome", status: 302, location: "/home"},
			{method: "GET", url: h + "/home?x=1"},
		}, []string{"GET GET /welcome", "GET GET /home"}, false},
		{"other requests in between", []redirEntry{
			{method: "GET", url: h + "/welcome", status: 302, location: "https://login.example.com/start"},
			{method: "GET", url: h + "/api/ping"},
			{method: "GET", url: "https://login.example.com/start"},
		}, []string{"GET GET /welcome -> https://login.example.com/start", "GET GET /api/ping"}, true},
		{"two hops fold, a third stays (the client follows two)", []redirEntry{
			{method: "GET", url: h + "/a", status: 302, location: "/b"},
			{method: "GET", url: h + "/b", status: 302, location: "/c"},
			{method: "GET", url: h + "/c", status: 302, location: "/d"},
			{method: "GET", url: h + "/d"},
		}, []string{"GET GET /a -> /c", "GET GET /d"}, true},
		{"a 3xx without Location stays", []redirEntry{
			{method: "GET", url: h + "/a", status: 304},
			{method: "GET", url: h + "/a?v=2"},
		}, []string{"GET GET /a", "GET GET /a #2"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := importRedir(t, HAROptions{}, c.entries...)
			got := stepNames(res.Config.Scenario.Steps)
			if strings.Join(got, " | ") != strings.Join(c.want, " | ") {
				t.Fatalf("steps %q, want %q", got, c.want)
			}
			note := strings.Join(res.Notes, "\n")
			if c.folded != strings.Contains(note, "folded") || (c.folded && !strings.Contains(note, "--keep-redirects")) {
				t.Fatalf("notes %q", res.Notes)
			}
			// --keep-redirects: every recorded request is its own step.
			kept := importRedir(t, HAROptions{KeepRedirects: true}, c.entries...)
			if len(kept.Config.Scenario.Steps) < len(got) || strings.Contains(strings.Join(kept.Notes, "\n"), "folded") {
				t.Fatalf("--keep-redirects: %q %q", stepNames(kept.Config.Scenario.Steps), kept.Notes)
			}
			for _, s := range kept.Config.Scenario.Steps {
				if strings.Contains(s.Name, "->") {
					t.Fatalf("--keep-redirects named a step %q", s.Name)
				}
			}
		})
	}
}

// TestHARFoldedRedirectCorrelates: values the follow-up's response produced
// are extracted by the 3xx step (the engine sees the final response), and a
// cookie the 3xx set goes to the jar and out of later Cookie headers.
func TestHARFoldedRedirectCorrelates(t *testing.T) {
	const h = "https://app.example.com"
	entries := []redirEntry{
		{method: "POST", url: h + "/login", body: `{"user":"demo"}`, status: 303, location: "/me", setCookie: "sid=sid-1234567890; Path=/"},
		{method: "GET", url: h + "/me", reqCookie: "sid=sid-1234567890", respBody: `{"account":{"id":"acc-998877"}}`},
		{method: "GET", url: h + "/accounts/acc-998877", reqCookie: "sid=sid-1234567890"},
	}
	res := importRedir(t, HAROptions{}, entries...)
	steps := res.Config.Scenario.Steps
	if len(steps) != 2 || steps[0].Name != "POST /login -> /me" {
		t.Fatalf("steps %q", stepNames(steps))
	}
	if steps[0].Extract["account_id"] != "account.id" || steps[1].URL != h+"/accounts/{{.Vars.account_id}}" {
		t.Fatalf("extract %v url %q (%v)", steps[0].Extract, steps[1].URL, res.Correlations)
	}
	if !res.Config.Scenario.Cookies || steps[1].Headers["Cookie"] != "" {
		t.Fatalf("the 3xx's cookie should go to the jar: cookies %v, headers %v", res.Config.Scenario.Cookies, steps[1].Headers)
	}
	var cookie bool
	for _, c := range res.Correlations {
		if c.Spec == "cookie sid" && c.From == 0 {
			cookie = true
		}
	}
	if !cookie {
		t.Fatalf("correlations %v", res.Correlations)
	}

	// Kept apart, the follow-up step extracts it, as before.
	res = importRedir(t, HAROptions{KeepRedirects: true}, entries...)
	steps = res.Config.Scenario.Steps
	if len(steps) != 3 || steps[1].Extract["account_id"] != "account.id" {
		t.Fatalf("--keep-redirects: %q %v", stepNames(steps), steps[1].Extract)
	}

	// Weighted mode folds too: the follow-up is not counted as a step.
	res = importRedir(t, HAROptions{Weighted: true}, entries...)
	if n := len(res.Config.Scenario.Steps); n != 2 {
		t.Fatalf("weighted: %q", stepNames(res.Config.Scenario.Steps))
	}
}
