// Package gotest is a small service with load tests written with
// brenchtest: see items_test.go, and docs/guide/go-library.md.
package gotest

import (
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
)

// Store keeps items in memory.
type Store struct {
	mu    sync.RWMutex
	items []string
}

// Handler serves GET /items and POST /items.
func (s *Store) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /items", func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		s.mu.RLock()
		items := s.items
		if limit > 0 && limit < len(items) {
			items = items[:limit]
		}
		out, err := json.Marshal(map[string]any{"items": items})
		s.mu.RUnlock()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(out)
	})
	mux.HandleFunc("POST /items", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name string `json:"name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Name == "" {
			http.Error(w, `want {"name": "..."}`, http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		s.items = append(s.items, in.Name)
		s.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	})
	return mux
}
