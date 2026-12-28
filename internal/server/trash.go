package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// Undo for deletes from the web UI.
//
//	DELETE /api/tests/{id}       also answers "undoSeconds" when the run can
//	DELETE /api/profiles/{name}  be restored (it was in the history / saved)
//	GET    /api/trash            what can still be restored, newest first
//	POST   /api/trash/restore    {"kind": "run"|"setup", "id": "..."}
//
// A deleted run or saved setup is kept in memory for undoWindow, so the
// page's Undo works and a reload in that time still offers it (GET
// /api/trash) instead of losing the item silently. The delete itself
// happens at once: other readers of the history file (brench history, the
// CLI) see it gone, as before. A server restart empties the trash.

// undoWindow is how long a deleted item can be restored.
const undoWindow = 60 * time.Second

// maxTrash bounds what the trash holds (the oldest goes first).
const maxTrash = 50

const (
	trashRun   = "run"
	trashSetup = "setup"
)

type trashItem struct {
	kind, id, name string
	at             time.Time
	run            *models.FinalResult
	setup          *Profile
}

type trash struct {
	mu    sync.Mutex
	items []trashItem // oldest first
	now   func() time.Time
}

func newTrash() *trash { return &trash{now: time.Now} }

// pruneLocked drops expired items and the oldest beyond maxTrash.
func (t *trash) pruneLocked() {
	now := t.now()
	keep := t.items[:0]
	for _, it := range t.items {
		if now.Sub(it.at) < undoWindow {
			keep = append(keep, it)
		}
	}
	if n := len(keep) - maxTrash; n > 0 {
		keep = keep[:copy(keep, keep[n:])]
	}
	clear(t.items[len(keep):]) // let dropped runs be collected
	t.items = keep
}

func (t *trash) put(it trashItem) {
	t.mu.Lock()
	defer t.mu.Unlock()
	it.at = t.now()
	for i, x := range t.items { // deleted again: only the newest copy counts
		if x.kind == it.kind && x.id == it.id {
			t.items = append(t.items[:i], t.items[i+1:]...)
			break
		}
	}
	t.items = append(t.items, it)
	t.pruneLocked()
}

// take removes and returns an item that is still within its window.
func (t *trash) take(kind, id string) (trashItem, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pruneLocked()
	for i, x := range t.items {
		if x.kind == kind && x.id == id {
			t.items = append(t.items[:i], t.items[i+1:]...)
			return x, true
		}
	}
	return trashItem{}, false
}

// putBack returns an item take removed (a restore that failed).
func (t *trash) putBack(it trashItem) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.items = append(t.items, it)
	sort.SliceStable(t.items, func(i, j int) bool { return t.items[i].at.Before(t.items[j].at) })
	t.pruneLocked()
}

// trashEntry is one item of GET /api/trash.
type trashEntry struct {
	Kind      string    `json:"kind"`
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	DeletedAt time.Time `json:"deletedAt"`
	// UndoSeconds is how long it can still be restored (whole seconds, at least 1).
	UndoSeconds int `json:"undoSeconds"`
}

func (t *trash) list() []trashEntry {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pruneLocked()
	now := t.now()
	out := make([]trashEntry, 0, len(t.items))
	for i := len(t.items) - 1; i >= 0; i-- {
		it := t.items[i]
		out = append(out, trashEntry{Kind: it.kind, ID: it.id, Name: it.name, DeletedAt: it.at, UndoSeconds: undoLeft(it.at, now)})
	}
	return out
}

func undoLeft(at, now time.Time) int {
	left := undoWindow - now.Sub(at)
	return max(1, int(left/time.Second))
}

// runLabel names a run in the trash: its name, else its target, with
// credentials hidden as GET /api/tests hides them (a history written by an
// older brench may hold them).
func runLabel(r models.FinalResult) string {
	if n := strings.TrimSpace(r.Test.Config.Name); n != "" {
		return n
	}
	return loadtest.RedactURL(r.Test.Config.URL)
}

func (s *Server) handleTrash(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, http.MethodGet, http.MethodHead)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": s.trash.list(), "windowSeconds": int(undoWindow / time.Second)})
}

func (s *Server) handleTrashRestore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	var body struct {
		Kind string `json:"kind"`
		ID   string `json:"id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil || body.ID == "" || (body.Kind != trashRun && body.Kind != trashSetup) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": `send {"kind": "run", "id": "RUN_ID"} or {"kind": "setup", "id": "SETUP_NAME"}`})
		return
	}
	it, ok := s.trash.take(body.Kind, body.ID)
	if !ok {
		writeJSON(w, http.StatusGone, map[string]string{"error": fmt.Sprintf("%q can no longer be restored: deletes can be undone for %d seconds, and only until brench serve restarts", body.ID, int(undoWindow/time.Second))})
		return
	}
	switch it.kind {
	case trashRun:
		if s.store == nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "this server keeps no history"})
			return
		}
		if err := s.store.Save(*it.run); err != nil {
			s.trash.putBack(it)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save the run back to the history: " + err.Error()})
			return
		}
	case trashSetup:
		ps := s.profiles
		b, _ := json.Marshal(*it.setup)
		ps.mu.Lock()
		if _, exists := ps.m[it.id]; exists {
			ps.mu.Unlock()
			s.trash.putBack(it)
			writeJSON(w, http.StatusConflict, map[string]string{"error": fmt.Sprintf("a setup named %q was saved again since: delete or rename it, then undo", it.id)})
			return
		}
		if len(ps.m) >= maxProfiles || ps.total+len(b) > maxProfilesBytes {
			ps.mu.Unlock()
			s.trash.putBack(it)
			writeJSON(w, http.StatusConflict, map[string]string{"error": "saved setups are full again: delete one first, then undo"})
			return
		}
		ps.putLocked(*it.setup, len(b))
		ps.persistLocked()
		ps.mu.Unlock()
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "restored", "kind": it.kind, "id": it.id, "name": it.name})
}
