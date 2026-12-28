package compare

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/samanx10/brench/internal/models"
)

// Store keeps finished comparisons in their own JSON file (next to the run
// history, never inside it, so test history is untouched). An empty path keeps
// them in memory only.
type Store struct {
	mu   sync.Mutex
	path string
	max  int
	byID map[string]models.Comparison
}

type storeFile struct {
	SchemaVersion int                 `json:"schemaVersion"`
	Comparisons   []models.Comparison `json:"comparisons"`
}

// StorePathFor returns the comparison file that sits next to a run history file.
func StorePathFor(runStorePath string) string {
	if runStorePath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(runStorePath), "compares.json")
}

// OpenStore loads path (if it exists). max <= 0 means 1000.
func OpenStore(path string, max int) (*Store, error) {
	if max <= 0 {
		max = 1000
	}
	s := &Store{path: path, max: max, byID: map[string]models.Comparison{}}
	if path == "" {
		return s, nil
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	var f struct {
		Comparisons []json.RawMessage `json:"comparisons"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return s, fmt.Errorf("read %s: %w", path, err)
	}
	for i, m := range f.Comparisons {
		var c models.Comparison
		if err := json.Unmarshal(m, &c); err != nil || c.ID == "" {
			slog.Warn("skipping damaged comparison", "index", i, "err", err)
			continue
		}
		s.byID[c.ID] = c
	}
	return s, nil
}

// Save stores c, dropping the oldest entries beyond the limit.
func (s *Store) Save(c models.Comparison) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.byID[c.ID] = c
	list := s.sortedLocked()
	for len(list) > s.max {
		delete(s.byID, list[len(list)-1].ID)
		list = list[:len(list)-1]
	}
	return s.persistLocked(list)
}

// Get returns one comparison.
func (s *Store) Get(id string) (models.Comparison, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.byID[id]
	return c, ok
}

// List returns comparisons newest first.
func (s *Store) List(limit, offset int) ([]models.Comparison, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.sortedLocked()
	total := len(list)
	if offset >= total {
		return []models.Comparison{}, total
	}
	list = list[offset:]
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	return list, total
}

// Delete removes one comparison.
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.byID[id]; !ok {
		return nil
	}
	delete(s.byID, id)
	return s.persistLocked(s.sortedLocked())
}

func (s *Store) sortedLocked() []models.Comparison {
	list := make([]models.Comparison, 0, len(s.byID))
	for _, c := range s.byID {
		list = append(list, c)
	}
	sort.Slice(list, func(i, j int) bool {
		if !list[i].CreatedAt.Equal(list[j].CreatedAt) {
			return list[i].CreatedAt.After(list[j].CreatedAt)
		}
		return list[i].ID > list[j].ID
	})
	return list
}

// persistLocked writes the file atomically (temp file + rename).
func (s *Store) persistLocked(list []models.Comparison) error {
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	raw, err := json.Marshal(storeFile{SchemaVersion: models.SchemaVersion, Comparisons: list})
	if err != nil {
		return err
	}
	// 0600 like the run history: targets and labels are this user's. A
	// leftover temp file would keep its old mode, so it goes first.
	tmp := s.path + ".tmp"
	_ = os.Remove(tmp)
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
