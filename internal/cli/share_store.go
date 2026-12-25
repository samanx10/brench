package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	share "github.com/samanx10/brench/internal/render"
)

// Storage layout in the data dir, per report id:
//
//	<id>.json   the redacted report
//	<id>.del    hex SHA-256 of the delete token
//	<id>.meta   shareMeta as JSON (kind, created, expires, size)
//	cache/<id>.<image>.<theme>.r<renderer>.png   rendered PNGs, safe to delete
//
// The index below is the source of truth while the server runs; it is built
// from the files at start, so one data dir belongs to one server process.

// shareMeta is what the server knows about a stored report. It holds no
// secrets: the delete token hash lives in its own file.
type shareMeta struct {
	ID      string    `json:"-"`
	Kind    string    `json:"kind"`
	Created time.Time `json:"created"`
	// Expires is what the uploader asked for (zero = the server maximum).
	Expires time.Time `json:"expires,omitzero"`
	Size    int64     `json:"size"`
}

type shareIndex struct {
	mu    sync.Mutex
	m     map[string]*shareMeta
	total int64
}

// loadIndex reads every <id>.json in dir. A report from before Sprint 7 has
// no .meta file: its creation time is the file's modification time.
func (s *shareServer) loadIndex() error {
	s.idx = &shareIndex{m: map[string]*shareMeta{}}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || e.IsDir() || !validShareID(id) {
			continue
		}
		m, err := s.readMeta(id)
		if err != nil {
			slog.Warn("share: skipping unreadable report", "id", id, "err", err)
			continue
		}
		s.idx.m[id] = m
		s.idx.total += m.Size
	}
	s.cleanCache()
	return nil
}

func (s *shareServer) readMeta(id string) (*shareMeta, error) {
	var m shareMeta
	if b, err := os.ReadFile(filepath.Join(s.dir, id+".meta")); err == nil && json.Unmarshal(b, &m) == nil && !m.Created.IsZero() {
		m.ID = id
		return &m, nil
	}
	path := filepath.Join(s.dir, id+".json")
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	d, err := share.Decode(data)
	if err != nil {
		return nil, err
	}
	m = shareMeta{ID: id, Kind: string(d.Kind), Created: fi.ModTime().UTC(), Size: fi.Size()}
	_ = s.writeMeta(&m)
	return &m, nil
}

func (s *shareServer) writeMeta(m *shareMeta) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(s.dir, m.ID+".meta"), b)
}

// expiry is when a report stops being served: the uploader's choice, capped
// by --max-age (which also applies to reports stored before it was set).
// Zero means never.
func (s *shareServer) expiry(m *shareMeta) time.Time {
	exp := m.Expires
	if s.maxAge > 0 {
		if lim := m.Created.Add(s.maxAge); exp.IsZero() || lim.Before(exp) {
			exp = lim
		}
	}
	return exp
}

// live returns the metadata of a report that exists and has not expired.
// An expired report is removed on the spot, so it is never served even
// between sweeps.
func (s *shareServer) live(id string) (*shareMeta, bool) {
	if !validShareID(id) {
		return nil, false
	}
	s.idx.mu.Lock()
	m, ok := s.idx.m[id]
	s.idx.mu.Unlock()
	if !ok {
		return nil, false
	}
	if exp := s.expiry(m); !exp.IsZero() && !s.now().Before(exp) {
		s.removeReport(id)
		return nil, false
	}
	return m, true
}

// add records a stored report and evicts the oldest others while a quota is
// exceeded. It returns the ids evicted.
func (s *shareServer) add(m *shareMeta) []string {
	s.idx.mu.Lock()
	s.idx.m[m.ID] = m
	s.idx.total += m.Size
	s.idx.mu.Unlock()
	return s.enforceQuotas(m.ID)
}

// enforceQuotas evicts the oldest reports (by creation time, then id) until
// --max-reports and --max-total-bytes hold. keep is never evicted.
func (s *shareServer) enforceQuotas(keep string) []string {
	if s.maxReports <= 0 && s.maxTotal <= 0 {
		return nil
	}
	s.idx.mu.Lock()
	over := func() bool {
		return (s.maxReports > 0 && len(s.idx.m) > s.maxReports) || (s.maxTotal > 0 && s.idx.total > s.maxTotal)
	}
	var victims []string
	if over() {
		all := s.sortedLocked()
		n, total := len(s.idx.m), s.idx.total
		for i := len(all) - 1; i >= 0 && ((s.maxReports > 0 && n > s.maxReports) || (s.maxTotal > 0 && total > s.maxTotal)); i-- {
			if all[i].ID == keep {
				continue
			}
			victims = append(victims, all[i].ID)
			n--
			total -= all[i].Size
		}
	}
	s.idx.mu.Unlock()
	for _, id := range victims {
		s.removeReport(id)
	}
	if len(victims) > 0 && s.log != nil {
		s.log.Info("share: quota eviction", "evicted", len(victims))
	}
	return victims
}

// sortedLocked lists reports newest first (ties by id). Caller holds mu.
func (s *shareServer) sortedLocked() []*shareMeta {
	all := make([]*shareMeta, 0, len(s.idx.m))
	for _, m := range s.idx.m {
		all = append(all, m)
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].Created.Equal(all[j].Created) {
			return all[i].Created.After(all[j].Created)
		}
		return all[i].ID < all[j].ID
	})
	return all
}

// removeReport deletes a report, its delete-token hash, metadata and cached
// images. It is safe to call twice.
func (s *shareServer) removeReport(id string) {
	s.idx.mu.Lock()
	if m, ok := s.idx.m[id]; ok {
		s.idx.total -= m.Size
		delete(s.idx.m, id)
	}
	s.idx.mu.Unlock()
	for _, ext := range []string{".json", ".del", ".meta"} {
		_ = os.Remove(filepath.Join(s.dir, id+ext))
	}
	s.dropCache(id)
}

// sweep removes every expired report and re-applies the quotas.
func (s *shareServer) sweep() int {
	now := s.now()
	s.idx.mu.Lock()
	var expired []string
	for id, m := range s.idx.m {
		if exp := s.expiry(m); !exp.IsZero() && !now.Before(exp) {
			expired = append(expired, id)
		}
	}
	s.idx.mu.Unlock()
	for _, id := range expired {
		s.removeReport(id)
	}
	if len(expired) > 0 && s.log != nil {
		s.log.Info("share: expired reports removed", "count", len(expired))
	}
	s.enforceQuotas("")
	return len(expired)
}

func (s *shareServer) sweepLoop(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.sweep()
		}
	}
}

// --- PNG cache ---

func (s *shareServer) cacheDir() string { return filepath.Join(s.dir, "cache") }

func (s *shareServer) cachePath(id, image, theme string) string {
	return filepath.Join(s.cacheDir(), fmt.Sprintf("%s.%s.%s.r%s.png", id, image, theme, share.RendererVersion))
}

func (s *shareServer) dropCache(id string) {
	matches, _ := filepath.Glob(filepath.Join(s.cacheDir(), id+".*.png"))
	for _, p := range matches {
		_ = os.Remove(p)
	}
}

// cleanCache removes cached images of reports that are gone and images drawn
// by another renderer version.
func (s *shareServer) cleanCache() {
	entries, err := os.ReadDir(s.cacheDir())
	if err != nil {
		return
	}
	suffix := ".r" + share.RendererVersion + ".png"
	for _, e := range entries {
		name := e.Name()
		id, _, _ := strings.Cut(name, ".")
		_, known := s.idx.m[id]
		if !known || !strings.HasSuffix(name, suffix) {
			_ = os.Remove(filepath.Join(s.cacheDir(), name))
		}
	}
}

// cachedPNG returns the cached image, or renders it with draw and stores it.
// hit reports whether the cache answered.
func (s *shareServer) cachedPNG(id, image, theme string, draw func() ([]byte, error)) (body []byte, hit bool, err error) {
	path := s.cachePath(id, image, theme)
	if b, err := os.ReadFile(path); err == nil && len(b) > 0 {
		return b, true, nil
	}
	b, err := draw()
	if err != nil {
		return nil, false, err
	}
	if err := os.MkdirAll(s.cacheDir(), 0o700); err == nil {
		if writeFileAtomic(path, b) == nil {
			// A delete or expiry may have raced the render: do not leave
			// an image behind for a report that is gone.
			s.idx.mu.Lock()
			_, still := s.idx.m[id]
			s.idx.mu.Unlock()
			if !still {
				_ = os.Remove(path)
			}
		}
	}
	return b, false, nil
}

// --- durations ---

// parseShareDuration accepts Go durations (90m, 12h) plus whole days (90d).
// "0", "never" and "forever" mean no limit (0).
func parseShareDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	switch s {
	case "0", "never", "forever":
		return 0, nil
	}
	if n, ok := strings.CutSuffix(s, "d"); ok {
		d, err := strconv.Atoi(n)
		if err != nil || d < 0 || d > 36500 {
			return 0, fmt.Errorf("bad duration %q (use e.g. 90d, 12h or 0 for never)", s)
		}
		return time.Duration(d) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("bad duration %q (use e.g. 90d, 12h or 0 for never)", s)
	}
	return d, nil
}

// errExpiryTooShort is returned for an upload expiry under a minute.
var errExpiryTooShort = errors.New("expires must be at least 1m")
