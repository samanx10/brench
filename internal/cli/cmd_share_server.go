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
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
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

  POST   /api/share            upload a run, vs or llm JSON -> {id, url,
                               deleteToken, expiresAt}; ?expires=7d asks for
                               an earlier expiry than --max-age
  GET    /r/{id}               the HTML report with Open Graph and Twitter tags
  GET    /r/{id}/og.png        1200x630 link-preview card (also og.svg)
  GET    /r/{id}/poster.png    1080x1350 poster (also poster.svg)
  GET    /r/{id}/badge.svg     README badge (also badge.png)
  GET    /r/{id}.json          the stored (redacted) JSON
  DELETE /api/share/{id}       with header X-Delete-Token: the token from upload
  GET    /api/admin/reports    with --admin-token: paged list (?limit, ?cursor)
  DELETE /api/admin/reports/{id}  with --admin-token: delete any report
  GET    /health

Uploads are checked (size, JSON schema) and redacted again on the server: auth
and secret-looking headers, request bodies, URL credentials and secret-looking
query values, agent error strings. IDs are 128-bit random. Delete tokens are
stored only as SHA-256 hashes and compared in constant time. PNGs are cached
on disk under DIR/cache and served with an ETag.

Flags:
      --data DIR            where reports are stored (required)
      --listen ADDR         listen address (default 127.0.0.1:8090)
      --public-url URL      how users reach this server, used in returned links
                            and og:image (default http://<listen address>)
      --token T             require "Authorization: Bearer T" for uploads
                            (default $BRENCH_SHARE_TOKEN; empty = open uploads)
      --admin-token T       enable the admin API with "Authorization: Bearer T"
                            (default $BRENCH_SHARE_ADMIN_TOKEN; empty = off)
      --max-bytes N         largest upload in bytes (default 2097152, 2 MiB)
      --max-age D           delete reports this long after upload: 90d
                            (default), 12h, or 0 for never; checked every minute
      --max-reports N       keep at most N reports, evicting the oldest
                            (default 0 = no limit)
      --max-total-bytes N   keep at most N bytes of stored reports, evicting
                            the oldest (default 0 = no limit)
      --rate N              uploads per minute per client IP (default 10)
      --trusted-proxies L   comma-separated CIDRs of your reverse proxies; only
                            connections from them may set X-Forwarded-For or
                            X-Real-IP (default: none, headers ignored)
      --theme T             card and poster theme: dark (default) or light
      --quiet               no access log on stderr

Put it behind a TLS reverse proxy to expose it, and pass that proxy's address
with --trusted-proxies so the rate limit sees real client addresses.

Examples:
  brench share-server --data ./shares    local only: http://127.0.0.1:8090
  brench share-server --data ./shares --public-url https://bench.example.com \
    --token "$TOKEN" --trusted-proxies 127.0.0.1 --max-age 30d
`

const (
	deleteTokenHeader   = "X-Delete-Token"
	shareCSP            = "default-src 'none'; style-src 'unsafe-inline'; img-src 'self' data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
	defaultShareMaxBody = 2 << 20
)

var shareIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{22}$`)

func validShareID(id string) bool { return shareIDRe.MatchString(id) }

// shareServerConfig is everything brench share-server is started with.
type shareServerConfig struct {
	Dir, PublicURL, Token, AdminToken, Theme string
	MaxUpload                                int64
	PerMin                                   int
	MaxAge                                   time.Duration // 0 = keep forever
	MaxReports                               int           // 0 = no limit
	MaxTotal                                 int64         // bytes of stored JSON; 0 = no limit
	Proxies                                  []netip.Prefix
	Log                                      *slog.Logger // nil = no access log
	Now                                      func() time.Time
}

// shareServer stores shared reports in dir (layout in share_store.go).
type shareServer struct {
	dir        string
	publicURL  string // no trailing slash; "" = derive from the request
	token      string
	adminToken string
	maxBytes   int64
	theme      string
	maxAge     time.Duration
	maxReports int
	maxTotal   int64
	proxies    []netip.Prefix
	limiter    *ipLimiter
	admin      *ipLimiter
	log        *slog.Logger
	now        func() time.Time
	idx        *shareIndex
}

// durationFlag is a flag.Value for parseShareDuration.
type durationFlag struct{ d *time.Duration }

func (f durationFlag) String() string {
	if f.d == nil {
		return ""
	}
	return f.d.String()
}

func (f durationFlag) Set(s string) error {
	d, err := parseShareDuration(s)
	if err != nil {
		return err
	}
	*f.d = d
	return nil
}

func (a *App) shareServer(args []string) int {
	fs := flag.NewFlagSet("share-server", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	c := shareServerConfig{MaxAge: 90 * 24 * time.Hour}
	var listen, proxies string
	var quiet bool
	fs.StringVar(&c.Dir, "data", "", "")
	fs.StringVar(&listen, "listen", "127.0.0.1:8090", "")
	fs.StringVar(&c.PublicURL, "public-url", "", "")
	fs.StringVar(&c.Token, "token", "", "")
	fs.StringVar(&c.AdminToken, "admin-token", "", "")
	fs.StringVar(&c.Theme, "theme", "", "")
	fs.Int64Var(&c.MaxUpload, "max-bytes", defaultShareMaxBody, "")
	fs.Var(durationFlag{&c.MaxAge}, "max-age", "")
	fs.IntVar(&c.MaxReports, "max-reports", 0, "")
	fs.Int64Var(&c.MaxTotal, "max-total-bytes", 0, "")
	fs.IntVar(&c.PerMin, "rate", 10, "")
	fs.StringVar(&proxies, "trusted-proxies", "", "")
	fs.BoolVar(&quiet, "quiet", false, "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			a.showHelp(shareServerHelp)
			return ExitOK
		}
		return a.usageFail("share-server", flagx.Explain(err, fs))
	}
	if fs.NArg() > 0 {
		return a.usageFail("share-server", fmt.Errorf("unexpected argument %q", fs.Arg(0)))
	}
	if c.Dir == "" {
		return a.usageFail("share-server", errors.New("--data DIR is required (where shared reports are stored)"))
	}
	if c.Token == "" {
		c.Token = a.getenv("BRENCH_SHARE_TOKEN")
	}
	if c.AdminToken == "" {
		c.AdminToken = a.getenv("BRENCH_SHARE_ADMIN_TOKEN")
	}
	if c.AdminToken != "" && len(c.AdminToken) < 16 {
		return a.usageFail("share-server", errors.New("--admin-token must be at least 16 characters"))
	}
	if c.AdminToken != "" && c.AdminToken == c.Token {
		return a.usageFail("share-server", errors.New("--admin-token must differ from the upload --token"))
	}
	if !share.ValidTheme(c.Theme) {
		return a.usageFail("share-server", fmt.Errorf("--theme must be dark or light, got %q", c.Theme))
	}
	if c.MaxUpload < 1024 || c.MaxUpload > 64<<20 {
		return a.usageFail("share-server", errors.New("--max-bytes must be between 1024 and 67108864"))
	}
	if c.PerMin < 1 || c.PerMin > 100000 {
		return a.usageFail("share-server", errors.New("--rate must be between 1 and 100000 uploads per minute"))
	}
	if c.MaxAge != 0 && c.MaxAge < time.Minute {
		return a.usageFail("share-server", errors.New("--max-age must be at least 1m, or 0 for never"))
	}
	if c.MaxReports < 0 {
		return a.usageFail("share-server", errors.New("--max-reports must be 0 (no limit) or more"))
	}
	if c.MaxTotal < 0 || (c.MaxTotal > 0 && c.MaxTotal < c.MaxUpload) {
		return a.usageFail("share-server", errors.New("--max-total-bytes must be 0 (no limit) or at least --max-bytes"))
	}
	var err error
	if c.Proxies, err = parseTrustedProxies(proxies); err != nil {
		return a.usageFail("share-server", err)
	}
	if c.PublicURL != "" {
		u, err := checkBaseURL("--public-url", c.PublicURL)
		if err != nil {
			return a.usageFail("share-server", err)
		}
		c.PublicURL = u
	}
	if err := os.MkdirAll(c.Dir, 0o700); err != nil {
		fmt.Fprintf(a.stderr, "brench share-server: --data %s: %v\n", c.Dir, err)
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
	if c.PublicURL == "" {
		c.PublicURL = "http://" + ln.Addr().String()
	}
	if c.Token == "" {
		fmt.Fprintln(a.stderr, "note: no --token, anyone who can reach this server can upload (rate limited)")
	}
	if !quiet {
		c.Log = slog.New(slog.NewTextHandler(a.stderr, nil))
	}
	ss, err := newShareServerConfig(c)
	if err != nil {
		ln.Close()
		fmt.Fprintf(a.stderr, "brench share-server: --data %s: %v\n", c.Dir, err)
		return ExitRunFailed
	}
	removed := ss.sweep()
	sweepCtx, stopSweep := context.WithCancel(context.Background())
	defer stopSweep()
	go ss.sweepLoop(sweepCtx, time.Minute)

	srv := &http.Server{Handler: ss.handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 120 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	keep := "forever"
	if c.MaxAge > 0 {
		keep = c.MaxAge.String()
	}
	fmt.Fprintf(a.stderr, "brench %s share server on %s, links as %s/r/<id>, data in %s (%d reports, %d expired removed, max age %s)  (Ctrl-C to stop)\n",
		a.build.Version, ln.Addr(), c.PublicURL, c.Dir, ss.count(), removed, keep)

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

// newShareServer is the test-friendly constructor with default retention
// (none) and no proxies; it panics if dir cannot be indexed.
func newShareServer(dir, publicURL, token string, maxBytes int64, perMin int, theme string) *shareServer {
	s, err := newShareServerConfig(shareServerConfig{Dir: dir, PublicURL: publicURL, Token: token, MaxUpload: maxBytes, PerMin: perMin, Theme: theme})
	if err != nil {
		panic(err)
	}
	return s
}

func newShareServerConfig(c shareServerConfig) (*shareServer, error) {
	if c.Now == nil {
		c.Now = time.Now
	}
	s := &shareServer{
		dir: c.Dir, publicURL: c.PublicURL, token: c.Token, adminToken: c.AdminToken,
		maxBytes: c.MaxUpload, theme: c.Theme, maxAge: c.MaxAge, maxReports: c.MaxReports,
		maxTotal: c.MaxTotal, proxies: c.Proxies, log: c.Log, now: c.Now,
		limiter: newIPLimiter(rate.Limit(float64(c.PerMin)/60), c.PerMin),
		admin:   newIPLimiter(rate.Limit(1), 60),
	}
	if err := s.loadIndex(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *shareServer) count() int {
	s.idx.mu.Lock()
	defer s.idx.mu.Unlock()
	return len(s.idx.m)
}

func (s *shareServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/share", s.upload)
	mux.HandleFunc("DELETE /api/share/{id}", s.remove)
	mux.HandleFunc("GET /api/admin/reports", s.adminList)
	mux.HandleFunc("DELETE /api/admin/reports/{id}", s.adminDelete)
	mux.HandleFunc("GET /r/{id}", s.page)
	mux.HandleFunc("GET /r/{id}/{file}", s.asset)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"ok","service":"brench-share"}`)
	})
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		_, _ = io.WriteString(w, faviconSVG)
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "brench share server. Upload with: brench share result.json --server <this URL>\n")
	})
	return s.accessLog(securityHeaders(mux))
}

// statusWriter records the status code for the access log.
type statusWriter struct {
	http.ResponseWriter
	status int
	n      int64
}

func (w *statusWriter) WriteHeader(c int) {
	if w.status == 0 {
		w.status = c
	}
	w.ResponseWriter.WriteHeader(c)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(b)
	w.n += int64(n)
	return n, err
}

// logPathRe matches report ids in paths: ids are capabilities (anyone with
// one can read the report), so they never reach the log.
var logPathRe = regexp.MustCompile(`[A-Za-z0-9_-]{22}`)

func (s *shareServer) accessLog(h http.Handler) http.Handler {
	if s.log == nil {
		return h
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		h.ServeHTTP(sw, r)
		s.log.Info("http", "method", r.Method, "path", logPathRe.ReplaceAllString(r.URL.Path, "{id}"),
			"status", sw.status, "bytes", sw.n, "ms", time.Since(start).Milliseconds(), "client", s.clientIP(r))
	})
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

// uploadExpiry is the expiry an upload gets: ?expires=D if given, never
// past --max-age. Zero means never.
func (s *shareServer) uploadExpiry(r *http.Request, now time.Time) (time.Time, error) {
	var want time.Duration
	if v := r.URL.Query().Get("expires"); v != "" {
		d, err := parseShareDuration(v)
		if err != nil {
			return time.Time{}, err
		}
		if d != 0 && d < time.Minute {
			return time.Time{}, errExpiryTooShort
		}
		want = d
	}
	if s.maxAge > 0 && (want == 0 || want > s.maxAge) {
		want = s.maxAge
	}
	if want == 0 {
		return time.Time{}, nil
	}
	return now.Add(want), nil
}

func (s *shareServer) upload(w http.ResponseWriter, r *http.Request) {
	// Every attempt counts, so the limit also slows down token guessing.
	if !s.limiter.allow(s.clientIP(r)) {
		w.Header().Set("Retry-After", "60")
		shareJSONError(w, http.StatusTooManyRequests, "too many uploads from this address; try again in a minute")
		return
	}
	if s.token != "" && !bearerOK(r, s.token) {
		shareJSONError(w, http.StatusUnauthorized, "upload token missing or wrong (Authorization: Bearer <token>)")
		return
	}
	if ct := r.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(ct, "application/json") {
		shareJSONError(w, http.StatusUnsupportedMediaType, "send application/json")
		return
	}
	now := s.now().UTC()
	expires, err := s.uploadExpiry(r, now)
	if err != nil {
		shareJSONError(w, http.StatusBadRequest, "expires: "+err.Error())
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
	m := &shareMeta{ID: id, Kind: string(doc.Kind), Created: now, Expires: expires, Size: int64(stored.Len())}
	sum := sha256.Sum256([]byte(del))
	fail := func(err error) {
		s.removeReport(id)
		slog.Error("share: store", "err", err)
		shareJSONError(w, http.StatusInternalServerError, "could not store")
	}
	if err := writeFileAtomic(filepath.Join(s.dir, id+".del"), []byte(hex.EncodeToString(sum[:]))); err != nil {
		fail(err)
		return
	}
	if err := s.writeMeta(m); err != nil {
		fail(err)
		return
	}
	if err := writeFileAtomic(filepath.Join(s.dir, id+".json"), stored.Bytes()); err != nil {
		fail(err)
		return
	}
	s.add(m)
	resp := shareResponse{ID: id, URL: s.base(r) + "/r/" + id, DeleteToken: del}
	if !expires.IsZero() {
		resp.ExpiresAt = expires.Format(time.RFC3339)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(resp)
}

// bearerOK compares "Authorization: Bearer <want>" in constant time.
func bearerOK(r *http.Request, want string) bool {
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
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
		if d.Comparison.A.Target == "" || d.Comparison.B.Target == "" {
			return errors.New("comparison: a.target and b.target are required")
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

func (s *shareServer) load(id string) (share.Doc, *shareMeta, bool) {
	m, ok := s.live(id)
	if !ok {
		return share.Doc{}, nil, false
	}
	data, err := os.ReadFile(filepath.Join(s.dir, id+".json"))
	if err != nil {
		return share.Doc{}, nil, false
	}
	d, err := share.Decode(data)
	if err != nil {
		return share.Doc{}, nil, false
	}
	return d, m, true
}

func (s *shareServer) page(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if raw, ok := strings.CutSuffix(id, ".json"); ok {
		d, _, ok := s.load(raw)
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, max-age=300")
		_ = writeJSONDoc(w, d)
		return
	}
	d, _, ok := s.load(id)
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

// assetETag names one rendering of one report. Stored reports never change,
// so id, image, theme and renderer version identify the bytes.
func assetETag(m *shareMeta, file, theme string) string {
	h := sha256.Sum256([]byte(m.ID + "\x00" + file + "\x00" + theme + "\x00" + share.RendererVersion + "\x00" + m.Created.Format(time.RFC3339Nano)))
	return `"r` + share.RendererVersion + "-" + hex.EncodeToString(h[:9]) + `"`
}

// etagMatch implements If-None-Match (weak comparison, as RFC 9110 says).
func etagMatch(header, etag string) bool {
	for _, t := range strings.Split(header, ",") {
		t = strings.TrimPrefix(strings.TrimSpace(t), "W/")
		if t == "*" || t == etag {
			return true
		}
	}
	return false
}

func (s *shareServer) asset(w http.ResponseWriter, r *http.Request) {
	id, file := r.PathValue("id"), r.PathValue("file")
	image, ext, _ := strings.Cut(file, ".")
	switch image {
	case "og", "poster", "badge":
	default:
		http.NotFound(w, r)
		return
	}
	if ext != "svg" && ext != "png" {
		http.NotFound(w, r)
		return
	}
	m, ok := s.live(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	theme := "dark"
	if strings.EqualFold(s.theme, "light") {
		theme = "light"
	}
	if t := r.URL.Query().Get("theme"); t != "" && share.ValidTheme(t) {
		theme = strings.ToLower(t)
	}
	if image == "badge" {
		theme = "-" // badges have one look
	}
	etag := assetETag(m, file, theme)
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "public, max-age=300")
	if inm := r.Header.Get("If-None-Match"); inm != "" && etagMatch(inm, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	render := func() (share.Doc, bool) {
		d, _, ok := s.load(id)
		if !ok {
			http.NotFound(w, r)
		}
		return d, ok
	}
	o := share.Options{Theme: theme}
	if ext == "svg" {
		d, ok := render()
		if !ok {
			return
		}
		var body string
		switch image {
		case "og":
			body = ogCard(d, o)
		case "poster":
			body = poster(d, o)
		default:
			body = badge(d)
		}
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = io.WriteString(w, body)
		return
	}
	var missing bool
	body, hit, err := s.cachedPNG(id, image, theme, func() ([]byte, error) {
		d, ok := render()
		if !ok {
			missing = true
			return nil, errors.New("gone")
		}
		switch image {
		case "og":
			return share.PNGBytes(ogCard(d, o))
		case "poster":
			return share.PNGBytes(poster(d, o))
		}
		return badgePNG(d)
	})
	if missing {
		return
	}
	if err != nil {
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	if hit {
		w.Header().Set("X-Cache", "hit")
	} else {
		w.Header().Set("X-Cache", "miss")
	}
	_, _ = w.Write(body)
}

func (s *shareServer) remove(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validShareID(id) {
		http.NotFound(w, r)
		return
	}
	if _, ok := s.live(id); !ok {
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
	s.removeReport(id)
	w.WriteHeader(http.StatusNoContent)
}

// --- admin API ---

// adminReport is one row of GET /api/admin/reports. No delete-token hash,
// no report content.
type adminReport struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Created string `json:"created"`
	Size    int64  `json:"size"`
	Expires string `json:"expires,omitempty"`
	URL     string `json:"url"`
}

type adminList struct {
	Reports    []adminReport `json:"reports"`
	Total      int           `json:"total"`
	TotalBytes int64         `json:"totalBytes"`
	Next       string        `json:"next,omitempty"`
}

// adminAuth checks the admin token. Without --admin-token the admin API
// does not exist (404). Every attempt is rate limited per client.
func (s *shareServer) adminAuth(w http.ResponseWriter, r *http.Request) bool {
	if s.adminToken == "" {
		http.NotFound(w, r)
		return false
	}
	if !s.admin.allow(s.clientIP(r)) {
		w.Header().Set("Retry-After", "60")
		shareJSONError(w, http.StatusTooManyRequests, "too many admin requests from this address")
		return false
	}
	if !bearerOK(r, s.adminToken) {
		shareJSONError(w, http.StatusUnauthorized, "admin token missing or wrong (Authorization: Bearer <admin token>)")
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	return true
}

func (s *shareServer) adminList(w http.ResponseWriter, r *http.Request) {
	if !s.adminAuth(w, r) {
		return
	}
	q := r.URL.Query()
	limit := 50
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			shareJSONError(w, http.StatusBadRequest, "limit must be 1 to 500")
			return
		}
		limit = n
	}
	off := 0
	if v := q.Get("cursor"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			shareJSONError(w, http.StatusBadRequest, "bad cursor")
			return
		}
		off = n
	}
	s.sweep()
	s.idx.mu.Lock()
	all := s.sortedLocked()
	total := s.idx.total
	s.idx.mu.Unlock()
	out := adminList{Reports: []adminReport{}, Total: len(all), TotalBytes: total}
	base := s.base(r)
	for i := off; i < len(all) && i < off+limit; i++ {
		m := all[i]
		row := adminReport{ID: m.ID, Kind: m.Kind, Created: m.Created.UTC().Format(time.RFC3339), Size: m.Size, URL: base + "/r/" + m.ID}
		if exp := s.expiry(m); !exp.IsZero() {
			row.Expires = exp.UTC().Format(time.RFC3339)
		}
		out.Reports = append(out.Reports, row)
	}
	if off+limit < len(all) {
		out.Next = strconv.Itoa(off + limit)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func (s *shareServer) adminDelete(w http.ResponseWriter, r *http.Request) {
	if !s.adminAuth(w, r) {
		return
	}
	id := r.PathValue("id")
	if _, ok := s.live(id); !ok {
		http.NotFound(w, r)
		return
	}
	s.removeReport(id)
	if s.log != nil {
		s.log.Info("share: admin delete", "client", s.clientIP(r))
	}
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

// maxLimiterKeys bounds the buckets an ipLimiter keeps.
const maxLimiterKeys = 10000

// allow takes a token from ip's bucket. IPv6 clients are keyed by their /64
// (one host usually owns the whole /64, so per-address buckets let it rotate
// addresses past the limit). When the table is full, buckets that have
// refilled are dropped (a new bucket is the same); if every bucket is still
// in use, new addresses are refused rather than everyone being reset.
func (l *ipLimiter) allow(ip string) bool {
	key := limiterKey(ip)
	l.mu.Lock()
	defer l.mu.Unlock()
	lim, ok := l.m[key]
	if !ok {
		if len(l.m) >= maxLimiterKeys {
			for k, b := range l.m {
				if b.Tokens() >= float64(l.burst) {
					delete(l.m, k)
				}
			}
			if len(l.m) >= maxLimiterKeys {
				return false
			}
		}
		lim = rate.NewLimiter(l.limit, l.burst)
		l.m[key] = lim
	}
	return lim.Allow()
}

func limiterKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	a = a.Unmap()
	if a.Is4() {
		return a.String()
	}
	p, err := a.Prefix(64)
	if err != nil {
		return ip
	}
	return p.String()
}
