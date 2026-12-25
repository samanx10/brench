package loadtest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// tls.insecure (or -k through SetTLSConfig) on an https run marks the
// result environment.insecureTls in the engine, so every command gets it.
func TestInsecureTLSIsRecordedByTheEngine(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	limits := models.DefaultLimits()
	limits.AllowPrivate = true
	run := func(cfg models.TestConfig) *models.Environment {
		t.Helper()
		e := NewEngine("k", cfg, limits)
		if err := e.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		e.Wait()
		fr := e.FinalResult()
		if fr.Metrics.SuccessfulRequests == 0 {
			t.Fatalf("no successful requests: %v", fr.Errors)
		}
		return fr.Environment
	}
	base := models.TestConfig{URL: srv.URL, Method: "GET", Workers: 1, DurationSeconds: 1, TimeoutSeconds: 5, Executor: models.ExecutorClosed}
	cfg := base
	cfg.TLS = &models.TLSOptions{Insecure: true}
	if env := run(cfg); env == nil || !env.InsecureTLS {
		t.Fatalf("tls.insecure: environment %+v", env)
	}
	cfg = base
	cfg.TLS = &models.TLSOptions{CAPEM: serverPEM(srv)}
	if env := run(cfg); env == nil || env.InsecureTLS {
		t.Fatalf("verified run marked insecure: %+v", env)
	}
}
