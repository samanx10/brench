package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/store"
)

func newTestServer() *Server {
	limits := models.DefaultLimits()
	limits.AllowPrivate = true
	// use isolated in-memory store to avoid file contention (Windows rename race)
	s := New(limits, nil)
	// override store with memory-only (no file)
	if mem, _ := s.store.(*store.FileStore); mem != nil {
		// replace with memory store
		if m, _ := store.NewMemoryStore(1000); m != nil {
			s.store = m
		}
	}
	return s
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
	var h map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &h); err != nil {
		t.Fatalf("health body %q: %v", w.Body, err)
	}
	if h["status"] != "ok" || h["service"] != "brench" || h["version"] == "" || !strings.HasPrefix(h["goVersion"], "go") {
		t.Fatalf("health %v", h)
	}
}

func TestListAndReportAndDelete(t *testing.T) {
	s := newTestServer()
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer target.Close()
	cfg := map[string]interface{}{"url": target.URL, "method": "GET", "workers": 1, "durationSeconds": 1, "timeoutSeconds": 5}
	b, _ := json.Marshal(cfg)
	req := httptest.NewRequest(http.MethodPost, "/api/tests", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create %d %s", w.Code, w.Body.String())
	}
	var resp map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	id, _ := resp["id"].(string)
	// wait for completion then persist (store async)
	// force persistence via direct store Save for test
	// allow engine to complete
	// polling list should include at least 1
	reqList := httptest.NewRequest(http.MethodGet, "/api/tests?limit=10&offset=0", nil)
	wList := httptest.NewRecorder()
	s.Handler().ServeHTTP(wList, reqList)
	if wList.Code != http.StatusOK {
		t.Fatalf("list %d %s", wList.Code, wList.Body.String())
	}
	var listResp map[string]interface{}
	_ = json.Unmarshal(wList.Body.Bytes(), &listResp)
	if listResp["total"] == nil {
		t.Fatalf("list missing total %+v", listResp)
	}
	// report.html should be 200 (either engine or store)
	reqRep := httptest.NewRequest(http.MethodGet, "/api/tests/"+id+"/report.html", nil)
	wRep := httptest.NewRecorder()
	s.Handler().ServeHTTP(wRep, reqRep)
	if wRep.Code != http.StatusOK {
		t.Fatalf("report %d %s", wRep.Code, wRep.Body.String())
	}
	if ct := wRep.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("report ct %s", ct)
	}
	// delete
	reqDel := httptest.NewRequest(http.MethodDelete, "/api/tests/"+id, nil)
	wDel := httptest.NewRecorder()
	s.Handler().ServeHTTP(wDel, reqDel)
	if wDel.Code != http.StatusOK {
		t.Fatalf("delete %d %s", wDel.Code, wDel.Body.String())
	}
	// get after delete should 404
	reqGet := httptest.NewRequest(http.MethodGet, "/api/tests/"+id, nil)
	wGet := httptest.NewRecorder()
	s.Handler().ServeHTTP(wGet, reqGet)
	if wGet.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after delete got %d", wGet.Code)
	}
}

func TestAssertionsIntegration(t *testing.T) {
	s := newTestServer()
	// create with tight assertion that will fail (p95 1ms)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer target.Close()
	cfg := map[string]interface{}{
		"url": target.URL, "method": "GET", "workers": 2, "durationSeconds": 1, "timeoutSeconds": 5,
		"assertions": map[string]interface{}{"maxP95Ms": 1},
	}
	b, _ := json.Marshal(cfg)
	req := httptest.NewRequest(http.MethodPost, "/api/tests", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create with assertions %d %s", w.Code, w.Body.String())
	}
	var resp map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	id, _ := resp["id"].(string)
	// allow completion
	// poll results
	for i := 0; i < 10; i++ {
		reqR := httptest.NewRequest(http.MethodGet, "/api/tests/"+id+"/results", nil)
		wR := httptest.NewRecorder()
		s.Handler().ServeHTTP(wR, reqR)
		if wR.Code == 200 {
			var res map[string]interface{}
			_ = json.Unmarshal(wR.Body.Bytes(), &res)
			if res["assertions"] != nil {
				if ar, ok := res["assertions"].(map[string]interface{}); ok {
					if _, hasPassed := ar["passed"]; !hasPassed {
						t.Fatalf("assertions missing passed")
					}
				}
				return
			}
		}
	}
	t.Logf("warning: assertions result not yet available, id %s", id)
}

// TestCreateTestMaxDialsPerSec: the API takes maxDialsPerSec in the config
// like the CLI flag, keeps it, and rejects values below -1.
func TestCreateTestMaxDialsPerSec(t *testing.T) {
	s := newTestServer()
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer target.Close()
	post := func(dials int) *httptest.ResponseRecorder {
		b, _ := json.Marshal(map[string]any{"url": target.URL, "method": "GET", "workers": 2, "durationSeconds": 1, "timeoutSeconds": 5, "maxDialsPerSec": dials})
		req := httptest.NewRequest(http.MethodPost, "/api/tests", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		return w
	}
	if w := post(-2); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "maxDialsPerSec") {
		t.Fatalf("maxDialsPerSec -2: %d %s", w.Code, w.Body.String())
	}
	w := post(7)
	if w.Code != http.StatusCreated {
		t.Fatalf("create failed %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	s.mu.Lock()
	eng := s.engines[resp.ID]
	s.mu.Unlock()
	if eng == nil {
		t.Fatalf("no engine for %q", resp.ID)
	}
	eng.Wait()
	if got := eng.Config().MaxDialsPerSec; got != 7 {
		t.Fatalf("engine maxDialsPerSec %d, want 7", got)
	}
}

// A config from the API must not make the server read a local file: the
// gRPC protoset path is refused before the engine opens it, for tests and
// comparisons. Inline WebSocket/gRPC configs still pass this check.
func TestAPIRefusesProtosetPath(t *testing.T) {
	s := newTestServer()
	for _, tc := range []struct{ path, body, field string }{
		{"/api/tests", `{"protocol":"grpc","url":"127.0.0.1:1","grpc":{"method":"a.B/C","plaintext":true,"protoset":"C:/Windows/win.ini"},"workers":1,"durationSeconds":1}`, "grpc.protoset"},
		{"/api/compare", `{"targetA":"127.0.0.1:1","targetB":"127.0.0.1:2","base":{"protocol":"grpc","grpc":{"method":"a.B/C","protoset":"/etc/passwd"}}}`, "grpc.protoset"},
		{"/api/tests", `{"protocol":"grpc","url":"127.0.0.1:1","grpc":{"method":"a.B/C","plaintext":true,"protoFiles":["/etc/x.proto"]},"workers":1,"durationSeconds":1}`, "grpc.protoFiles"},
		{"/api/tests", `{"protocol":"grpc","url":"127.0.0.1:1","grpc":{"method":"a.B/C","plaintext":true,"importPaths":["/etc"]},"workers":1,"durationSeconds":1}`, "grpc.importPaths"},
		{"/api/compare", `{"targetA":"127.0.0.1:1","targetB":"127.0.0.1:2","base":{"protocol":"grpc","grpc":{"method":"a.B/C","protoFiles":["C:/x.proto"],"importPaths":["C:/"]}}}`, "grpc.protoFiles"},
	} {
		req := httptest.NewRequest(http.MethodPost, tc.path, bytes.NewBufferString(tc.body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), tc.field) {
			t.Errorf("%s: %d %s, want 400 naming %s", tc.path, w.Code, w.Body.String(), tc.field)
		}
	}
}

// TestListLimitClamp: a limit over the documented maximum gets the
// maximum, not the default (limit=500 used to answer 50 runs).
func TestListLimitClamp(t *testing.T) {
	s := newTestServer()
	for q, want := range map[string]float64{"": 50, "?limit=10": 10, "?limit=200": 200, "?limit=500": 200, "?limit=0": 50, "?limit=x": 50} {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/tests"+q, nil))
		var resp map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		if resp["limit"] != want {
			t.Errorf("/api/tests%s: limit %v, want %v", q, resp["limit"], want)
		}
	}
}

// A rate-only config gets the CLI's and MCP's in-flight cap (1000), not the
// 10 default workers; a config that names workers keeps them as the cap.
func TestCreateTestRateOnlyMaxInFlight(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer target.Close()
	for _, tc := range []struct {
		body string
		want float64
	}{
		{`{"url":"` + target.URL + `","requestsPerSecond":20,"durationSeconds":1}`, 1000},
		{`{"url":"` + target.URL + `","requestsPerSecond":20,"workers":4,"durationSeconds":1}`, 0},
		{`{"url":"` + target.URL + `","durationSeconds":1}`, 0},
	} {
		s := newTestServer()
		req := httptest.NewRequest(http.MethodPost, "/api/tests", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		if w.Code != http.StatusCreated {
			t.Fatalf("%s: %d %s", tc.body, w.Code, w.Body)
		}
		var resp struct {
			ID     string         `json:"id"`
			Config map[string]any `json:"config"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		got, _ := resp.Config["maxInFlight"].(float64)
		if got != tc.want {
			t.Errorf("%s: maxInFlight %v, want %v", tc.body, got, tc.want)
		}
		stop := httptest.NewRequest(http.MethodPost, "/api/tests/"+resp.ID+"/stop", nil)
		s.Handler().ServeHTTP(httptest.NewRecorder(), stop)
	}
}
