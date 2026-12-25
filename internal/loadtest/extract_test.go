package loadtest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestParseExtract(t *testing.T) {
	for _, tc := range []struct {
		spec string
		kind extractKind
		path string
		err  string
	}{
		{spec: "data.token", kind: extractJSON, path: "data/token"},
		{spec: ".items.0.id", kind: extractJSON, path: "items/0/id"},
		{spec: "items[0].id", kind: extractJSON, path: "items/0/id"},
		{spec: "json:a.b", kind: extractJSON, path: "a/b"},
		{spec: "header:location", kind: extractHeader},
		{spec: "cookie:sid", kind: extractCookie},
		{spec: `regex:name="csrf" value="([^"]+)"`, kind: extractRegex},
		{spec: "", err: "needs a JSON path"},
		{spec: "a..b", err: "empty segment"},
		{spec: "header:", err: "needs a header name"},
		{spec: "cookie: ", err: "needs a cookie name"},
		{spec: "regex:(", err: "bad regular expression"},
		{spec: "regex:(a)(b)", err: "2 capture groups"},
	} {
		x, err := parseExtract("v", tc.spec)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%q: error %v, want %q", tc.spec, err, tc.err)
			}
			continue
		}
		if err != nil || x.kind != tc.kind || strings.Join(x.path, "/") != tc.path {
			t.Errorf("%q: got %+v, %v", tc.spec, x, err)
		}
	}
	if x, _ := parseExtract("v", "header:location"); x.header != "Location" {
		t.Errorf("header name not canonical: %q", x.header)
	}
}

func TestValidateRejectsBadExtract(t *testing.T) {
	sc := &models.Scenario{Steps: []models.Step{{URL: "http://x", Extract: map[string]string{"v": "regex:("}}}}
	if err := validateScenarioShape(sc); err == nil || !strings.Contains(err.Error(), "scenario.steps[0]") {
		t.Fatalf("got %v", err)
	}
}

// TestExtractSources chains a value through each extract source: an array
// element of a JSON body, a header, a cookie and a regex over HTML.
func TestExtractSources(t *testing.T) {
	var good, bad atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/start":
			w.Header().Set("Location", "/next/loc-abc123")
			http.SetCookie(w, &http.Cookie{Name: "XSRF-TOKEN", Value: "xsrf-777888", Path: "/"})
			fmt.Fprint(w, `{"items": [{"id": "item-424242"}, {"id": "other"}]}`)
		case "/page":
			fmt.Fprint(w, `<form><input type="hidden" name="csrf" value="csrf-99887766"></form>`)
		case "/check":
			q := r.URL.Query()
			if q.Get("id") == "item-424242" && q.Get("loc") == "/next/loc-abc123" &&
				r.Header.Get("X-XSRF-TOKEN") == "xsrf-777888" && r.Header.Get("X-CSRF") == "csrf-99887766" {
				good.Add(1)
				return
			}
			bad.Add(1)
			w.WriteHeader(403)
		}
	}))
	defer srv.Close()
	cfg := models.TestConfig{
		URL: srv.URL, DurationSeconds: 1, Workers: 2, TimeoutSeconds: 5,
		Scenario: &models.Scenario{Mode: models.ScenarioSequence, Steps: []models.Step{
			{URL: srv.URL + "/start", Extract: map[string]string{"id": "items[0].id", "loc": "header:location", "xsrf": "cookie:XSRF-TOKEN"}},
			{URL: srv.URL + "/page", Extract: map[string]string{"csrf": `regex:name="csrf" value="([^"]+)"`}},
			{URL: srv.URL + "/check?id={{.Vars.id}}&loc={{.Vars.loc}}",
				Headers: map[string]string{"X-XSRF-TOKEN": "{{.Vars.xsrf}}", "X-CSRF": "{{.Vars.csrf}}"}},
		}},
	}
	runEngine(t, cfg)
	if bad.Load() != 0 || good.Load() == 0 {
		t.Fatalf("good %d bad %d", good.Load(), bad.Load())
	}
}

// TestCookieJarPerIteration: with cookies: true, a cookie set by /login is
// sent back by later steps, and every iteration starts with an empty jar, so
// /login never sees a cookie and no session is shared between iterations or
// virtual users.
func TestCookieJarPerIteration(t *testing.T) {
	var next, leaked, good, bad atomic.Int64
	var mu sync.Mutex
	seen := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			if _, err := r.Cookie("sid"); err == nil {
				leaked.Add(1)
			}
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: fmt.Sprintf("s%d", next.Add(1)), Path: "/"})
		case "/me":
			c, err := r.Cookie("sid")
			if err != nil {
				bad.Add(1)
				w.WriteHeader(401)
				return
			}
			mu.Lock()
			seen[c.Value]++
			mu.Unlock()
			good.Add(1)
		}
	}))
	defer srv.Close()
	steps := []models.Step{{URL: srv.URL + "/login"}, {URL: srv.URL + "/me"}, {URL: srv.URL + "/me"}}
	cfg := models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 3, TimeoutSeconds: 5,
		Scenario: &models.Scenario{Mode: models.ScenarioSequence, Cookies: true, Steps: steps}}
	runEngine(t, cfg)
	if leaked.Load() != 0 || bad.Load() != 0 || good.Load() == 0 {
		t.Fatalf("leaked %d bad %d good %d", leaked.Load(), bad.Load(), good.Load())
	}
	mu.Lock()
	for sid, n := range seen {
		if n > 2 { // two /me per iteration; more means a session was reused
			t.Fatalf("session %s used %d times", sid, n)
		}
	}
	mu.Unlock()

	// Without cookies: true nothing is stored.
	bad.Store(0)
	good.Store(0)
	cfg.Scenario.Cookies = false
	runEngine(t, cfg)
	if good.Load() != 0 || bad.Load() == 0 {
		t.Fatalf("no jar: good %d bad %d", good.Load(), bad.Load())
	}
}

// TestCookieJarRedirects: a cookie set by a redirect the client follows is
// stored in the jar and sent on the followed request and on later steps;
// cookies the jar already held go along once, not twice.
// TestCookieJarRedirects runs on both HTTP clients: the direct HTTP/1.1 path
// (h1.go) sends these GETs, and the redirect hop it follows must see the
// cookie set on the 303 just as through net/http.
func TestCookieJarRedirects(t *testing.T) {
	defer func(v bool) { useH1 = v }(useH1)
	for _, h1 := range []bool{true, false} {
		useH1 = h1
		t.Run(map[bool]string{true: "h1", false: "nethttp"}[h1], testCookieJarRedirects)
	}
}

func testCookieJarRedirects(t *testing.T) {
	var next, good, bad atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: fmt.Sprintf("s%d", next.Add(1)), Path: "/"})
		case "/go":
			http.SetCookie(w, &http.Cookie{Name: "hop", Value: "h-" + r.URL.Query().Get("n"), Path: "/"})
			http.Redirect(w, r, "/landing", http.StatusSeeOther)
		case "/landing", "/me":
			_, errSid := r.Cookie("sid")
			hop, errHop := r.Cookie("hop")
			if errSid != nil || errHop != nil || hop.Value != "h-1" || strings.Count(r.Header.Get("Cookie"), "sid=") != 1 {
				bad.Add(1)
				w.WriteHeader(401)
				return
			}
			good.Add(1)
		}
	}))
	defer srv.Close()
	steps := []models.Step{{URL: srv.URL + "/login"}, {URL: srv.URL + "/go?n=1"}, {URL: srv.URL + "/me"}}
	cfg := models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 2, TimeoutSeconds: 5,
		Scenario: &models.Scenario{Mode: models.ScenarioSequence, Cookies: true, Steps: steps}}
	runEngine(t, cfg)
	if bad.Load() != 0 || good.Load() == 0 {
		t.Fatalf("bad %d good %d", bad.Load(), good.Load())
	}
}

func TestRelPath(t *testing.T) {
	for in, want := range map[any]string{
		"https://api.example.com/items/42?x=1": "items/42?x=1",
		"http://127.0.0.1:8080/a/b":            "a/b",
		"/items/42":                            "items/42",
		"items/42":                             "items/42",
		"https://h.example/":                   "",
	} {
		if got := relPath(in); got != want {
			t.Errorf("relpath %v = %q, want %q", in, got, want)
		}
	}
	if got := relPath(nil); got != "<no value>" {
		t.Errorf("relpath nil = %q", got)
	}
	tm := compileTemplate("u", "http://h/{{relpath .Vars.loc}}")
	var b strings.Builder
	if err := tm.Execute(&b, map[string]any{"Vars": map[string]any{"loc": "https://other/x/1"}}); err != nil || b.String() != "http://h/x/1" {
		t.Fatalf("%q %v", b.String(), err)
	}
}
