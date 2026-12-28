// Package brenchtest load-tests HTTP handlers and services inside go test.
//
//	func TestItemsLatency(t *testing.T) {
//		res := brenchtest.Run(t, api.Handler(), brenchtest.Path("/items"), brenchtest.Rate(500))
//		brenchtest.AssertP99Below(t, res, 20*time.Millisecond)
//		brenchtest.AssertNoErrors(t, res)
//	}
//
// Run starts an httptest server for an http.Handler (or takes a URL or an
// *httptest.Server), sends the load with the brench engine and returns a
// *bench.Result. The assertions fail the test with the numbers that matter
// and a hint, for example:
//
//	brench: p99 is 61.2ms, want below 20ms
//	  run:     1500 requests in 3s, 500.0 req/s, open loop at 500 req/s (queueing counted), 0 errors
//	  latency: p50 1.2ms  p90 4.1ms  p99 61.2ms  p99.9 80.4ms  max 95.1ms
//	  hint: built with -race, which slows Go code several times over: use a looser limit when brenchtest.RaceEnabled
//
// With go test -short a run lasts at most 1s (SkipInShort skips it instead,
// FullInShort keeps its length). Set BRENCH_REPORT_DIR to a directory to keep
// the full JSON report (brench run -o json) of every failing test.
//
// The default run is 2s of closed-loop load from 10 workers. For a latency
// objective prefer Rate: an open loop counts queueing in the handler, a
// closed loop slows down with it and hides it.
package brenchtest

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/bench"
)

// Defaults for a run started by brenchtest.
const (
	// DefaultDuration is a test run's length when neither Duration nor
	// Requests is given.
	DefaultDuration = 2 * time.Second
	// ShortDuration is the longest a run lasts under go test -short.
	ShortDuration = time.Second
	// DefaultRounds and DefaultRound shape Compare.
	DefaultRounds = 6
	DefaultRound  = time.Second
	// ShortRounds is Compare's round count under go test -short.
	ShortRounds = 4
)

// ReportDirEnv names the environment variable that, when set to a
// directory, makes a failing test write each run's JSON report there.
const ReportDirEnv = "BRENCH_REPORT_DIR"

// Option configures a Run or a Compare.
type Option func(*config)

type config struct {
	opts         bench.Options
	path         string
	tls          bool
	skipShort    bool
	fullShort    bool
	allowPrivate bool
	rounds       int
	round        time.Duration
	labelA       string
	labelB       string
}

// Rate sends an open-loop load of n requests per second.
func Rate(n int) Option { return func(c *config) { c.opts.Rate = n } }

// Concurrency sets the closed-loop worker count (with Rate: the cap on
// requests in flight).
func Concurrency(n int) Option { return func(c *config) { c.opts.Concurrency = n } }

// Duration sets the measured window (whole seconds, rounded up).
func Duration(d time.Duration) Option { return func(c *config) { c.opts.Duration = d } }

// Requests ends the run after n measured requests.
func Requests(n int64) Option { return func(c *config) { c.opts.Requests = n } }

// Warmup sends load first and leaves it out of every number.
func Warmup(d time.Duration) Option { return func(c *config) { c.opts.Warmup = d } }

// Timeout bounds each request.
func Timeout(d time.Duration) Option { return func(c *config) { c.opts.Timeout = d } }

// Method sets the HTTP method (default GET).
func Method(m string) Option { return func(c *config) { c.opts.Method = m } }

// Header adds a request header.
func Header(name, value string) Option {
	return func(c *config) {
		if c.opts.Headers == nil {
			c.opts.Headers = map[string]string{}
		}
		c.opts.Headers[name] = value
	}
}

// Body sets the request body.
func Body(s string) Option { return func(c *config) { c.opts.Body = s } }

// Path is appended to the target's URL, for example "/items?limit=10".
func Path(p string) Option { return func(c *config) { c.path = p } }

// Check adds response checks in brench run --check form: "status=200",
// "contains=ok", "json=data.id", "max-ms=50".
func Check(specs ...string) Option {
	return func(c *config) { c.opts.Checks = append(c.opts.Checks, specs...) }
}

// SLO evaluates an SLO with the run; read it in Result.SLO, or use
// RequireSLO / AssertSLO to evaluate one after the run.
func SLO(spec string) Option { return func(c *config) { c.opts.SLO = spec } }

// TLS serves an http.Handler target over HTTPS (httptest.NewTLSServer) and
// trusts its certificate. It has no effect on a URL target.
func TLS() Option { return func(c *config) { c.tls = true } }

// AllowPrivate lets a URL target be a private address (10.x, 192.168.x,
// a name that resolves to one). Loopback URLs (127.0.0.1, ::1, localhost)
// and servers brenchtest starts are allowed without it.
func AllowPrivate() Option { return func(c *config) { c.allowPrivate = true } }

// SkipInShort skips the test under go test -short instead of running a
// shorter load.
func SkipInShort() Option { return func(c *config) { c.skipShort = true } }

// FullInShort runs the full load even under go test -short.
func FullInShort() Option { return func(c *config) { c.fullShort = true } }

// Rounds sets Compare's rounds per side.
func Rounds(n int) Option { return func(c *config) { c.rounds = n } }

// Round sets how long each Compare round runs.
func Round(d time.Duration) Option { return func(c *config) { c.round = d } }

// Labels names Compare's two sides in its verdict.
func Labels(a, b string) Option { return func(c *config) { c.labelA, c.labelB = a, b } }

// Steps make the run a scenario (bench.Options.Steps). A step URL that
// starts with / is a path on the target; an empty one is the target's URL
// (with Path).
func Steps(steps ...bench.Step) Option {
	return func(c *config) { c.opts.Steps = append(c.opts.Steps, steps...) }
}

// Sequence runs every step in order on each iteration (login, then the
// calls that use its token) instead of picking one by weight.
func Sequence() Option { return func(c *config) { c.opts.Sequence = true } }

// With edits the bench.Options directly, for settings without an Option.
func With(f func(*bench.Options)) Option { return func(c *config) { f(&c.opts) } }

func newConfig(opts []Option) *config {
	c := &config{}
	for _, o := range opts {
		if o != nil {
			o(c)
		}
	}
	return c
}

// shorten applies go test -short to a run's options and says what changed.
func (c *config) shorten() string {
	o := &c.opts
	changed := false
	if o.Duration == 0 && o.Requests == 0 {
		o.Duration = DefaultDuration
	}
	if o.Duration > ShortDuration || (o.Duration == 0 && o.Rate == 0) {
		o.Duration = ShortDuration
		changed = true
	}
	if o.Warmup > 0 {
		o.Warmup = 0
		changed = true
	}
	if o.Requests > 0 && o.Rate > 0 && o.Requests > int64(o.Rate) {
		o.Requests = int64(o.Rate)
		o.Duration = 0
		changed = true
	}
	if !changed {
		return ""
	}
	return "brenchtest: -short: the run lasts at most 1s with no warmup (FullInShort keeps the full run, SkipInShort skips it)"
}

// target resolves what to send load to. It starts an httptest server for a
// handler and closes it when the test ends.
func (c *config) target(t testing.TB, target any) string {
	t.Helper()
	var base string
	switch v := target.(type) {
	case nil:
		t.Fatalf("brenchtest: the target is nil: pass a URL string, an http.Handler or an *httptest.Server")
	case string:
		base = v
		if c.allowPrivate || isLoopbackURL(v) {
			c.opts.AllowPrivate = true
		}
	case *httptest.Server:
		base = v.URL
		c.opts.AllowPrivate = true
		c.trust(v)
	case http.Handler:
		var srv *httptest.Server
		if c.tls {
			srv = httptest.NewTLSServer(v)
		} else {
			srv = httptest.NewServer(v)
		}
		t.Cleanup(srv.Close)
		base = srv.URL
		c.opts.AllowPrivate = true
		c.trust(srv)
	default:
		t.Fatalf("brenchtest: cannot load-test a %T: pass a URL string, an http.Handler or an *httptest.Server", target)
	}
	if len(c.opts.Steps) > 0 {
		steps := make([]bench.Step, len(c.opts.Steps))
		copy(steps, c.opts.Steps)
		for i := range steps {
			if strings.HasPrefix(steps[i].URL, "/") {
				steps[i].URL = strings.TrimSuffix(base, "/") + steps[i].URL
			}
		}
		c.opts.Steps = steps
	}
	return joinPath(base, c.path)
}

// trust adds a TLS test server's certificate to the run's roots.
func (c *config) trust(srv *httptest.Server) {
	cert := srv.Certificate()
	if cert == nil || c.opts.TLSConfig != nil {
		return
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	c.opts.TLSConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
}

func joinPath(base, p string) string {
	if p == "" {
		return base
	}
	if !strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "?") {
		p = "/" + p
	}
	return strings.TrimSuffix(base, "/") + p
}

func isLoopbackURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// Run load-tests target and returns the result. target is a URL string, an
// http.Handler (served by an httptest server for the test) or an
// *httptest.Server. Run fails the test at once when the run cannot start
// or fails; a run that is slow or has errors is returned for the
// assertions to judge.
func Run(t testing.TB, target any, opts ...Option) *bench.Result {
	t.Helper()
	c := newConfig(opts)
	if testing.Short() {
		if c.skipShort {
			t.Skip("brenchtest: load test skipped with -short")
		}
		if !c.fullShort {
			if note := c.shorten(); note != "" {
				t.Log(note)
			}
		}
	}
	if c.opts.Duration == 0 && c.opts.Requests == 0 {
		c.opts.Duration = DefaultDuration
	}
	c.opts.URL = c.target(t, target)
	if c.opts.Name == "" {
		c.opts.Name = t.Name()
	}
	res, err := bench.Run(testContext(t), c.opts)
	if res != nil {
		keepReport(t, res)
	}
	if err != nil {
		t.Fatalf("brenchtest: %v", err)
	}
	return res
}

// RunFile runs a brench config file (bench.LoadFile) and returns the
// result, like Run: fo picks an environment, an env file or one benchmark
// of a project file, and opts override the file as brench run flags do
// (Rate, Duration, Header, Check, SLO, Steps, ...; Path and TLS do not
// apply). As with brench run -f, a loopback or private target needs
// allowPrivate: true in the file or the AllowPrivate option. Under go test
// -short the run lasts at most 1s with no warmup, as with Run.
func RunFile(t testing.TB, path string, fo bench.FileOptions, opts ...Option) *bench.Result {
	t.Helper()
	short := testing.Short() && !newConfig(opts).fullShort
	if testing.Short() && newConfig(opts).skipShort {
		t.Skip("brenchtest: load test skipped with -short")
	}
	if short {
		fo.NoWarmup = true
	}
	o, err := bench.LoadFile(path, fo)
	if err != nil {
		t.Fatalf("brenchtest: %v", err)
	}
	c := &config{opts: o}
	for _, f := range opts {
		if f != nil {
			f(c)
		}
	}
	if short {
		t.Log(c.shortenFile())
	}
	if c.allowPrivate {
		c.opts.AllowPrivate = true
	}
	if c.opts.Name == "" {
		c.opts.Name = t.Name()
	}
	res, err := bench.Run(testContext(t), c.opts)
	if res != nil {
		keepReport(t, res)
	}
	if err != nil {
		t.Fatalf("brenchtest: %v", err)
	}
	return res
}

// shortenFile is shorten for a config file run, whose own duration is not
// known here: it sets one as -d would (the warmup is dropped by
// FileOptions.NoWarmup).
func (c *config) shortenFile() string {
	o := &c.opts
	switch {
	case o.Requests > 0 && o.Rate > 0:
		if o.Requests > int64(o.Rate) {
			o.Requests = int64(o.Rate)
			o.Duration = 0
		}
	case o.Requests > 0:
		// the count ends it; the file's rate (if any) sets how fast
	case o.Duration == 0 || o.Duration > ShortDuration:
		o.Duration = ShortDuration
	}
	o.Warmup = 0
	return "brenchtest: -short: the run lasts at most 1s with no warmup (FullInShort keeps the full run, SkipInShort skips it)"
}

// Compare runs an interleaved A/B comparison between a and b (each a URL,
// an http.Handler or an *httptest.Server) and returns its verdict. A is the
// baseline, B the candidate. Defaults: DefaultRounds rounds of DefaultRound
// per side (ShortRounds under -short).
func Compare(t testing.TB, a, b any, opts ...Option) *bench.Comparison {
	t.Helper()
	c := newConfig(opts)
	if testing.Short() && c.skipShort {
		t.Skip("brenchtest: comparison skipped with -short")
	}
	co := bench.CompareOptions{
		LabelA: c.labelA, LabelB: c.labelB,
		Rounds: c.rounds, Round: c.round,
	}
	if co.Rounds == 0 {
		co.Rounds = DefaultRounds
	}
	if co.Round == 0 {
		co.Round = DefaultRound
	}
	if testing.Short() && !c.fullShort {
		co.Rounds = min(co.Rounds, ShortRounds)
		co.Round = min(co.Round, ShortDuration)
		c.opts.Warmup = 0
	}
	ca := *c
	co.A = ca.target(t, a)
	cb := *c
	co.B = cb.target(t, b)
	co.Load = c.opts
	co.Load.AllowPrivate = ca.opts.AllowPrivate && cb.opts.AllowPrivate
	if co.Load.TLSConfig == nil {
		co.Load.TLSConfig = mergeTLS(ca.opts.TLSConfig, cb.opts.TLSConfig)
	}
	if co.Load.Name == "" {
		co.Load.Name = t.Name()
	}
	cmp, err := bench.Compare(testContext(t), co)
	if err != nil {
		t.Fatalf("brenchtest: %v", err)
	}
	return cmp
}

// mergeTLS picks the TLS config of a side that is a TLS test server.
// httptest serves every TLS server with the same built-in certificate, so
// one side's roots trust both.
func mergeTLS(a, b *tls.Config) *tls.Config {
	if a != nil {
		return a
	}
	return b
}

// testContext ends with the test binary's -timeout deadline, a little
// before it, so a hung run fails the test with its numbers instead of a
// goroutine dump.
func testContext(t testing.TB) context.Context {
	ctx := context.Background()
	if d, ok := t.(interface{ Deadline() (time.Time, bool) }); ok {
		if dl, ok := d.Deadline(); ok {
			grace := time.Until(dl) / 20
			c, cancel := context.WithDeadline(ctx, dl.Add(-min(grace, 5*time.Second)))
			t.Cleanup(cancel)
			return c
		}
	}
	return ctx
}

// keepReport writes res's JSON report to $BRENCH_REPORT_DIR when the test
// has failed by the time it ends.
func keepReport(t testing.TB, res *bench.Result) {
	dir := os.Getenv(ReportDirEnv)
	if dir == "" {
		return
	}
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		if abs, err := filepath.Abs(dir); err == nil {
			dir = abs
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Logf("brenchtest: %s: %v", ReportDirEnv, err)
			return
		}
		f, err := os.CreateTemp(dir, reportName(t.Name())+"-*.json")
		if err != nil {
			t.Logf("brenchtest: %s: %v", ReportDirEnv, err)
			return
		}
		werr := res.WriteJSON(f)
		cerr := f.Close()
		if werr != nil || cerr != nil {
			t.Logf("brenchtest: writing %s: %v", f.Name(), firstErr(werr, cerr))
			return
		}
		t.Logf("brenchtest: report written to %s (summary: brench report %s; HTML: add --html report.html)", f.Name(), f.Name())
	})
}

func firstErr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

// reportName makes a test name safe as a file name.
func reportName(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "brench"
	}
	return b.String()
}
