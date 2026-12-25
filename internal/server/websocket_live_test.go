package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/samanx10/brench/internal/config"
	"github.com/samanx10/brench/internal/models"
)

// The live WebSocket frames carry the insights live line once a measured
// window has closed: the page shows the server's reading, it has no rules of
// its own.
func TestLiveSnapshotCarriesLiveLine(t *testing.T) {
	for _, c := range []struct {
		name, path, wantID, wantTone, wantPrefix string
	}{
		{"healthy", "/", "planned", "ok", "Running at "},
		{"failing", "/fail", "errors", "bad", "Requests failing: "},
	} {
		t.Run(c.name, func(t *testing.T) {
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/fail" {
					w.WriteHeader(http.StatusServiceUnavailable)
				}
			}))
			defer target.Close()
			cfg := config.Default()
			cfg.Limits.AllowPrivate = true
			cfg.StorePath = filepath.Join(t.TempDir(), "runs.json")
			api := httptest.NewServer(NewWithConfig(cfg, nil).Handler())
			defer api.Close()

			body, _ := json.Marshal(models.TestConfig{URL: target.URL + c.path, Method: "GET", Executor: models.ExecutorConstantRate,
				RequestsPerSecond: 50, MaxInFlight: 10, Workers: 10, DurationSeconds: 4})
			resp, err := http.Post(api.URL+"/api/tests", "application/json", bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			var created struct{ ID string }
			_ = json.NewDecoder(resp.Body).Decode(&created)
			resp.Body.Close()
			if created.ID == "" {
				t.Fatalf("create: %d", resp.StatusCode)
			}
			ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(api.URL, "http")+"/ws/tests/"+created.ID, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer ws.Close()
			_ = ws.SetReadDeadline(time.Now().Add(30 * time.Second))
			var last map[string]any
			for {
				var m map[string]any
				if err := ws.ReadJSON(&m); err != nil {
					t.Fatalf("read: %v", err)
				}
				if m["type"] == "final" {
					break
				}
				if l, ok := m["live"].(map[string]any); ok {
					if m["interval"] == nil {
						t.Fatalf("live line without a closed window: %v", m)
					}
					last = l
				}
			}
			if last == nil {
				t.Fatal("no frame carried a live line")
			}
			if last["id"] != c.wantID || last["tone"] != c.wantTone || !strings.HasPrefix(last["text"].(string), c.wantPrefix) {
				t.Fatalf("live line %v, want id %s tone %s text %q...", last, c.wantID, c.wantTone, c.wantPrefix)
			}
		})
	}
}
