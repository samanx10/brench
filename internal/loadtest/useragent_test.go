package loadtest

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestDefaultUserAgent(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.UserAgent()] = true
		mu.Unlock()
	}))
	t.Cleanup(srv.Close)

	runEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 1, TimeoutSeconds: 5})
	mu.Lock()
	if len(seen) != 1 || !seen[UserAgent()] {
		t.Fatalf("user agents %v, want only %q", seen, UserAgent())
	}
	clear(seen)
	mu.Unlock()

	runEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 1, TimeoutSeconds: 5, Headers: map[string]string{"user-agent": "mine/1"}})
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 || !seen["mine/1"] {
		t.Fatalf("user agents %v, want only the configured one", seen)
	}
}
