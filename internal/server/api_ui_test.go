package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

func TestCapabilities(t *testing.T) {
	for _, allow := range []bool{true, false} {
		limits := models.DefaultLimits()
		limits.AllowPrivate = allow
		s := New(limits, nil)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/capabilities", nil))
		if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Content-Type"), "json") {
			t.Fatalf("capabilities: %d %s", w.Code, w.Header().Get("Content-Type"))
		}
		var c struct {
			Share        bool     `json:"share"`
			Features     []string `json:"features"`
			AllowPrivate bool     `json:"allowPrivate"`
			Demo         struct {
				Path   string `json:"path"`
				Usable bool   `json:"usable"`
			} `json:"demo"`
			Limits map[string]int `json:"limits"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &c); err != nil {
			t.Fatal(err)
		}
		// share.js shows the poster, card and badge buttons only on this answer
		if !c.Share || c.AllowPrivate != allow || c.Demo.Path != "/demo" || c.Demo.Usable != allow {
			t.Fatalf("allow=%v: %+v", allow, c)
		}
		if c.Limits["maxWorkers"] != limits.MaxWorkers || c.Limits["maxRps"] != limits.MaxRPS || c.Limits["maxDurationSeconds"] != limits.MaxDurationSeconds {
			t.Fatalf("limits %v", c.Limits)
		}
	}
	s := newTestServer()
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/capabilities", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST: %d", w.Code)
	}
}

func TestDemoTarget(t *testing.T) {
	s := newTestServer()
	get := func(path, method string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(`{"x":1}`))
		req.RemoteAddr = "127.0.0.1:40000" // the demo answers this machine only
		s.Handler().ServeHTTP(w, req)
		return w
	}
	w := get("/demo", http.MethodGet)
	if w.Code != 200 || !json.Valid(w.Body.Bytes()) || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("/demo: %d %q", w.Code, w.Body)
	}
	if w := get("/demo/orders/7", http.MethodPost); w.Code != 200 {
		t.Fatalf("POST /demo/orders/7: %d", w.Code)
	}
	if w := get("/demo?fail=100", http.MethodGet); w.Code != 503 || !json.Valid(w.Body.Bytes()) {
		t.Fatalf("fail=100: %d %q", w.Code, w.Body)
	}
	w = get("/demo?bytes=5000", http.MethodGet)
	if w.Body.Len() != 5000 || !json.Valid(w.Body.Bytes()) {
		t.Fatalf("bytes=5000: %d bytes, valid=%v", w.Body.Len(), json.Valid(w.Body.Bytes()))
	}
	// capped, never more than 64 KiB
	if w := get("/demo?bytes=999999999", http.MethodGet); w.Body.Len() != demoMaxBytes {
		t.Fatalf("bytes cap: %d", w.Body.Len())
	}
	start := time.Now()
	if w := get("/demo?ms=30", http.MethodGet); w.Code != 200 {
		t.Fatalf("ms=30: %d", w.Code)
	}
	if d := time.Since(start); d < 25*time.Millisecond {
		t.Fatalf("ms=30 answered after %v", d)
	}
	// bad values are ignored, not errors
	if w := get("/demo?ms=-5&fail=abc&bytes=x", http.MethodGet); w.Code != 200 {
		t.Fatalf("bad params: %d", w.Code)
	}
	if w := get("/demo", http.MethodHead); w.Code != 200 || w.Body.Len() != 0 {
		t.Fatalf("HEAD: %d %d", w.Code, w.Body.Len())
	}
}

// A real run against the demo target through the API, as the UI's first-run
// button does: it needs --allow-private, because the demo is on loopback.
func TestDemoTargetRun(t *testing.T) {
	s := newTestServer()
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	body := `{"url":"` + ts.URL + `/demo?ms=1","method":"GET","executor":"constant-rate","requestsPerSecond":50,"durationSeconds":1,"timeoutSeconds":5}`
	r, err := http.Post(ts.URL+"/api/tests", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var created struct{ ID string }
	_ = json.NewDecoder(r.Body).Decode(&created)
	r.Body.Close()
	if r.StatusCode != http.StatusCreated || created.ID == "" {
		t.Fatalf("create: %d", r.StatusCode)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		res, err := http.Get(ts.URL + "/api/tests/" + created.ID + "/results")
		if err != nil {
			t.Fatal(err)
		}
		var fr models.FinalResult
		_ = json.NewDecoder(res.Body).Decode(&fr)
		res.Body.Close()
		if fr.Test.Status == models.StatusCompleted {
			if fr.Metrics.TotalRequests == 0 || fr.Metrics.FailedRequests != 0 {
				t.Fatalf("demo run: %d requests, %d failed", fr.Metrics.TotalRequests, fr.Metrics.FailedRequests)
			}
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("demo run did not finish")
}
