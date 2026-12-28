package server

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// brench serve's "test created" log line printed the URL as the engine
// sends it: login, ?token= and, with --expand-env, the variable's value
// filled in. Logs go to terminals, files and container log stores; the line
// shows the URL as history does.
func TestCreateLogHidesURLSecrets(t *testing.T) {
	var logs lockedBuffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	withEnv(t, map[string]string{"TOKEN": "env-s3cret"})

	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer target.Close()
	s := newTestServer()
	expandOn(s, "TOKEN")
	u := strings.Replace(target.URL, "http://", "http://ann:pw-s3cret@", 1) + "/?token=${env:TOKEN}&page=2"
	body := `{"url":"` + u + `","method":"GET","workers":1,"durationSeconds":1}`
	req := httptest.NewRequest(http.MethodPost, "/api/tests", bytes.NewBufferString(body))
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	s.mu.Lock()
	e := s.current
	s.mu.Unlock()
	if e != nil {
		e.Stop()
		e.Wait()
	}
	time.Sleep(50 * time.Millisecond)
	out := logs.String()
	if !strings.Contains(out, "test created") {
		t.Fatalf("no create log line:\n%s", out)
	}
	for _, secret := range []string{"env-s3cret", "pw-s3cret"} {
		if strings.Contains(out, secret) {
			t.Errorf("log holds %q:\n%s", secret, out)
		}
	}
}

// With --expand-env a config refused after the values are filled in
// echoed them: "URL \"http:///env-s3cret\" has no host" told the caller the
// value of a variable it may only use, not read.
func TestExpandedValuesNotEchoedInErrors(t *testing.T) {
	withEnv(t, map[string]string{"TOKEN": "env-s3cret%zz"})
	s := newTestServer()
	expandOn(s, "TOKEN")
	for _, path := range []string{"/api/tests", "/api/find"} {
		body := `{"url":"http://api.example.com/${env:TOKEN}","method":"GET","workers":1,"durationSeconds":1,"slo":"p99<1s"}`
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		if strings.Contains(w.Body.String(), "env-s3cret") || !strings.Contains(w.Body.String(), "${env:TOKEN}") {
			t.Errorf("%s: %s", path, w.Body)
		}
	}
}
