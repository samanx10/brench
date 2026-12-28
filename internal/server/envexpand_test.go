package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/hostlist"
	"github.com/samanx10/brench/internal/models"
)

func withEnv(t *testing.T, m map[string]string) {
	t.Helper()
	old := getenv
	getenv = func(k string) string { return m[k] }
	t.Cleanup(func() { getenv = old })
}

// expandOn is brench serve --expand-env --env-allow names --env-hosts
// 127.0.0.1,localhost,api.example.com.
func expandOn(s *Server, names ...string) {
	s.config.ExpandEnv, s.config.EnvAllow = true, names
	s.config.EnvHosts = hostlist.MustParse("127.0.0.1,localhost,api.example.com")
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
	expandOn(s, "TOKEN")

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
	expandOn(s, "TOKEN")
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

// ${env:NAME} in grpc.data is filled with --expand-env (allowlisted names
// only) and stays out of every response: the payload is shown as a size.
func TestExpandEnvInGRPCData(t *testing.T) {
	addr := startGRPCTarget(t)
	withEnv(t, map[string]string{"TOKEN": "s3cret-value", "OTHER": "nope"})
	body := `{"protocol":"grpc","url":"` + addr + `","grpc":{"method":"brench.target.Target/Echo","plaintext":true,"data":"{\"message\":\"${env:TOKEN}\"}"},"workers":1,"durationSeconds":1,"timeoutSeconds":2}`
	post := func(s *Server, b string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/tests", bytes.NewBufferString(b)))
		return w
	}

	off := newTestServer()
	w := post(off, body)
	if w.Code != http.StatusCreated {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	var created struct{ ID string }
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	off.mu.Lock()
	eng := off.engines[created.ID]
	off.mu.Unlock()
	if d := eng.Config().GRPC.Data; !strings.Contains(d, "${env:TOKEN}") {
		t.Fatalf("expanded without --expand-env: %s", d)
	}
	eng.Wait()

	s := newTestServer()
	expandOn(s, "TOKEN")
	if w := post(s, strings.Replace(body, "TOKEN", "OTHER", 1)); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "grpc.data") || strings.Contains(w.Body.String(), "nope") {
		t.Fatalf("not allowlisted: %d %s", w.Code, w.Body.String())
	}
	w = post(s, body)
	if w.Code != http.StatusCreated || strings.Contains(w.Body.String(), "s3cret-value") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	s.mu.Lock()
	eng = s.engines[created.ID]
	s.mu.Unlock()
	if d := eng.Config().GRPC.Data; d != `{"message":"s3cret-value"}` {
		t.Fatalf("the engine did not get the value: %s", d)
	}
	eng.Wait()
	if fr := eng.FinalResult(); fr.Metrics.TotalRequests == 0 || fr.Metrics.FailedRequests != 0 {
		t.Fatalf("run: %d requests, errors %v", fr.Metrics.TotalRequests, fr.Errors)
	}
	for _, path := range []string{"/api/tests/" + created.ID, "/api/tests/" + created.ID + "/results", "/api/tests", "/api/tests/" + created.ID + "/report.html"} {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if strings.Contains(w.Body.String(), "s3cret-value") {
			t.Fatalf("%s shows the value", path)
		}
	}
}
