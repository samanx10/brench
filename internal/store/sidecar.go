package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Sidecar is a small JSON file of values keyed by run id that sits next to a
// history file (brench's run log keeps the command line of each run there).
// Writes take the same lock file protocol as FileStore and merge what another
// process wrote in between, so two brench processes finishing at once both
// keep their entry.
type Sidecar struct {
	path string
}

// SidecarEntry is one run's value with the time it was written, which
// pruning uses.
type SidecarEntry struct {
	At    time.Time       `json:"at"`
	Value json.RawMessage `json:"value"`
}

// NewSidecar returns the sidecar file at path (created on the first Put).
func NewSidecar(path string) *Sidecar { return &Sidecar{path: path} }

// Path is the sidecar's file.
func (s *Sidecar) Path() string { return s.path }

// Load reads every entry. A file that does not exist is empty.
func (s *Sidecar) Load() (map[string]SidecarEntry, error) {
	data, err := readFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]SidecarEntry{}, nil
	}
	if err != nil {
		return nil, err
	}
	return decodeSidecar(data)
}

func decodeSidecar(data []byte) (map[string]SidecarEntry, error) {
	out := map[string]SidecarEntry{}
	if len(data) == 0 {
		return out, nil
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	return out, nil
}

// Put stores value under id. keep reports whether another entry still
// belongs to a run the history holds; entries it rejects that are older
// than oldest (the oldest run the history keeps) are removed. An entry newer
// than oldest is kept even when keep rejects it: it may belong to a run
// another process is saving right now.
func (s *Sidecar) Put(id string, value any, keep func(id string) bool, oldest time.Time) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	defer lockFile(s.path + ".lock")()
	entries := map[string]SidecarEntry{}
	cur, rerr := readFile(s.path)
	switch {
	case rerr == nil:
		if e, err := decodeSidecar(cur); err == nil {
			entries = e
		}
	case !errors.Is(rerr, fs.ErrNotExist):
		return fmt.Errorf("reading %s before saving: %w", s.path, rerr)
	}
	entries[id] = SidecarEntry{At: time.Now().UTC(), Value: raw}
	if keep != nil {
		for k, e := range entries {
			if k != id && !keep(k) && e.At.Before(oldest) {
				delete(entries, k)
			}
		}
	}
	data, err := json.MarshalIndent(entries, "", "  ") // keys sorted
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, filepath.Base(s.path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(data)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(tmp, 0o600)
	}
	if werr == nil {
		werr = renameRetry(tmp, s.path)
	}
	if werr != nil {
		_ = os.Remove(tmp)
	}
	return werr
}
