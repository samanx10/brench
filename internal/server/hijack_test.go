package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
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
