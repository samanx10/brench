package server

import (
	"net/http"
	"testing"
)

// A setup named "." or ".." was saved, but its URL is cleaned to / so it
// could never be loaded or deleted (DELETE answered the UI page, 200).
func TestProfileDotNamesRefused(t *testing.T) {
	h := llmTestServer(t, false, t.TempDir())
	for _, name := range []string{".", "..", " .. "} {
		if code, b := do(t, h, http.MethodPost, "/api/profiles", `{"name":"`+name+`","config":{"url":"https://example.com/"}}`); code != http.StatusBadRequest {
			t.Errorf("%q: %d %s", name, code, b)
		}
	}
	if code, b := do(t, h, http.MethodPost, "/api/profiles", `{"name":"...","config":{"url":"https://example.com/"}}`); code != http.StatusCreated {
		t.Errorf("...: %d %s", code, b)
	}
}
