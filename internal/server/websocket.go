package server

import (
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 4096,
	CheckOrigin:     func(r *http.Request) bool { return true },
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

	// ping ticker
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			_ = conn.WriteControl(websocket.PingMessage, []byte{}, time.Now().Add(10*time.Second))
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
			snap := engine.MetricsSnapshot()
			// include final status
			if err := conn.WriteJSON(snap); err != nil {
				return
			}
			// if test completed, send one final and close after 1s
			st := engine.Status()
			if st == "completed" || st == "failed" || st == "cancelled" {
				time.Sleep(500 * time.Millisecond)
				// send final result
				result := s.shownResult(engine)
				_ = conn.WriteJSON(map[string]interface{}{
					"type":   "final",
					"result": result,
				})
				return
			}
		}
	}
}
