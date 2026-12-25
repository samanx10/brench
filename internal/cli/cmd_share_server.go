package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/samanx10/brench/internal/flagx"
	share "github.com/samanx10/brench/internal/render"
)

const shareServerHelp = `Usage:
  brench share-server --data DIR [flags]

A small self-hosted service for share links. brench share (or --share URL on
run, vs and llm) uploads a result; the server stores it as a file and serves:

  POST   /api/share            upload a run, vs or llm JSON -> {id, url, deleteToken}
  GET    /r/{id}               the HTML report with Open Graph and Twitter tags
  GET    /r/{id}/og.png        1200x630 link-preview card (also og.svg)
  GET    /r/{id}/poster.png    1080x1350 poster (also poster.svg)
  GET    /r/{id}/badge.svg     README badge
  GET    /r/{id}.json          the stored (redacted) JSON
  DELETE /api/share/{id}       with header X-Delete-Token: the token from upload
  GET    /health

Uploads are checked (size, JSON schema) and redacted again on the server: auth
and secret-looking headers, request bodies, URL credentials and secret-looking
query values, agent error strings. IDs are 128-bit random. Delete tokens are
stored only as SHA-256 hashes and compared in constant time.

Flags:
      --data DIR          where reports are stored (required)
      --listen ADDR       listen address (default 127.0.0.1:8090)
      --public-url URL    how users reach this server, used in returned links
                          and og:image (default http://<listen address>)
      --token T           require "Authorization: Bearer T" for uploads
                          (default $BRENCH_SHARE_TOKEN; empty = open uploads)
      --max-bytes N       largest upload in bytes (default 2097152, 2 MiB)
      --rate N            uploads per minute per client IP (default 10)
      --theme T           card and poster theme: dark (default) or light

Put it behind a TLS reverse proxy to expose it; the rate limit keys on the
connecting address, so behind a proxy every client shares one bucket.

Example:
  brench share-server --data ./shares --public-url https://bench.example.com --token "$TOKEN"
`

const (
	deleteTokenHeader   = "X-Delete-Token"
	shareCSP            = "default-src 'none'; style-src 'unsafe-inline'; img-src 'self' data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
	defaultShareMaxBody = 2 << 20
)

var shareIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{22}$`)

func validShareID(id string) bool { return shareIDRe.MatchString(id) }

// shareServer stores shared reports in dir as <id>.json plus <id>.del (the
// SHA-256 of the delete token).
type shareServer struct {
	dir       string
	publicURL string // no trailing slash; "" = derive from the request
	token     string
	maxBytes  int64
	theme     string
	limiter   *ipLimiter
}

func (a *App) shareServer(args []string) int {
	fs := flag.NewFlagSet("share-server", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	var dir, listen, publicURL, token, theme string
	var maxBytes int64
	var perMin int
	fs.StringVar(&dir, "data", "", "")
	fs.StringVar(&listen, "listen", "127.0.0.1:8090", "")
	fs.StringVar(&publicURL, "public-url", "", "")
	fs.StringVar(&token, "token", "", "")
	fs.StringVar(&theme, "theme", "", "")
	fs.Int64Var(&maxBytes, "max-bytes", defaultShareMaxBody, "")
	fs.IntVar(&perMin, "rate", 10, "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(a.stdout, shareServerHelp)
			return ExitOK
		}
		return a.usageFail("share-server", flagx.Explain(err, fs))
	}
	if fs.NArg() > 0 {
		return a.usageFail("share-server", fmt.Errorf("unexpected argument %q", fs.Arg(0)))
	}
	if dir == "" {
		return a.usageFail("share-server", errors.New("--data DIR is required (where shared reports are stored)"))
	}
	if token == "" {
		token = a.getenv("BRENCH_SHARE_TOKEN")
	}
	if !share.ValidTheme(theme) {
		return a.usageFail("share-server", fmt.Errorf("--theme must be dark or light, got %q", theme))
	}
	if maxBytes < 1024 || maxBytes > 64<<20 {
		return a.usageFail("share-server", errors.New("--max-bytes must be between 1024 and 67108864"))
	}
	if perMin < 1 || perMin > 100000 {
		return a.usageFail("share-server", errors.New("--rate must be between 1 and 100000 uploads per minute"))
	}
	if publicURL != "" {
		u, err := checkBaseURL("--public-url", publicURL)
		if err != nil {
			return a.usageFail("share-server", err)
		}
		publicURL = u
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		fmt.Fprintf(a.stderr, "brench share-server: --data %s: %v\n", dir, err)
		return ExitRunFailed
	}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		_, port, _ := net.SplitHostPort(listen)
		fmt.Fprintf(a.stderr, "brench share-server: cannot listen on %s: %s\n", listen, listenAdvice(err, port, "--listen 127.0.0.1:PORT"))
		return ExitRunFailed
	}
	host, _, _ := net.SplitHostPort(listen)
	if !isLoopbackHost(host) {
		fmt.Fprintf(a.stderr, "note: listening on %s, reachable from other machines; put TLS in front of it\n", listen)
	}
	if publicURL == "" {
		publicURL = "http://" + ln.Addr().String()
	}
	if token == "" {
		fmt.Fprintln(a.stderr, "note: no --token, anyone who can reach this server can upload (rate limited)")
	}
	ss := newShareServer(dir, publicURL, token, maxBytes, perMin, theme)
	srv := &http.Server{Handler: ss.handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 120 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	fmt.Fprintf(a.stderr, "brench %s share server on %s, links as %s/r/<id>, data in %s  (Ctrl-C to stop)\n", a.build.Version, ln.Addr(), publicURL, dir)

	sig := make(chan os.Signal, 1)
	a.notify(sig)
	defer a.stop(sig)
	select {
	case err := <-errc:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintf(a.stderr, "brench share-server: %v\n", err)
			return ExitRunFailed
		}
		return ExitOK
	case <-sig:
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
	return ExitOK
}

func newShareServer(dir, publicURL, token string, maxBytes int64, perMin int, theme string) *shareServer {
	return &shareServer{
		dir: dir, publicURL: publicURL, token: token, maxBytes: maxBytes, theme: theme,
		limiter: newIPLimiter(rate.Limit(float64(perMin)/60), perMin),
	}
}

func (s *shareServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/share", s.upload)
	mux.HandleFunc("DELETE /api/share/{id}", s.remove)
	mux.HandleFunc("GET /r/{id}", s.page)
	mux.HandleFunc("GET /r/{id}/{file}", s.asset)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"ok","service":"brench-share"}`)
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "brench share server. Upload with: brench share result.json --server <this URL>\n")
	})
	return securityHeaders(mux)
}

func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Referrer-Policy", "no-referrer")
		hd.Set("X-Frame-Options", "DENY")
		hd.Set("Content-Security-Policy", shareCSP)
		h.ServeHTTP(w, r)
	})
}

func shareJSONError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func (s *shareServer) upload(w http.ResponseWriter, r *http.Request) {
	// Every attempt counts, so the limit also slows down token guessing.
	if !s.limiter.allow(clientIP(r)) {
		w.Header().Set("Retry-After", "60")
		shareJSONError(w, http.StatusTooManyRequests, "too many uploads from this address; try again in a minute")
		return
	}
	if s.token != "" {
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) != 1 {
			shareJSONError(w, http.StatusUnauthorized, "upload token missing or wrong (Authorization: Bearer <token>)")
			return
		}
	}
	if ct := r.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(ct, "application/json") {
		shareJSONError(w, http.StatusUnsupportedMediaType, "send application/json")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.maxBytes))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			shareJSONError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("upload larger than %d bytes", s.maxBytes))
			return
		}
		shareJSONError(w, http.StatusBadRequest, "could not read the body")
		return
	}
	doc, err := share.Decode(data)
	if err != nil {
		shareJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := checkShareDoc(doc); err != nil {
		shareJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	doc = scrubDoc(doc)
	var stored bytes.Buffer
	if err := writeJSONDoc(&stored, doc); err != nil {
		shareJSONError(w, http.StatusInternalServerError, "could not encode")
		return
	}
	id, err := randomToken(16)
	if err != nil {
		shareJSONError(w, http.StatusInternalServerError, "no randomness")
		return
	}
	del, err := randomToken(24)
	if err != nil {
		shareJSONError(w, http.StatusInternalServerError, "no randomness")
		return
	}
	sum := sha256.Sum256([]byte(del))
	if err := writeFileAtomic(filepath.Join(s.dir, id+".del"), []byte(hex.EncodeToString(sum[:]))); err != nil {
		slog.Error("share: store", "err", err)
		shareJSONError(w, http.StatusInternalServerError, "could not store")
		return
	}
	if err := writeFileAtomic(filepath.Join(s.dir, id+".json"), stored.Bytes()); err != nil {
		os.Remove(filepath.Join(s.dir, id+".del"))
		slog.Error("share: store", "err", err)
		shareJSONError(w, http.StatusInternalServerError, "could not store")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(shareResponse{ID: id, URL: s.base(r) + "/r/" + id, DeleteToken: del})
}

// checkShareDoc is the schema check after Decode: the fields every renderer
// relies on must be present and sane.
func checkShareDoc(d share.Doc) error {
	switch d.Kind {
	case share.KindRun:
		if d.Run.Metrics.TotalRequests < 0 {
			return errors.New("run: negative request count")
		}
		if d.Run.Test.Config.URL == "" && d.Run.Test.Config.Scenario == nil {
			return errors.New("run: test.config.url is missing")
		}
	case share.KindComparison:
		if len(d.Comparison.Metrics) > 64 {
			return errors.New("comparison: too many metrics")
		}
	case share.KindLLM:
		if len(d.LLM.Levels) == 0 || len(d.LLM.Levels) > 64 {
			return errors.New("llm: expected 1 to 64 levels")
		}
	default:
		return errors.New("unknown document kind")
	}
	return nil
}

func (s *shareServer) base(r *http.Request) string {
	if s.publicURL != "" {
		return s.publicURL
	}
	return "http://" + r.Host
}

func (s *shareServer) load(id string) (share.Doc, bool) {
	if !validShareID(id) {
		return share.Doc{}, false
	}
	data, err := os.ReadFile(filepath.Join(s.dir, id+".json"))
	if err != nil {
		return share.Doc{}, false
	}
	d, err := share.Decode(data)
	if err != nil {
		return share.Doc{}, false
	}
	return d, true
}

func (s *shareServer) page(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if raw, ok := strings.CutSuffix(id, ".json"); ok {
		d, ok := s.load(raw)
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, max-age=300")
		_ = writeJSONDoc(w, d)
		return
	}
	d, ok := s.load(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	title, desc := docSummary(d)
	base := s.base(r) + "/r/" + id
	m := pageMeta{Title: title, Desc: desc, URL: base, Image: base + "/og.png", ImageSVG: base + "/og.svg", ImageAlt: desc}
	var buf bytes.Buffer
	if err := writeSharePage(&buf, d, m); err != nil {
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	_, _ = w.Write(buf.Bytes())
}

func (s *shareServer) asset(w http.ResponseWriter, r *http.Request) {
	d, ok := s.load(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	o := share.Options{Theme: s.theme}
	if t := r.URL.Query().Get("theme"); t != "" && share.ValidTheme(t) {
		o.Theme = t
	}
	var body []byte
	ctype := "image/svg+xml"
	switch r.PathValue("file") {
	case "og.svg":
		body = []byte(ogCard(d, o))
	case "poster.svg":
		body = []byte(poster(d, o))
	case "badge.svg":
		body = []byte(badge(d))
	case "og.png", "poster.png":
		svg := ogCard(d, o)
		if r.PathValue("file") == "poster.png" {
			svg = poster(d, o)
		}
		b, err := share.PNGBytes(svg)
		if err != nil {
			http.Error(w, "render failed", http.StatusInternalServerError)
			return
		}
		body, ctype = b, "image/png"
	default:
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "public, max-age=300")
	_, _ = w.Write(body)
}

func (s *shareServer) remove(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validShareID(id) {
		http.NotFound(w, r)
		return
	}
	want, err := os.ReadFile(filepath.Join(s.dir, id+".del"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	sum := sha256.Sum256([]byte(r.Header.Get(deleteTokenHeader)))
	got := []byte(hex.EncodeToString(sum[:]))
	if subtle.ConstantTimeCompare(got, bytes.TrimSpace(want)) != 1 {
		shareJSONError(w, http.StatusForbidden, "wrong delete token")
		return
	}
	if err := os.Remove(filepath.Join(s.dir, id+".json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		shareJSONError(w, http.StatusInternalServerError, "could not delete")
		return
	}
	_ = os.Remove(filepath.Join(s.dir, id+".del"))
	w.WriteHeader(http.StatusNoContent)
}

// randomToken returns n random bytes, base64url without padding.
func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// ipLimiter is a token bucket per client address.
type ipLimiter struct {
	mu    sync.Mutex
	limit rate.Limit
	burst int
	m     map[string]*rate.Limiter
}

func newIPLimiter(l rate.Limit, burst int) *ipLimiter {
	return &ipLimiter{limit: l, burst: burst, m: map[string]*rate.Limiter{}}
}

func (l *ipLimiter) allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	lim, ok := l.m[ip]
	if !ok {
		if len(l.m) > 10000 { // bound memory; buckets refill anyway
			l.m = map[string]*rate.Limiter{}
		}
		lim = rate.NewLimiter(l.limit, l.burst)
		l.m[ip] = lim
	}
	return lim.Allow()
}
