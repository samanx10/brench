package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/store"
)

// The API takes connection.proxy as a URL (the engine's proxy guard keeps
// the private-address rule), refuses "env" (this machine's proxy settings)
// and, on a server that blocks private targets, a loopback proxy up front.
func TestAPIProxy(t *testing.T) {
	var proxied atomic.Int64
	target := quietTarget(t)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied.Add(1)
		resp, err := http.DefaultTransport.RoundTrip(r)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		resp.Body.Close()
		w.WriteHeader(resp.StatusCode)
	}))
	defer proxy.Close()
	post := func(s *Server, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/tests", strings.NewReader(body)))
		return rec
	}

	s := newTestServer() // ALLOW_PRIVATE: a loopback proxy is fine
	rec := post(s, `{"url":"`+target.URL+`","workers":1,"durationSeconds":1,"connection":{"proxy":"http://u:pw-secret@`+strings.TrimPrefix(proxy.URL, "http://")+`"}}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create through a proxy: %d %s", rec.Code, rec.Body)
	}
	s.mu.Lock()
	e := s.current
	s.mu.Unlock()
	e.Wait()
	if proxied.Load() == 0 {
		t.Fatal("no request went through the proxy")
	}
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/tests/"+e.ID()+"/results", nil))
	if strings.Contains(rec.Body.String(), "pw-secret") || !strings.Contains(rec.Body.String(), "proxy") {
		t.Errorf("results: proxy credentials shown or proxy missing")
	}

	if rec := post(s, `{"url":"`+target.URL+`","workers":1,"durationSeconds":1,"connection":{"proxy":"env"}}`); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `env`) {
		t.Errorf("proxy env: %d %s", rec.Code, rec.Body)
	}

	strict := New(models.DefaultLimits(), nil)
	strict.store, _ = store.NewMemoryStore(10)
	if rec := post(strict, `{"url":"http://203.0.113.7/","workers":1,"durationSeconds":1,"connection":{"proxy":"`+proxy.URL+`"}}`); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "proxy 127.0.0.1") {
		t.Errorf("loopback proxy on a strict server: %d %s", rec.Code, rec.Body)
	}
}
