package cli

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"math"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/insights"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/protowords"
	"github.com/samanx10/brench/internal/slo"
	"github.com/samanx10/brench/internal/textenc"
)

// Run flags added for request helpers, load shape, TLS, connections and
// thresholds. They are parsed by parseRunArgs with every other run flag.

// stringList collects a repeatable flag.
type stringList []string

func (l *stringList) String() string { return strings.Join(*l, ",") }
func (l *stringList) Set(v string) error {
	*l = append(*l, v)
	return nil
}

// duration is a flag that takes a Go duration ("500ms", "3s") or plain
// seconds ("3").
type duration struct{ d time.Duration }

func (d *duration) String() string { return d.d.String() }

// Kind says what the flag takes, for flagx's error messages.
func (d *duration) Kind() string { return "a duration, for example 500ms, 3s or 5 (seconds)" }

func (d *duration) Set(v string) error {
	v = strings.TrimSpace(v)
	if f, err := strconv.ParseFloat(v, 64); err == nil {
		if f < 0 {
			return fmt.Errorf("must not be negative")
		}
		d.d = time.Duration(f * float64(time.Second))
		return nil
	}
	x, err := time.ParseDuration(v)
	if err != nil {
		return fmt.Errorf("want a duration like 500ms, 3s or 5 (seconds)")
	}
	if x < 0 {
		return fmt.Errorf("must not be negative")
	}
	d.d = x
	return nil
}

// applyRequestHelpers applies --header-file, --basic-auth, --bearer and
// --content-type. -H (applied after) beats the header file; an explicit
// Authorization or Content-Type in -H together with the helper is refused.
func (o runOptions) applyRequestHelpers(cfg *models.TestConfig) error {
	if !o.set["header-file"] && !o.set["basic-auth"] && !o.set["bearer"] && !o.set["content-type"] {
		return nil
	}
	if cfg.Headers == nil {
		cfg.Headers = map[string]string{}
	} else {
		h := make(map[string]string, len(cfg.Headers))
		for k, v := range cfg.Headers {
			h[k] = v
		}
		cfg.Headers = h
	}
	if o.set["header-file"] {
		data, err := readInputFile(o.headerFile)
		if err != nil {
			return usagef("read --header-file: %v", err)
		}
		// a byte order mark (Notepad, PowerShell 5.1) would become part of
		// the first header's name: "\ufeffAuthorization" is neither sent as
		// Authorization nor redacted as one
		sc := bufio.NewScanner(bytes.NewReader(textenc.Decode(data)))
		line := 0
		for sc.Scan() {
			line++
			t := strings.TrimSpace(sc.Text())
			if t == "" || strings.HasPrefix(t, "#") {
				continue
			}
			name, value, ok := strings.Cut(t, ":")
			if !ok || strings.TrimSpace(name) == "" {
				return usagef("--header-file %s line %d: want \"Name: value\", got %q", o.headerFile, line, t)
			}
			cfg.Headers[strings.TrimSpace(name)] = strings.TrimSpace(value)
		}
	}
	inH := func(name string) bool {
		for _, h := range o.headers {
			n, _, _ := strings.Cut(h, ":")
			if strings.EqualFold(strings.TrimSpace(n), name) {
				return true
			}
		}
		return false
	}
	setHeader := func(name, value string) {
		for k := range cfg.Headers {
			if strings.EqualFold(k, name) {
				delete(cfg.Headers, k)
			}
		}
		cfg.Headers[name] = value
	}
	if o.set["basic-auth"] && o.set["bearer"] {
		return usagef("use either --basic-auth or --bearer, not both (each sets the Authorization header)")
	}
	if (o.set["basic-auth"] || o.set["bearer"]) && inH("Authorization") {
		return usagef("-H Authorization and --basic-auth/--bearer both set the Authorization header: keep one")
	}
	if o.set["basic-auth"] {
		if !strings.Contains(o.basicAuth, ":") {
			return usagef("--basic-auth wants user:password, got %q (an empty password is user:)", redactUser(o.basicAuth))
		}
		setHeader("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(o.basicAuth)))
	}
	if o.set["bearer"] {
		t := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(o.bearer), "Bearer "))
		if t == "" {
			return usagef("--bearer needs a token, for example --bearer \"$TOKEN\"")
		}
		setHeader("Authorization", "Bearer "+t)
	}
	if o.set["content-type"] {
		if inH("Content-Type") {
			return usagef("-H Content-Type and --content-type both set the Content-Type header: keep one")
		}
		if strings.TrimSpace(o.contentType) == "" {
			return usagef("--content-type needs a value, for example --content-type application/json")
		}
		setHeader("Content-Type", strings.TrimSpace(o.contentType))
	}
	return nil
}

func redactUser(s string) string {
	if s == "" {
		return ""
	}
	return s[:1] + "…"
}

// checkExclusive rejects flags that contradict each other.
func (o runOptions) checkExclusive() error {
	switch {
	case o.live && o.noLive:
		return usagef("--live and --no-live: pick one")
	case o.quiet && o.live:
		return usagef("--quiet prints one line at the end, --live draws a dashboard: pick one")
	case o.set["timeout"] && o.timeout.n < 1:
		return usagef("--timeout must be at least 1s (whole seconds, up to 60s)")
	}
	return nil
}

// applyLoadShape applies -n/--requests, --max-rate and --seed checks.
func (o runOptions) applyLoadShape(cfg *models.TestConfig, getenv func(string) string) ([]string, error) {
	var notes []string
	if err := o.applyStages(cfg); err != nil {
		return nil, err
	}
	if o.set["max-rate"] {
		switch {
		case o.maxRate < 1:
			return nil, usagef("--max-rate must be at least 1 request per second")
		case o.set["rate"]:
			return nil, usagef("--rate and --max-rate: pick one (--rate sends on a fixed schedule and counts queueing; --max-rate caps a closed loop)")
		case o.set["executor"] && o.executor != models.ExecutorClosed:
			return nil, usagef("--max-rate caps the closed executor: drop --executor %s (or use --rate for constant-rate)", o.executor)
		}
		cfg.Executor = models.ExecutorClosed
		cfg.RequestsPerSecond = o.maxRate
	}
	if o.set["seed"] {
		if _, err := strconv.ParseUint(o.seed, 10, 64); err != nil {
			return nil, usagef("--seed must be a whole number from 0 to 18446744073709551615, got %q", o.seed)
		}
	}
	if err := o.applyArrival(cfg); err != nil {
		return nil, err
	}
	if !o.set["requests"] {
		return notes, nil
	}
	if o.requests < 1 {
		return nil, usagef("-n/--requests must be at least 1")
	}
	if cfg.Protocol == models.ProtocolWebSocket && cfg.WebSocket != nil && cfg.WebSocket.Mode == models.WSModeSubscribe {
		return nil, usagef("-n/--requests does not apply to --mode subscribe (the server decides how many messages arrive): use -d")
	}
	if effectiveExecutor(*cfg) == models.ExecutorConstantRate {
		// A fixed schedule sends exactly N measured requests and ends when
		// the next one would have been due (any N: the last second may be
		// partial). The duration is what the schedule needs.
		if cfg.RequestsPerSecond <= 0 {
			return nil, usagef("-n/--requests on a fixed schedule needs --rate N")
		}
		need := loadtest.CountDuration(*cfg, int64(o.requests))
		if len(cfg.Stages) > 0 {
			// The stages set the duration; -n ends the schedule early.
			if need == math.MaxInt64 {
				return nil, usagef("-n %d: the stages schedule only %d requests in all: lower -n, or add or lengthen a stage", o.requests, loadtest.StagedSlots(cfg.Stages))
			}
			notes = append(notes, fmt.Sprintf("-n %d with --stages: the schedule ends after %s, %s into the stages' %ds", o.requests, countText(*cfg, int64(o.requests)), fmtNeed(need), cfg.DurationSeconds))
			return notes, nil
		}
		if need == math.MaxInt64 {
			return nil, usagef("-n %d: the schedule never reaches that many requests", o.requests)
		}
		secs := int((need + time.Second - 1) / time.Second)
		if o.set["duration"] && cfg.DurationSeconds < secs {
			return nil, usagef("-n %d at --rate %d needs %s, but -d is %ds: raise -d or drop it", o.requests, cfg.RequestsPerSecond, fmtNeed(need), cfg.DurationSeconds)
		}
		if !o.set["duration"] {
			cfg.DurationSeconds = secs
		}
		notes = append(notes, fmt.Sprintf("-n %d at --rate %d: the schedule sends %s in %s", o.requests, cfg.RequestsPerSecond, countText(*cfg, int64(o.requests)), fmtNeed(need)))
		return notes, nil
	}
	if len(cfg.Stages) > 0 {
		notes = append(notes, fmt.Sprintf("-n %d with worker stages: the run ends after %s or when the stages end (%ds), whichever comes first", o.requests, countText(*cfg, int64(o.requests)), cfg.DurationSeconds))
		return notes, nil
	}
	if !o.set["duration"] && cfg.DurationSeconds == 0 {
		// The count ends the run; the duration is only a safety cap.
		cfg.DurationSeconds = limitsFromEnv(getenv).MaxDurationSeconds
	}
	return notes, nil
}

// applyStages parses --stages (or checks stages: from a config file) and
// derives the duration, the peak rate and the executor from them.
func (o runOptions) applyStages(cfg *models.TestConfig) error {
	if o.set["stages"] {
		st, err := parseStages(o.stages)
		if err != nil {
			return err
		}
		cfg.Stages = st
	}
	if len(cfg.Stages) == 0 {
		return nil
	}
	for _, f := range []string{"rate", "ramp", "warmup"} {
		if o.set[f] {
			return usagef("--stages sets the load over time: drop --%s (start with a low stage instead of --ramp or --warmup)", f)
		}
	}
	sum, peak, peakW, workers := 0, 0, 0, false
	for _, s := range cfg.Stages {
		sum += s.DurationSeconds
		peak = max(peak, s.Rate)
		peakW = max(peakW, s.Workers)
		workers = workers || s.Workers > 0
	}
	if workers && peak > 0 {
		return usagef("--stages mixes rates and workers: give every stage in one unit (30s:100,1m:100 for a rate, 30s:10w,1m:50w for workers)")
	}
	if o.set["stages"] {
		workers = workers || strings.Contains(strings.ToLower(o.stages), "w") // parseStages: one unit
	} else {
		workers = workers || (cfg.Executor == models.ExecutorClosed && peak == 0)
	}
	if cfg.DurationSeconds != 0 && cfg.DurationSeconds != sum {
		return usagef("-d (or durationSeconds) is %ds but the stages add up to %ds: drop -d", cfg.DurationSeconds, sum)
	}
	if workers {
		if o.set["executor"] && o.executor != models.ExecutorClosed {
			return usagef("worker stages (30s:10w) shape a closed loop: drop --executor %s", o.executor)
		}
		if o.set["concurrency"] && o.concurrency != peakW {
			return usagef("worker stages set the workers over time (peak %d): drop -c", peakW)
		}
		// requestsPerSecond (or --max-rate, applied after this) caps the
		// closed loop across the workers running at the time.
		cfg.DurationSeconds, cfg.Workers, cfg.Executor = sum, peakW, models.ExecutorClosed
		return nil
	}
	if o.set["max-rate"] {
		return usagef("--max-rate caps a closed loop, but rate stages already set the rate over time: drop --max-rate (or give the stages as workers, 30s:10w,1m:50w, to cap them)")
	}
	if o.set["executor"] && o.executor != models.ExecutorConstantRate {
		return usagef("--stages shape a constant-rate schedule: drop --executor %s (or give workers: --stages 30s:10w,1m:50w)", o.executor)
	}
	if cfg.RequestsPerSecond != 0 && cfg.RequestsPerSecond != peak {
		return usagef("requestsPerSecond is %d but the highest stage rate is %d: leave it out", cfg.RequestsPerSecond, peak)
	}
	cfg.DurationSeconds, cfg.RequestsPerSecond, cfg.Executor = sum, peak, models.ExecutorConstantRate
	return nil
}

// applyArrival applies --arrival (or checks arrival: from a config file)
// and fixes a poisson run's seed now, so -n can size the run and the
// report records the seed (the same seed repeats the same arrivals).
func (o runOptions) applyArrival(cfg *models.TestConfig) error {
	if o.set["arrival"] {
		cfg.Arrival = o.arrival
	}
	if cfg.Arrival == "" {
		return nil
	}
	a, err := loadtest.ParseArrival(cfg.Arrival)
	if err != nil {
		return usagef("--%v", err)
	}
	cfg.Arrival = a
	if a == "" {
		return nil
	}
	if effectiveExecutor(*cfg) != models.ExecutorConstantRate {
		return usagef("--arrival %s spaces the requests of a fixed schedule: add --rate N (or --stages with rates)", a)
	}
	if loadtest.IsPoisson(a) {
		var seed uint64
		if o.set["seed"] {
			seed, _ = strconv.ParseUint(o.seed, 10, 64)
		}
		cfg.ArrivalSeed = loadtest.ArrivalSeed(cfg.ArrivalSeed, o.set["seed"], seed)
	}
	return nil
}

// applyTrace applies --trace and --trace-url.
func (o runOptions) applyTrace(cfg *models.TestConfig) error {
	if o.set["trace"] {
		cfg.Trace = o.trace
	}
	if o.set["trace-url"] {
		cfg.TraceURL = strings.TrimSpace(o.traceURL)
		if cfg.TraceURL != "" {
			cfg.Trace = true
		}
	}
	if cfg.TraceURL != "" {
		cfg.Trace = true
		if err := loadtest.ValidateTraceURL(cfg.TraceURL); err != nil {
			return usageError{err}
		}
	}
	if cfg.Trace && (cfg.Protocol == models.ProtocolWebSocket) {
		return usagef("--trace adds a traceparent header to HTTP requests and gRPC calls; WebSocket messages have none: drop --trace")
	}
	return nil
}

// parseStages reads "30s:100,1m:500,30s:0" (DURATION:RATE pairs, rate in
// requests per second) or "30s:10w,1m:50w,30s:0w" (DURATION:WORKERS, closed
// loop). Every stage uses the same unit.
func parseStages(v string) ([]models.Stage, error) {
	var out []models.Stage
	units := map[bool]bool{}
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		d, r, ok := strings.Cut(part, ":")
		if !ok {
			return nil, usagef("--stages wants DURATION:RATE pairs (30s:100,1m:500,30s:0) or DURATION:WORKERS with a w (30s:10w,1m:50w,30s:0w); got %q", part)
		}
		n, rounded, err := parseSeconds(d)
		if err != nil || n < 1 {
			return nil, usagef("--stages %q: the duration must be 1s or more (10s, 1m, 90)", part)
		}
		if rounded {
			return nil, usagef("--stages %q: use whole seconds", part)
		}
		r = strings.ToLower(strings.TrimSpace(r))
		w := strings.HasSuffix(r, "w")
		units[w] = true
		val, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSuffix(r, "w"), "/s"))
		if err != nil || val < 0 {
			if w {
				return nil, usagef("--stages %q: the workers must be a whole number, 0 or more, followed by w (10w)", part)
			}
			return nil, usagef("--stages %q: the rate must be a whole number of requests per second, 0 or more (or workers: 10w)", part)
		}
		st := models.Stage{DurationSeconds: n, Rate: val}
		if w {
			st = models.Stage{DurationSeconds: n, Workers: val}
		}
		out = append(out, st)
	}
	if len(out) == 0 {
		return nil, usagef("--stages needs at least one DURATION:RATE pair, for example --stages 30s:100,1m:100 (or workers: 30s:10w,1m:10w)")
	}
	if len(units) > 1 {
		return nil, usagef("--stages %q mixes rates and workers: give every stage in one unit (30s:100,1m:100 for a rate, 30s:10w,1m:50w for workers)", v)
	}
	return out, nil
}

// stagesText writes stages back in --stages syntax: 30s:100,1m:0 or
// 30s:10w,1m:0w.
func stagesText(stages []models.Stage) string {
	workers := false
	for _, st := range stages {
		workers = workers || st.Workers > 0
	}
	parts := make([]string, len(stages))
	for i, st := range stages {
		d := fmt.Sprintf("%ds", st.DurationSeconds)
		if st.DurationSeconds%60 == 0 {
			d = fmt.Sprintf("%dm", st.DurationSeconds/60)
		}
		if workers {
			parts[i] = fmt.Sprintf("%s:%dw", d, st.Workers)
		} else {
			parts[i] = fmt.Sprintf("%s:%d", d, st.Rate)
		}
	}
	return strings.Join(parts, ",")
}

// fmtNeed prints a schedule length: 3s, 2.5s.
func fmtNeed(d time.Duration) string {
	return strconv.FormatFloat(d.Round(time.Millisecond).Seconds(), 'f', -1, 64) + "s"
}

// countText is what -n n counts in a run of cfg: "50 requests", "1
// iteration" in a sequence scenario, "20 messages" over WebSocket.
func countText(cfg models.TestConfig, n int64) string {
	one, many := "request", "requests"
	if insights.SlotNoun(models.FinalResult{Test: models.Test{Config: cfg}}) == "iterations" {
		one, many = "iteration", "iterations"
	} else if w := protowords.Of(cfg, nil, nil); w.One != "" {
		one, many = w.One, w.Many
	}
	if n == 1 {
		return "1 " + one
	}
	return fmtInt(n) + " " + many
}

// applySLO validates --slo (or slo: in the config file) and stores it in
// canonical form.
func (o runOptions) applySLO(cfg *models.TestConfig) error {
	spec := cfg.SLO
	if len(o.slo) > 0 {
		spec = strings.Join(o.slo, ",")
	}
	if o.set["abort-on-fail"] {
		cfg.AbortOnFail = o.abortOnFail
	}
	if o.set["abort-after"] {
		cfg.AbortAfterSeconds = o.abortAfter.n
		if o.abortAfter.n == 0 {
			// 0 is the field's "default" value: --abort-after 0 means judge
			// from the first second, so store the smallest delay there is.
			cfg.AbortAfterSeconds = 1
		}
		if !o.set["abort-on-fail"] {
			cfg.AbortOnFail = true // --abort-after implies --abort-on-fail
		}
	}
	if strings.TrimSpace(spec) == "" {
		cfg.SLO = ""
		if cfg.AbortOnFail {
			return usagef("--abort-on-fail stops a run on a failed SLO check: give the checks with --slo, for example --slo 'p99<300ms,error-rate<1%%' --abort-on-fail")
		}
		return nil
	}
	checks, err := slo.Parse(spec)
	if err != nil {
		return usagef("--slo: %v", err)
	}
	cfg.SLO = slo.Spec(checks)
	return nil
}

// evaluateSLO fills fr.SLO from the config's SLO, if any.
func evaluateSLO(fr *models.FinalResult) {
	if fr.Test.Config.SLO == "" {
		return
	}
	fr.SLO = loadtest.EvaluateSLO(fr.Test.Config.SLO, *fr)
}

// transportFlags are the TLS and connection flags: they configure the local
// client, so they work for run, curl, ws, grpc, vs and gate but not for
// distributed agents (which never read local files from a controller).
var transportFlags = []string{"cacert", "cert", "key", "insecure", "sni", "tls-min", "http1", "http2", "proxy", "resolve", "connect-to", "connect-timeout", "max-conns", "disable-keepalive", "seed", "requests"}

// httpOnlyFlags change how HTTP requests are sent; WebSocket and gRPC runs
// refuse them.
var httpOnlyFlags = []string{"http1", "http2", "proxy", "max-conns", "disable-keepalive"}

// runOnlyFlags produce or judge a single run's report.
var runOnlyFlags = []string{"slo", "abort-on-fail", "abort-after", "requests", "stages", "output", "html", "csv", "baseline", "save-baseline", "fail-on-regression", "history", "print-curl", "show-secrets", "no-preflight"}

// rejectFlags returns a usage error naming the first flag of names that was
// given, with why.
func (o runOptions) rejectFlags(names []string, why string) error {
	for _, n := range names {
		if o.set[n] {
			return usagef("--%s %s", n, why)
		}
	}
	return nil
}

// engineSetup turns the TLS and connection flags into a function that sets
// them on an engine before it starts (nil when none was given).
func (o runOptions) engineSetup(cfg models.TestConfig) (func(*loadtest.Engine), error) {
	o = o.withConfigClient(cfg)
	// Data files are read once, here, before any engine exists: gate and
	// vs runs share them, and the run's clock never includes the read.
	sets, err := loadtest.LoadDataSets(cfg)
	if err != nil {
		return nil, usageError{err}
	}
	// A template typo is a usage error found now, not a run that sends
	// "<no value>" to the target for its whole length.
	if err := loadtest.CheckTemplates(cfg, sets); err != nil {
		return nil, usageError{err}
	}
	if cfg.Protocol == models.ProtocolWebSocket || cfg.Protocol == models.ProtocolGRPC {
		if err := o.rejectFlags(httpOnlyFlags, "applies to HTTP runs only"); err != nil {
			return nil, err
		}
	}
	tlsCfg, err := o.tlsConfig(cfg)
	if err != nil {
		return nil, err
	}
	topts, err := o.transportOptions()
	if err != nil {
		return nil, err
	}
	var seed uint64
	if o.set["seed"] {
		seed, _ = strconv.ParseUint(o.seed, 10, 64)
	}
	if tlsCfg == nil && o.rejectFlags(transportFlags, "") == nil && len(sets) == 0 {
		return nil, nil
	}
	return func(e *loadtest.Engine) {
		if len(sets) > 0 {
			e.SetDataSets(sets)
		}
		if tlsCfg != nil {
			e.SetTLSConfig(tlsCfg)
		}
		e.SetTransportOptions(topts)
		if o.set["seed"] {
			e.SetSeed(seed)
		}
		if o.set["requests"] {
			e.SetMaxRequests(int64(o.requests))
		}
	}, nil
}

// transportOptions builds the connection options from the flags.
func (o runOptions) transportOptions() (loadtest.TransportOptions, error) {
	var t loadtest.TransportOptions
	if o.http1 && o.http2 {
		return t, usagef("--http1 and --http2 force opposite protocols: pick one")
	}
	if o.http1 {
		t.HTTPVersion = loadtest.HTTPVersion1
	}
	if o.http2 {
		t.HTTPVersion = loadtest.HTTPVersion2
	}
	if o.set["proxy"] {
		switch p := strings.TrimSpace(o.proxy); {
		case strings.EqualFold(p, "env"):
			t.ProxyFromEnv = true
		case p == "":
			return t, usagef("--proxy needs a URL (http://host:port) or env (use HTTP_PROXY/HTTPS_PROXY/NO_PROXY)")
		default:
			if !strings.Contains(p, "://") {
				p = "http://" + p
			}
			u, err := url.Parse(p)
			if err != nil || u.Host == "" {
				return t, usagef("--proxy %q is not a URL; try --proxy http://127.0.0.1:3128", o.proxy)
			}
			switch u.Scheme {
			case "http", "https", "socks5", "socks5h":
			default:
				return t, usagef("--proxy scheme %q: use http://, https:// or socks5://", u.Scheme)
			}
			t.Proxy = u
		}
	}
	t.ConnectTo = map[string]string{}
	for _, r := range o.resolve {
		// host:port:addr, addr may be [v6].
		host, rest, ok1 := strings.Cut(r, ":")
		port, addr, ok2 := strings.Cut(rest, ":")
		addr = strings.TrimSuffix(strings.TrimPrefix(addr, "["), "]")
		if !ok1 || !ok2 || host == "" || addr == "" || !isPort(port) {
			return t, usagef("--resolve wants host:port:address, for example --resolve api.example.com:443:127.0.0.1; got %q", r)
		}
		if net.ParseIP(addr) == nil {
			return t, usagef("--resolve %q: %q is not an IP address (use --connect-to to send a host's connections to another name)", r, addr)
		}
		t.ConnectTo[net.JoinHostPort(host, port)] = net.JoinHostPort(addr, port)
	}
	for _, c := range o.connectTo {
		// host:port:host2:port2 (curl --connect-to); an empty host2 keeps the host.
		parts := strings.Split(c, ":")
		if len(parts) != 4 || parts[0] == "" || !isPort(parts[1]) || !isPort(parts[3]) {
			return t, usagef("--connect-to wants host:port:host2:port2, for example --connect-to api.example.com:443:127.0.0.1:8443; got %q", c)
		}
		to := parts[2]
		if to == "" {
			to = parts[0]
		}
		t.ConnectTo[net.JoinHostPort(parts[0], parts[1])] = net.JoinHostPort(to, parts[3])
	}
	if len(t.ConnectTo) == 0 {
		t.ConnectTo = nil
	}
	if o.set["connect-timeout"] {
		if o.connectTimeout.d <= 0 {
			return t, usagef("--connect-timeout must be more than 0, for example 2s")
		}
		t.ConnectTimeout = o.connectTimeout.d
	}
	if o.set["max-conns"] {
		if o.maxConns < 1 {
			return t, usagef("--max-conns must be at least 1 connection")
		}
		t.MaxConnsPerHost = o.maxConns
	}
	t.DisableKeepAlives = o.disableKeepAlive
	if o.disableKeepAlive && o.set["max-conns"] {
		return t, usagef("--disable-keepalive opens a connection per request, so --max-conns has nothing to reuse: drop one")
	}
	if err := loadtest.ValidateTransportOptions(t); err != nil {
		return t, usageError{err}
	}
	return t, nil
}

func isPort(s string) bool {
	n, err := strconv.Atoi(s)
	return err == nil && n > 0 && n < 65536
}

var tlsVersions = map[string]uint16{"1.0": tls.VersionTLS10, "1.1": tls.VersionTLS11, "1.2": tls.VersionTLS12, "1.3": tls.VersionTLS13}

// tlsConfig builds the client TLS config from --cacert, --cert/--key,
// --insecure, --sni and --tls-min (nil when none was given).
func (o runOptions) tlsConfig(cfg models.TestConfig) (*tls.Config, error) {
	if len(o.caCert) == 0 && o.caPEM == "" && o.cert == "" && o.key == "" && !o.insecure && o.sni == "" && o.tlsMin == "" {
		return nil, nil
	}
	if cfg.Protocol == models.ProtocolGRPC && cfg.GRPC != nil && cfg.GRPC.Plaintext {
		return nil, usagef("--plaintext turns TLS off: drop it or the TLS flags (--cacert, --cert, -k, --sni, --tls-min)")
	}
	c := &tls.Config{MinVersion: tls.VersionTLS12}
	if len(o.caCert) > 0 || o.caPEM != "" {
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		for _, p := range o.caCert {
			data, err := readInputFile(p)
			if err != nil {
				return nil, usagef("read --cacert: %v", err)
			}
			if !pool.AppendCertsFromPEM(data) {
				return nil, usagef("--cacert %s holds no PEM certificate (want -----BEGIN CERTIFICATE-----; convert DER with openssl x509 -inform der -in %s)", p, p)
			}
		}
		if o.caPEM != "" && !pool.AppendCertsFromPEM([]byte(o.caPEM)) {
			return nil, usagef("tls.caPem holds no PEM certificate (want -----BEGIN CERTIFICATE-----)")
		}
		c.RootCAs = pool
	}
	switch {
	case o.cert != "" && o.key == "":
		// A PEM file may hold both the certificate and the key.
		pair, err := tls.LoadX509KeyPair(o.cert, o.cert)
		if err != nil {
			return nil, usagef("--cert %s: %v (give the key with --key FILE)", o.cert, err)
		}
		c.Certificates = []tls.Certificate{pair}
	case o.cert == "" && o.key != "":
		return nil, usagef("--key needs --cert (the client certificate it belongs to)")
	case o.cert != "":
		pair, err := tls.LoadX509KeyPair(o.cert, o.key)
		if err != nil {
			return nil, usagef("--cert/--key: %v", err)
		}
		c.Certificates = []tls.Certificate{pair}
	}
	if o.insecure {
		if len(o.caCert) > 0 || o.caPEM != "" {
			return nil, usagef("--insecure skips certificate checks, so --cacert has no effect: drop one")
		}
		c.InsecureSkipVerify = true //nolint:gosec // explicit -k for self-signed test servers
	}
	if cfg.Protocol == models.ProtocolGRPC && cfg.GRPC != nil && cfg.GRPC.Insecure {
		c.InsecureSkipVerify = true //nolint:gosec // grpc --insecure
	}
	if o.sni != "" {
		c.ServerName = o.sni
	}
	if o.tlsMin != "" {
		v, ok := tlsVersions[strings.TrimPrefix(strings.ToLower(o.tlsMin), "tls")]
		if !ok {
			return nil, usagef("--tls-min must be 1.0, 1.1, 1.2 or 1.3, got %q", o.tlsMin)
		}
		c.MinVersion = v
	}
	return c, nil
}

// isTLSURL reports whether a target URL speaks TLS (https or wss).
func isTLSURL(u string) bool {
	l := strings.ToLower(strings.TrimSpace(u))
	return strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "wss://")
}
