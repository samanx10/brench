package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// Deleting a running test keeps the run slot until it has stopped: a run
// started meanwhile is refused instead of overlapping the old one's drain.
func TestDeleteRunningHoldsSlotUntilStopped(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(50 * time.Millisecond)
	}))
	defer target.Close()
	s := newTestServer()
	h := s.Handler()
	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	start := `{"url":"` + target.URL + `","method":"GET","workers":20,"durationSeconds":30,"timeoutSeconds":10}`
	for i := range 5 {
		w := do(http.MethodPost, "/api/tests", start)
		if w.Code != http.StatusCreated {
			t.Fatalf("start %d: %d %s", i, w.Code, w.Body.String())
		}
		var c struct{ ID string }
		_ = json.Unmarshal(w.Body.Bytes(), &c)
		s.mu.Lock()
		old := s.engines[c.ID]
		s.mu.Unlock()
		time.Sleep(150 * time.Millisecond) // requests in flight
		if d := do(http.MethodDelete, "/api/tests/"+c.ID, ""); d.Code != http.StatusOK {
			t.Fatalf("delete: %d %s", d.Code, d.Body.String())
		}
		next := do(http.MethodPost, "/api/tests", start)
		switch next.Code {
		case http.StatusConflict:
			if !strings.Contains(next.Body.String(), "still stopping") {
				t.Errorf("409 while the deleted run stops: %s", next.Body.String())
			}
		case http.StatusCreated:
			// the slot was only free if the old run had stopped already
			if st := old.Status(); st == models.StatusRunning || st == models.StatusStopping || st == models.StatusStarting {
				t.Fatalf("round %d: a new run started while the deleted one was %s", i, st)
			}
			_ = json.Unmarshal(next.Body.Bytes(), &c)
		default:
			t.Fatalf("next start: %d %s", next.Code, next.Body.String())
		}
		// clean up whichever run is live and wait for the slot
		if next.Code == http.StatusCreated {
			do(http.MethodDelete, "/api/tests/"+c.ID, "")
		}
		old.Wait()
		deadline := time.Now().Add(15 * time.Second)
		for {
			s.mu.Lock()
			busy := s.drainingLocked()
			s.mu.Unlock()
			if !busy || time.Now().After(deadline) {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}
