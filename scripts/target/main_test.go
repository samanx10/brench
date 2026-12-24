package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func get(t *testing.T, h http.Handler, url string) (*http.Response, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", url, nil))
	res := rec.Result()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

func TestRoutes(t *testing.T) {
	h := newHandler(time.Now())
	if res, body := get(t, h, "/"); res.StatusCode != 200 || len(body) != 12 {
		t.Fatalf("/: %d %q", res.StatusCode, body)
	}
	if res, _ := get(t, h, "/status?code=503"); res.StatusCode != 503 {
		t.Fatalf("/status: %d", res.StatusCode)
	}
	if _, body := get(t, h, "/json"); body != `{"id": 1, "token": "t-1"}` {
		t.Fatalf("/json: %q", body)
	}
	if _, body := get(t, h, "/json"); !strings.Contains(body, `"id": 2`) {
		t.Fatalf("/json does not increase: %q", body)
	}
	if _, body := get(t, h, "/big?kb=3"); len(body) != 3*1024 {
		t.Fatalf("/big: %d bytes", len(body))
	}
	start := time.Now()
	get(t, h, "/sleep?ms=30")
	if d := time.Since(start); d < 30*time.Millisecond {
		t.Fatalf("/sleep returned after %v", d)
	}
}

func TestStallHoldsRequestsUntilTheStallEnds(t *testing.T) {
	// Server started "now": the first 200 ms of every second are a stall.
	h := newHandler(time.Now())
	start := time.Now()
	get(t, h, "/stall?every=1&for=200")
	if d := time.Since(start); d < 150*time.Millisecond {
		t.Fatalf("request inside the stall returned after %v", d)
	}
	start = time.Now()
	get(t, h, "/stall?every=1&for=200")
	if d := time.Since(start); d > 50*time.Millisecond {
		t.Fatalf("request outside the stall took %v", d)
	}
}

func TestRequireLoopback(t *testing.T) {
	for _, ok := range []string{"127.0.0.1:1", "[::1]:1", "localhost:1"} {
		if err := requireLoopback(ok); err != nil {
			t.Fatalf("%s rejected: %v", ok, err)
		}
	}
	for _, bad := range []string{"0.0.0.0:1", ":1", "192.168.1.2:1"} {
		if err := requireLoopback(bad); err == nil {
			t.Fatalf("%s accepted", bad)
		}
	}
}
