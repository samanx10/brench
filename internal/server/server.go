package server

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	_ "net/http/pprof"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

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
	engines    map[string]*loadtest.Engine // history
	webFS      fs.FS
	store      store.Store
	cmp        compareState // brench vs comparisons (api_compare.go)
	// inbound rate limiter for POST /api/tests
	rlMu   sync.Mutex
	rlHits map[string][]time.Time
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
		config:  cfg,
		limits:  cfg.Limits,
		engines: make(map[string]*loadtest.Engine),
		webFS:   webFS,
		rlHits:  make(map[string][]time.Time),
		store:   st,
	}
	mux := http.NewServeMux()
	s.mux = mux
	s.routes()
	// wrap with middleware chain
	var handler http.Handler = s.mux
	handler = requestIDMiddleware(handler)
	handler = loggingMiddleware(handler)
	handler = securityHeadersMiddleware(handler)
	handler = corsMiddleware(cfg.CORSAllowOrigins, handler)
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
		result := e.FinalResult()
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

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func parseEnvInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

func parseEnvBool(key string, fallback bool) bool {
	if v := os.Getenv(key); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return fallback
}

// LoadLimitsFromEnv reads env vars per spec — kept for backwards compat (tests)
func LoadLimitsFromEnv() models.Limits {
	return config.LoadFromEnv().Limits
}

func (s *Server) Start(host, port string) error {
	addr := fmt.Sprintf("%s:%s", host, port)
	s.httpServer.Addr = addr
	slog.Info("API Benchmark Server", "addr", addr, "host", host, "port", port)
	if !s.limits.AllowPrivate {
		slog.Info("SSRF protection enabled: private IPs blocked", "hint", "set ALLOW_PRIVATE=true to allow")
	}
	slog.Info("limits", "maxWorkers", s.limits.MaxWorkers, "maxDuration", s.limits.MaxDurationSeconds, "maxRPS", s.limits.MaxRPS, "maxBodyBytes", s.limits.MaxBodyBytes, "pprof", s.config.EnablePprof, "cors", s.config.CORSAllowOrigins)
	// pprof is registered via import _ "net/http/pprof" on DefaultServeMux; mount it under /debug/pprof if enabled
	if s.config.EnablePprof {
		slog.Info("pprof enabled at /debug/pprof")
	}
	return s.httpServer.ListenAndServe()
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
func (s *Server) allowCreate(ip string) bool {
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
	if len(kept) >= 10 {
		s.rlHits[ip] = kept
		return false
	}
	kept = append(kept, now)
	s.rlHits[ip] = kept
	// cleanup old ips occasionally
	if len(s.rlHits) > 1000 {
		for k, v := range s.rlHits {
			if len(v) == 0 {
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
	s.registerLLM()
	s.mux.HandleFunc("/api/profiles/", s.handleProfileByName)
	s.mux.HandleFunc("/health", s.handleHealth)
	s.mux.HandleFunc("/readyz", s.handleReadyz)
	s.mux.HandleFunc("/metrics", s.handleMetrics)
	s.mux.HandleFunc("/ws/tests/", s.handleWebSocket)
	s.shareRoutes()
	s.registerCompareRoutes()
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
		if strings.HasPrefix(r.URL.Path, "/ws/") {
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

func corsMiddleware(allowOrigins string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		allowed := "*"
		if allowOrigins != "*" && allowOrigins != "" {
			allowedOrigins := strings.Split(allowOrigins, ",")
			allowed = ""
			for _, ao := range allowedOrigins {
				ao = strings.TrimSpace(ao)
				if ao == origin || ao == "*" {
					allowed = origin
					break
				}
			}
			if allowed == "" {
				// not allowed
			} else {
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

func clientIP(r *http.Request) string {
	if v := r.Header.Get("X-Forwarded-For"); v != "" {
		if idx := strings.Index(v, ","); idx != -1 {
			return strings.TrimSpace(v[:idx])
		}
		return strings.TrimSpace(v)
	}
	if v := r.Header.Get("X-Real-IP"); v != "" {
		return v
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	return r.RemoteAddr
}
