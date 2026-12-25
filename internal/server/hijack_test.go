package server

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestLoggingMiddlewareKeepsHijacker(t *testing.T) {
	var ok bool
	h := loggingMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, ok = w.(http.Hijacker)
	}))
	srv := httptest.NewServer(h)
	defer srv.Close()
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !ok {
		t.Fatal("logging middleware hides http.Hijacker; WebSocket upgrades would fail")
	}
}

func TestAccessLogCarriesRequestID(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(prev)
	s := New(models.DefaultLimits(), nil)
	for _, id := range []string{"", "abc-123"} {
		buf.Reset()
		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		req.Host = "127.0.0.1"
		if id != "" {
			req.Header.Set("X-Request-ID", id)
		}
		rec := httptest.NewRecorder()
		s.httpServer.Handler.ServeHTTP(rec, req)
		got := rec.Header().Get("X-Request-ID")
		if got == "" || (id != "" && got != id) {
			t.Fatalf("X-Request-ID = %q, want %q or a generated one", got, id)
		}
		if line := buf.String(); !strings.Contains(line, "rid="+got) {
			t.Fatalf("access log lacks rid=%s: %s", got, line)
		}
	}
}
