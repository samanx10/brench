package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/samanx10/brench/internal/flagx"
	"github.com/samanx10/brench/internal/loadtest"
)

// `brench init --template NAME [URL]`: a known-good, commented starting
// config in one command, no questions (k6 new --template). The wizard's
// modes stay as they are; templates add the shapes it does not make.

type initTemplate struct {
	name, about, defURL string
	// body renders the file; u is the URL (quoted for YAML by the caller).
	body func(u, name, file string) string
}

var initTemplates = []initTemplate{
	{"api", "a REST endpoint at a fixed rate, with response checks and an SLO", "http://127.0.0.1:8080/health", tmplAPI},
	{"scenario", "log in, then call the API with the token (extract and checks)", "http://127.0.0.1:8080", tmplScenario},
	{"llm", "an OpenAI-compatible chat endpoint as plain HTTP (see brench llm for tokens)", "http://127.0.0.1:11434/v1", tmplLLM},
	{"ws", "a WebSocket echo server: round trips per connection", "ws://127.0.0.1:8080/ws", tmplWS},
	{"grpc", "a unary gRPC method found by server reflection", "127.0.0.1:50051", tmplGRPC},
}

func templateNames() []string {
	out := make([]string, len(initTemplates))
	for i, t := range initTemplates {
		out[i] = t.name
	}
	return out
}

// takeTemplateFlag finds --template NAME (or --template=NAME, -t NAME) in
// args and returns the name and the other arguments.
func takeTemplateFlag(args []string) (name string, rest []string, ok bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--template" || a == "-template" || a == "-t":
			if i+1 < len(args) {
				name, ok = args[i+1], true
				i++
				continue
			}
			return "", nil, true // a missing name: initTemplate says so
		case strings.HasPrefix(a, "--template=") || strings.HasPrefix(a, "-template="):
			_, name, _ = strings.Cut(a, "=")
			ok = true
			continue
		}
		rest = append(rest, a)
	}
	return name, rest, ok
}

func (a *App) initTemplate(name string, args []string) int {
	if name == "" || name == "list" {
		if name == "" {
			fmt.Fprintln(a.stderr, "brench init: --template needs a name:")
		}
		w := a.stdout
		if name == "" {
			w = a.stderr
		}
		for _, t := range initTemplates {
			fmt.Fprintf(w, "  %-9s %s\n", t.name, t.about)
		}
		if name == "" {
			return ExitUsage
		}
		return ExitOK
	}
	var t *initTemplate
	for i := range initTemplates {
		if initTemplates[i].name == strings.ToLower(name) {
			t = &initTemplates[i]
		}
	}
	if t == nil {
		msg := fmt.Sprintf("brench init: unknown template %q: want one of %s", name, strings.Join(templateNames(), ", "))
		if s := flagx.Suggest(strings.ToLower(name), templateNames()); len(s) > 0 {
			msg += fmt.Sprintf(" (did you mean %s?)", s[0])
		}
		fmt.Fprintln(a.stderr, msg)
		return ExitUsage
	}
	fs := flag.NewFlagSet("init --template", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	output, cfgName, force := "brench.yaml", "", false
	fs.StringVar(&output, "o", output, "")
	fs.StringVar(&output, "output", output, "")
	fs.StringVar(&cfgName, "name", "", "")
	fs.BoolVar(&force, "force", false, "")
	var yes bool
	fs.BoolVar(&yes, "y", false, "") // accepted: a template never asks
	fs.BoolVar(&yes, "yes", false, "")
	var pos []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				a.showHelp(initHelp)
				return ExitOK
			}
			fmt.Fprintf(a.stderr, "brench init --template: %v (a template takes a URL, -o, --name and --force; edit the file for the rest)\n", flagx.Explain(err, fs))
			return ExitUsage
		}
		args = fs.Args()
		if len(args) > 0 {
			pos, args = append(pos, args[0]), args[1:]
		}
	}
	if len(pos) > 1 {
		fmt.Fprintf(a.stderr, "brench init --template: want at most one URL, got %d (%s)\n", len(pos), strings.Join(pos, " "))
		return ExitUsage
	}
	u := t.defURL
	if len(pos) == 1 {
		u = localShorthand(pos[0])
	}
	mode := map[string]string{"ws": initWS, "grpc": initGRPC}[t.name]
	if mode == "" {
		mode = initQuick
	}
	if err := checkInitURL(mode, u); err != nil {
		fmt.Fprintf(a.stderr, "brench init --template %s: %v\n", t.name, err)
		return ExitUsage
	}
	if cfgName == "" {
		cfgName = t.name
		if p, err := url.Parse(u); err == nil && p.Hostname() != "" {
			cfgName = t.name + " " + p.Hostname()
		}
	}
	if output != "-" && !force {
		if _, err := os.Stat(output); err == nil {
			fmt.Fprintf(a.stderr, "brench init: %s already exists; pass --force to overwrite it, or -o another.yaml\n", output)
			return ExitUsage
		}
	}
	file := output
	if file == "-" {
		file = "brench.yaml"
	}
	text := schemaModeline + t.body(u, cfgName, file) // editor autocomplete, as init and import write
	if err := validateTemplateConfig(text); err != nil {
		fmt.Fprintf(a.stderr, "brench init: the %s template would not load with %s: %v\n", t.name, u, err)
		return ExitUsage
	}
	ui := a.stdout
	if output == "-" {
		fmt.Fprint(a.stdout, text)
		ui = a.stderr
	} else if err := writeFileAtomic(output, []byte(text)); err != nil {
		fmt.Fprintf(a.stderr, "brench init: %v\n", err)
		return ExitRunFailed
	} else {
		_ = os.Chmod(output, 0o644)
		fmt.Fprintf(ui, "Wrote %s (template %s).\n", output, t.name)
	}
	for _, w := range initTargetWarnings(mode, u) {
		a.initSay(ui, "note: "+w, 6)
	}
	run := "brench run -f " + shellQuote(file)
	if strings.Contains(templateRunLine(text), "--allow-private") {
		run += " --allow-private"
	}
	fmt.Fprintf(ui, "\nRun it:\n  %s\n", run)
	fmt.Fprintf(ui, "\nThe comments say what to change; every field is in docs/guide/config.md.\n")
	return ExitOK
}

// templateRunLine is the "#   brench run ..." line of a template.
func templateRunLine(text string) string {
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "#   brench ") {
			return l
		}
	}
	return ""
}

// runHint is the command line a template's header shows.
func runHint(file, u string) string {
	cmd := "brench run -f " + shellQuote(file)
	for _, w := range initTargetWarnings("", u) {
		if strings.Contains(w, "--allow-private") {
			return cmd + " --allow-private"
		}
	}
	return cmd
}

func joinURL(base, p string) string { return strings.TrimRight(base, "/") + p }

func tmplAPI(u, name, file string) string {
	return `# Made by ` + "`brench init --template api`" + `. Every field: docs/guide/config.md.
# Run it:
#   ` + runHint(file, u) + `
#
# A fixed rate (open model): 50 requests every second whether or not earlier
# ones came back, so queueing behind a slow server shows in the latency. Each
# response is checked; the SLO decides pass or fail (exit code 1) for CI.

name: ` + yq(name) + `
url: ` + yq(u) + `
method: GET
headers:
  Accept: application/json
  # Authorization: Bearer ${env:TOKEN}   # filled from TOKEN when the file loads; reports never store it

requestsPerSecond: 50        # the load you expect at peak
maxInFlight: 100             # more open at once -> counted as dropped, never hidden
warmupSeconds: 3             # sent first, left out of every number
durationSeconds: 30
timeoutSeconds: 10

check:                       # looked at on every response, counted in the report
  - status: 2xx
  - maxMs: 500
  # - json: data.id          # the JSON field is there
  # - header: Content-Type
  #   contains: json

slo: "p99<500ms, error-rate<1%, checks>99%"
`
}

func tmplScenario(u, name, file string) string {
	base := strings.TrimRight(u, "/")
	return `# Made by ` + "`brench init --template scenario`" + `. Every field: docs/guide/config.md.
# Run it:
#   ` + runHint(file, u) + `
#
# A sequence scenario: every iteration logs in, then uses the token, like one
# user. extract pulls values out of a response; later steps use them as
# {{.Vars.NAME}}. Change the paths, the body and the JSON paths to your API.
# Set PASSWORD in the environment first (${env:PASSWORD}; never stored).

name: ` + yq(name) + `
workers: 10                  # virtual users, each running the steps in order
durationSeconds: 30
timeoutSeconds: 10

scenario:
  mode: sequence
  cookies: true              # a cookie jar per user, emptied each iteration
  steps:
    - name: log in
      method: POST
      url: ` + yq(base+"/login") + `
      headers:
        Content-Type: application/json
      body: '{"username": "demo", "password": "${env:PASSWORD}"}'
      extract:
        token: access_token  # JSON path in the login response
        user_id: user.id
      check:
        - status: 200
        - json: access_token
    - name: my profile
      method: GET
      url: ` + yq(base+"/users/{{.Vars.user_id}}") + `
      headers:
        Authorization: "Bearer {{.Vars.token}}"
      check:
        - status: 200
      thinkTimeMs: 500       # a pause like a person's
    - name: list items
      method: GET
      url: ` + yq(base+"/items?limit=20") + `
      headers:
        Authorization: "Bearer {{.Vars.token}}"
      check:
        - status: 2xx

slo: "p99<800ms, error-rate<1%, checks>99%"
`
}

func tmplLLM(u, name, file string) string {
	return `# Made by ` + "`brench init --template llm`" + `. Every field: docs/guide/config.md.
# Run it:
#   ` + runHint(file, u) + `
#
# An OpenAI-compatible chat endpoint (vLLM, Ollama, llama.cpp, LM Studio,
# OpenRouter ...) benchmarked as plain HTTP: whole responses, at a low fixed
# rate. For streaming numbers (time to first token, tokens per second, a
# concurrency sweep) use brench llm instead:
#   brench llm --base-url ` + u + ` --model MODEL -c 1,4,16
# Set the model below, and OPENAI_API_KEY if your server needs a key.

name: ` + yq(name) + `
url: ` + yq(joinURL(u, "/chat/completions")) + `
method: POST
headers:
  Content-Type: application/json
  # Authorization: Bearer ${env:OPENAI_API_KEY}
body: '{"model": "MODEL", "max_tokens": 64, "temperature": 0, "messages": [{"role": "user", "content": "Say hello in five words."}]}'

requestsPerSecond: 2         # LLM calls are slow and costly: start low
maxInFlight: 16
durationSeconds: 60
timeoutSeconds: 60

check:
  - status: 200
  - json: choices.0.message.content

slo: "p95<10000ms, error-rate<1%"
`
}

func tmplWS(u, name, file string) string {
	return `# Made by ` + "`brench init --template ws`" + `. Every field: docs/guide/websocket.md.
# Run it:
#   ` + runHint(file, u) + `
#
# WebSocket echo: each connection sends the message and waits for the reply;
# one round trip is one request in the report. Other modes: connect
# (handshakes per second) and subscribe (a server feed).

name: ` + yq(name) + `
protocol: websocket
url: ` + yq(u) + `
websocket:
  mode: echo                 # echo | connect | subscribe
  message: '{"type": "ping"}'
  # expect: "pong"           # every reply must contain this, else it counts as an error

workers: 20                  # open connections
durationSeconds: 30
timeoutSeconds: 10
`
}

func tmplGRPC(u, name, file string) string {
	return `# Made by ` + "`brench init --template grpc`" + `. Every field: docs/guide/grpc.md.
# Run it:
#   ` + runHint(file, u) + `
#
# A unary gRPC method: brench finds the message types by server reflection
# (or set protoFiles / protoset). List the methods with: brench grpc list ` + strings.TrimPrefix(u, "grpc://") + ` --plaintext

name: ` + yq(name) + `
protocol: grpc
url: ` + yq(strings.TrimPrefix(u, "grpc://")) + `
grpc:
  method: "grpc.health.v1.Health/Check"   # package.Service/Method
  data: '{}'                 # the request, as protobuf JSON
  plaintext: true            # no TLS (h2c), usual for local servers
# headers:                   # sent as gRPC metadata
#   authorization: ${env:TOKEN}

requestsPerSecond: 200
maxInFlight: 200
durationSeconds: 30
timeoutSeconds: 10

slo: "p99<100ms, error-rate<1%"
`
}

// validateTemplateConfig loads text as brench run -f would, with every
// ${env:NAME} set (a template names variables the user sets later).
func validateTemplateConfig(text string) error {
	dir, err := os.MkdirTemp("", "brench-init-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	p := filepath.Join(dir, "brench.yaml")
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		return err
	}
	env := func(string) string { return "set-later" }
	ro := runOptions{configPath: p, allowPrivate: true, set: map[string]bool{}}
	full, limits, _, err := ro.testConfig(env)
	if err != nil {
		return err
	}
	return loadtest.ValidateConfig(full, limits)
}
