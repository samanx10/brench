package server

import (
	"context"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	_ "net/http/pprof"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"github.com/samanx10/brench/internal/config"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/store"
)

// Server holds state and limits
type Server struct {
	mux        *http.ServeMux
	httpServer *http.Server
	config     config.Config
	limits     models.Limits
	mu         sync.Mutex
	current    *loadtest.Engine
	// draining is a test deleted while it ran: it keeps the run slot until
	// it has stopped, so the next run does not overlap its drain
	draining *loadtest.Engine
	engines  map[string]*loadtest.Engine // history
	webFS    fs.FS
	store    store.Store
	cmp      compareState // brench vs comparisons (api_compare.go)
	profiles *profileStore
	// shownConfigs holds, per test id, the submitted config with its
	// ${env:NAME} placeholders (--expand-env), shown instead of the values.
	shownConfigs sync.Map
	// inbound rate limiter for POST /api/tests
	rlMu   sync.Mutex
	rlHits map[string][]time.Time
	// loopback is set by Serve when the listener is on a loopback address:
	// requests must then name a loopback host (DNS rebinding guard).
	loopback atomic.Bool
	// localTargets: what the web UI allowed until the server stops
	// (api_local.go; loopback listeners only): scopeOff, scopeLoopback
	// (this machine) or scopePrivate (every private address).
	localTargets atomic.Int32
	// trash: deleted runs and saved setups the page can still restore
	// (trash.go)
	trash *trash
	// version backs GET /api/version/check (api_version.go).
	version versionChecker
	// demoURL is the loopback (or own-address) URL of the demo target,
	// set by Serve from the listener.
	demoURL atomic.Value // string
	// testStarting: a test holds the slot but its engine has not started
	// yet (guarded by mu).
	testStarting bool
	// findRunning is the id of the brench find search in progress
	// (api_find.go), "" when none. Guarded by mu.
	findRunning string
	// bigPosts bounds the result uploads decoded at once (bigPost).
	bigPosts chan struct{}
}

func New(limits models.Limits, webFS fs.FS) *Server {
	cfg := config.Default()
	cfg.Limits = limits
	return NewWithConfig(cfg, webFS)
}

func NewWithConfig(cfg config.Config, webFS fs.FS) *Server {
	st, err := store.NewFileStore(cfg.StorePath, cfg.MaxHistory)
	if err != nil {
		slog.Error("store init failed, using memory", "err", err)
		st, _ = store.NewMemoryStore(cfg.MaxHistory)
	}
	s := &Server{
		config:   cfg,
		limits:   cfg.Limits,
		engines:  make(map[string]*loadtest.Engine),
		webFS:    webFS,
		rlHits:   make(map[string][]time.Time),
		store:    st,
		bigPosts: make(chan struct{}, maxBigPosts),
	}
	s.profiles = newProfileStore(cfg.StorePath)
	s.trash = newTrash()
	mux := http.NewServeMux()
	s.mux = mux
	s.routes()
	// wrap with middleware chain
	var handler http.Handler = s.mux
	// The request ID wraps the logger so the access log line carries it.
	handler = loggingMiddleware(handler)
	handler = requestIDMiddleware(handler)
	handler = securityHeadersMiddleware(handler)
	handler = corsMiddleware(cfg.CORSAllowOrigins, handler)
	handler = s.originGuard(handler)
	s.httpServer = &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	return s
}

func (s *Server) Handler() http.Handler { return s.httpServer.Handler }

func (s *Server) SetWebFS(f fs.FS) { s.webFS = f }

func (s *Server) Store() store.Store { return s.store }

// persistEngine waits for engine done then saves to store
func (s *Server) persistEngine(e *loadtest.Engine) {
	go func() {
		e.Wait()
		result := s.shownResult(e)
		// A run deleted while it was still running must not be saved when it
		// finishes. Holding s.mu across the check and the save orders this
		// with the delete handler, which removes the engine under s.mu before
		// deleting from the store.
		s.mu.Lock()
		defer s.mu.Unlock()
		if _, live := s.engines[e.ID()]; !live {
			return
		}
		// only persist completed/cancelled/failed (not idle)
		if result.Test.Status == models.StatusCompleted || result.Test.Status == models.StatusCancelled || result.Test.Status == models.StatusFailed {
			if err := s.store.Save(result); err != nil {
				slog.Error("store save failed", "id", e.ID(), "err", err)
			} else {
				slog.Info("persisted run", "id", e.ID(), "status", result.Test.Status)
			}
		}
	}()
}

// LoadLimitsFromEnv reads env vars per spec — kept for backwards compat (tests)
func LoadLimitsFromEnv() models.Limits {
	return config.LoadFromEnv().Limits
}

// Start listens on host:port and serves until Shutdown.
func (s *Server) Start(host, port string) error {
	ln, err := net.Listen("tcp", net.JoinHostPort(host, port))
	if err != nil {
		return err
	}
	return s.Serve(ln)
}

// Serve serves on ln until Shutdown. Callers that bind the listener
// themselves (brench serve) can report a busy port before printing the URL.
func (s *Server) Serve(ln net.Listener) error {
	addr := ln.Addr().String()
	s.httpServer.Addr = addr
	if ta, ok := ln.Addr().(*net.TCPAddr); ok {
		if ta.IP.IsLoopback() {
			s.loopback.Store(true)
		}
		host := ta.IP.String()
		if ta.IP.IsUnspecified() {
			host = "127.0.0.1" // 0.0.0.0 and [::] also answer on loopback
		}
		s.demoURL.Store("http://" + net.JoinHostPort(host, strconv.Itoa(ta.Port)) + demoPath)
	}
	if strings.TrimSpace(s.config.AllowedHosts) == "*" {
		slog.Warn("--allowed-hosts '*': any Host header is answered, so the DNS-rebinding guard is off; use it only behind a proxy that checks Host itself")
	}
	slog.Info("brench server listening", "addr", addr)
	switch {
	case s.limits.AllowPrivate:
	case s.limits.AllowLoopback:
		slog.Info("SSRF protection enabled: loopback targets allowed, other private IPs blocked", "hint", "set ALLOW_PRIVATE=true to allow them")
	default:
		slog.Info("SSRF protection enabled: private IPs blocked", "hint", "set ALLOW_LOOPBACK=true for this machine only, or ALLOW_PRIVATE=true")
	}
	slog.Info("limits", "maxWorkers", s.limits.MaxWorkers, "maxDuration", s.limits.MaxDurationSeconds, "maxRPS", s.limits.MaxRPS, "maxBodyBytes", s.limits.MaxBodyBytes, "pprof", s.config.EnablePprof, "cors", s.config.CORSAllowOrigins)
	// pprof is registered via import _ "net/http/pprof" on DefaultServeMux; mount it under /debug/pprof if enabled
	if s.config.EnablePprof {
		slog.Info("pprof enabled at /debug/pprof")
	}
	return s.httpServer.Serve(ln)
}

func (s *Server) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	if s.current != nil {
		s.current.Stop()
	}
	s.mu.Unlock()
	return s.httpServer.Shutdown(ctx)
}

// allowCreate enforces 10 POST /api/tests per minute per IP
// rlPruneAt is how many rate-limit keys trigger a sweep of idle ones.
const rlPruneAt = 1000

func (s *Server) allowCreate(ip string) bool { return s.allow(ip, 10) }

// allow enforces n hits per minute for key (an IP, or a prefixed IP for
// another endpoint).
func (s *Server) allow(ip string, n int) bool {
	s.rlMu.Lock()
	defer s.rlMu.Unlock()
	now := time.Now()
	hits := s.rlHits[ip]
	// prune >1m old
	var kept []time.Time
	for _, t := range hits {
		if now.Sub(t) < time.Minute {
			kept = append(kept, t)
		}
	}
	if len(kept) >= n {
		s.rlHits[ip] = kept
		return false
	}
	kept = append(kept, now)
	s.rlHits[ip] = kept
	// drop keys idle for a minute once there are many: hits are in time
	// order, so the last one says when the key was last seen. Bounds the
	// map by the clients of the last minute (a --host 0.0.0.0 server).
	if len(s.rlHits) > rlPruneAt {
		for k, v := range s.rlHits {
			if len(v) == 0 || now.Sub(v[len(v)-1]) >= time.Minute {
				delete(s.rlHits, k)
			}
		}
	}
	return true
}

func (s *Server) routes() {
	// API
	s.mux.HandleFunc("/api/tests", s.handleCreateTest)
	s.mux.HandleFunc("/api/tests/", s.handleTestSubroutes)
	s.mux.HandleFunc("/api/profiles", s.handleProfiles)
	s.mux.HandleFunc("/api/grpc/methods", s.handleGRPCMethods)
	s.registerLLM()
	s.registerFind()
	s.mux.HandleFunc("/api/profiles/", s.handleProfileByName)
	s.mux.HandleFunc("/api/trash", s.handleTrash)
	s.mux.HandleFunc("/api/trash/restore", s.handleTrashRestore)
	s.mux.HandleFunc("/health", s.handleHealth)
	s.mux.HandleFunc("/readyz", s.handleReadyz)
	s.mux.HandleFunc("/metrics", s.handleMetrics)
	s.mux.HandleFunc("/ws/tests/", s.handleWebSocket)
	s.shareRoutes()
	s.registerCompareRoutes()
	s.registerTrendRoutes()
	s.uiRoutes()
	s.mux.HandleFunc("/", s.handleWeb)
	// pprof via default mux if enabled — explicitly handle
	if true {
		// delegate /debug/pprof/* to http.DefaultServeMux when enabled, otherwise 404
		s.mux.HandleFunc("/debug/pprof/", func(w http.ResponseWriter, r *http.Request) {
			if !s.config.EnablePprof {
				http.NotFound(w, r)
				return
			}
			http.DefaultServeMux.ServeHTTP(w, r)
		})
		s.mux.HandleFunc("/debug/pprof/cmdline", func(w http.ResponseWriter, r *http.Request) {
			if !s.config.EnablePprof {
				http.NotFound(w, r)
				return
			}
			http.DefaultServeMux.ServeHTTP(w, r)
		})
		s.mux.HandleFunc("/debug/pprof/profile", func(w http.ResponseWriter, r *http.Request) {
			if !s.config.EnablePprof {
				http.NotFound(w, r)
				return
			}
			http.DefaultServeMux.ServeHTTP(w, r)
		})
		s.mux.HandleFunc("/debug/pprof/symbol", func(w http.ResponseWriter, r *http.Request) {
			if !s.config.EnablePprof {
				http.NotFound(w, r)
				return
			}
			http.DefaultServeMux.ServeHTTP(w, r)
		})
		s.mux.HandleFunc("/debug/pprof/trace", func(w http.ResponseWriter, r *http.Request) {
			if !s.config.EnablePprof {
				http.NotFound(w, r)
				return
			}
			http.DefaultServeMux.ServeHTTP(w, r)
		})
	}
}

// --- middleware ---

func requestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		if id == "" {
			id = generateID()
		}
		w.Header().Set("X-Request-ID", id)
		ctx := context.WithValue(r.Context(), ctxKeyRequestID, id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

type ctxKey string

const ctxKeyRequestID ctxKey = "requestID"

func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &responseWriter{ResponseWriter: w, status: 200}
		next.ServeHTTP(rw, r)
		dur := time.Since(start)
		// avoid logging health/readyz every time at info? keep at debug
		// the demo target takes load: one log line per request would flood the log
		if strings.HasPrefix(r.URL.Path, "/ws/") || r.URL.Path == demoPath || strings.HasPrefix(r.URL.Path, demoPath+"/") {
			slog.Debug("websocket", "method", r.Method, "path", r.URL.Path, "status", rw.status, "dur", dur, "rid", r.Context().Value(ctxKeyRequestID))
		} else {
			slog.Info("http", "method", r.Method, "path", r.URL.Path, "status", rw.status, "dur", dur, "ip", clientIP(r), "rid", r.Context().Value(ctxKeyRequestID))
		}
	})
}

type responseWriter struct {
	http.ResponseWriter
	status int
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.status = code
	rw.ResponseWriter.WriteHeader(code)
}

func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

// corsMiddleware answers CORS for the origins in allowOrigins: "*" (any
// origin may read the API: opt-in), a comma-separated list, or "" (the
// default: same origin only, no CORS headers).
func corsMiddleware(allowOrigins string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if allowOrigins == "" {
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		if allowOrigins != "*" {
			allowed := ""
			for _, ao := range strings.Split(allowOrigins, ",") {
				ao = strings.TrimSpace(ao)
				if ao == origin || ao == "*" {
					allowed = origin
					break
				}
			}
			// An origin that is not listed gets no CORS header at all.
			if allowed != "" {
				w.Header().Set("Access-Control-Allow-Origin", allowed)
				w.Header().Set("Vary", "Origin")
			}
		} else {
			w.Header().Set("Access-Control-Allow-Origin", "*")
		}
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Request-ID")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// originAllowed reports whether a browser request from r's Origin may act
// on the API: no Origin (curl, the CLI, agents), the page's own origin, or
// one the CORS list names.
func (s *Server) originAllowed(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	if u, err := url.Parse(origin); err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host) {
		return true
	}
	for _, ao := range strings.Split(s.config.CORSAllowOrigins, ",") {
		if ao = strings.TrimSpace(ao); ao != "" && (ao == "*" || ao == origin) {
			return true
		}
	}
	return false
}

// loopbackHost reports whether a Host header names this machine:
// localhost, a name under .localhost, or a loopback IP.
func loopbackHost(hostport string) bool {
	h := hostport
	if hh, _, err := net.SplitHostPort(hostport); err == nil {
		h = hh
	}
	h = strings.TrimSuffix(strings.ToLower(strings.Trim(h, "[]")), ".")
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// hostAllowed reports whether hostport's host is in the comma-separated
// list: an exact name or IP, "loopback" for any loopback name, "*" for any.
// It is the DNS-rebinding guard for listeners that are not on loopback, such
// as 0.0.0.0 inside a container whose port is published on the host's
// loopback.
func hostAllowed(list, hostport string) bool {
	h := hostport
	if hh, _, err := net.SplitHostPort(hostport); err == nil {
		h = hh
	}
	h = strings.TrimSuffix(strings.ToLower(strings.Trim(h, "[]")), ".")
	for _, a := range strings.Split(list, ",") {
		a = strings.TrimSuffix(strings.ToLower(strings.Trim(strings.TrimSpace(a), "[]")), ".")
		switch {
		case a == "":
		case a == "*", a == h:
			return true
		case a == "loopback" && loopbackHost(hostport):
			return true
		}
	}
	return false
}

// originGuard refuses what a hostile web page could make the browser send:
// a state-changing request (POST, DELETE, ... and WebSocket upgrades) from
// another origin, which a text/plain form POST does without any CORS
// preflight, and, on a loopback listener, any request whose Host is not a
// loopback name (a DNS-rebinding page is "same origin" with its own name).
func (s *Server) originGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.config.AllowedHosts != "" {
			// Liveness probes (Kubernetes httpGet sends the pod IP as Host)
			// still get the read-only health endpoints. On a loopback
			// listener loopback names always pass: the list adds names (a
			// reverse proxy's), it does not take localhost away.
			probe := r.Method == http.MethodGet && (r.URL.Path == "/health" || r.URL.Path == "/readyz")
			loopbackOK := s.loopback.Load() && loopbackHost(r.Host)
			if !probe && !loopbackOK && !hostAllowed(s.config.AllowedHosts, r.Host) {
				http.Error(w, "Host "+r.Host+" is not in --allowed-hosts (ALLOWED_HOSTS="+s.config.AllowedHosts+"): add the name you browse to", http.StatusForbidden)
				return
			}
		} else if s.loopback.Load() && !loopbackHost(r.Host) {
			http.Error(w, "brench serve listens on loopback: requests must use localhost or a loopback address (Host "+r.Host+" refused)", http.StatusForbidden)
			return
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			if !websocket.IsWebSocketUpgrade(r) {
				break
			}
			fallthrough
		default:
			if !s.originAllowed(r) {
				http.Error(w, "cross-origin request refused (origin "+r.Header.Get("Origin")+"): add it to --cors to allow it", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// clientIP is the address the rate limits count. X-Forwarded-For and
// X-Real-IP are trusted only from a loopback peer (a reverse proxy on this
// machine); from anyone else they are a free way past the limits.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return host
	}
	if v := r.Header.Get("X-Forwarded-For"); v != "" {
		if idx := strings.Index(v, ","); idx != -1 {
			return strings.TrimSpace(v[:idx])
		}
		return strings.TrimSpace(v)
	}
	if v := r.Header.Get("X-Real-IP"); v != "" {
		return v
	}
	return host
}
