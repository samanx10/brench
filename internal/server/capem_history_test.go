package server

import (
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// An inline tls.caPem (up to 64 KiB) is not kept in history: stored runs,
// the API and runs stored before this change show only its size and
// fingerprint, and a rerun that sends that placeholder back is refused with
// a message asking for the CA.
func TestHistoryKeepsOnlyTheCASizeAndFingerprint(t *testing.T) {
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	tlsSrv.Close()
	caPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tlsSrv.Certificate().Raw}))
	body := strings.Split(strings.TrimSpace(caPEM), "\n")[2] // a line of the base64 body
	marker := loadtest.RedactCAPEM(caPEM)
	if !loadtest.IsRedactedCAPEM(marker) || loadtest.RedactCAPEM(marker) != marker || !strings.Contains(marker, " bytes, sha256 ") {
		t.Fatalf("marker %q", marker)
	}

	target := quietTarget(t)
	s := newTestServer()
	h := s.Handler()
	cfg, _ := json.Marshal(models.TestConfig{URL: target.URL, Workers: 1, DurationSeconds: 1, TLS: &models.TLSOptions{CAPEM: caPEM}})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/tests", strings.NewReader(string(cfg))))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	s.mu.Lock()
	e := s.current
	s.mu.Unlock()
	e.Wait()
	for d := time.Now().Add(5 * time.Second); s.store.Count() == 0 && time.Now().Before(d); {
		time.Sleep(20 * time.Millisecond)
	}
	fr, ok := s.store.Get(e.ID())
	if !ok || fr.Test.Config.TLS == nil || fr.Test.Config.TLS.CAPEM != marker {
		t.Fatalf("stored tls = %+v, want caPem %q", fr.Test.Config.TLS, marker)
	}

	// A run stored before (inline PEM in the file) still loads and is shown
	// with the placeholder.
	old := fr
	old.Test.ID = "old-ca-run"
	old.Test.Config.TLS = &models.TLSOptions{CAPEM: caPEM}
	if err := s.store.Save(old); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/tests", "/api/tests/" + e.ID(), "/api/tests/" + e.ID() + "/results", "/api/tests/old-ca-run", "/api/tests/old-ca-run/results"} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), body) || !strings.Contains(rec.Body.String(), "sha256 ") {
			t.Errorf("%s: %d, holds the PEM %v", path, rec.Code, strings.Contains(rec.Body.String(), body))
		}
	}

	// Rerun from history as stored: refused, and the message asks for the CA.
	var got struct {
		Test struct {
			Config models.TestConfig `json:"config"`
		} `json:"test"`
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/tests/old-ca-run/results", nil))
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	again, _ := json.Marshal(got.Test.Config)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/tests", strings.NewReader(string(again))))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Give the CA again") {
		t.Fatalf("rerun with the placeholder: %d %s", rec.Code, rec.Body)
	}
}
