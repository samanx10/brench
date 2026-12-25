package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/config"
	"github.com/samanx10/brench/internal/flagx"
	"github.com/samanx10/brench/internal/models"
)

// Defaults for a run when neither a flag nor the config file sets a value.
const (
	defaultConcurrency     = 10
	defaultDurationSeconds = 10
	defaultMaxInFlight     = 1000
)

// usageError marks problems with what the user typed (exit code 2).
type usageError struct{ err error }

func (e usageError) Error() string { return e.err.Error() }
func (e usageError) Unwrap() error { return e.err }

func usagef(format string, args ...any) error { return usageError{fmt.Errorf(format, args...)} }

// runOptions is what the user typed on the command line for `brench run`.
type runOptions struct {
	url         string
	concurrency int
	duration    seconds
	rate        int
	method      string
	headers     headerList
	body        string
	bodyFile    string
	timeout     seconds
	warmup      seconds
	ramp        seconds
	maxInFlight int
	maxDials    int // --max-dials-per-sec; see dialRate
	executor    string
	configPath  string
	name        string

	jsonOut  string
	junitOut string
	mdOut    string
	shareDir string
	share    string // --share URL: upload to a share server

	// Load shape.
	requests int    // -n/--requests: stop after N measured requests (closed loop)
	maxRate  int    // --max-rate: closed loop throttled to N requests/s
	seed     string // --seed N: repeatable random picks per worker
	stages   string // --stages 30s:100,1m:500,30s:0

	// Request helpers.
	headerFile  string // --header-file: "Name: value" lines
	basicAuth   string // -u/--basic-auth user:password
	bearer      string // --bearer TOKEN
	contentType string // --content-type

	// TLS and connections (see transport.go).
	caCert           stringList // --cacert, repeatable
	cert, key        string     // --cert/--key client certificate
	insecure         bool       // -k/--insecure
	sni              string     // --sni NAME
	tlsMin           string     // --tls-min 1.0|1.1|1.2|1.3
	http1, http2     bool       // --http1/--http2
	proxy            string     // --proxy URL|env
	resolve          stringList // --resolve host:port:addr, repeatable
	connectTo        stringList // --connect-to host:port:host2:port2, repeatable
	connectTimeout   duration   // --connect-timeout D
	maxConns         int        // --max-conns N
	disableKeepAlive bool       // --disable-keepalive
	caPEM            string     // tls.caPem from a config file (no flag)

	// Thresholds.
	slo stringList // --slo, repeatable; joined with commas

	// Test data and response checks (runflags_data.go).
	dataFile string     // --data FILE: CSV, JSON or text rows for {{.Data.col}}
	dataMode string     // --data-mode sequential|random|unique|per-worker
	checks   stringList // --check KEY=VALUE, repeatable

	// Baseline regression (baseline.go).
	baselinePath     string // --baseline FILE: compare with a saved result
	saveBaseline     string // --save-baseline FILE: save this run as the next baseline
	failOnRegression string // --fail-on-regression 10% | p99:10%,rps:-5%

	// CI output (ci.go).
	githubSummary string // --github-summary FILE
	noCIOutput    bool   // --no-ci-output

	// More outputs.
	output  string // -o/--output FORMAT or PATH
	htmlOut string // --html PATH
	csvOut  string // --csv PATH

	allowPrivate bool
	quiet        bool
	noColor      bool
	live         bool // --live: draw the live dashboard (live.go)
	noLive       bool // --no-live: never draw it

	// Metric export (metrics_export.go).
	metrics metricsFlags

	// base, when set, is the request config built by brench curl; it takes
	// the place of a config file and flags still override it.
	base *models.TestConfig

	// set holds the canonical names of flags given explicitly (aliases resolved).
	set map[string]bool
}

// seconds is a flag value that accepts a Go duration ("10s", "1m30s") or plain
// seconds ("10"). TestConfig stores whole seconds, so fractions round up.
type seconds struct {
	n       int
	rounded bool
}

func (s *seconds) String() string { return strconv.Itoa(s.n) + "s" }

// Kind says what the flag takes, for flagx's error messages.
func (s *seconds) Kind() string { return "a duration, for example 10s, 2m or 90 (seconds)" }

func (s *seconds) Set(v string) error {
	n, rounded, err := parseSeconds(v)
	if err != nil {
		return err
	}
	s.n, s.rounded = n, rounded
	return nil
}

func parseSeconds(v string) (n int, rounded bool, err error) {
	v = strings.TrimSpace(v)
	if i, err := strconv.Atoi(v); err == nil {
		if i < 0 {
			return 0, false, fmt.Errorf("must not be negative")
		}
		return i, false, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, false, fmt.Errorf("want a duration like 10s, 2m or 90 (seconds)")
	}
	if d < 0 {
		return 0, false, fmt.Errorf("must not be negative")
	}
	secs := int(math.Ceil(d.Seconds()))
	return secs, d%time.Second != 0, nil
}

// headerList collects repeated -H "Name: value" flags.
type headerList []string

func (h *headerList) String() string { return strings.Join(*h, ", ") }

// Kind says what the flag takes, for flagx's error messages.
func (h *headerList) Kind() string { return `a header, for example -H "Authorization: Bearer $TOKEN"` }

func (h *headerList) Set(v string) error {
	name, _, ok := strings.Cut(v, ":")
	if !ok || strings.TrimSpace(name) == "" {
		return fmt.Errorf("want \"Name: value\", got %q", v)
	}
	*h = append(*h, v)
	return nil
}

// errHelp is returned when the user asked for help (-h/--help).
var errHelp = flag.ErrHelp

// parseRunArgs parses `brench run` arguments. Flags and the URL may come in any
// order ("brench https://x -c 5" and "brench -c 5 https://x" both work).
// extra names flags the calling command parses itself (vs, gate, --agents),
// so an unknown flag can be matched against them too.
func parseRunArgs(args []string, extra ...string) (runOptions, error) {
	o := runOptions{set: map[string]bool{}}
	fs, canon := newRunFlags(&o)

	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return o, errHelp
			}
			return o, usageError{flagx.Explain(err, fs, append(extra, distFlagNames...)...)}
		}
		rest := fs.Args()
		consumed := len(args) - len(rest)
		if consumed > 0 && args[consumed-1] == "--" {
			positional = append(positional, rest...)
			break
		}
		if len(rest) == 0 {
			break
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
	fs.Visit(func(f *flag.Flag) { o.set[canon[f.Name]] = true })

	switch len(positional) {
	case 0:
	case 1:
		if o.set["url"] {
			return o, usagef("URL given twice (%q and --url %q)", positional[0], o.url)
		}
		o.url = positional[0]
	default:
		return o, usagef("expected one URL, got %d arguments: %s", len(positional), strings.Join(positional, " "))
	}
	return o, nil
}

// newRunFlags defines every run flag on a new flag set, writing into o, and
// returns the canonical name of every flag name (aliases resolved).
func newRunFlags(o *runOptions) (*flag.FlagSet, map[string]string) {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}

	// canonical name for every flag name, so aliases count as their canonical flag.
	canon := map[string]string{}
	alias := func(c string, names ...string) {
		canon[c] = c
		for _, n := range names {
			canon[n] = c
		}
	}
	intVar := func(p *int, c string, names ...string) {
		for _, n := range append([]string{c}, names...) {
			fs.IntVar(p, n, *p, "")
		}
		alias(c, names...)
	}
	strVar := func(p *string, c string, names ...string) {
		for _, n := range append([]string{c}, names...) {
			fs.StringVar(p, n, *p, "")
		}
		alias(c, names...)
	}
	boolVar := func(p *bool, c string, names ...string) {
		for _, n := range append([]string{c}, names...) {
			fs.BoolVar(p, n, *p, "")
		}
		alias(c, names...)
	}
	valVar := func(v flag.Value, c string, names ...string) {
		for _, n := range append([]string{c}, names...) {
			fs.Var(v, n, "")
		}
		alias(c, names...)
	}

	// Short names, then hidden aliases kept from api-benchmark (--workers, --rps, --url).
	intVar(&o.concurrency, "concurrency", "c", "workers")
	valVar(&o.duration, "duration", "d")
	intVar(&o.rate, "rate", "r", "rps")
	strVar(&o.method, "method", "m", "X")
	valVar(&o.headers, "header", "H")
	strVar(&o.body, "body", "b")
	strVar(&o.bodyFile, "body-file")
	valVar(&o.timeout, "timeout")
	valVar(&o.warmup, "warmup")
	valVar(&o.ramp, "ramp", "ramp-up")
	intVar(&o.maxInFlight, "max-in-flight")
	intVar(&o.maxDials, "max-dials-per-sec")
	strVar(&o.executor, "executor")
	strVar(&o.configPath, "config", "f")
	strVar(&o.name, "name")
	strVar(&o.url, "url")
	strVar(&o.jsonOut, "json")
	strVar(&o.junitOut, "junit")
	strVar(&o.mdOut, "md", "markdown")
	strVar(&o.shareDir, "share-dir")
	strVar(&o.share, "share")
	intVar(&o.requests, "requests", "n")
	intVar(&o.maxRate, "max-rate")
	strVar(&o.seed, "seed")
	strVar(&o.stages, "stages")
	strVar(&o.headerFile, "header-file")
	strVar(&o.basicAuth, "basic-auth", "u", "user")
	strVar(&o.bearer, "bearer")
	strVar(&o.contentType, "content-type")
	valVar(&o.caCert, "cacert", "ca-cert")
	strVar(&o.cert, "cert")
	strVar(&o.key, "key")
	boolVar(&o.insecure, "insecure", "k")
	strVar(&o.sni, "sni")
	strVar(&o.tlsMin, "tls-min")
	boolVar(&o.http1, "http1", "http1.1")
	boolVar(&o.http2, "http2")
	strVar(&o.proxy, "proxy", "x")
	valVar(&o.resolve, "resolve")
	valVar(&o.connectTo, "connect-to")
	valVar(&o.connectTimeout, "connect-timeout")
	intVar(&o.maxConns, "max-conns")
	boolVar(&o.disableKeepAlive, "disable-keepalive", "no-keepalive")
	valVar(&o.slo, "slo")
	strVar(&o.dataFile, "data")
	strVar(&o.dataMode, "data-mode")
	valVar(&o.checks, "check")
	strVar(&o.output, "output", "o")
	strVar(&o.htmlOut, "html")
	strVar(&o.csvOut, "csv")
	strVar(&o.baselinePath, "baseline")
	strVar(&o.saveBaseline, "save-baseline")
	strVar(&o.failOnRegression, "fail-on-regression")
	strVar(&o.githubSummary, "github-summary")
	boolVar(&o.noCIOutput, "no-ci-output")
	boolVar(&o.allowPrivate, "allow-private")
	boolVar(&o.quiet, "quiet", "q")
	boolVar(&o.noColor, "no-color")
	boolVar(&o.live, "live")
	boolVar(&o.noLive, "no-live")
	strVar(&o.metrics.prometheus, "prometheus")
	boolVar(&o.metrics.public, "prometheus-public")
	valVar(&o.metrics.linger, "metrics-linger")
	strVar(&o.metrics.otlp, "otlp")
	strVar(&o.metrics.influx, "influx")
	valVar(&o.metrics.interval, "metrics-interval")
	valVar(&o.metrics.headers, "metrics-header")
	valVar(&o.metrics.labels, "metrics-label")
	strVar(&o.metrics.buckets, "metrics-buckets")
	return fs, canon
}

// runFlagNames lists every name run accepts (canonical and aliases).
func runFlagNames() []string {
	var o runOptions
	fs, _ := newRunFlags(&o)
	var out []string
	fs.VisitAll(func(f *flag.Flag) { out = append(out, f.Name) })
	return out
}

// dialRate is the engine's connection pacing for --max-dials-per-sec: not
// given = the engine default, 0 = no limit, N = N new connections per second.
func (o runOptions) dialRate() (int, error) {
	switch {
	case !o.set["max-dials-per-sec"]:
		return 0, nil
	case o.maxDials < 0:
		return 0, usagef("--max-dials-per-sec must be 0 (no limit) or a positive number of new connections per second, got %d", o.maxDials)
	case o.maxDials == 0:
		return -1, nil
	}
	return o.maxDials, nil
}

// testConfig merges the config file (if any), flags and defaults into the
// TestConfig the engine runs, plus the safety limits. Flags beat the file.
func (o runOptions) testConfig(getenv func(string) string) (models.TestConfig, models.Limits, []string, error) {
	var notes []string
	var cfg models.TestConfig
	switch {
	case o.configPath != "" && o.base != nil:
		if o.base.Protocol != "" && o.base.Protocol != models.ProtocolHTTP {
			return cfg, models.Limits{}, nil, usagef("brench %s builds the config from its flags: drop -f/--config (or use brench run -f with protocol: %s in the file)", protoCommand(o.base.Protocol), o.base.Protocol)
		}
		return cfg, models.Limits{}, nil, usagef("brench curl builds the config from the curl command: drop -f/--config")
	case o.base != nil:
		cfg = *o.base
		h := make(map[string]string, len(o.base.Headers))
		for k, v := range o.base.Headers {
			h[k] = v
		}
		cfg.Headers = h
	case o.configPath != "":
		var err error
		cfg, err = LoadConfigFileEnv(o.configPath, getenv)
		if err != nil {
			return cfg, models.Limits{}, nil, usageError{err}
		}
	}
	if err := o.checkExclusive(); err != nil {
		return cfg, models.Limits{}, nil, err
	}
	if o.url != "" {
		cfg.URL = o.url
	}
	if o.set["concurrency"] {
		if o.concurrency < 1 {
			return cfg, models.Limits{}, nil, usagef("--concurrency must be at least 1")
		}
		cfg.Workers = o.concurrency
	}
	if o.set["duration"] {
		cfg.DurationSeconds = o.duration.n
		if o.duration.rounded {
			notes = append(notes, fmt.Sprintf("duration rounded up to %ds (brench measures whole seconds)", o.duration.n))
		}
	}
	if o.set["rate"] {
		if o.rate < 0 {
			return cfg, models.Limits{}, nil, usagef("--rate must not be negative")
		}
		cfg.RequestsPerSecond = o.rate
	}
	if o.set["method"] {
		cfg.Method = strings.ToUpper(o.method)
	}
	if err := o.applyRequestHelpers(&cfg); err != nil {
		return cfg, models.Limits{}, nil, err
	}
	if len(o.headers) > 0 {
		if cfg.Headers == nil {
			cfg.Headers = map[string]string{}
		}
		for _, h := range o.headers {
			name, value, _ := strings.Cut(h, ":")
			cfg.Headers[strings.TrimSpace(name)] = strings.TrimSpace(value)
		}
	}
	if o.set["body"] && o.set["body-file"] {
		return cfg, models.Limits{}, nil, usagef("use either --body or --body-file, not both")
	}
	if o.set["body"] {
		cfg.Body = o.body
		if p, ok := strings.CutPrefix(o.body, "@"); ok && p != "" {
			// -b @file, as curl -d @file.
			data, err := os.ReadFile(p)
			if err != nil {
				return cfg, models.Limits{}, nil, usagef("read -b @%s: %v (to send a body that starts with @, use --body-file)", p, err)
			}
			cfg.Body = string(data)
		}
	}
	if o.set["body-file"] {
		data, err := os.ReadFile(o.bodyFile)
		if err != nil {
			return cfg, models.Limits{}, nil, usagef("read --body-file: %v", err)
		}
		cfg.Body = string(data)
	}
	if o.set["timeout"] {
		cfg.TimeoutSeconds = o.timeout.n
	}
	if o.set["warmup"] {
		cfg.WarmupSeconds = o.warmup.n
	}
	if o.set["ramp"] {
		cfg.RampUpSeconds = o.ramp.n
	}
	// -d shorter than a config file's ramp: the ramp covers the whole
	// (shorter) run instead of refusing it. An explicit --ramp longer than
	// -d is still an error, since both were typed for this run.
	if o.set["duration"] && !o.set["ramp"] && cfg.RampUpSeconds > cfg.DurationSeconds && cfg.DurationSeconds > 0 {
		notes = append(notes, fmt.Sprintf("ramp-up %ds from the config is longer than -d %ds: ramping over the whole %ds instead", cfg.RampUpSeconds, cfg.DurationSeconds, cfg.DurationSeconds))
		cfg.RampUpSeconds = cfg.DurationSeconds
	}
	if o.set["max-in-flight"] {
		if o.maxInFlight < 1 {
			return cfg, models.Limits{}, nil, usagef("--max-in-flight must be at least 1")
		}
		cfg.MaxInFlight = o.maxInFlight
	}
	if o.set["executor"] {
		cfg.Executor = o.executor
	}
	if o.set["max-dials-per-sec"] {
		d, err := o.dialRate()
		if err != nil {
			return cfg, models.Limits{}, nil, err
		}
		cfg.MaxDialsPerSec = d
	}
	if o.set["name"] {
		cfg.Name = o.name
	}
	n, err := o.applyLoadShape(&cfg, getenv)
	if err != nil {
		return cfg, models.Limits{}, nil, err
	}
	notes = append(notes, n...)
	if err := o.applySLO(&cfg); err != nil {
		return cfg, models.Limits{}, nil, err
	}
	if err := o.applyData(&cfg); err != nil {
		return cfg, models.Limits{}, nil, err
	}

	// Defaults.
	if cfg.Method == "" {
		cfg.Method = "GET"
	}
	if cfg.Headers == nil {
		cfg.Headers = map[string]string{}
	}
	if cfg.DurationSeconds == 0 {
		cfg.DurationSeconds = defaultDurationSeconds
	}

	limits := limitsFromEnv(getenv)
	if o.allowPrivate {
		limits.AllowPrivate = true
	}
	if cfg.TimeoutSeconds == 0 {
		cfg.TimeoutSeconds = limits.DefaultTimeoutSeconds
	}

	switch cfg.Executor {
	case "", models.ExecutorClosed, models.ExecutorConstantRate:
	default:
		return cfg, limits, nil, usagef("--executor must be %q or %q, got %q", models.ExecutorClosed, models.ExecutorConstantRate, cfg.Executor)
	}
	exec := effectiveExecutor(cfg)
	if exec == models.ExecutorConstantRate && cfg.RequestsPerSecond <= 0 {
		return cfg, limits, nil, usagef("the constant-rate executor needs a rate: add --rate N")
	}
	if cfg.Workers == 0 {
		cfg.Workers = defaultConcurrency
		// An open-model run sized by the default 10 workers would drop arrivals as
		// soon as latency x rate > 10. Unless the user chose a cap, allow plenty.
		if exec == models.ExecutorConstantRate && cfg.MaxInFlight == 0 {
			cfg.MaxInFlight = min(defaultMaxInFlight, limits.MaxWorkers)
		}
	}

	normalize(&cfg)

	hasScenario := cfg.Scenario != nil && len(cfg.Scenario.Steps) > 0
	if cfg.URL == "" && !hasScenario {
		switch cfg.Protocol {
		case models.ProtocolWebSocket:
			return cfg, limits, nil, usagef("missing URL: brench ws wss://example.com/socket --message TEXT")
		case models.ProtocolGRPC:
			return cfg, limits, nil, usagef("missing target: brench grpc HOST:PORT --method package.Service/Method")
		}
		return cfg, limits, nil, usagef("missing URL: brench run https://example.com (or -f config.yaml)")
	}
	if cfg.URL != "" && !strings.Contains(cfg.URL, "://") && cfg.Protocol != models.ProtocolGRPC {
		return cfg, limits, nil, usagef("URL %q has no scheme; try https://%s", cfg.URL, cfg.URL)
	}
	return cfg, limits, notes, nil
}

// effectiveExecutor applies the contract rule: "" means constant-rate when a
// rate is set, otherwise closed.
func effectiveExecutor(cfg models.TestConfig) string {
	if cfg.Executor != "" {
		return cfg.Executor
	}
	if cfg.RequestsPerSecond > 0 {
		return models.ExecutorConstantRate
	}
	return models.ExecutorClosed
}

// limitsFromEnv reads the same safety limits as `brench serve` (MAX_WORKERS,
// ALLOW_PRIVATE, ...) through getenv so tests do not depend on the process env.
func limitsFromEnv(getenv func(string) string) models.Limits {
	return config.LoadFromEnvFunc(getenv).Limits
}

// normalize applies the same clean-up as POST /api/tests, so a config behaves
// the same in the CLI and the web UI: methods upper-case (steps default to
// GET), step weights default to 1, and transport headers (Host,
// Content-Length, Connection) are dropped because net/http sets them.
func normalize(cfg *models.TestConfig) {
	cfg.Method = strings.ToUpper(cfg.Method)
	cfg.Headers = cleanHeaders(cfg.Headers)
	if cfg.Scenario == nil {
		return
	}
	for i := range cfg.Scenario.Steps {
		st := &cfg.Scenario.Steps[i]
		if st.Method == "" {
			st.Method = "GET"
		}
		st.Method = strings.ToUpper(st.Method)
		if st.Weight <= 0 {
			st.Weight = 1
		}
		st.Headers = cleanHeaders(st.Headers)
	}
}

func cleanHeaders(h map[string]string) map[string]string {
	out := make(map[string]string, len(h))
	for k, v := range h {
		k = strings.TrimSpace(k)
		switch strings.ToLower(k) {
		case "", "host", "content-length", "connection":
			continue
		}
		out[k] = v
	}
	return out
}
