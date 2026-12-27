package server

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/samanx10/brench/internal/loadtest"
)

// Live controls of a running test:
//
//	POST /api/tests/{id}/control
//	{"action":"rate","rate":N} | {"action":"workers","workers":N} |
//	{"action":"pause"} | {"action":"resume"} | {"action":"stop"}
//
// 200 with the state after the change (controlResponse); 400 for a body or
// value that is not valid; 404 for an unknown test; 409 when the run cannot
// take the change now: it has finished, is still warming up, cannot take
// controls at all (stages, -n, WebSocket subscribe, a --stream-rate gRPC
// run), or is closed-loop and was asked for a rate (closed-loop runs take
// "workers", 1 to the run's workers). Every change is recorded in the
// result (controls) and the report splits the run at it (segments).

// controlRequest is the body of a control call.
type controlRequest struct {
	Action  string `json:"action"`
	Rate    int    `json:"rate,omitempty"`
	Workers int    `json:"workers,omitempty"`
}

// controlResponse is a run's live-control state.
type controlResponse struct {
	State      string `json:"state"` // running, paused or stopping
	Rate       int    `json:"rate"`  // constant-rate: arrivals per second (resumed-to rate while paused); 0 for closed-loop
	Segment    int    `json:"segment"`
	OpenModel  bool   `json:"openModel"`
	Workers    int    `json:"workers,omitempty"`    // closed loop: workers allowed to send
	MaxWorkers int    `json:"maxWorkers,omitempty"` // closed loop: the run's workers
}

func controlBody(st loadtest.ControlState) controlResponse {
	return controlResponse{State: st.State, Rate: st.Rate, Segment: st.Segment, OpenModel: st.OpenModel, Workers: st.Workers, MaxWorkers: st.MaxWorkers}
}

// maxControlBody bounds a control request.
const maxControlBody = 4 << 10

func (s *Server) handleControl(w http.ResponseWriter, r *http.Request, engine *loadtest.Engine) {
	var req controlRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxControlBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": `want a JSON body such as {"action":"rate","rate":500}, {"action":"pause"}, {"action":"resume"} or {"action":"stop"}`})
		return
	}
	value := 0
	switch req.Action {
	case loadtest.ControlRate:
		value = req.Rate
	case loadtest.ControlWorkers:
		value = req.Workers
	case loadtest.ControlPause, loadtest.ControlResume, loadtest.ControlStop:
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown action " + quote(req.Action) + ": use rate, workers, pause, resume or stop"})
		return
	}
	st, err := engine.Control(req.Action, value, "api")
	if err != nil {
		code := http.StatusConflict
		if errors.Is(err, loadtest.ErrControlBadValue) {
			code = http.StatusBadRequest
		}
		writeJSON(w, code, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, controlBody(st))
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
