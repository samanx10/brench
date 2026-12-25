package server

import (
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/buildinfo"
)

// UI support endpoints:
//
//	GET /api/capabilities  what this server can do, so the web UI shows only
//	                       what works: share images, the demo target, limits.
//	ANY /demo, /demo/...   a tiny built-in target for a first run, so a
//	                       beginner can see a whole report without a server of
//	                       their own. It lives on loopback next to the UI, so a
//	                       run against it needs --allow-private like any local
//	                       target; the UI says so instead of offering it.

// demoPath is where the built-in demo target answers.
const demoPath = "/demo"

// Demo knobs are capped so the demo cannot be turned into anything heavy.
const (
	demoMaxDelayMs = 2000
	demoMaxBytes   = 64 << 10
)

func (s *Server) uiRoutes() {
	s.mux.HandleFunc("/api/capabilities", s.handleCapabilities)
	s.mux.HandleFunc("/api/insights", s.handleInsights)
	s.mux.HandleFunc(demoPath, handleDemo)
	s.mux.HandleFunc(demoPath+"/", handleDemo)
}

func (s *Server) handleCapabilities(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "use GET"})
		return
	}
	l := s.limits
	writeJSON(w, http.StatusOK, map[string]any{
		"version":      buildinfo.Current().Version,
		"share":        true,
		"features":     []string{"share", "demo", "grpc-discovery", "profiles", "compare", "llm", "insights", "slo", "stages"},
		"allowPrivate": l.AllowPrivate,
		"demo": map[string]any{
			"path": demoPath,
			// usable: the server allows private targets, so a run against its
			// own loopback address is not refused.
			"usable": l.AllowPrivate,
			"params": map[string]string{
				"ms":     "added latency per request in ms (0-2000)",
				"jitter": "extra random latency, 0 to this many ms (0-2000)",
				"fail":   "percent of requests answered 503 (0-100)",
				"bytes":  "response body size in bytes (0-65536)",
			},
		},
		"limits": map[string]int{
			"maxWorkers":            l.MaxWorkers,
			"maxDurationSeconds":    l.MaxDurationSeconds,
			"maxRps":                l.MaxRPS,
			"maxBodyBytes":          l.MaxBodyBytes,
			"defaultTimeoutSeconds": l.DefaultTimeoutSeconds,
		},
	})
}

// demoInt reads a whole-number query value clamped to [0, max]; anything
// unreadable is 0.
func demoInt(r *http.Request, name string, max int) int {
	v, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get(name)))
	if err != nil || v < 0 {
		return 0
	}
	if v > max {
		return max
	}
	return v
}

// handleDemo answers like a small JSON API: ?ms= adds latency, ?jitter= adds
// random latency on top, ?fail= answers that percent with 503, ?bytes= pads
// the body. Any method works and request bodies are drained and ignored.
func handleDemo(w http.ResponseWriter, r *http.Request) {
	if r.Body != nil {
		buf := make([]byte, 4096)
		for n := 0; n < 1<<20; {
			k, err := r.Body.Read(buf)
			n += k
			if err != nil {
				break
			}
		}
	}
	delay := demoInt(r, "ms", demoMaxDelayMs)
	if j := demoInt(r, "jitter", demoMaxDelayMs); j > 0 {
		delay += rand.IntN(j + 1)
	}
	if delay > 0 {
		t := time.NewTimer(time.Duration(delay) * time.Millisecond)
		select {
		case <-t.C:
		case <-r.Context().Done():
			t.Stop()
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	status := http.StatusOK
	if f := demoInt(r, "fail", 100); f > 0 && rand.IntN(100) < f {
		status = http.StatusServiceUnavailable
	}
	body := `{"ok":true,"service":"brench demo"}`
	if status != http.StatusOK {
		body = `{"ok":false,"error":"demo failure (fail=` + strconv.Itoa(demoInt(r, "fail", 100)) + `)"}`
	}
	if n := demoInt(r, "bytes", demoMaxBytes); n > len(body) {
		// pad inside a JSON string so the body stays valid JSON
		pad := n - len(body) - len(`,"pad":""`)
		if pad > 0 {
			body = body[:len(body)-1] + `,"pad":"` + strings.Repeat("x", pad) + `"}`
		}
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(body))
	}
}
