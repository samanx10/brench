package server

import (
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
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
	s.mux.HandleFunc("/api/local-targets", s.handleLocalTargets)
	s.mux.HandleFunc("/api/version/check", s.handleVersionCheck)
	s.mux.HandleFunc("/api/insights", s.bigPost(s.handleInsights))
	s.mux.HandleFunc("/api/csv", s.bigPost(s.handlePostCSV))
	s.mux.HandleFunc("/api/report.html", s.bigPost(s.handlePostReport))
	s.mux.HandleFunc(demoPath, demoGuard(handleDemo))
	s.mux.HandleFunc(demoPath+"/", demoGuard(handleDemo))
}

// maxBigPosts is how many result uploads (POST /api/insights, /api/csv,
// /api/report.html: up to 16 MiB of JSON each, several times that once
// decoded) are handled at once. More are answered 503 instead of letting a
// burst of them take the server's memory.
const maxBigPosts = 4

func (s *Server) bigPost(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			next(w, r)
			return
		}
		select {
		case s.bigPosts <- struct{}{}:
			defer func() { <-s.bigPosts }()
			next(w, r)
		default:
			w.Header().Set("Retry-After", "1")
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "busy: other results are being read; try again in a moment"})
		}
	}
}

// demoGuard keeps the demo target for this machine: it answers only a peer
// on loopback or on the server's own address (brench's own engine, a browser
// on this machine), whatever --allowed-hosts and --cors open, so a published
// or public listener is not a free load sink for others.
func demoGuard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !selfPeer(r) {
			http.Error(w, "the demo target answers this machine only (brench's own runs and a browser here)", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

// selfPeer reports whether r comes from loopback or from the address it
// arrived on (a connection from this machine to its own LAN address).
func selfPeer(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	if la, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
		if ta, ok := la.(*net.TCPAddr); ok && ta.IP.Equal(ip) {
			return true
		}
	}
	return false
}

func (s *Server) handleCapabilities(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, http.MethodGet, http.MethodHead)
		return
	}
	l := s.runLimits()
	writeJSON(w, http.StatusOK, map[string]any{
		"version":      buildinfo.Current().Version,
		"share":        true,
		"features":     []string{"share", "demo", "grpc-discovery", "profiles", "compare", "find", "llm", "insights", "slo", "stages", "export"},
		"allowPrivate": l.AllowPrivate,
		// allowLoopback: this machine's addresses are allowed (127.0.0.1,
		// ::1, localhost), the rest of the private network may not be
		"allowLoopback": l.AllowPrivate || l.AllowLoopback,
		"localTargets":  s.localTargetsState(r),
		"demo": map[string]any{
			"path": demoPath,
			// url is where brench's own engine reaches the demo (loopback, or
			// the listener's own address): the browser's origin may be a
			// name the demo does not answer for (--allowed-hosts, a proxy).
			"url": s.demoTargetURL(),
			// usable: the server allows private targets (or loopback ones and
			// the demo is on loopback), so a run against it is not refused.
			"usable": l.AllowPrivate || (l.AllowLoopback && loopbackURL(s.demoTargetURL())),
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

// demoTargetURL is the demo's URL on this server's listener ("" before Serve).
// loopbackURL: raw's host is a loopback IP or a localhost name.
func loopbackURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Host != "" && loopbackHost(u.Hostname())
}

func (s *Server) demoTargetURL() string {
	if v, ok := s.demoURL.Load().(string); ok {
		return v
	}
	return ""
}
