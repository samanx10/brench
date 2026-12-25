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

// A bidi method typed by hand (never discovered) with a stream rate: the UI
// sends a Concurrency config, the engine turns it into a fixed schedule of
// rate x streams, and the live snapshots say so (targetRps), so the live view
// can show completions against the target instead of plain throughput.
func TestLiveSnapshotCarriesResolvedTarget(t *testing.T) {
	addr := startGRPCTarget(t)
	cfg := config.Default()
	cfg.Limits.AllowPrivate = true
	cfg.StorePath = filepath.Join(t.TempDir(), "runs.json")
	api := httptest.NewServer(NewWithConfig(cfg, nil).Handler())
	defer api.Close()

	body, _ := json.Marshal(models.TestConfig{Protocol: models.ProtocolGRPC, URL: addr, Workers: 2, DurationSeconds: 2,
		GRPC: &models.GRPCConfig{Method: "brench.target.Target/Chat", Data: `{"message":"hi"}`, Plaintext: true, StreamRate: 20}})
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
	_ = ws.SetReadDeadline(time.Now().Add(20 * time.Second))
	saw, sawKind := false, false
	for {
		var m map[string]any
		if err := ws.ReadJSON(&m); err != nil {
			t.Fatalf("read: %v", err)
		}
		if m["type"] == "final" {
			break // the run has finished and been stored: the temp dir can go
		}
		if m["testId"] == nil {
			t.Fatalf("snapshot fields are not at the top level: %v", m)
		}
		if v, ok := m["targetRps"].(float64); ok {
			if v != 40 {
				t.Fatalf("targetRps %v, want 20/stream x 2 streams = 40", v)
			}
			saw = true
		}
		if k, ok := m["grpcKind"]; ok && k != "bidi-streaming" {
			t.Fatalf("grpcKind %v", k)
		} else if ok {
			sawKind = true
		}
	}
	if !saw || !sawKind {
		t.Fatalf("no snapshot carried targetRps (%v) or grpcKind (%v)", saw, sawKind)
	}
}

// An HTTP closed-loop run sends no target.
func TestLiveSnapshotOmitsTargetForClosedLoop(t *testing.T) {
	b, _ := json.Marshal(liveSnapshot{MetricsSnapshot: models.MetricsSnapshot{TestID: "x"}})
	if strings.Contains(string(b), "targetRps") || strings.Contains(string(b), "grpcKind") || !strings.Contains(string(b), `"testId":"x"`) {
		t.Fatalf("%s", b)
	}
}
