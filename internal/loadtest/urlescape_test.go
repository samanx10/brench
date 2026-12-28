package loadtest

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func renderURLWith(t *testing.T, rawURL string, data map[string]any) string {
	t.Helper()
	p, err := newPlanSteps(models.TestConfig{URL: rawURL})
	if err != nil {
		t.Fatal(err)
	}
	st := &p.steps[0]
	if st.urlTmpl == nil {
		t.Fatalf("%q: not a template", rawURL)
	}
	s := &sender{e: &Engine{plan: p}, ctx: context.Background()}
	s.data = data
	return strings.Clone(s.render(st.urlTmpl, st.url))
}

// A value inserted into a URL is escaped for where it stands: a path
// segment, a query key or value. Before the path (no path yet) and in the
// fragment it is inserted as written, and so is any action that already
// picks an encoding (urlquery, pathescape, queryescape, relpath, slice, raw).
func TestURLTemplatesEscapeValues(t *testing.T) {
	data := map[string]any{
		"Data": map[string]string{"q": "a b&c=d#e?f", "id": "x/y z", "plain": "42", "path": "items/7?x=1"},
		"Vars": map[string]any{"loc": "/items/9?p=1", "abs": "https://h.example/v/1?k=2"},
	}
	for _, c := range []struct{ in, want string }{
		{"http://h.example/s?q={{.Data.q}}", "http://h.example/s?q=a+b%26c%3Dd%23e%3Ff"},
		{"http://h.example/s?{{.Data.q}}=1", "http://h.example/s?a+b%26c%3Dd%23e%3Ff=1"},
		{"http://h.example/items/{{.Data.id}}", "http://h.example/items/x%2Fy%20z"},
		{"http://h.example/items/{{.Data.id}}?q={{.Data.q}}", "http://h.example/items/x%2Fy%20z?q=a+b%26c%3Dd%23e%3Ff"},
		{"http://h.example/items/{{.Data.plain}}", "http://h.example/items/42"},
		{"http://h.example/{{raw .Data.path}}", "http://h.example/items/7?x=1"},
		{"http://h.example/{{.Data.path | raw}}", "http://h.example/items/7?x=1"},
		{"http://h.example/s?q={{urlquery .Data.q}}", "http://h.example/s?q=a+b%26c%3Dd%23e%3Ff"},
		{"http://h.example/s/{{queryescape .Data.id}}", "http://h.example/s/x%2Fy+z"},
		{"http://h.example/{{slice .Vars.loc 1}}", "http://h.example/items/9?p=1"},
		{"http://h.example/{{relpath .Vars.abs}}", "http://h.example/v/1?k=2"},
		{"http://h.example/u/{{upper .Data.id}}", "http://h.example/u/X%2FY%20Z"},
		{"http://h.example/s?q={{or .Vars.missing `a b`}}", "http://h.example/s?q=a+b"},
		{"http://h.example/s?q={{.Vars.missing}}", "http://h.example/s?q=%3Cno+value%3E"},
		{"http://h.example/s#{{.Data.q}}", "http://h.example/s#a b&c=d#e?f"},
		{"http://h.example/{{if .Data.plain}}a/{{.Data.id}}{{end}}?q={{.Data.q}}", "http://h.example/a/x%2Fy%20z?q=a+b%26c%3Dd%23e%3Ff"},
		{"http://h.example/{{$v := .Data.id}}{{$v}}", "http://h.example/x%2Fy%20z"},
	} {
		if got := renderURLWith(t, c.in, data); got != c.want {
			t.Errorf("%s\n got %s\nwant %s", c.in, got, c.want)
		}
	}
}

// The escaping is for URLs only: bodies and headers get the value as it is.
func TestBodiesAndHeadersAreNotEscaped(t *testing.T) {
	var mu sync.Mutex
	var gotQuery, gotPath, gotBody, gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 256)
		n, _ := r.Body.Read(b)
		mu.Lock()
		gotQuery, gotPath, gotBody, gotHeader = r.URL.Query().Get("q"), r.URL.EscapedPath(), string(b[:n]), r.Header.Get("X-Q")
		mu.Unlock()
	}))
	defer srv.Close()
	cfg := models.TestConfig{
		URL: srv.URL + "/items/{{.Data.id}}?q={{.Data.q}}", Method: "POST", Workers: 1, DurationSeconds: 5, TimeoutSeconds: 2,
		Headers: map[string]string{"X-Q": "{{.Data.q}}"},
		Body:    `{"q":"{{.Data.q}}"}`,
		Data:    &models.DataSource{Rows: []map[string]string{{"q": "a b&c", "id": "x/y"}}, Mode: models.DataUnique},
	}
	e := NewEngine("t", cfg, models.Limits{MaxWorkers: 10, MaxDurationSeconds: 10, AllowPrivate: true, MaxBodyBytes: 1 << 20})
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.Wait()
	mu.Lock()
	defer mu.Unlock()
	if gotQuery != "a b&c" || gotPath != "/items/x%2Fy" {
		t.Errorf("url: query %q path %q", gotQuery, gotPath)
	}
	if gotBody != `{"q":"a b&c"}` || gotHeader != "a b&c" {
		t.Errorf("body %q header %q: want the value as written", gotBody, gotHeader)
	}
}

// The escaping writer gives exactly what net/url gives, for every byte.
func TestEscapeTablesMatchNetURL(t *testing.T) {
	var all []byte
	for b := range 256 {
		all = append(all, byte(b))
	}
	for _, in := range []string{string(all), "a b+c/d?e#f&g=h%i", "héllo wörld", ""} {
		var pb, qb bytes.Buffer
		escapeInto(&pb, []byte(in), &pathKeep, false)
		escapeInto(&qb, []byte(in), &queryKeep, true)
		if pb.String() != url.PathEscape(in) {
			t.Errorf("path %q: %q, want %q", in, pb.String(), url.PathEscape(in))
		}
		if qb.String() != url.QueryEscape(in) {
			t.Errorf("query %q: %q, want %q", in, qb.String(), url.QueryEscape(in))
		}
	}
}

// A value made of the marker bytes is escaped like any other: markers are
// known by address, not by content.
func TestValuesCannotFakeEscapeMarkers(t *testing.T) {
	data := map[string]any{"Data": map[string]string{"a": "\x02 &x=1", "b": "\x00", "c": "\x01"}}
	got := renderURLWith(t, "http://h.example/p/{{.Data.a}}?q={{.Data.a}}&r={{.Data.b}}{{.Data.c}}", data)
	want := "http://h.example/p/%02%20&x=1?q=%02+%26x%3D1&r=%00%01"
	if got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
}

// The scheme, host and port of a URL cannot come from a template, wherever
// the template sits before the path: brench checks the target before the
// run, so every request must go to that host. Private targets allowed or
// not, the URL is refused with a message that says what to do.
func TestURLTemplatesCannotChooseTheHost(t *testing.T) {
	for _, raw := range []string{
		"http://{{.Data.host}}/",
		"{{.Vars.base}}/x",
		"{{.Data.scheme}}://h.example/",
		"https://{{.Data.sub}}.example.com/x",
		"https://h.example:{{.Data.port}}/x",
		"https://h.example{{.Data.path}}",
		"https://{{.Data.user}}@h.example/",
		"http://[{{.Data.ip}}]:8080/",
		"{{if .Vars.a}}http://a.example{{else}}http://b.example{{end}}/p",
	} {
		for _, allow := range []bool{false, true} {
			err := checkTarget(raw, addrPolicy{private: allow})
			if err == nil || !strings.Contains(err.Error(), "cannot come from a template") || !strings.Contains(err.Error(), "--connect-to") {
				t.Errorf("%s (allowPrivate %v): %v", raw, allow, err)
			}
		}
	}
	cfg := models.TestConfig{Workers: 1, DurationSeconds: 1, TimeoutSeconds: 1, Scenario: &models.Scenario{Steps: []models.Step{
		{URL: "https://h.example/login"}, {URL: "{{.Vars.base}}/next"},
	}}}
	if err := ValidateConfig(cfg, models.Limits{MaxWorkers: 10, MaxDurationSeconds: 10, MaxRPS: 100, MaxBodyBytes: 1 << 20, AllowPrivate: true}); err == nil || !strings.Contains(err.Error(), "scenario.steps[1]") {
		t.Errorf("a step URL whose host comes from a template: %v", err)
	}
	// templates after the host are fine
	for _, raw := range []string{"https://203.0.113.7/{{.Data.id}}", "https://203.0.113.7?q={{.Data.q}}", "https://203.0.113.7#{{.Data.f}}"} {
		if err := checkTarget(raw, addrPolicy{}); err != nil {
			t.Errorf("%s: %v", raw, err)
		}
	}
}

// {{define}}, {{template}} and {{block}} are refused in URLs: the named
// template's output would skip the escaping. Bodies and headers keep them.
func TestURLSubTemplatesAreRefused(t *testing.T) {
	for _, raw := range []string{
		`https://h.example/{{define "p"}}{{.Data.id}}{{end}}{{template "p" .}}`,
		`https://h.example/{{block "p" .}}{{.Data.id}}{{end}}`,
		`https://h.example/{{if .Data.id}}{{template "x"}}{{end}}`,
	} {
		if err := checkTarget(raw, addrPolicy{private: true}); err == nil || !strings.Contains(err.Error(), "{{define}}, {{template}} and {{block}}") {
			t.Errorf("%s: %v", raw, err)
		}
		if _, err := newPlan(models.TestConfig{URL: raw}); err == nil {
			t.Errorf("%s: the plan accepted it", raw)
		}
	}
	p, err := newPlan(models.TestConfig{URL: "https://h.example/", Body: `{{define "b"}}x{{end}}{{template "b"}}`})
	if err != nil || p.steps[0].bodyTmpl == nil {
		t.Errorf("a body with a named template: %v", err)
	}
}

// Whatever a value holds (URL syntax, an @, a scheme, //, a backslash,
// percent escapes, unicode, an IPv6 literal) and wherever it goes after the
// host (escaped, raw, a ready path), the rendered URL keeps the host the
// run was checked against: a template can never send a request elsewhere.
func TestRenderedURLKeepsTheCheckedHost(t *testing.T) {
	values := []string{
		"@evil.example", "//evil.example/x", "http://127.0.0.1/", `\\evil.example`, "%2F%2Fevil.example",
		"%40evil.example", "évil.example/ü?ß#∂", "[::1]:80", "a?b#c@d", "../../../", "\x00\r\n", " evil", ":443@evil",
	}
	for _, host := range []string{"h.example:8443", "[2001:db8::1]:8443", "203.0.113.7"} {
		for _, shape := range []string{
			"https://%s/{{.Data.v}}", "https://%s/{{raw .Data.v}}", "https://%s/a/{{raw .Data.v}}/b",
			"https://%s?{{raw .Data.v}}", "https://%s/?q={{.Data.v}}", "https://%s#{{raw .Data.v}}",
			"https://%s/{{relpath .Data.v}}", "https://%s/{{pathescape .Data.v}}", "https://%s/x{{raw .Data.v}}{{raw .Data.v}}",
		} {
			raw := fmt.Sprintf(shape, host)
			if err := checkTarget(raw, addrPolicy{private: true}); err != nil {
				t.Fatalf("%s: %v", raw, err)
			}
			for _, v := range values {
				got := renderURLWith(t, raw, map[string]any{"Data": map[string]string{"v": v}})
				u, err := url.Parse(got)
				if err != nil {
					continue // the request fails to build; nothing is sent
				}
				if u.Host != host || u.Scheme != "https" || u.User != nil {
					t.Errorf("%s with %q rendered %q: host %q, want %q", raw, v, got, u.Host, host)
				}
			}
		}
	}
}

// A Host header with a template is rendered per request, like every other
// header (it was sent as the literal text before). It names the virtual
// host only: the connection still goes to the URL's host. A value that is
// not a valid Host header is never sent as written (net/http sends an empty
// Host instead, so a CR LF in a value cannot add a header).
func TestHostHeaderTemplateIsRendered(t *testing.T) {
	var mu sync.Mutex
	hosts := map[string]int{}
	evil := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hosts[r.Host]++
		if r.Header.Get("X-Evil") != "" {
			evil++
		}
		mu.Unlock()
	}))
	defer srv.Close()
	cfg := models.TestConfig{
		URL: srv.URL + "/", Workers: 1, DurationSeconds: 5, TimeoutSeconds: 2,
		Headers: map[string]string{"Host": "{{.Data.vhost}}.example"},
		Data: &models.DataSource{Rows: []map[string]string{{"vhost": "a"}, {"vhost": "b"}, {"vhost": "bad\r\nX-Evil: 1"}},
			Mode: models.DataUnique},
	}
	e := NewEngine("t", cfg, models.Limits{MaxWorkers: 10, MaxDurationSeconds: 10, AllowPrivate: true, MaxBodyBytes: 1 << 20})
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.Wait()
	mu.Lock()
	defer mu.Unlock()
	if hosts["a.example"] != 1 || hosts["b.example"] != 1 || hosts[""] != 1 || len(hosts) != 3 || evil != 0 {
		t.Errorf("Host headers seen: %v (X-Evil %d), want a.example, b.example and an empty Host once each", hosts, evil)
	}
}
