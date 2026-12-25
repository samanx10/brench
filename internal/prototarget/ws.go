// Package prototarget holds the WebSocket and gRPC test servers brench is
// verified against (scripts/target, scripts/grpctarget and the engine tests).
// They are test kits: callers bind them to loopback addresses only.
package prototarget

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gorilla/websocket"
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin:     func(*http.Request) bool { return true },
}

// WSHandler serves
//
//	/ws/echo?delay_ms=N&every=S&for=MS  echoes every message back after N ms;
//	                                    for MS ms of every S seconds (aligned
//	                                    to start) replies are held until the
//	                                    stall ends
//	/ws/subscribe?rate=N&size=B         pushes N messages per second of B bytes
//	                                    (default 100/s, 32 B) on a fixed
//	                                    schedule until the client goes away
func WSHandler(start time.Time) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/ws/echo", func(w http.ResponseWriter, r *http.Request) {
		delay := time.Duration(intParam(r, "delay_ms", 0, 0, 60_000)) * time.Millisecond
		every := time.Duration(intParam(r, "every", 0, 0, 3600)) * time.Second
		stall := time.Duration(intParam(r, "for", 0, 0, 3_600_000)) * time.Millisecond
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		c.SetReadLimit(1 << 20)
		for {
			mt, msg, err := c.ReadMessage()
			if err != nil {
				return
			}
			if every > 0 && stall > 0 {
				if phase := time.Since(start) % every; phase < stall {
					time.Sleep(stall - phase)
				}
			}
			if delay > 0 {
				time.Sleep(delay)
			}
			if err := c.WriteMessage(mt, msg); err != nil {
				return
			}
		}
	})
	mux.HandleFunc("/ws/subscribe", func(w http.ResponseWriter, r *http.Request) {
		rate := intParam(r, "rate", 100, 1, 100_000)
		size := intParam(r, "size", 32, 1, 1<<20)
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		gone := make(chan struct{})
		go func() { // read side: notice the client closing
			defer close(gone)
			for {
				if _, _, err := c.ReadMessage(); err != nil {
					return
				}
			}
		}()
		payload := make([]byte, size)
		for i := range payload {
			payload[i] = 'a' + byte(i%26)
		}
		t0 := time.Now()
		interval := time.Second / time.Duration(rate)
		for k := 1; ; k++ {
			select {
			case <-gone:
				return
			case <-time.After(time.Until(t0.Add(time.Duration(k) * interval))):
			}
			if err := c.WriteMessage(websocket.TextMessage, payload); err != nil {
				return
			}
		}
	})
	return mux
}

func intParam(r *http.Request, name string, def, lo, hi int) int {
	v, err := strconv.Atoi(r.URL.Query().Get(name))
	if err != nil {
		return def
	}
	return min(max(v, lo), hi)
}
