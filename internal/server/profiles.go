package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/samanx10/brench/internal/models"
)

type Profile struct {
	Name   string            `json:"name"`
	Config models.TestConfig `json:"config"`
}

// maxProfiles bounds the saved setups one server keeps.
const maxProfiles = 200

// maxProfileBytes caps one saved setup (its JSON) and maxProfilesBytes all
// of them: profiles.json is rewritten whole on every save and delete, so
// its size bounds what one request costs (at most 8 MiB written).
const (
	maxProfileBytes  = 1 << 20
	maxProfilesBytes = 8 << 20
)

// profileStore holds the saved setups (/api/profiles). They live next to the
// history file (profiles.json in the --store-path directory); with no store
// path (memory-only history) they are kept in memory only.
type profileStore struct {
	mu    sync.RWMutex
	path  string
	m     map[string]Profile
	size  map[string]int // JSON size of each profile
	total int            // sum of size
}

// putLocked stores p (size n), replacing a profile of the same name; the
// caller holds mu.
func (ps *profileStore) putLocked(p Profile, n int) {
	ps.total += n - ps.size[p.Name]
	ps.m[p.Name], ps.size[p.Name] = p, n
}

func (ps *profileStore) deleteLocked(name string) {
	ps.total -= ps.size[name]
	delete(ps.m, name)
	delete(ps.size, name)
}

func newProfileStore(storePath string) *profileStore {
	ps := &profileStore{m: map[string]Profile{}, size: map[string]int{}}
	if storePath == "" {
		return ps
	}
	ps.path = filepath.Join(filepath.Dir(storePath), "profiles.json")
	data, err := os.ReadFile(ps.path)
	if err != nil {
		return ps
	}
	var list []Profile
	if err := json.Unmarshal(data, &list); err != nil {
		slog.Warn("profiles: unreadable file, starting empty", "path", ps.path, "err", err)
		return ps
	}
	for _, p := range list { // a file written by hand or an older build keeps the limits too
		b, _ := json.Marshal(p)
		_, had := ps.m[p.Name]
		if (!had && len(ps.m) >= maxProfiles) || len(b) > maxProfileBytes || ps.total-ps.size[p.Name]+len(b) > maxProfilesBytes {
			slog.Warn("profiles: over the limits, not loaded", "name", p.Name)
			continue
		}
		ps.putLocked(p, len(b))
	}
	return ps
}

// listLocked returns the profiles sorted by name; the caller holds mu.
func (ps *profileStore) listLocked() []Profile {
	list := make([]Profile, 0, len(ps.m))
	for _, p := range ps.m {
		list = append(list, p)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list
}

// persistLocked writes the profiles; the caller holds mu.
func (ps *profileStore) persistLocked() {
	if ps.path == "" {
		return
	}
	data, _ := json.MarshalIndent(ps.listLocked(), "", "  ")
	if err := os.MkdirAll(filepath.Dir(ps.path), 0o755); err != nil {
		slog.Warn("profiles: not saved", "err", err)
		return
	}
	tmp := ps.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		slog.Warn("profiles: not saved", "err", err)
		return
	}
	if err := os.Rename(tmp, ps.path); err != nil {
		slog.Warn("profiles: not saved", "err", err)
	}
}

func (s *Server) handleProfiles(w http.ResponseWriter, r *http.Request) {
	ps := s.profiles
	switch r.Method {
	case http.MethodGet:
		ps.mu.RLock()
		list := ps.listLocked()
		ps.mu.RUnlock()
		writeJSON(w, http.StatusOK, map[string]interface{}{"profiles": list})
	case http.MethodPost:
		var p Profile
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxProfileBytes)).Decode(&p); err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": fmt.Sprintf("this setup is over %d KiB; a saved setup holds at most %d KiB (paste big test data at run time instead)", maxProfileBytes>>10, maxProfileBytes>>10)})
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
			return
		}
		p.Name = strings.TrimSpace(p.Name)
		if p.Name == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name required"})
			return
		}
		if p.Name == "." || p.Name == ".." {
			// /api/profiles/.. is cleaned to / before it gets here: such a
			// setup could never be loaded or deleted
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name cannot be . or .."})
			return
		}
		if len(p.Name) > 64 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name too long"})
			return
		}
		b, _ := json.Marshal(p)
		if len(b) > maxProfileBytes {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": fmt.Sprintf("this setup is %d KiB; a saved setup holds at most %d KiB (paste big test data at run time instead)", len(b)>>10, maxProfileBytes>>10)})
			return
		}
		ps.mu.Lock()
		if _, ok := ps.m[p.Name]; !ok && len(ps.m) >= maxProfiles {
			ps.mu.Unlock()
			writeJSON(w, http.StatusConflict, map[string]string{"error": fmt.Sprintf("%d saved setups already: delete one first", maxProfiles)})
			return
		}
		if ps.total-ps.size[p.Name]+len(b) > maxProfilesBytes {
			ps.mu.Unlock()
			writeJSON(w, http.StatusConflict, map[string]string{"error": fmt.Sprintf("saved setups hold at most %d MiB together: delete some first", maxProfilesBytes>>20)})
			return
		}
		ps.putLocked(p, len(b))
		ps.persistLocked()
		ps.mu.Unlock()
		writeJSON(w, http.StatusCreated, p)
	default:
		methodNotAllowed(w, http.MethodGet, http.MethodPost)
	}
}

func (s *Server) handleProfileByName(w http.ResponseWriter, r *http.Request) {
	ps := s.profiles
	name := strings.TrimPrefix(r.URL.Path, "/api/profiles/")
	name = strings.TrimSpace(name)
	if name == "" {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodGet:
		ps.mu.RLock()
		p, ok := ps.m[name]
		ps.mu.RUnlock()
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "profile not found"})
			return
		}
		writeJSON(w, http.StatusOK, p)
	case http.MethodDelete:
		ps.mu.Lock()
		p, ok := ps.m[name]
		if !ok {
			ps.mu.Unlock()
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "profile not found"})
			return
		}
		ps.deleteLocked(name)
		ps.persistLocked()
		ps.mu.Unlock()
		// kept for undoWindow: Undo, or a reload, can bring it back
		s.trash.put(trashItem{kind: trashSetup, id: name, name: name, setup: &p})
		writeJSON(w, http.StatusOK, map[string]any{"status": "deleted", "undoSeconds": int(undoWindow / time.Second)})
	default:
		methodNotAllowed(w, http.MethodGet, http.MethodDelete)
	}
}
