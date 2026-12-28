package bench

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/loadtest"
)

// recorder is a target that remembers each request as "METHOD path?query
// header-x".
type recorder struct {
	mu   sync.Mutex
	seen map[string]int
}

func newRecorder(t *testing.T) (*recorder, *httptest.Server) {
	t.Helper()
	r := &recorder{seen: map[string]int{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		key := q.Method + " " + q.URL.RequestURI()
		if x := q.Header.Get("X-Env"); x != "" {
			key += " x-env=" + x
		}
		r.mu.Lock()
		r.seen[key]++
		r.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if q.URL.Path == "/login" {
			_, _ = w.Write([]byte(`{"token":"t-42"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(srv.Close)
	return r, srv
}

func (r *recorder) count(key string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.seen[key]
}

func (r *recorder) keys() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for k := range r.seen {
		out = append(out, k)
	}
	return out
}

func writeFile(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRunSteps(t *testing.T) {
	rec, srv := newRecorder(t)
	res, err := Run(context.Background(), Options{
		URL:      srv.URL + "/login",
		Requests: 30, Concurrency: 2, AllowPrivate: true,
		Sequence: true,
		Steps: []Step{
			{Name: "login", Method: "post", Extract: map[string]string{"token": "token"}},
			{Name: "item", URL: srv.URL + "/item?t={{.Vars.token}}", Checks: []string{"status=200"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Steps) != 2 || res.Steps[0].Name != "login" || res.Steps[1].Name != "item" {
		t.Fatalf("steps %+v, want login and item", res.Steps)
	}
	if res.Steps[0].Requests+res.Steps[1].Requests != res.Requests || res.Steps[1].Requests == 0 {
		t.Fatalf("step requests %d + %d, run %d", res.Steps[0].Requests, res.Steps[1].Requests, res.Requests)
	}
	if res.Steps[1].StatusCodes[200] != res.Steps[1].Requests || res.Steps[1].Latency.P50 <= 0 {
		t.Fatalf("item step %+v", res.Steps[1])
	}
	if n := rec.count("GET /item?t=t-42"); n == 0 {
		t.Fatalf("the item step never sent the extracted token; saw %v", rec.keys())
	}
	if rec.count("POST /login") == 0 {
		t.Fatalf("login was not a POST to Options.URL; saw %v", rec.keys())
	}
	if len(res.Checks) != 1 || res.Checks[0].Fails != 0 {
		t.Fatalf("checks %+v", res.Checks)
	}
}

func TestStepsErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		o    Options
		want string
	}{
		{"no url", Options{Steps: []Step{{Name: "a"}}}, "Steps[0] (a): no URL"},
		{"weight", Options{URL: "https://example.com", Steps: []Step{{Weight: -1}}}, "Weight is -1"},
		{"think", Options{URL: "https://example.com", Steps: []Step{{ThinkTime: -time.Second}}}, "ThinkTime"},
		{"check", Options{URL: "https://example.com", Steps: []Step{{Checks: []string{"bogus"}}}}, "Steps[0]: Checks"},
		{"sequence alone", Options{URL: "https://example.com", Sequence: true}, "go with Steps"},
		{"unknown var", Options{URL: "https://example.com", Steps: []Step{{URL: "https://example.com/{{.Vars.nope}}"}}}, `no step extracts "nope"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Run(context.Background(), tc.o)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err %v, want %q", err, tc.want)
			}
		})
	}
}

func TestStepThinkTimeRoundsUp(t *testing.T) {
	sc, err := Options{URL: "https://example.com", Steps: []Step{{ThinkTime: 1500 * time.Microsecond}}}.scenario()
	if err != nil {
		t.Fatal(err)
	}
	if got := sc.Steps[0].ThinkTimeMs; got != 2 {
		t.Fatalf("think time %d ms, want 2", got)
	}
	if sc.Steps[0].Weight != 1 || sc.Mode != "weighted" {
		t.Fatalf("defaults: %+v mode %q", sc.Steps[0], sc.Mode)
	}
}

const projectYAML = `baseUrl: ${env:BASE}
durationSeconds: 30
allowPrivate: true
vars:
  item: "a b"
headers:
  X-Env: top
environments:
  staging:
    headers:
      X-Env: staging
benchmarks:
  home:
    url: /home
  item:
    url: /items/{{.Vars.item}}?q={{.Vars.item}}
    requestsPerSecond: 50
    duration: 2s
`

func TestLoadFileProject(t *testing.T) {
	rec, srv := newRecorder(t)
	dir := t.TempDir()
	path := writeFile(t, dir, "brench.yaml", projectYAML)
	env := func(n string) string {
		if n == "BASE" {
			return srv.URL
		}
		return ""
	}
	o, err := LoadFile(path, FileOptions{Benchmark: "item", Env: "staging", Getenv: env})
	if err != nil {
		t.Fatal(err)
	}
	o.Requests = 10 // like -n 10: 10 requests at the file's 50/s
	res, err := Run(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if res.Requests != 10 || res.Executor != "constant-rate" || res.TargetRPS != 50 {
		t.Fatalf("got %d requests %s at %v, want 10 constant-rate at 50", res.Requests, res.Executor, res.TargetRPS)
	}
	if n := rec.count("GET /items/a%20b?q=a+b x-env=staging"); n < 10 {
		t.Fatalf("want the item URL with vars escaped and the staging header; saw %v", rec.keys())
	}
	if !strings.Contains(string(mustJSON(t, res)), `"name": "item"`) {
		t.Fatalf("the report does not name the benchmark")
	}
}

func mustJSON(t *testing.T, r *Result) []byte {
	t.Helper()
	b, err := r.JSON()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestLoadFileOverridesAndDataPaths(t *testing.T) {
	rec, srv := newRecorder(t)
	dir := t.TempDir()
	writeFile(t, dir, "ids.csv", "id\n7\n8\n")
	sub := filepath.Join(dir, "conf")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := "url: " + srv.URL + "/x/{{.Data.id}}?k=${env:KEY}\ndata:\n  file: ../ids.csv\nworkers: 1\nduration: 20s\nslo: p99<10s\n"
	path := writeFile(t, sub, "run.yaml", cfg)
	envFile := writeFile(t, dir, "test.env", "KEY=from-file\n")
	o, err := LoadFile(path, FileOptions{EnvFile: envFile, Getenv: func(string) string { return "" }})
	if err != nil {
		t.Fatal(err)
	}
	o.AllowPrivate = true
	o.Requests = 4
	o.Method = "PUT"
	o.Headers = map[string]string{"X-Env": "lib"}
	res, err := Run(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if res.Requests != 4 {
		t.Fatalf("requests %d, want 4", res.Requests)
	}
	if rec.count("PUT /x/7?k=from-file x-env=lib")+rec.count("PUT /x/8?k=from-file x-env=lib") != 4 {
		t.Fatalf("want PUTs over the data rows with the env-file value; saw %v", rec.keys())
	}
	if res.SLO == nil || res.SLO.Spec != "p99<10000ms" {
		t.Fatalf("the file's SLO was not evaluated: %+v", res.SLO)
	}
}

func TestLoadFileErrors(t *testing.T) {
	dir := t.TempDir()
	proj := writeFile(t, dir, "brench.yaml", projectYAML)
	plain := writeFile(t, dir, "plain.yaml", "url: https://example.com\nworker: 3\n")
	local := writeFile(t, dir, "local.yaml", "url: http://127.0.0.1:1/\n")
	env := func(n string) string {
		if n == "BASE" {
			return "https://example.com"
		}
		return ""
	}
	for _, tc := range []struct {
		name string
		path string
		fo   FileOptions
		want string
	}{
		{"missing", filepath.Join(dir, "nope.yaml"), FileOptions{}, "not found"},
		{"typo", plain, FileOptions{}, `did you mean "workers"`},
		{"needs a name", proj, FileOptions{Getenv: env}, "holds 2 benchmarks (home, item): name one in Benchmark"},
		{"unknown name", proj, FileOptions{Getenv: env, Benchmark: "itme"}, `Did you mean "item"?`},
		{"name on a plain file", local, FileOptions{Benchmark: "x"}, "has no benchmarks: section"},
		{"unset env", proj, FileOptions{Benchmark: "home", Getenv: func(string) string { return "" }}, "BASE"},
		{"bad environment", proj, FileOptions{Benchmark: "home", Getenv: env, Env: "stagign"}, `did you mean "staging"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadFile(tc.path, tc.fo)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err %v, want %q", err, tc.want)
			}
		})
	}
	o, err := LoadFile(local, FileOptions{})
	if err != nil {
		t.Fatalf("a private target is judged at Run, so AllowPrivate can be set after LoadFile: %v", err)
	}
	_, err = Run(context.Background(), o)
	if err == nil || !strings.Contains(err.Error(), "Options.AllowPrivate") || !errors.Is(err, loadtest.ErrPrivateAddress) {
		t.Fatalf("a private target error should unwrap to ErrPrivateAddress: %v", err)
	}
}

func TestLoadFileCompareRefused(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "x.yaml", "url: https://example.com\n")
	o, err := LoadFile(path, FileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = Compare(context.Background(), CompareOptions{A: "https://a.example", B: "https://b.example", Load: o})
	if err == nil || !strings.Contains(err.Error(), "LoadFile") {
		t.Fatalf("err %v", err)
	}
}

func TestLoadFileIgnoresLimitsEnv(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "x.yaml", "url: http://127.0.0.1:1/\n")
	env := func(n string) string {
		switch n {
		case "ALLOW_PRIVATE", "BRENCH_ALLOW_PRIVATE":
			return "true"
		}
		return ""
	}
	o, err := LoadFile(path, FileOptions{Getenv: env})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Run(context.Background(), o); !errors.Is(err, loadtest.ErrPrivateAddress) {
		t.Fatalf("ALLOW_PRIVATE in Getenv opened private targets: %v", err)
	}
}
