package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"api-benchmark/internal/models"
)

func newTestServer() *Server {
	limits := models.DefaultLimits()
	limits.AllowPrivate = true
	// use empty FS
	return New(limits, nil)
}

func TestCreateTestValidation(t *testing.T) {
	s := newTestServer()
	// invalid url
	body := `{"url":"","method":"GET","workers":10,"durationSeconds":10,"timeoutSeconds":10}`
	req := httptest.NewRequest(http.MethodPost, "/api/tests", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d body %s", w.Code, w.Body.String())
	}
}

func TestCreateAndGetTest(t *testing.T) {
	s := newTestServer()
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer target.Close()

	cfg := map[string]interface{}{
		"url": target.URL, "method": "GET", "workers": 2, "durationSeconds": 1, "timeoutSeconds": 5,
	}
	b, _ := json.Marshal(cfg)
	req := httptest.NewRequest(http.MethodPost, "/api/tests", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create failed %d %s", w.Code, w.Body.String())
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal %v", err)
	}
	id, _ := resp["id"].(string)
	if id == "" {
		t.Fatalf("no id")
	}
	// get test
	req2 := httptest.NewRequest(http.MethodGet, "/api/tests/"+id, nil)
	w2 := httptest.NewRecorder()
	s.Handler().ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("get failed %d %s", w2.Code, w2.Body.String())
	}
	// conflict second test while running
	req3 := httptest.NewRequest(http.MethodPost, "/api/tests", bytes.NewReader(b))
	req3.Header.Set("Content-Type", "application/json")
	w3 := httptest.NewRecorder()
	s.Handler().ServeHTTP(w3, req3)
	if w3.Code != http.StatusConflict {
		t.Fatalf("expected conflict 409, got %d", w3.Code)
	}
	// stop
	req4 := httptest.NewRequest(http.MethodPost, "/api/tests/"+id+"/stop", nil)
	w4 := httptest.NewRecorder()
	s.Handler().ServeHTTP(w4, req4)
	if w4.Code != http.StatusOK {
		t.Fatalf("stop failed %d", w4.Code)
	}
}

func TestHealth(t *testing.T) {
	s := newTestServer()
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("health %d", w.Code)
	}
}
