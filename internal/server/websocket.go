package server

import (
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"github.com/samanx10/brench/internal/models"
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 4096,
	// originGuard has already refused upgrades from origins the server
	// does not allow (same origin or --cors).
	CheckOrigin: func(r *http.Request) bool { return true },
}

// WS /ws/tests/{id}
func (s *Server) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/ws/tests/")
	if idx := strings.Index(id, "/"); idx != -1 {
		id = id[:idx]
	}
	if id == "" {
		http.Error(w, "test id required", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	engine, ok := s.engines[id]
	s.mu.Unlock()
	if !ok {
		http.Error(w, "test not found", http.StatusNotFound)
		return
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("websocket upgrade failed: %v", err)
		return
	}
	defer conn.Close()

	// set read deadline and handle client close
	conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	conn.SetPongHandler(func(string) error {
		conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		return nil
	})

	// ping ticker, stopped when the handler returns (it ran forever, one
	// goroutine and ticker per connection ever made)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				_ = conn.WriteControl(websocket.PingMessage, []byte{}, time.Now().Add(10*time.Second))
			}
		}
	}()

	// stream snapshots every 500ms
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	// also handle read loop to detect close
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, _, err := conn.NextReader(); err != nil {
				return
			}
		}
	}()

	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			snap := liveSnapshot{MetricsSnapshot: engine.MetricsSnapshot(), GRPCKind: engine.GRPCKind()}
			if cfg := engine.Config(); cfg.Executor == models.ExecutorConstantRate {
				snap.TargetRPS = float64(cfg.RequestsPerSecond)
			}
			// include final status; a client that stops reading must not
			// block the handler forever
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := conn.WriteJSON(snap); err != nil {
				return
			}
			// if test completed, send one final and close after 1s
			st := engine.Status()
			if st == "completed" || st == "failed" || st == "cancelled" {
				time.Sleep(500 * time.Millisecond)
				// send final result
				result := s.shownResult(engine)
				_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
				_ = conn.WriteJSON(map[string]interface{}{
					"type":   "final",
					"result": withInsights(result),
				})
				return
			}
		}
	}
}

// liveSnapshot is one live WebSocket message: the engine's snapshot plus the
// constant-rate target the engine is running. The target can differ from the
// config the UI sent: a bidi gRPC stream rate becomes a fixed schedule of rate
// x streams only once the engine has resolved the method's kind, which the UI
// does not know for a method typed by hand.
type liveSnapshot struct {
	models.MetricsSnapshot
	TargetRPS float64 `json:"targetRps,omitempty"`
	// GRPCKind is the gRPC call kind the engine resolved (unary,
	// server-streaming, client-streaming, bidi-streaming), so the live view
	// names a method typed by hand once the run starts.
	GRPCKind string `json:"grpcKind,omitempty"`
}
