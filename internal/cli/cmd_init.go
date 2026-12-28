package cli

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/flagx"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/tui"
)

const initHelp = `Usage:
  brench init [URL] [flags]
  brench init --template NAME [URL] [-o FILE]
  brench init ci github|gitlab|circleci|jenkins [flags]

Asks what you want to test and writes a commented config file (brench.yaml)
plus the exact command to run it. On a terminal it asks questions; with --yes,
or when stdin is not a terminal (CI, scripts, pipes), it uses the flags and
sensible defaults and asks nothing.

What to test (--mode):
  quick     quick check: 10 connections for 10 s, is it up and how fast
            (default)
  max       find max throughput: more connections, ramp-up and warmup
  rate      fixed rate: N requests/s on a schedule, the SLO question
            ("what do users wait at N req/s?"), with a p99 limit
  compare   compare two URLs (A vs B) with brench vs
  har       replay a browser recording (HAR file), via brench import har
  grpc      a gRPC method (unary or streaming)
  ws        a WebSocket server (echo round trips)

Flags:
  -m, --mode M            one of the modes above
  -t, --template NAME     write a ready template instead (see Templates below)
  -d, --duration D        how long to measure: 10s, 1m or seconds (default 10s
                          quick, 30s otherwise)
  -r, --rate N            requests per second (rate mode, default 100)
  -c, --concurrency N     connections (default 10, 50 for max)
      --url-b URL         the second URL (compare)
      --har FILE          the HAR file to replay (har)
      --grpc-method M     package.Service/Method (grpc)
      --data JSON         gRPC request as protobuf JSON (default {})
      --plaintext         gRPC without TLS (h2c), for local servers
      --message S         WebSocket message to echo (default ping)
      --name S            run name in reports (default from the host)
  -o, --output PATH       where to write the config (default brench.yaml;
                          - = stdout)
      --force             overwrite an existing file
  -y, --yes               ask nothing: use the flags and defaults
      --ask               ask the questions even when stdin does not look like a
                          terminal (Git Bash / mintty on Windows, some IDE
                          consoles)

The file is checked with the same rules brench run uses before it is written.
Nothing is sent to the target.

Templates (--template NAME, no questions; --template list shows them):
  api       a REST endpoint at a fixed rate, with response checks and an SLO
  scenario  log in, then call the API with the token (extract and checks)
  llm       an OpenAI-compatible chat endpoint as plain HTTP
  ws        a WebSocket echo server
  grpc      a unary gRPC method found by server reflection

CI files (brench init ci NAME): start the service, wait for it, run brench
with an SLO and keep the reports. github uses the brench action; gitlab,
circleci and jenkins install the release with scripts/install.sh. The target
is the config file (-f, or brench.yaml when it exists), else the URL.
  -f, --config FILE       config to run (default brench.yaml when it exists)
      --slo S             pass/fail rule (default p99<500ms,error-rate<1%)
      --start CMD         command that starts your service (default: a TODO)
      --health URL        URL to poll until the service answers (default: the
                          target)
      --gate              github: an interleaved pull-request gate instead
  -o, --output PATH       default .github/workflows/brench.yml, .gitlab-ci.yml,
                          .circleci/config.yml or Jenkinsfile; - = stdout

Examples:
  brench init                                   ask me
  brench init https://api.example.com/health -y
  brench init https://api.example.com/items --mode rate --rate 200 -d 1m -y
  brench init https://old.example.com --mode compare \
      --url-b https://new.example.com -y
  brench init --mode har --har session.har -y
  brench init 127.0.0.1:50051 --mode grpc --grpc-method pkg.Svc/Get \
      --plaintext -y
  brench init --template scenario https://staging.example.com
  brench init ci github --start "make run &"
`

// Init modes.
const (
	initQuick   = "quick"
	initMax     = "max"
	initRate    = "rate"
	initCompare = "compare"
	initHAR     = "har"
	initGRPC    = "grpc"
	initWS      = "ws"
)

var initModes = []struct{ name, label string }{
	{initQuick, "Quick check: is it up, how fast is a typical request?"},
	{initMax, "Find max throughput: how many requests/s can it serve?"},
	{initRate, "Fixed rate: at N requests/s, what do users wait? (SLO check)"},
	{initCompare, "Compare two URLs: is B faster than A?"},
	{initHAR, "Replay a browser recording (HAR file)"},
	{initGRPC, "A gRPC method"},
	{initWS, "A WebSocket server (echo)"},
}

var initModeAliases = map[string]string{
	"quick-check": initQuick, "check": initQuick, "smoke": initQuick,
	"throughput": initMax, "max-throughput": initMax,
	"fixed-rate": initRate, "slo": initRate, "constant-rate": initRate,
	"vs": initCompare, "ab": initCompare,
	"replay":    initHAR,
	"websocket": initWS,
}

type initOpts struct {
	url, urlB, mode, har, grpcMethod, data, message, name, output string
	duration                                                      time.Duration
	rate, conc                                                    int
	plaintext, force, yes, asked, ask                             bool
	harURLs                                                       []string // hosts of an imported HAR, for --allow-private
	set                                                           map[string]bool
}

// initStdinTTY reports whether init may ask questions. A var so tests can
// drive the interactive path.
var initStdinTTY = func(r io.Reader) bool {
	f, ok := r.(*os.File)
	return ok && fileIsConsole(f)
}

// initLookup resolves a host for the private-address warning (tests replace it).
var initLookup = func(host string) ([]net.IP, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	ips := make([]net.IP, len(addrs))
	for i, a := range addrs {
		ips[i] = a.IP
	}
	return ips, err
}

func parseInitArgs(args []string) (initOpts, error) {
	o := initOpts{output: "brench.yaml", set: map[string]bool{}}
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	var dur string
	for _, n := range []string{"m", "mode"} {
		fs.StringVar(&o.mode, n, "", "")
	}
	for _, n := range []string{"d", "duration"} {
		fs.StringVar(&dur, n, "", "")
	}
	for _, n := range []string{"r", "rate"} {
		fs.IntVar(&o.rate, n, 0, "")
	}
	for _, n := range []string{"c", "concurrency"} {
		fs.IntVar(&o.conc, n, 0, "")
	}
	for _, n := range []string{"o", "output"} {
		fs.StringVar(&o.output, n, o.output, "")
	}
	for _, n := range []string{"y", "yes"} {
		fs.BoolVar(&o.yes, n, false, "")
	}
	fs.StringVar(&o.url, "url", "", "")
	fs.StringVar(&o.urlB, "url-b", "", "")
	fs.StringVar(&o.har, "har", "", "")
	fs.StringVar(&o.grpcMethod, "grpc-method", "", "")
	fs.StringVar(&o.data, "data", "", "")
	fs.BoolVar(&o.plaintext, "plaintext", false, "")
	fs.StringVar(&o.message, "message", "", "")
	fs.StringVar(&o.name, "name", "", "")
	fs.BoolVar(&o.force, "force", false, "")
	fs.BoolVar(&o.ask, "ask", false, "")
	// Accept the URL before or after the flags.
	var pos []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return o, errHelp
			}
			return o, flagx.Explain(err, fs)
		}
		args = fs.Args()
		if len(args) > 0 {
			pos = append(pos, args[0])
			args = args[1:]
		}
	}
	fs.Visit(func(f *flag.Flag) { o.set[f.Name] = true })
	switch {
	case len(pos) > 1:
		return o, fmt.Errorf("init takes one URL, got %d (%s); for two URLs use --mode compare --url-b URL", len(pos), strings.Join(pos, " "))
	case len(pos) == 1 && o.url != "":
		return o, errors.New("give the URL once: as an argument or with --url")
	case len(pos) == 1:
		o.url = pos[0]
	}
	if o.mode != "" {
		m, err := normalizeInitMode(o.mode)
		if err != nil {
			return o, err
		}
		o.mode = m
	}
	if dur != "" {
		d, err := parseDurationArg(dur)
		if err != nil || d < time.Second {
			return o, fmt.Errorf("invalid --duration %q: want 10s, 1m or plain seconds", dur)
		}
		o.duration = d
	}
	if o.rate < 0 || o.conc < 0 {
		return o, errors.New("--rate and --concurrency must be positive")
	}
	return o, nil
}

func normalizeInitMode(m string) (string, error) {
	m = strings.ToLower(strings.TrimSpace(m))
	if a, ok := initModeAliases[m]; ok {
		return a, nil
	}
	if n, err := strconv.Atoi(m); err == nil && n >= 1 && n <= len(initModes) {
		return initModes[n-1].name, nil
	}
	for _, x := range initModes {
		if x.name == m {
			return m, nil
		}
	}
	names := make([]string, len(initModes))
	for i, x := range initModes {
		names[i] = x.name
	}
	msg := fmt.Sprintf("unknown --mode %q: want one of %s", m, strings.Join(names, ", "))
	if s := flagx.Suggest(m, names); len(s) > 0 {
		msg += fmt.Sprintf(" (did you mean %s?)", s[0])
	}
	return "", errors.New(msg)
}

// guessInitMode picks a mode from the URL's shape.
func guessInitMode(raw string) string {
	switch {
	case strings.HasPrefix(raw, "ws://"), strings.HasPrefix(raw, "wss://"):
		return initWS
	case strings.HasPrefix(raw, "grpc://"), raw != "" && !strings.Contains(raw, "://") && strings.Contains(raw, ":"):
		return initGRPC
	case strings.HasSuffix(strings.ToLower(raw), ".har"):
		return initHAR
	}
	return initQuick
}

func (a *App) initCmd(args []string) int {
	if len(args) > 0 && args[0] == "ci" {
		return a.initCI(args[1:])
	}
	if name, rest, ok := takeTemplateFlag(args); ok {
		return a.initTemplate(name, rest)
	}
	o, err := parseInitArgs(args)
	if errors.Is(err, errHelp) {
		a.showHelp(initHelp)
		return ExitOK
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench init: %v\nRun 'brench help init' for usage.\n", err)
		return ExitUsage
	}
	// A HAR file given as the "URL" is a replay.
	if o.har == "" && strings.HasSuffix(strings.ToLower(o.url), ".har") {
		o.har, o.url = o.url, ""
		if o.mode == "" {
			o.mode = initHAR
		}
	}
	// Questions go to stdout, unless the config does.
	ui := a.stdout
	if o.output == "-" {
		ui = a.stderr
	}
	if o.ask && o.yes {
		fmt.Fprintln(a.stderr, "brench init: --ask and --yes contradict each other; pick one")
		return ExitUsage
	}
	interactive := o.ask || (!o.yes && initStdinTTY(a.stdin))
	if interactive {
		o.asked = true
		if err := a.askInterruptible(&o, ui); errors.Is(err, errInitCancelled) {
			fmt.Fprintln(ui)
			fmt.Fprintln(a.stderr, "brench init: cancelled; nothing was written.")
			return ExitInterrupted
		} else if err != nil {
			fmt.Fprintf(a.stderr, "brench init: %v\n", err)
			return ExitUsage
		}
	}
	if o.mode == "" {
		o.mode = guessInitMode(o.url)
	}
	fillInitDefaults(&o)
	if err := checkInitInputs(o); err != nil {
		fmt.Fprintf(a.stderr, "brench init: %v\n", err)
		if !interactive {
			fmt.Fprintln(a.stderr, "brench init asks its questions only on a terminal, and this stdin is not one. Give the answers as arguments and flags instead ('brench help init' lists them), or add --ask to be asked anyway (Git Bash and mintty need it).")
		}
		return ExitUsage
	}

	if o.output != "-" && !o.force {
		if _, err := os.Stat(o.output); err == nil {
			fmt.Fprintf(a.stderr, "brench init: %s already exists; pass --force to overwrite it, or -o another.yaml\n", o.output)
			return ExitUsage
		}
	}

	if o.mode == initHAR {
		return a.initHAR(o, ui)
	}

	text := renderInitConfig(o)
	if err := validateInitConfig(text); err != nil {
		// A bug in the template, or a value the engine refuses (say a rate
		// above the safety cap): say which, never write a broken file.
		fmt.Fprintf(a.stderr, "brench init: the config would not load: %v\n", err)
		return ExitUsage
	}
	if o.output == "-" {
		fmt.Fprint(a.stdout, text)
	} else if err := writeFileAtomic(o.output, []byte(text)); err != nil {
		// written to a temporary file and renamed: Ctrl-C or a full disk
		// never leaves half a config behind
		fmt.Fprintf(a.stderr, "brench init: %v\n", err)
		return ExitRunFailed
	} else {
		_ = os.Chmod(o.output, 0o644) // a config, not a secret (CreateTemp makes 0600)
	}
	a.initNext(o, ui)
	return ExitOK
}

func (a *App) initHAR(o initOpts, ui io.Writer) int {
	args := []string{"har", o.har}
	if o.name != "" {
		args = append(args, "--name", o.name)
	}
	if o.output != "-" {
		args = append(args, "-o", o.output)
	}
	if code := a.importCmd(args); code != ExitOK {
		return code
	}
	if o.output != "-" {
		if cfg, err := LoadConfigFile(o.output); err == nil {
			if cfg.URL != "" {
				o.harURLs = append(o.harURLs, cfg.URL)
			}
			if cfg.Scenario != nil {
				for _, st := range cfg.Scenario.Steps {
					o.harURLs = append(o.harURLs, st.URL)
				}
			}
		}
	}
	a.initNext(o, ui)
	return ExitOK
}

var errInitCancelled = errors.New("cancelled")

// askInterruptible runs askInit and turns Ctrl-C into errInitCancelled. A
// console read can end with "no input" a moment before the interrupt
// arrives, so an input error waits briefly for one before it counts as
// closed input.
func (a *App) askInterruptible(o *initOpts, ui io.Writer) error {
	sig := make(chan os.Signal, 1)
	a.notify(sig)
	defer a.stop(sig)
	done := make(chan error, 1)
	asked := *o
	go func() { done <- a.askInit(&asked, bufio.NewReader(a.stdin), ui) }()
	select {
	case <-sig:
		return errInitCancelled
	case err := <-done:
		if err != nil {
			select {
			case <-sig:
				return errInitCancelled
			case <-time.After(200 * time.Millisecond):
			}
		}
		*o = asked
		return err
	}
}

// askInit asks the questions o's flags did not answer.
func (a *App) askInit(o *initOpts, in *bufio.Reader, w io.Writer) error {
	a.initSay(w, "brench init: a few questions, then a ready-to-run config. Enter accepts [the default]; Ctrl-C quits without writing anything.", 0)
	fmt.Fprintln(w)
	ask := func(q, def string) (string, error) {
		prompt := q + ": "
		if def != "" {
			prompt = fmt.Sprintf("%s [%s]: ", q, def)
		}
		// a long question wraps on words; the answer goes after its last line
		lines := a.initWrap(w, strings.TrimRight(prompt, " "), 0)
		for _, l := range lines[:len(lines)-1] {
			fmt.Fprintln(w, l)
		}
		fmt.Fprint(w, lines[len(lines)-1]+" ")
		line, err := in.ReadString('\n')
		if err != nil && line == "" {
			return "", errors.New("input ended (Ctrl-D, or Ctrl-Z then Enter on Windows); nothing was written. To skip the questions, pass the answers as flags: brench help init")
		}
		if v := strings.TrimSpace(cleanAnswer(line)); v != "" {
			return v, nil
		}
		return def, nil
	}
	askUntil := func(q, def string, check func(string) error) (string, error) {
		for range 5 {
			v, err := ask(q, def)
			if err != nil {
				return "", err
			}
			if cerr := check(v); cerr == nil {
				return v, nil
			} else {
				a.initSay(w, fmt.Sprintf("  %v", cerr), 2)
			}
		}
		return "", errors.New("too many invalid answers")
	}

	if o.mode == "" {
		fmt.Fprintln(w, "What do you want to test?")
		def := 1
		guess := guessInitMode(o.url)
		for i, m := range initModes {
			if m.name == guess {
				def = i + 1
			}
			a.initSay(w, fmt.Sprintf("  %d) %s", i+1, m.label), 3)
		}
		v, err := askUntil(fmt.Sprintf("Choose 1-%d", len(initModes)), strconv.Itoa(def), func(s string) error {
			if _, err := normalizeInitMode(s); err != nil {
				return fmt.Errorf("type a number from 1 to %d (or a name: quick, max, rate, compare, har, grpc, ws)", len(initModes))
			}
			return nil
		})
		if err != nil {
			return err
		}
		o.mode, _ = normalizeInitMode(v)
	}
	if o.mode == initHAR {
		if o.har == "" {
			v, err := askUntil("Path to the .har file (browser DevTools > Network > Save all as HAR)", "", func(s string) error {
				if _, err := os.Stat(s); err != nil {
					return fmt.Errorf("cannot read %q: %v", s, err)
				}
				return nil
			})
			if err != nil {
				return err
			}
			o.har = v
		}
	} else if o.url == "" {
		q, ex := "Target URL", "e.g. https://api.example.com/health"
		switch o.mode {
		case initGRPC:
			q, ex = "gRPC server (host:port)", "e.g. api.example.com:443"
		case initWS:
			q, ex = "WebSocket URL", "e.g. wss://api.example.com/socket"
		case initCompare:
			q = "URL A (the baseline, e.g. the current version)"
		}
		fmt.Fprintf(w, "(%s)\n", ex)
		v, err := askUntil(q, "", func(s string) error { return checkInitURL(o.mode, s) })
		if err != nil {
			return err
		}
		o.url = v
	}
	for _, warn := range initTargetWarnings(o.mode, o.url) {
		a.initSay(w, "  note: "+warn, 6)
	}
	switch o.mode {
	case initCompare:
		if o.urlB == "" {
			v, err := askUntil("URL B (the candidate, e.g. the new version)", "", func(s string) error { return checkInitURL(initCompare, s) })
			if err != nil {
				return err
			}
			o.urlB = v
		}
	case initRate:
		if !o.set["rate"] && !o.set["r"] {
			v, err := askUntil("Requests per second (your expected peak traffic)", "100", positiveInt)
			if err != nil {
				return err
			}
			o.rate, _ = strconv.Atoi(v)
		}
	case initMax:
		if !o.set["concurrency"] && !o.set["c"] {
			v, err := askUntil("Connections (try 50; raise it until throughput stops growing)", "50", positiveInt)
			if err != nil {
				return err
			}
			o.conc, _ = strconv.Atoi(v)
		}
	case initGRPC:
		if o.grpcMethod == "" {
			v, err := askUntil("Method (package.Service/Method, e.g. helloworld.Greeter/SayHello)", "", func(s string) error {
				if !strings.Contains(s, "/") {
					return errors.New("write it as package.Service/Method")
				}
				return nil
			})
			if err != nil {
				return err
			}
			o.grpcMethod = v
		}
		if o.data == "" {
			v, err := ask("Request as JSON", "{}")
			if err != nil {
				return err
			}
			o.data = v
		}
		if !o.set["plaintext"] {
			v, err := ask("Plaintext, no TLS? (usual for a local server) y/n", "n")
			if err != nil {
				return err
			}
			o.plaintext = strings.HasPrefix(strings.ToLower(v), "y")
		}
	case initWS:
		if o.message == "" {
			v, err := ask("Message to send (the server should echo it)", "ping")
			if err != nil {
				return err
			}
			o.message = v
		}
	}
	if o.duration == 0 && o.mode != initHAR {
		def := "30s"
		if o.mode == initQuick {
			def = "10s"
		}
		if o.mode == initCompare {
			def = "10s"
			fmt.Fprintln(w, "(compare runs 6 rounds per side of this length, about 2 minutes for 10s)")
		}
		v, err := askUntil("How long to measure", def, func(s string) error {
			d, err := parseDurationArg(s)
			if err != nil || d < time.Second {
				return errors.New("write it like 10s, 1m or 30")
			}
			return nil
		})
		if err != nil {
			return err
		}
		o.duration, _ = parseDurationArg(v)
	}
	if !o.set["output"] && !o.set["o"] {
		v, err := ask("Save the config as", o.output)
		if err != nil {
			return err
		}
		o.output = v
	}
	if o.output != "-" && !o.force {
		if _, err := os.Stat(o.output); err == nil {
			v, err := ask(o.output+" exists. Overwrite? y/n", "n")
			if err != nil {
				return err
			}
			if !strings.HasPrefix(strings.ToLower(v), "y") {
				return fmt.Errorf("kept %s; run again with -o another.yaml", o.output)
			}
			o.force = true
		}
	}
	fmt.Fprintln(w)
	return nil
}

func positiveInt(s string) error {
	if n, err := strconv.Atoi(s); err != nil || n < 1 {
		return errors.New("write a whole number above 0")
	}
	return nil
}

func fillInitDefaults(o *initOpts) {
	if o.duration == 0 {
		o.duration = 30 * time.Second
		if o.mode == initQuick || o.mode == initCompare {
			o.duration = 10 * time.Second
		}
	}
	if o.conc == 0 {
		o.conc = 10
		if o.mode == initMax {
			o.conc = 50
		}
	}
	if o.mode == initRate && o.rate == 0 {
		o.rate = 100
	}
	if o.mode == initWS && o.message == "" {
		o.message = "ping"
	}
	if o.mode == initGRPC && o.data == "" {
		o.data = "{}"
	}
	if o.name == "" {
		o.name = initName(*o)
	}
}

// initName is a run name from the host and mode: "api-example-com-rate".
func initName(o initOpts) string {
	host := o.url
	if u, err := url.Parse(o.url); err == nil && u.Hostname() != "" {
		host = u.Hostname()
	} else if h, _, err := net.SplitHostPort(o.url); err == nil {
		host = h
	}
	if o.mode == initHAR {
		host = strings.TrimSuffix(filepath.Base(o.har), filepath.Ext(o.har))
	}
	var b strings.Builder
	for _, r := range strings.ToLower(host) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	n := strings.Trim(b.String(), "-")
	if n == "" {
		n = "my-service"
	}
	return n + "-" + o.mode
}

func checkInitInputs(o initOpts) error {
	if o.mode == initHAR {
		if o.har == "" {
			return errors.New("--mode har needs --har FILE (a recording from your browser's DevTools > Network > Save all as HAR)")
		}
		if _, err := os.Stat(o.har); err != nil {
			return fmt.Errorf("cannot read the HAR file: %v", err)
		}
		return nil
	}
	if o.url == "" {
		return errors.New("which URL? e.g. brench init https://api.example.com/health")
	}
	if err := checkInitURL(o.mode, o.url); err != nil {
		return err
	}
	switch o.mode {
	case initCompare:
		if o.urlB == "" {
			return errors.New("--mode compare needs the second URL: --url-b URL")
		}
		if err := checkInitURL(initCompare, o.urlB); err != nil {
			return fmt.Errorf("--url-b: %v", err)
		}
	case initGRPC:
		if !strings.Contains(o.grpcMethod, "/") {
			return errors.New("--mode grpc needs --grpc-method package.Service/Method, e.g. helloworld.Greeter/SayHello")
		}
	}
	return nil
}

// checkInitURL says what is wrong with a target, in words a beginner can act on.
func checkInitURL(mode, raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("a URL is needed")
	}
	if mode == initGRPC {
		hp := strings.TrimPrefix(raw, "grpc://")
		if _, port, err := net.SplitHostPort(hp); err != nil || port == "" {
			return fmt.Errorf("%q: a gRPC target is host:port, e.g. api.example.com:443 or 127.0.0.1:50051", raw)
		}
		return nil
	}
	if !strings.Contains(raw, "://") {
		s := "https://"
		if mode == initWS {
			s = "wss://"
		}
		return fmt.Errorf("%q has no scheme: did you mean %s%s ?", raw, s, raw)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return fmt.Errorf("%q is not a URL", raw)
	}
	switch mode {
	case initWS:
		if u.Scheme != "ws" && u.Scheme != "wss" {
			return fmt.Errorf("a WebSocket URL starts with ws:// or wss://, not %s://", u.Scheme)
		}
	default:
		if u.Scheme != "http" && u.Scheme != "https" {
			return fmt.Errorf("want an http:// or https:// URL, not %s:// (WebSocket: --mode ws; gRPC: --mode grpc with host:port)", u.Scheme)
		}
	}
	return nil
}

// initTargetWarnings are polite notes about where the load will go.
func initTargetWarnings(mode, raw string) []string {
	host := raw
	if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
		host = u.Hostname()
	} else if h, _, err := net.SplitHostPort(strings.TrimPrefix(raw, "grpc://")); err == nil {
		host = h
	}
	if host == "" {
		return nil
	}
	var out []string
	if private, loop := initIsPrivate(host); loop {
		out = append(out, "this target is on your own machine: add --allow-private when you run it (brench blocks loopback by default). The server and brench will share CPUs, so treat the numbers as rough.")
	} else if private {
		out = append(out, "this target is on a private network: add --allow-private when you run it, and only if you own it or may test it.")
	} else {
		out = append(out, "only benchmark services you own or have permission to test. Load from brench can look like an attack to a provider's firewall.")
	}
	l := strings.ToLower(host)
	if strings.Contains(l, "prod") || strings.Contains(l, "live") {
		out = append(out, "this looks like production. Start small (--rate 10 -d 10s), tell the people on call, and prefer a staging copy.")
	}
	return out
}

func initIsPrivate(host string) (private, loopback bool) {
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return true, true
	}
	ips := []net.IP{net.ParseIP(host)}
	if ips[0] == nil {
		var err error
		if ips, err = initLookup(host); err != nil {
			return false, false
		}
	}
	for _, ip := range ips {
		switch {
		case ip.IsLoopback() || ip.IsUnspecified():
			return true, true
		case ip.IsPrivate() || ip.IsLinkLocalUnicast():
			private = true
		}
	}
	return private, false
}

// validateInitConfig loads text exactly as brench run -f would.
func validateInitConfig(text string) error {
	dir, err := os.MkdirTemp("", "brench-init-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	p := filepath.Join(dir, "brench.yaml")
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		return err
	}
	ro := runOptions{configPath: p, allowPrivate: true, set: map[string]bool{}}
	full, limits, _, err := ro.testConfig(func(string) string { return "" })
	if err != nil {
		return err
	}
	return loadtest.ValidateConfig(full, limits)
}

// yq quotes a string for YAML (JSON strings are valid YAML).
func yq(s string) string { return strconv.Quote(s) }

func renderInitConfig(o initOpts) string {
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }
	// kv writes "key: value" with its comment in the file's comment column,
	// whatever the value's width
	kv := func(key string, val any, comment string) {
		fmt.Fprintf(&b, "%-26s # %s\n", fmt.Sprintf("%s: %v", key, val), comment)
	}
	secs := int(o.duration / time.Second)
	file := o.output
	if file == "-" {
		file = "brench.yaml"
	}
	w("%s", schemaModeline)
	w("# Made by `brench init`. Every field is explained in docs/guide/config.md.\n")
	w("# Run it:\n#   %s\n", strings.Join(initCommand(o, file), " "))
	w("# Flags override the file, e.g. a longer run: add -d 2m\n")
	w("# Add --seed N to repeat the random template values ({{randInt}}, uuid) run to run.\n#\n")
	switch o.mode {
	case initQuick:
		w("# Quick check: %d connections for %d s. Each connection sends its next\n", o.conc, secs)
		w("# request as soon as the last answer arrives (closed model). Good for\n")
		w("# \"is it up and how fast is a typical request?\". It cannot show queueing:\n")
		w("# for \"what do users wait at N req/s?\" use requestsPerSecond (see below).\n")
	case initMax:
		w("# Find max throughput: %d connections, started gradually, after a warmup\n", o.conc)
		w("# that is not counted. Throughput (req/s) is the answer here; latency is\n")
		w("# service time only. Raise workers (or -c) until req/s stops growing and\n")
		w("# p99 shoots up: that is the knee. Then test below it at a fixed rate.\n")
	case initRate:
		w("# Fixed rate (open model): %d requests every second on a schedule, whether\n", o.rate)
		w("# or not earlier ones came back, like real users. Latency is measured from\n")
		w("# when each request was due, so queueing behind a slow server counts.\n")
		w("# The assertions make it an SLO check: exit code 1 when one fails.\n")
	case initCompare:
		w("# Compare two URLs: this file sets the shared load; brench vs runs A and B\n")
		w("# in interleaved rounds (6 per side of %d s each) and says whether B is\n", secs)
		w("# significantly faster or slower, with a confidence interval.\n")
		w("#   A: %s\n#   B: %s\n", o.url, o.urlB)
	case initGRPC:
		w("# gRPC: %d connections calling %s for %d s. brench finds the\n", o.conc, o.grpcMethod, secs)
		w("# message types by server reflection (or set protoFiles / protoset).\n")
		w("# Streaming methods work too; see docs/guide/grpc.md.\n")
	case initWS:
		w("# WebSocket echo: %d connections, each sends the message and waits for the\n", o.conc)
		w("# reply (one round trip = one request in the report). Other modes:\n")
		w("# connect (handshakes) and subscribe (a feed); see docs/guide/websocket.md.\n")
	}
	w("\nname: %s\n", yq(o.name))
	switch o.mode {
	case initGRPC:
		w("protocol: grpc\n")
		w("url: %s                # host:port\n", yq(strings.TrimPrefix(o.url, "grpc://")))
		w("grpc:\n")
		w("  method: %s\n", yq(o.grpcMethod))
		w("  data: %s                 # the request, as protobuf JSON\n", yq(o.data))
		w("  plaintext: %t             # true = no TLS (h2c), usual for local servers\n", o.plaintext)
		w("  # insecure: true          # TLS without checking the certificate (self-signed test servers)\n")
		w("# headers:                  # sent as gRPC metadata\n")
		w("#   authorization: ${env:TOKEN}\n")
	case initWS:
		w("protocol: websocket\n")
		w("url: %s\n", yq(o.url))
		w("websocket:\n")
		w("  mode: echo                # echo | connect | subscribe\n")
		w("  message: %s\n", yq(o.message))
		w("  # expect: \"ping\"          # every reply must contain this, else it counts as an error\n")
	default:
		w("url: %s\n", yq(o.url))
		w("method: GET\n")
		w("# headers:                  # uncomment to send headers\n")
		w("#   Accept: application/json\n")
		w("#   Authorization: ${env:TOKEN}   # filled from the TOKEN environment variable at run time;\n")
		w("#                                 # reports never store it\n")
		w("# body: '{\"name\": \"x\"}'      # for POST/PUT; set method: POST and a Content-Type header\n")
	}
	w("\n")
	switch o.mode {
	case initRate:
		kv("requestsPerSecond", o.rate, "the load you expect at peak")
		kv("maxInFlight", max(o.rate, 50), "more open at once than this -> counted as dropped, never hidden")
		w("warmupSeconds: 5           # sent first, left out of every number\n")
	case initMax:
		kv("workers", o.conc, "connections; raise until req/s stops growing")
		w("rampUpSeconds: 5           # start connections gradually\n")
		w("warmupSeconds: 5           # sent first, left out of every number\n")
		w("# requestsPerSecond: 0      # set a number to switch to the fixed-rate (open) model\n")
	default:
		kv("workers", o.conc, "connections (closed model)")
		w("# requestsPerSecond: 100    # uncomment for a fixed rate (open model): latency from the\n")
		w("#                           # intended send time, so queueing shows (coordinated omission)\n")
		w("# warmupSeconds: 3          # load sent first and left out of every number\n")
	}
	kv("durationSeconds", secs, "how long to measure")
	w("timeoutSeconds: 10         # a request slower than this counts as an error\n")
	if o.mode != initHAR {
		w("\n# TLS and connections: uncomment what you need (docs/guide/config.md).\n")
		w("# The same as --cacert, -k, --tls-min, --connect-timeout and --resolve.\n")
		w("# tls:\n")
		w("#   caFile: ca.pem           # trust a private CA (caPem: inline PEM works too)\n")
		w("#   # insecure: true         # skip certificate checks: self-signed test servers only\n")
		w("#   # minVersion: \"1.3\"\n")
		if o.mode != initGRPC && o.mode != initWS {
			w("# http:\n")
			w("#   version: \"1.1\"           # auto | 1.1 | 2\n")
		}
		w("# connection:\n")
		w("#   connectTimeoutMs: 2000\n")
		if o.mode != initGRPC && o.mode != initWS {
			w("#   # maxConns: 50           # per host; waiting for one counts in latency\n")
		}
		w("#   # resolve: [\"api.example.com:443:203.0.113.7\"]   # dial this address instead\n")
	}
	w("\n# Pass/fail rules. brench exits 1 when one fails, so CI can gate on it.\n")
	w("assertions:\n")
	w("  maxErrorRate: 1          # percent of requests that may fail\n")
	switch o.mode {
	case initRate:
		w("  maxP99Ms: 500            # your SLO: 99 in 100 requests faster than this\n")
		w("  minRps: %d              # we really did offer the load we meant to\n", max(1, o.rate*95/100))
	case initMax, initCompare:
		w("  # minRps: 1000           # fail if throughput drops below this\n")
	default:
		w("  # maxP99Ms: 500          # 99 in 100 requests faster than this (milliseconds)\n")
		w("  # maxP95Ms: 200\n")
	}
	return b.String()
}

// initCommand is the command that runs the generated config.
func initCommand(o initOpts, file string) []string {
	var cmd []string
	if o.mode == initCompare {
		cmd = []string{"brench", "vs", shellQuote(o.url), shellQuote(o.urlB), "-f", shellQuote(file)}
	} else {
		cmd = []string{"brench", "run", "-f", shellQuote(file)}
	}
	if o.mode == initHAR {
		// The imported file keeps its own load; flags given to init go on the command.
		if o.set["d"] || o.set["duration"] {
			cmd = append(cmd, "-d", strconv.Itoa(int(o.duration/time.Second))+"s")
		}
		if o.set["c"] || o.set["concurrency"] {
			cmd = append(cmd, "-c", strconv.Itoa(o.conc))
		}
	}
	priv := false
	for _, u := range append([]string{o.url, o.urlB}, o.harURLs...) {
		if u == "" {
			continue
		}
		for _, w := range initTargetWarnings(o.mode, u) {
			if strings.Contains(w, "--allow-private") {
				priv = true
			}
		}
	}
	if priv {
		cmd = append(cmd, "--allow-private")
	}
	return cmd
}

// shellQuote quotes s for a POSIX shell unless every byte is one a shell
// leaves alone (letters, digits and @%+=:,./_-). Braces, brackets, ~, !, #,
// backslashes and whitespace all change what a pasted command does.
func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		safe := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("@%+=:,./_-", c) >= 0
		if !safe {
			return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
		}
	}
	return s
}

func (a *App) initNext(o initOpts, w io.Writer) {
	file := o.output
	if file == "-" {
		file = "brench.yaml"
	}
	if o.output != "-" && o.mode != initHAR { // brench import already said so
		fmt.Fprintf(w, "Wrote %s.\n", o.output)
	}
	if o.mode != initHAR && !o.asked { // the questions already showed the notes
		for _, n := range initTargetWarnings(o.mode, o.url) {
			a.initSay(w, "note: "+n, 6)
		}
	}
	// the command stays on one line so it can be copied whole
	head := "Run it:"
	if o.output == "-" {
		head = "The config went to stdout. Saved as brench.yaml, it runs with:"
	}
	fmt.Fprintf(w, "\n%s\n  %s\n", head, strings.Join(initCommand(o, file), " "))
	if o.mode == initHAR {
		a.initSay(w, "  (secrets in the recording became ${env:NAME} placeholders: set those variables first)", 3)
	}
	fmt.Fprintln(w, "\nUseful next:")
	a.initRow(w, "brench doctor", 27, "check this machine before numbers you care about")
	a.initRow(w, "add --share-dir out/", 27, "an HTML report, poster and badge from the run")
	a.initRow(w, "edit "+file, 27, "the comments say what each line does; docs/guide/config.md has every field")
}

// initSay prints s word-wrapped to the terminal width (when w is a terminal
// of known size): continuation lines keep s's leading spaces plus hang more,
// so a wrapped note or menu item stays readable at 60 columns instead of
// breaking mid-word at the terminal's edge.
func (a *App) initSay(w io.Writer, s string, hang int) {
	for _, l := range a.initWrap(w, s, hang) {
		fmt.Fprintln(w, l)
	}
}

func (a *App) initWrap(w io.Writer, s string, hang int) []string {
	width := a.lineWidth(w)
	if width <= 0 || tui.VisibleWidth(s) <= width {
		return []string{s}
	}
	lead := len(s) - len(strings.TrimLeft(s, " "))
	lines := wrapText(s[lead:], max(width-lead-hang, 20))
	for i := range lines {
		in := lead
		if i > 0 {
			in += hang
		}
		// a URL or path longer than the line moves left to fit, never split
		lines[i] = strings.Repeat(" ", min(in, max(width-tui.VisibleWidth(lines[i]), 0))) + lines[i]
	}
	return lines
}

// initRow prints "  left  desc" with desc in a column col runes from the
// left edge, wrapped under itself; on a terminal too narrow for a useful
// column the description goes on the next line instead.
func (a *App) initRow(w io.Writer, left string, col int, desc string) {
	width := a.lineWidth(w)
	pad := max(col-2-tui.VisibleWidth(left), 2)
	head := "  " + left + strings.Repeat(" ", pad)
	if width > 0 && width-tui.VisibleWidth(head) < 24 {
		fmt.Fprintln(w, "  "+left)
		a.initSay(w, "      "+desc, 0)
		return
	}
	if width <= 0 {
		fmt.Fprintln(w, head+desc)
		return
	}
	lines := wrapText(desc, max(width-tui.VisibleWidth(head), 20))
	for i, l := range lines {
		if i == 0 {
			fmt.Fprintln(w, head+l)
		} else {
			fmt.Fprintln(w, strings.Repeat(" ", tui.VisibleWidth(head))+l)
		}
	}
}

// cleanAnswer drops what a terminal sends for keys a line prompt cannot use:
// arrow and function keys (ESC [ ... or ESC O x, typed into a Unix terminal
// in cooked mode, or a console with VT input on), a lone ESC and other
// control characters (Ctrl-D, Ctrl-Z typed mid-line). Tabs become spaces.
func cleanAnswer(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == 0x1b:
			if i+1 < len(s) && s[i+1] == '[' {
				j := i + 2
				for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
					j++
				}
				i = j
			} else if i+1 < len(s) && s[i+1] == 'O' {
				i += 2
			}
		case c == '\t':
			b.WriteByte(' ')
		case c < 0x20 || c == 0x7f:
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}
