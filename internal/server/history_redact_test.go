package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/prototarget"
)

// History keeps WebSocket messages and gRPC data as sizes only, like shared
// outputs; an HTTP body is stored as sent.
func TestHistoryRedactsProtocolPayloads(t *testing.T) {
	ws := httptest.NewServer(prototarget.WSHandler(time.Now()))
	defer ws.Close()
	httpT := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer httpT.Close()
	addr := startGRPCTarget(t)
	s := newTestServer()
	cfgs := []string{
		`{"protocol":"websocket","url":"` + strings.Replace(ws.URL, "http", "ws", 1) + `/ws/echo","websocket":{"message":"secret-msg","expect":"secret-msg"},"workers":1,"durationSeconds":1}`,
		`{"protocol":"grpc","url":"` + addr + `","grpc":{"method":"brench.target.Target/Echo","data":"{\"message\":\"secret-data\"}","plaintext":true},"workers":1,"durationSeconds":1}`,
		`{"url":"` + httpT.URL + `","method":"POST","body":"plain-body","workers":1,"durationSeconds":1}`,
	}
	var ids []string
	for _, c := range cfgs {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/tests", bytes.NewBufferString(c)))
		if w.Code != http.StatusCreated {
			t.Fatalf("create %d %s", w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "secret-") {
			t.Errorf("create response carries the payload: %s", w.Body.String())
		}
		var resp map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		id := resp["id"].(string)
		ids = append(ids, id)
		deadline := time.Now().Add(10 * time.Second)
		for {
			if fr, ok := s.store.Get(id); ok {
				_ = fr
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("run %s was not stored", id)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	for i, id := range ids {
		fr, _ := s.store.Get(id)
		b, _ := json.Marshal(fr.Test.Config)
		if strings.Contains(string(b), "secret-") {
			t.Errorf("stored config %d keeps the payload: %s", i, b)
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/tests?limit=10", nil))
		if strings.Contains(w.Body.String(), "secret-") {
			t.Errorf("history list keeps a payload")
		}
	}
	ws0, _ := s.store.Get(ids[0])
	if got := ws0.Test.Config.WebSocket; got.Message != "[redacted: 10 bytes]" || got.Expect != "[redacted: 10 bytes]" {
		t.Errorf("ws = %+v", got)
	}
	g, _ := s.store.Get(ids[1])
	if g.Test.Config.GRPC.Data != "[redacted: 25 bytes]" || g.Test.Config.GRPC.Method != "brench.target.Target/Echo" {
		t.Errorf("grpc = %+v", g.Test.Config.GRPC)
	}
	if g.Metrics.SuccessfulRequests == 0 {
		t.Errorf("grpc run made no successful call: %+v", g.Errors)
	}
	h, _ := s.store.Get(ids[2])
	if h.Test.Config.Body != "plain-body" {
		t.Errorf("HTTP body = %q, want it stored as sent", h.Test.Config.Body)
	}
}
