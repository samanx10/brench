package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func withEnv(t *testing.T, m map[string]string) {
	t.Helper()
	old := getenv
	getenv = func(k string) string { return m[k] }
	t.Cleanup(func() { getenv = old })
}

func TestExpandEnvOffByDefault(t *testing.T) {
	withEnv(t, map[string]string{"TOKEN": "s3cret"})
	s := newTestServer()
	cfg := models.TestConfig{URL: "http://127.0.0.1:18560/", Headers: map[string]string{"Authorization": "Bearer ${env:TOKEN}"}}
	if err := s.expandEnv(&cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Headers["Authorization"] != "Bearer ${env:TOKEN}" {
		t.Fatalf("expanded without --expand-env: %q", cfg.Headers["Authorization"])
	}
}

func TestExpandEnvAllowlist(t *testing.T) {
	withEnv(t, map[string]string{"TOKEN": "s3cret", "AWS_SECRET_ACCESS_KEY": "nope"})
	s := newTestServer()
	s.config.ExpandEnv, s.config.EnvAllow = true, []string{"TOKEN"}

	cfg := models.TestConfig{URL: "http://127.0.0.1:18560/", Headers: map[string]string{"Authorization": "Bearer ${env:TOKEN}"}}
	if err := s.expandEnv(&cfg); err != nil || cfg.Headers["Authorization"] != "Bearer s3cret" {
		t.Fatalf("allowed var: %q %v", cfg.Headers["Authorization"], err)
	}

	// A caller naming a variable outside the allowlist gets a 400, not its value.
	for _, path := range []string{"/api/tests", "/api/compare"} {
		body := `{"url":"http://127.0.0.1:18560/?k=${env:AWS_SECRET_ACCESS_KEY}","method":"GET","workers":1,"durationSeconds":1}`
		if path == "/api/compare" {
			body = `{"base":{"method":"GET"},"targetA":"http://127.0.0.1:18560/${env:AWS_SECRET_ACCESS_KEY}","targetB":"http://127.0.0.1:18561/","rounds":2,"roundSeconds":1}`
		}
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		want := "refused"
		if path == "/api/compare" {
			want = "POST /api/tests only"
		}
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), want) {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "nope") {
			t.Fatalf("%s: the refused variable's value leaked: %s", path, w.Body.String())
		}
	}
}

func TestExpandedValuesStayInside(t *testing.T) {
	withEnv(t, map[string]string{"TOKEN": "s3cret-value"})
	s := newTestServer()
	s.config.ExpandEnv, s.config.EnvAllow = true, []string{"TOKEN"}
	body := `{"url":"http://127.0.0.1:18564/?t=${env:TOKEN}","method":"GET","headers":{"X-Token":"${env:TOKEN}"},"workers":1,"durationSeconds":1,"timeoutSeconds":1}`
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/tests", bytes.NewBufferString(body)))
	if w.Code != http.StatusCreated {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "s3cret-value") || !strings.Contains(w.Body.String(), "${env:TOKEN}") {
		t.Fatalf("create response: %s", w.Body.String())
	}
	var created struct{ ID string }
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	s.mu.Lock()
	eng := s.engines[created.ID]
	s.mu.Unlock()
	if got := eng.Config(); got.Headers["X-Token"] != "s3cret-value" {
		t.Fatalf("the engine did not get the value: %v", got.Headers)
	}
	eng.Wait()
	for _, path := range []string{"/api/tests/" + created.ID, "/api/tests/" + created.ID + "/results", "/api/tests"} {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if strings.Contains(w.Body.String(), "s3cret-value") {
			t.Fatalf("%s shows the value: %s", path, w.Body.String())
		}
	}
}
