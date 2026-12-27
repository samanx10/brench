package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/samanx10/brench/internal/models"
)

func startServeTest(t *testing.T, s *Server, cfg models.TestConfig) string {
	t.Helper()
	b, _ := json.Marshal(cfg)
	req := httptest.NewRequest(http.MethodPost, "/api/tests", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	var resp struct{ ID string }
	json.Unmarshal(w.Body.Bytes(), &resp)
	return resp.ID
}

func postControl(s *Server, id, body string) (int, map[string]any) {
	req := httptest.NewRequest(http.MethodPost, "/api/tests/"+id+"/control", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestControlEndpoint(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer target.Close()
	s := newTestServer()
	id := startServeTest(t, s, models.TestConfig{URL: target.URL, Method: "GET", RequestsPerSecond: 50, Workers: 4, DurationSeconds: 4, TimeoutSeconds: 5})
	time.Sleep(1200 * time.Millisecond) // past the start, in the measured window

	steps := []struct {
		body  string
		code  int
		state string
		rate  float64
	}{
		{`{"action":"rate","rate":120}`, 200, "running", 120},
		{`{"action":"pause"}`, 200, "paused", 120},
		{`{"action":"resume"}`, 200, "running", 120},
		{`{"action":"workers","workers":2}`, 409, "", 0}, // a constant-rate run takes a rate
		{`{"action":"rate","rate":0}`, 400, "", 0},
		{`{"action":"rate","rate":1000000000}`, 400, "", 0},
		{`{"action":"jump"}`, 400, "", 0},
		{`not json`, 400, "", 0},
		{`{"action":"pause","extra":1}`, 400, "", 0},
	}
	for _, st := range steps {
		code, out := postControl(s, id, st.body)
		if code != st.code {
			t.Fatalf("%s: %d %v, want %d", st.body, code, out, st.code)
		}
		if code == 200 && (out["state"] != st.state || out["rate"] != st.rate || out["openModel"] != true) {
			t.Fatalf("%s: %v", st.body, out)
		}
		if code != 200 && out["error"] == "" {
			t.Fatalf("%s: no error message: %v", st.body, out)
		}
	}
	if code, out := postControl(s, id, `{"action":"rate","rate":100}`); code != 200 || out["segment"] != float64(4) {
		t.Fatalf("segment after 4 changes: %d %v", code, out)
	}
	if code, out := postControl(s, id, `{"action":"stop"}`); code != 200 || out["state"] != "stopping" {
		t.Fatalf("stop: %d %v", code, out)
	}
	if code, _ := postControl(s, "nope", `{"action":"pause"}`); code != 404 {
		t.Fatalf("unknown test: %d", code)
	}
	waitFinished(t, s, id)
	if code, _ := postControl(s, id, `{"action":"pause"}`); code != 409 {
		t.Fatalf("finished test: %d", code)
	}
	// The result carries every change and the segments.
	req := httptest.NewRequest(http.MethodGet, "/api/tests/"+id+"/results", nil)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	var fr models.FinalResult
	if err := json.Unmarshal(w.Body.Bytes(), &fr); err != nil {
		t.Fatal(err)
	}
	if len(fr.Controls) != 5 || fr.Controls[0].Source != "api" || fr.Controls[4].Action != "stop" {
		t.Fatalf("controls %+v", fr.Controls)
	}
}

func TestControlEndpointClosedLoop(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer target.Close()
	s := newTestServer()
	id := startServeTest(t, s, models.TestConfig{URL: target.URL, Method: "GET", Workers: 4, DurationSeconds: 3, TimeoutSeconds: 5})
	time.Sleep(1100 * time.Millisecond)
	if code, _ := postControl(s, id, `{"action":"rate","rate":100}`); code != 409 {
		t.Fatalf("rate on a closed-loop run: %d, want 409", code)
	}
	code, out := postControl(s, id, `{"action":"workers","workers":2}`)
	if code != 200 || out["workers"] != float64(2) || out["maxWorkers"] != float64(4) || out["openModel"] != false {
		t.Fatalf("workers: %d %v", code, out)
	}
	if code, _ := postControl(s, id, `{"action":"workers","workers":5}`); code != 400 {
		t.Fatalf("workers above the run's: %d", code)
	}
	postControl(s, id, `{"action":"stop"}`)
	waitFinished(t, s, id)
}

func waitFinished(t *testing.T, s *Server, id string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		e := s.engines[id]
		s.mu.Unlock()
		if st := e.Status(); st == models.StatusCompleted || st == models.StatusCancelled || st == models.StatusFailed {
			e.Wait()
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("run did not finish")
}

// Live snapshots carry the control state and follow the live rate.
func TestLiveSnapshotCarriesControl(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer target.Close()
	s := newTestServer()
	api := httptest.NewServer(s.Handler())
	defer api.Close()
	id := startServeTest(t, s, models.TestConfig{URL: target.URL, Method: "GET", RequestsPerSecond: 50, Workers: 4, DurationSeconds: 4, TimeoutSeconds: 5})
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(api.URL, "http")+"/ws/tests/"+id, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	_ = ws.SetReadDeadline(time.Now().Add(30 * time.Second))
	changed, sawPaused := false, false
	for {
		var m map[string]any
		if err := ws.ReadJSON(&m); err != nil {
			t.Fatalf("read: %v", err)
		}
		if m["type"] == "final" {
			break
		}
		c, ok := m["control"].(map[string]any)
		if !ok {
			continue
		}
		if !changed && m["phase"] == "measure" {
			if code, out := postControl(s, id, `{"action":"pause"}`); code != 200 {
				t.Fatalf("pause: %d %v", code, out)
			}
			changed = true
			continue
		}
		if changed && c["state"] == "paused" {
			if _, has := m["targetRps"]; has {
				t.Fatalf("paused snapshot still has a target rate: %v", m)
			}
			sawPaused = true
			postControl(s, id, `{"action":"stop"}`)
		}
	}
	if !sawPaused {
		t.Fatal("no snapshot showed the paused state")
	}
}
