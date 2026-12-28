package server

import (
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"github.com/samanx10/brench/internal/insights"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/protowords"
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

	var lw liveWindows
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			snap := liveSnapshot{MetricsSnapshot: engine.MetricsSnapshot(), GRPCKind: engine.GRPCKind()}
			cfg := engine.Config()
			if cfg.Executor == models.ExecutorConstantRate {
				snap.TargetRPS = float64(cfg.RequestsPerSecond)
			}
			if st, err := engine.ControlState(); err == nil {
				c := controlBody(st)
				snap.Control = &c
				if st.OpenModel {
					snap.TargetRPS = float64(st.Rate) // the live rate
					if st.State == loadtest.ControlPaused {
						snap.TargetRPS = 0
					}
				}
			}
			snap.Live = lw.line(engine, cfg, snap)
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
					"result": s.withInsights(result),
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
	// Live is the plain-English live line (insights.LiveStatus) once a
	// measured one-second window has closed.
	Live *insights.LiveLine `json:"live,omitempty"`
	// Control is the run's live-control state (POST /api/tests/{id}/control);
	// absent once the run has finished or for runs that cannot take controls.
	Control *controlResponse `json:"control,omitempty"`
}

// liveWindows keeps one connection's closed windows for the live line.
type liveWindows struct {
	iv          []models.IntervalStat
	seeded      bool
	stageTarget float64
	pts         []donePoint // running totals over the last second
	last        *insights.LiveLine
}

// donePoint is the completed total at one moment, for a completions rate.
type donePoint struct {
	at    time.Time
	total int64
}

// maxLiveWindows is how many windows the live line looks back over (its
// rules read the last few seconds).
const maxLiveWindows = 16

// line adds the snapshot's latest window and reads the live line. A
// connection opened mid-run starts from the engine's published windows.
func (lw *liveWindows) line(e *loadtest.Engine, cfg models.TestConfig, snap liveSnapshot) *insights.LiveLine {
	if snap.Phase == "warmup" {
		return nil
	}
	// completions over about the last second, like the page's Completed tile
	now := time.Now()
	lw.pts = append(lw.pts, donePoint{now, snap.TotalRequests})
	for len(lw.pts) > 2 && now.Sub(lw.pts[1].at) >= time.Second {
		lw.pts = lw.pts[1:]
	}
	if snap.Interval == nil || snap.Status != models.StatusRunning ||
		(cfg.DurationSeconds > 0 && snap.ElapsedSeconds >= float64(cfg.DurationSeconds)) {
		// a run that is stopping, draining or done keeps its last reading
		return lw.last
	}
	if !lw.seeded {
		lw.seeded = true
		if snap.Interval.T > 1 {
			lw.iv = append(lw.iv, e.Live().Intervals...)
		}
	}
	fresh := false
	if n := len(lw.iv); n == 0 || snap.Interval.T > lw.iv[n-1].T {
		lw.iv = append(lw.iv, *snap.Interval)
		fresh = true
	}
	if !fresh && lw.last != nil {
		return lw.last // the reading changes once per closed window
	}
	if len(lw.iv) > maxLiveWindows {
		lw.iv = append(lw.iv[:0], lw.iv[len(lw.iv)-maxLiveWindows:]...)
	}
	var env *models.Environment
	if snap.GRPCKind != "" {
		env = &models.Environment{Protocol: models.ProtocolGRPC + " " + snap.GRPCKind}
	}
	paused := snap.Control != nil && snap.Control.State == loadtest.ControlPaused
	target := snap.TargetRPS
	if target == 0 && cfg.Executor == models.ExecutorConstantRate && !paused {
		target = float64(cfg.RequestsPerSecond)
	}
	if len(cfg.Stages) > 0 {
		// a staged rate moves: compare with what the schedule asks for now,
		// read once per new window
		if fresh || lw.stageTarget == 0 {
			lw.stageTarget = e.Live().TargetRPS
		}
		target = lw.stageTarget
	}
	l := insights.LiveStatus(insights.Live{
		Intervals: lw.iv, OpenModel: cfg.Executor == models.ExecutorConstantRate, TargetRPS: target,
		Errors: snap.Errors, StatusCodes: snap.StatusCodes, Words: protowords.Of(cfg, env, nil),
		Total: snap.TotalRequests, Failed: snap.FailedRequests, P99Ms: snap.P99LatencyMs,
		Completed: lw.completed(), Lag: snap.ElapsedSeconds - lw.iv[len(lw.iv)-1].T,
		Paused: paused,
	})
	if l.Text == "" {
		return nil
	}
	lw.last = &l
	return &l
}

// completed is completions per second over the kept points, 0 until half a
// second of history exists.
func (lw *liveWindows) completed() float64 {
	if len(lw.pts) < 2 {
		return 0
	}
	a, b := lw.pts[0], lw.pts[len(lw.pts)-1]
	dt := b.at.Sub(a.at).Seconds()
	if dt < 0.5 {
		return 0
	}
	return max(0, float64(b.total-a.total)/dt)
}
