package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/samanx10/brench/internal/models"
)

type Profile struct {
	Name   string            `json:"name"`
	Config models.TestConfig `json:"config"`
}

var (
	profileMu   sync.RWMutex
	profiles    = map[string]Profile{}
	profilePath = "data/profiles.json"
)

func init() {
	// try load existing
	if data, err := os.ReadFile(profilePath); err == nil {
		var list []Profile
		if json.Unmarshal(data, &list) == nil {
			for _, p := range list {
				profiles[p.Name] = p
			}
		}
	}
}

func persistProfiles() {
	// caller holds lock if needed
	list := make([]Profile, 0, len(profiles))
	for _, p := range profiles {
		list = append(list, p)
	}
	data, _ := json.MarshalIndent(list, "", "  ")
	_ = os.MkdirAll(filepath.Dir(profilePath), 0755)
	tmp := profilePath + ".tmp"
	_ = os.WriteFile(tmp, data, 0644)
	_ = os.Rename(tmp, profilePath)
}

func (s *Server) handleProfiles(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		profileMu.RLock()
		list := make([]Profile, 0, len(profiles))
		for _, p := range profiles {
			list = append(list, p)
		}
		profileMu.RUnlock()
		writeJSON(w, http.StatusOK, map[string]interface{}{"profiles": list})
	case http.MethodPost:
		var p Profile
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&p); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
			return
		}
		p.Name = strings.TrimSpace(p.Name)
		if p.Name == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name required"})
			return
		}
		if len(p.Name) > 64 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name too long"})
			return
		}
		profileMu.Lock()
		profiles[p.Name] = p
		persistProfiles()
		profileMu.Unlock()
		writeJSON(w, http.StatusCreated, p)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleProfileByName(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/api/profiles/")
	name = strings.TrimSpace(name)
	if name == "" {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodGet:
		profileMu.RLock()
		p, ok := profiles[name]
		profileMu.RUnlock()
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "profile not found"})
			return
		}
		writeJSON(w, http.StatusOK, p)
	case http.MethodDelete:
		profileMu.Lock()
		if _, ok := profiles[name]; !ok {
			profileMu.Unlock()
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "profile not found"})
			return
		}
		delete(profiles, name)
		persistProfiles()
		profileMu.Unlock()
		writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
