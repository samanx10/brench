package server

import (
	"context"
	"net/http"
	"sync"
	"time"
)

// GET /api/version/check asks for the latest release on behalf of the page.
// Like brench version --check it runs only when someone asks (the page's
// "Check for updates", never on load), and the answer is kept for an hour
// so repeated clicks do not spend GitHub's rate limit. The check itself
// lives with the CLI (cmd_version.go); serve hands it over with
// SetVersionCheck. Without one the route answers 404.

// VersionCheck is the answer of one update check.
type VersionCheck struct {
	Version         string `json:"version"`
	Latest          string `json:"latest,omitempty"`
	URL             string `json:"latestUrl,omitempty"`
	UpdateAvailable bool   `json:"updateAvailable"`
	// Note is the plain sentence the CLI prints, e.g. "You have the latest release, v1.2.0."
	Note string `json:"note"`
}

type versionChecker struct {
	mu    sync.Mutex
	check func(context.Context) (VersionCheck, error)
	at    time.Time
	last  *VersionCheck
}

// SetVersionCheck gives the server the update check behind /api/version/check.
func (s *Server) SetVersionCheck(f func(context.Context) (VersionCheck, error)) {
	s.version.mu.Lock()
	s.version.check = f
	s.version.mu.Unlock()
}

const versionCacheFor = time.Hour

func (s *Server) handleVersionCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "use GET"})
		return
	}
	v := &s.version
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.check == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "this brench server cannot check for updates; run brench version --check"})
		return
	}
	if v.last != nil && time.Since(v.at) < versionCacheFor {
		writeJSON(w, http.StatusOK, v.last)
		return
	}
	res, err := v.check(r.Context())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	v.last, v.at = &res, time.Now()
	writeJSON(w, http.StatusOK, res)
}
