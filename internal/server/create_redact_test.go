package server

import (
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// The create response of POST /api/tests echoes the config the way history
// shows it: secret headers, the proxy login, URL secrets and an inline CA
// are hidden, other values kept.
func TestCreateResponseIsRedactedLikeHistory(t *testing.T) {
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	tlsSrv.Close()
	caPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tlsSrv.Certificate().Raw}))
	caLine := strings.Split(strings.TrimSpace(caPEM), "\n")[2]

	target := quietTarget(t)
	s := newTestServer()
	cfg, _ := json.Marshal(models.TestConfig{
		URL: target.URL + "/?token=url-secret&page=2", Workers: 1, DurationSeconds: 1, TimeoutSeconds: 1,
		Headers:    map[string]string{"Authorization": "Bearer hdr-secret", "X-Trace": "keep-me"},
		TLS:        &models.TLSOptions{CAPEM: caPEM},
		Connection: &models.ConnectionOptions{Proxy: "http://u:proxy-secret@203.0.113.9:3128"},
	})
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/tests", strings.NewReader(string(cfg))))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	s.mu.Lock()
	e := s.current
	s.mu.Unlock()
	defer e.Wait()
	defer e.Stop()
	body := rec.Body.String()
	for _, secret := range []string{"hdr-secret", "proxy-secret", "url-secret", caLine} {
		if strings.Contains(body, secret) {
			t.Errorf("create response shows %q: %s", secret, body)
		}
	}
	for _, kept := range []string{"keep-me", "page=2", "203.0.113.9:3128", "sha256 "} {
		if !strings.Contains(body, kept) {
			t.Errorf("create response lost %q: %s", kept, body)
		}
	}
}
