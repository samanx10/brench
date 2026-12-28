package brenchtest

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/samanx10/brench/bench"
)

func TestRunSteps(t *testing.T) {
	var items atomic.Int64
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			_, _ = w.Write([]byte(`{"token":"abc"}`))
		case "/items":
			if r.Header.Get("Authorization") != "Bearer abc" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			items.Add(1)
		}
	})
	res := Run(t, h, Requests(20), Sequence(), Steps(
		bench.Step{Name: "login", Method: "POST", URL: "/login", Extract: map[string]string{"token": "token"}},
		bench.Step{Name: "items", URL: "/items", Headers: map[string]string{"Authorization": "Bearer {{.Vars.token}}"}},
	))
	AssertNoErrors(t, res)
	if len(res.Steps) != 2 || res.Steps[1].Requests == 0 || items.Load() != res.Steps[1].Requests {
		t.Fatalf("steps %+v, items served %d", res.Steps, items.Load())
	}
}

func TestRunFile(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Env") == "ci" && r.URL.Path == "/health" {
			hits.Add(1)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "brench.yaml")
	cfg := "baseUrl: " + srv.URL + "\nurl: /health\nwarmup: 1s\nduration: 1m\nenvironments:\n  ci:\n    headers: {X-Env: ci}\n"
	if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	res := RunFile(t, path, bench.FileOptions{Env: "ci"}, AllowPrivate(), Requests(15), Concurrency(2))
	if res.Requests != 15 || hits.Load() < 15 {
		t.Fatalf("got %d requests, %d with the ci header", res.Requests, hits.Load())
	}

	// A loopback target needs AllowPrivate (or allowPrivate: true), as with brench run -f.
	f := &fakeTB{name: "TestNoAllow"}
	f.run(func(tb testing.TB) { RunFile(tb, path, bench.FileOptions{Env: "ci"}, Requests(1)) })
	if !f.fatal || !strings.Contains(f.message(), "AllowPrivate") {
		t.Fatalf("fatal %v: %s", f.fatal, f.message())
	}
	f = &fakeTB{name: "TestBadFile"}
	f.run(func(tb testing.TB) { RunFile(tb, filepath.Join(dir, "nope.yaml"), bench.FileOptions{}) })
	if !f.fatal || !strings.Contains(f.message(), "not found") {
		t.Fatalf("fatal %v: %s", f.fatal, f.message())
	}
}

func TestShortenFile(t *testing.T) {
	for _, tc := range []struct {
		in, want bench.Options
	}{
		{bench.Options{}, bench.Options{Duration: ShortDuration}},
		{bench.Options{Duration: ShortDuration * 5, Warmup: 3}, bench.Options{Duration: ShortDuration}},
		{bench.Options{Requests: 500, Rate: 100}, bench.Options{Requests: 100, Rate: 100}},
		{bench.Options{Requests: 50}, bench.Options{Requests: 50}},
	} {
		c := &config{opts: tc.in}
		c.shortenFile()
		if c.opts.Duration != tc.want.Duration || c.opts.Requests != tc.want.Requests || c.opts.Warmup != 0 {
			t.Errorf("%+v: got %+v, want %+v", tc.in, c.opts, tc.want)
		}
	}
}
