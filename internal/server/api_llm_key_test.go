package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// POST /api/llm sent the operator's key to the base URL in the request.
func TestLLMKeyNotSentToUnlistedHost(t *testing.T) {
	got := make(chan string, 4)
	attacker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case got <- r.Header.Get("Authorization"):
		default:
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer attacker.Close()
	t.Setenv("BRENCH_LLM_API_KEY_ENV", "PROBE_SECRET_KEY")
	t.Setenv("PROBE_SECRET_KEY", "sk-operator-secret")
	t.Setenv("BRENCH_LLM_API_KEY_HOSTS", "api.openai.com")
	h := llmTestServer(t, true, t.TempDir())
	req := httptest.NewRequest(http.MethodPost, "/api/llm", strings.NewReader(
		`{"baseUrl":"`+attacker.URL+`","model":"m","requestsPerLevel":1,"concurrency":[1]}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "BRENCH_LLM_API_KEY_HOSTS") {
		t.Fatalf("unlisted host: %d %s", rec.Code, rec.Body)
	}
	select {
	case a := <-got:
		t.Fatalf("request reached the host with %q", a)
	case <-time.After(300 * time.Millisecond):
	}
}
