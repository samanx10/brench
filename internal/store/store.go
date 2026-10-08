package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"api-benchmark/internal/models"
)

// Store persists FinalResult runs. Interface matches FUTURE.md 2.1 spec:
// CREATE TABLE runs (id TEXT PK, config JSON, result JSON, created_at)
// Here backed by file JSON (pure Go stdlib), swappable to sqlite/bbolt.
type Store interface {
	Save(result models.FinalResult) error
	Get(id string) (models.FinalResult, bool)
	List(limit, offset int) ([]models.FinalResult, int, error)
	Delete(id string) error
	Count() int
}

// FileStore persists to JSON file. Thread-safe, prune MAX_HISTORY, downsample timeSeries to 1s for storage.
type FileStore struct {
	mu         sync.RWMutex
	path       string
	maxHistory int
	runs       map[string]models.FinalResult
	order      []string // insertion order sorted by CreatedAt desc after load
}

// NewFileStore creates or loads existing file. path may be empty for in-memory only.
func NewFileStore(path string, maxHistory int) (*FileStore, error) {
	if maxHistory <= 0 {
		maxHistory = 1000
	}
	s := &FileStore{
		path:       path,
		maxHistory: maxHistory,
		runs:       make(map[string]models.FinalResult),
	}
	if path != "" {
		if err := s.load(); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	return s, nil
}

// NewMemoryStore returns in-memory store (no persistence).
func NewMemoryStore(maxHistory int) (*FileStore, error) {
	return NewFileStore("", maxHistory)
}

func (s *FileStore) Save(result models.FinalResult) error {
	// downsample timeSeries to 1s for storage: keep max 3600 points (1h), downsample evenly if larger
	if len(result.TimeSeries) > 3600 {
		// if >7200, sample every N to fit 3600, else keep last 3600
		if len(result.TimeSeries) > 7200 {
			step := len(result.TimeSeries) / 3600
			if step < 2 {
				step = 2
			}
			sampled := make([]models.MetricsSnapshot, 0, 3600)
			for i := 0; i < len(result.TimeSeries); i += step {
				sampled = append(sampled, result.TimeSeries[i])
				if len(sampled) >= 3600 {
					break
				}
			}
			result.TimeSeries = sampled
		} else {
			result.TimeSeries = result.TimeSeries[len(result.TimeSeries)-3600:]
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.runs[result.Test.ID] = result
	// prune if over maxHistory: sort by CreatedAt desc and keep newest
	if len(s.runs) > s.maxHistory {
		all := make([]models.FinalResult, 0, len(s.runs))
		for _, v := range s.runs {
			all = append(all, v)
		}
		sort.Slice(all, func(i, j int) bool { return all[i].Test.CreatedAt.After(all[j].Test.CreatedAt) })
		// build new map with first maxHistory
		keep := make(map[string]models.FinalResult, s.maxHistory)
		for i := 0; i < s.maxHistory && i < len(all); i++ {
			keep[all[i].Test.ID] = all[i]
		}
		s.runs = keep
	}
	if s.path == "" {
		return nil
	}
	return s.persistLocked()
}

func (s *FileStore) Get(id string) (models.FinalResult, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.runs[id]
	return r, ok
}

func (s *FileStore) List(limit, offset int) ([]models.FinalResult, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	all := make([]models.FinalResult, 0, len(s.runs))
	for _, v := range s.runs {
		all = append(all, v)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Test.CreatedAt.After(all[j].Test.CreatedAt) })
	total := len(all)
	if offset < 0 {
		offset = 0
	}
	if offset >= total {
		return []models.FinalResult{}, total, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return all[offset:end], total, nil
}

func (s *FileStore) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.runs[id]; !ok {
		return fmt.Errorf("not found")
	}
	delete(s.runs, id)
	if s.path == "" {
		return nil
	}
	return s.persistLocked()
}

func (s *FileStore) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.runs)
}

// persistLocked writes runs to file atomically. Caller must hold mu.
func (s *FileStore) persistLocked() error {
	if s.path == "" {
		return nil
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	// collect sorted for deterministic file
	all := make([]models.FinalResult, 0, len(s.runs))
	for _, v := range s.runs {
		all = append(all, v)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Test.CreatedAt.After(all[j].Test.CreatedAt) })
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *FileStore) load() error {
	data, err := os.ReadFile(s.path)
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return nil
	}
	var all []models.FinalResult
	if err := json.Unmarshal(data, &all); err != nil {
		// try legacy single object envelope
		return fmt.Errorf("load store: %w", err)
	}
	for _, r := range all {
		// ensure CreatedAt set
		if r.Test.CreatedAt.IsZero() && r.Test.StartedAt != nil {
			r.Test.CreatedAt = *r.Test.StartedAt
		}
		if r.Test.CreatedAt.IsZero() {
			r.Test.CreatedAt = time.Now()
		}
		s.runs[r.Test.ID] = r
	}
	return nil
}

// Ensure implements Store.
var _ Store = (*FileStore)(nil)
