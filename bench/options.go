package bench

import (
	"cmp"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// Defaults used when an Options field is left zero.
const (
	// DefaultDuration is how long a run lasts when neither Duration nor
	// Requests is set.
	DefaultDuration = 10 * time.Second
	// DefaultConcurrency is the closed-loop worker count when neither Rate
	// nor Concurrency is set.
	DefaultConcurrency = 10
	// DefaultRequestsCap bounds a closed-loop run that sets Requests but no
	// Duration: it ends after Requests requests or this long, whichever
	// comes first.
	DefaultRequestsCap = 60 * time.Second
)

// Options describes one run. Only URL is required.
//
// The load is either open loop (Rate set: requests arrive on a fixed
// schedule whether or not earlier ones finished, and latency is measured
// from the intended send time, so queueing in the target counts) or closed
// loop (Rate zero: Concurrency workers each send the next request when the
// previous one finishes; latency is service time only). Prefer Rate for a
// latency objective: a closed loop slows down with the target and hides
// queueing (coordinated omission).
type Options struct {
	// URL is the target, http:// or https://. It may use brench templates
	// such as {{.RandInt}}.
	URL string
	// Method defaults to GET.
	Method string
	// Headers are sent with every request.
	Headers map[string]string
	// Body is sent with every request.
	Body string
	// Name labels the run in its report.
	Name string

	// Duration is the measured window. brench measures whole seconds, so a
	// fraction is rounded up (1500ms runs 2s). Default: DefaultDuration, or
	// with Requests the time the schedule needs (open loop) or
	// DefaultRequestsCap (closed loop).
	Duration time.Duration
	// Requests ends the run after this many measured requests (brench run
	// -n). With Rate the schedule sends exactly this many.
	Requests int64
	// Warmup sends load first and leaves it out of every number (whole
	// seconds, rounded up).
	Warmup time.Duration

	// Rate is the open-loop arrival rate in requests per second.
	Rate int
	// Concurrency is the closed-loop worker count (default
	// DefaultConcurrency); with Rate it caps requests in flight instead
	// (default 1000), and arrivals over the cap are counted as dropped.
	Concurrency int
	// Timeout bounds each request (default 10s; whole seconds, 1s to 60s).
	Timeout time.Duration

	// Checks are response checks in brench run --check form, for example
	// "status=200", "contains=ok", "json=data.id", "header=Content-Type~json"
	// or "max-ms=50". Each is counted in Result.Checks. A failed check does
	// not make the request fail: gate on it with SLO "checks>99%" or
	// brenchtest.AssertChecksPass.
	Checks []string
	// SLO is evaluated when the run ends, for example "p99<50ms,errors<1%"
	// (brench run --slo); the outcome is Result.SLO. A run that breaks its
	// SLO is not an error: read Result.SLO.Pass.
	SLO string

	// AllowPrivate lets the run reach private, loopback and link-local
	// addresses (brench run --allow-private). Needed for localhost and
	// httptest servers; brenchtest sets it for servers it starts.
	AllowPrivate bool
	// TLSConfig is the client TLS config the run starts from (nil: the
	// system roots). Use it to trust a test server's certificate, for
	// example from httptest.Server.Certificate.
	TLSConfig *tls.Config
	// Seed makes random template values and weighted choices repeat
	// between runs (brench run --seed). Nil: random each run.
	Seed *uint64
	// Logger receives the engine's log lines (run started, run finished,
	// drain warnings). Nil: they are discarded.
	Logger *slog.Logger

	// Steps make the run a scenario: each iteration sends one step picked
	// by Weight (the default) or, with Sequence, every step in order, so a
	// value one step extracts ({{.Vars.token}}) reaches the next. URL is
	// then the URL of a step that leaves its own empty; Headers go with
	// every step. Result.Steps has each step's numbers.
	Steps []Step
	// Sequence runs every step of Steps in order on each iteration (login,
	// create, fetch) instead of picking one by weight. Each iteration starts
	// with no extracted values, except those of Once steps.
	Sequence bool
	// Cookies gives each virtual user a cookie jar for Steps: a Set-Cookie
	// is sent back on later requests. With Sequence the jar is emptied at
	// the start of each iteration (unless a Once step filled it).
	Cookies bool

	// file is the run a config file describes (LoadFile); the fields above
	// override it where they are set.
	file *fileRun
}

// Step is one request of a scenario (Options.Steps).
type Step struct {
	// Name labels the step in Result.Steps (default "METHOD path").
	Name string
	// Method defaults to GET.
	Method string
	// URL may use brench templates, including values earlier steps
	// extracted: {{.Vars.NAME}}. Empty: Options.URL.
	URL string
	// Headers are added to Options.Headers for this step.
	Headers map[string]string
	// Body is sent with the step. A step with neither Method nor Body sends
	// Options.Body.
	Body string
	// Weight is the step's share of iterations when Sequence is off
	// (default 1).
	Weight int
	// Extract maps a name to where its value comes from in the response:
	// a JSON path (data.token, items.0.id), header:NAME, cookie:NAME or
	// regex:PATTERN (first capture group). Later steps read it as
	// {{.Vars.NAME}}.
	Extract map[string]string
	// ThinkTime is a pause after the step (Sequence only; whole
	// milliseconds).
	ThinkTime time.Duration
	// Once runs the step once per virtual user, before its other steps: a
	// login whose token the other steps use. Its requests are counted in
	// its own Result.Steps entry.
	Once bool
	// Checks are response checks for this step, in Options.Checks form;
	// Options.Checks apply to every step as well.
	Checks []string
}

// ParseSLO checks an SLO spec such as "p99<50ms,errors<1%" without running
// anything, and returns it normalised.
func ParseSLO(spec string) (string, error) {
	if strings.TrimSpace(spec) == "" {
		return "", errors.New("slo is empty: write checks like p99<50ms,errors<1%")
	}
	checks, err := sloParse(spec)
	if err != nil {
		return "", err
	}
	return sloSpec(checks), nil
}

// checkNumbers refuses negative counts and durations.
func (o Options) checkNumbers() error {
	switch {
	case o.Rate < 0:
		return fmt.Errorf("bench: Rate is %d: use 0 (closed loop) or a positive number of requests per second", o.Rate)
	case o.Concurrency < 0:
		return fmt.Errorf("bench: Concurrency is %d: use 0 for the default or a positive number", o.Concurrency)
	case o.Requests < 0:
		return fmt.Errorf("bench: Requests is %d: use 0 (no count) or a positive number", o.Requests)
	case o.Duration < 0 || o.Warmup < 0 || o.Timeout < 0:
		return errors.New("bench: Duration, Warmup and Timeout must not be negative")
	}
	return nil
}

// wholeSeconds rounds a positive duration up to whole seconds.
func wholeSeconds(d time.Duration) int {
	if d <= 0 {
		return 0
	}
	return int((d + time.Second - 1) / time.Second)
}

// testConfig turns Options into the engine's config and limits.
func (o Options) testConfig() (models.TestConfig, models.Limits, error) {
	limits := models.DefaultLimits()
	limits.AllowPrivate = o.AllowPrivate
	if err := o.checkNumbers(); err != nil {
		return models.TestConfig{}, limits, err
	}
	cfg := models.TestConfig{
		Name:              o.Name,
		URL:               o.URL,
		Method:            o.Method,
		Body:              o.Body,
		RequestsPerSecond: o.Rate,
		Workers:           o.Concurrency,
		WarmupSeconds:     wholeSeconds(o.Warmup),
		TimeoutSeconds:    wholeSeconds(o.Timeout),
		SLO:               strings.TrimSpace(o.SLO),
	}
	if len(o.Headers) > 0 {
		cfg.Headers = make(map[string]string, len(o.Headers))
		for k, v := range o.Headers {
			cfg.Headers[k] = v
		}
	}
	if cfg.TimeoutSeconds == 0 {
		cfg.TimeoutSeconds = limits.DefaultTimeoutSeconds
	}
	if o.Rate == 0 && cfg.Workers == 0 {
		cfg.Workers = DefaultConcurrency
	}
	for _, s := range o.Checks {
		c, err := loadtest.ParseCheckFlag(s)
		if err != nil {
			return cfg, limits, fmt.Errorf("bench: Checks: %w", err)
		}
		cfg.Check = append(cfg.Check, c)
	}
	sc, err := o.scenario()
	if err != nil {
		return cfg, limits, err
	}
	cfg.Scenario = sc
	if sc == nil && (o.Sequence || o.Cookies) {
		return cfg, limits, errors.New("bench: Sequence and Cookies go with Steps")
	}
	switch {
	case o.Duration > 0:
		cfg.DurationSeconds = wholeSeconds(o.Duration)
		if o.Requests > 0 && o.Rate > 0 {
			need := loadtest.CountDuration(cfg, o.Requests)
			if need == math.MaxInt64 {
				return cfg, limits, fmt.Errorf("bench: Requests %d: the schedule never reaches that many requests", o.Requests)
			}
			if secs := wholeSeconds(need); secs > cfg.DurationSeconds {
				return cfg, limits, fmt.Errorf("bench: %d requests at Rate %d need %ds, but Duration is %ds: raise Duration or leave it zero", o.Requests, o.Rate, secs, cfg.DurationSeconds)
			}
		}
	case o.Requests > 0 && o.Rate > 0:
		need := loadtest.CountDuration(cfg, o.Requests)
		if need == math.MaxInt64 {
			return cfg, limits, fmt.Errorf("bench: Requests %d: the schedule never reaches that many requests", o.Requests)
		}
		cfg.DurationSeconds = max(1, wholeSeconds(need))
	case o.Requests > 0:
		cfg.DurationSeconds = wholeSeconds(DefaultRequestsCap)
	default:
		cfg.DurationSeconds = wholeSeconds(DefaultDuration)
	}
	if err := loadtest.ValidateConfig(cfg, limits); err != nil {
		if errors.Is(err, loadtest.ErrPrivateAddress) {
			return cfg, limits, fmt.Errorf("%w (set Options.AllowPrivate to test a local or private address you own)", libError(err))
		}
		return cfg, limits, libError(err)
	}
	// A template typo ({{.Vars.tokn}}) is an error now, not a run that
	// sends "<no value>", as in brench run.
	if err := loadtest.CheckTemplates(cfg, nil); err != nil {
		return cfg, limits, fmt.Errorf("bench: %w", err)
	}
	return cfg, limits, nil
}

// scenario turns Steps into the engine's scenario (nil without steps).
func (o Options) scenario() (*models.Scenario, error) {
	if len(o.Steps) == 0 {
		return nil, nil
	}
	sc := &models.Scenario{Mode: models.ScenarioWeighted, Cookies: o.Cookies}
	if o.Sequence {
		sc.Mode = models.ScenarioSequence
	}
	for i, st := range o.Steps {
		at := fmt.Sprintf("bench: Steps[%d]", i)
		if st.Name != "" {
			at += " (" + st.Name + ")"
		}
		if st.URL == "" && o.URL == "" {
			return nil, fmt.Errorf("%s: no URL: set the step's URL or Options.URL", at)
		}
		if st.Weight < 0 {
			return nil, fmt.Errorf("%s: Weight is %d: use 0 for the default (1) or a positive number", at, st.Weight)
		}
		if st.ThinkTime < 0 {
			return nil, fmt.Errorf("%s: ThinkTime must not be negative", at)
		}
		ms := st.ThinkTime.Milliseconds()
		if st.ThinkTime%time.Millisecond != 0 {
			ms++
		}
		m := models.Step{
			Name:        st.Name,
			Method:      strings.ToUpper(st.Method),
			URL:         cmp.Or(st.URL, o.URL),
			Body:        st.Body,
			Weight:      max(1, st.Weight),
			ThinkTimeMs: int(ms),
			Once:        st.Once,
		}
		if len(st.Headers) > 0 {
			m.Headers = make(map[string]string, len(st.Headers))
			for k, v := range st.Headers {
				m.Headers[k] = v
			}
		}
		if len(st.Extract) > 0 {
			m.Extract = make(map[string]string, len(st.Extract))
			for k, v := range st.Extract {
				m.Extract[k] = v
			}
		}
		for _, c := range st.Checks {
			pc, err := loadtest.ParseCheckFlag(c)
			if err != nil {
				return nil, fmt.Errorf("%s: Checks: %w", at, err)
			}
			m.Check = append(m.Check, pc)
		}
		sc.Steps = append(sc.Steps, m)
	}
	return sc, nil
}

// cliRef matches the CLI flag notes in engine messages, such as
// " (--timeout, timeoutSeconds in a config file)": they name flags a
// library user does not have.
var cliRef = regexp.MustCompile(` \(--[^()]*\)`)

// libError is an engine validation error worded for the library. It keeps
// the original error for errors.Is and errors.As.
func libError(err error) error {
	msg := cliRef.ReplaceAllString(err.Error(), "")
	return &wrapped{msg: "bench: " + msg, err: err}
}

type wrapped struct {
	msg string
	err error
}

func (w *wrapped) Error() string { return w.msg }
func (w *wrapped) Unwrap() error { return w.err }
