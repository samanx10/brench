package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/flagx"
	"github.com/samanx10/brench/internal/importer"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

const curlHelp = `Usage:
  brench curl [run flags] -- curl <curl args...>
  brench curl <curl args...>
  brench curl [run flags] -- '<pasted curl command>'
  brench curl 'curl <url> ...' [run flags]   a pasted command first, flags after
  brench curl -                        read the curl command from stdin

Benchmarks the request a curl command describes, with every brench run flag.
Paste a command from your terminal or from the browser's "Copy as cURL" (bash
or cmd), with or without the leading curl. brench flags go before -- (or
before the word curl); without -- every argument is read as curl's.

Read from curl: the URL, -X/--request, -H/--header, -d/--data, --data-raw,
--data-binary, --data-urlencode (and @file), --json, -u/--user, -A/--user-agent,
-b/--cookie (name=value), -e/--referer, -G/--get, -I/--head, -m/--max-time,
--oauth2-bearer, -F/--form and --form-string (multipart body with a generated
boundary; name=value, name=@file uploads, name=<file, ;type= and ;filename=),
--variable and --expand-<option> (curl 8.3+: {{name}},
{{name:trim|json|url|b64|64dec}}, %NAME reads the environment), -K/--config FILE
(curl config syntax).
URL globs ([1-10], [01-10], [a-z], [1-10:2], {a,b}) become one weighted
scenario step per URL, at most 20; -g/--globoff sends brackets as written.
Output and transport options (-s, -o, -v, -L, --compressed, -k ...) do not
change the request and are ignored with a note. -T and --next are refused.

Flags:
      --print-config   print the config as YAML instead of running (save it and
                       use brench run -f); secrets become ${env:NAME}
                       placeholders
      --show-secrets   keep Authorization, Cookie, API-key and token values in
                       the printed config

Examples:
  brench curl -c 50 -d 30s -- curl -X POST https://api.example.com/items \
    -H 'Content-Type: application/json' -d '{"name":"x"}'
  brench curl https://api.example.com/health
  brench curl --print-config -- curl https://api.example.com/me \
      -H "Authorization: Bearer $TOKEN" > me.yaml
`

const importHelp = `Usage:
  brench import har <file.har> [flags]
  brench import openapi <spec.yaml|spec.json> [flags]
  brench import http <requests.http> [--env NAME] [flags]
  brench import postman <collection.json> [-e environment.json] [flags]
  brench import bruno <collection-folder> [--env NAME] [flags]
  brench import mcp <URL> [flags]

Turns a browser recording, an API description or the requests you already
keep (REST Client / JetBrains .http files, Postman, Bruno) into a brench
config file (YAML on stdout, or -o PATH). Run it with brench run -f PATH.
Secrets (Authorization, Cookie, API-key and token headers, token-like query
and body fields) become ${env:NAME} placeholders that brench fills in from
the environment when it loads the file.

Common flags:
  -o, --output PATH       write the config here instead of stdout
      --name S            name for the run (default: the file name, or
                          info.title)
      --max-steps N       most steps to keep (default and maximum 20)

har: one scenario step per request, in order (sequence mode), with the pause
the browser made before the next request as thinkTimeMs.
      --show-secrets          keep secret values instead of placeholders
      --weighted              weighted mode instead: each distinct request once,
                              weighted by how often it was recorded (values are
                              still chained; a step waits until the step that
                              produces its value has run for that user)
      --include-host H        keep only this host and its subdomains (repeat, or
                              a,b)
      --exclude-static        leave out images, CSS, scripts, fonts and media
                              (default true; --exclude-static=false keeps them)
      --keep-browser-headers  keep sec-ch-*, sec-fetch-* and similar headers
      --no-dedupe             keep repeated identical requests (sequence mode)
      --no-think-time         no pauses between steps
      --keep-redirects        keep a recorded 3xx and the request that followed
                              it as two steps; by default they are one step
                              (named "GET /a -> /b"), since brench follows
                              redirects itself
      --keep-preflight        keep CORS preflights (OPTIONS the browser sent
                              itself)
      --keep-failed           keep requests that got no response (status 0:
                              blocked, cancelled or failed in the browser)
      --keep-cached           keep requests the browser answered from its cache
                              or a service worker (the server never saw them)
      --no-checks             no status checks; by default each step checks that
                              it gets the status the recording got
      --no-correlate          send recorded values as they are; by default a
                              value a response produced (JSON field, header,
                              Set-Cookie, hidden input) and a later request sent
                              back becomes an extract rule and {{.Vars.NAME}},
                              and cookies go to a per-user cookie jar (cookies:
                              true)

openapi (Swagger 2.0, OpenAPI 3.0 and 3.1): one weighted step per operation.
The spec may be a file or an http(s) URL (fetched with the run's safety rules:
private and loopback addresses need --allow-private; $refs on the spec's own
host are fetched too).
      --methods LIST          operations to import (default GET; e.g. GET,POST)
      --base-url URL          target instead of servers[0]
      --param NAME=VALUE      value for a path, query or header parameter
                              (repeat); beats examples and defaults in the spec
      --seed N                seed for values generated from schemas (default 0;
                              the same seed gives the same config)
      --no-generate           never invent values: skip operations whose
                              parameters or body have no example
      --allow-remote-refs     fetch $refs to http(s) URLs (off by default;
                              private and loopback addresses also need
                              --allow-private)
      --allow-private         fetch the spec or $refs from private and loopback
                              addresses
  Swagger 2.0 is read too (host, basePath, schemes, body/formData parameters,
  consumes/produces). External $refs to other files resolve relative to the
  spec. Path and required query parameters are filled from --param, example(s),
  schema example, default or the first enum value, else generated from the
  schema (types, formats such as uuid, date-time and email, enums, min/max,
  pattern, uniqueItems, required properties). Bodies: JSON,
  x-www-form-urlencoded, multipart and XML.
  Operations that still cannot be filled are skipped and listed.

http, postman, bruno: one request gives a plain config, several a sequence
scenario in file order (--weighted: a mix, weight 1 each). {{variables}} are
filled in from the file and the chosen environment; a value one request's
response sets (client.global.set, pm.environment.set, vars:post-response) and
a later one uses becomes an extract rule and {{.Vars.NAME}}; a status the
script asserts becomes a check. Scripts brench cannot read are listed as
"not imported", never dropped silently. The host must be written out or come
from a variable with a value: a request whose host stays a variable is skipped.
      --show-secrets          keep secret-looking values written in the file
      --weighted              a weighted mix instead of a sequence
  http (VS Code REST Client and JetBrains HTTP Client: .http, .rest):
      --env NAME              environment from http-client.env.json and
                              http-client.private.env.json next to the file, or
                              REST Client's environments in
                              .vscode/settings.json
      --env-file FILE         public environment file to use instead
      --private-env-file FILE private environment file; its values are never
                              written out, they become ${env:NAME} placeholders
  postman (collection v2.0/v2.1):
  -e, --environment FILE      exported Postman environment; secret values
                              become ${env:NAME} placeholders
      --folder NAME           import only this folder (Users or Users/Admin)
  bruno (a collection folder with bruno.json and .bru files):
      --env NAME              environment from environments/NAME.bru
      --folder NAME           import only this folder

Examples:
  brench import http api.http --env dev -o api.yaml
  brench import postman shop.json -e staging.json -o shop.yaml
  brench import har checkout.har --include-host api.example.com -o checkout.yaml
  brench import openapi openapi.yaml --base-url https://staging.example.com \
      -o api.yaml
  brench run -f api.yaml -c 20 -d 30s
`

// curl is `brench curl`.
func (a *App) curl(args []string) int {
	if len(args) == 0 || (len(args) == 1 && isHelpArg(args[0])) {
		a.showHelp(curlHelp)
		return ExitOK
	}
	var runArgs, curlArgs []string
	switch i, q := indexOf(args, "--"), quotedCurl(args); {
	case i >= 0:
		runArgs, curlArgs = args[:i], args[i+1:]
	case q >= 0:
		// brench curl 'curl https://... -H ...' -n 5: the quoted string is
		// the whole curl command, and every other word is a brench flag
		curlArgs = []string{args[q]}
		runArgs = append(append([]string(nil), args[:q]...), args[q+1:]...)
	default:
		if j := indexFunc(args, importer.IsCurlWord); j >= 0 {
			runArgs, curlArgs = args[:j], args[j:]
		} else {
			curlArgs = args
		}
	}
	printCfg, showSecrets := false, false
	takeOwn := func(list []string) []string {
		var out []string
		for _, x := range list {
			switch x {
			case "--print-config", "-print-config":
				printCfg = true
			case "--show-secrets", "-show-secrets":
				showSecrets = true
			default:
				out = append(out, x)
			}
		}
		return out
	}
	runArgs, curlArgs = takeOwn(runArgs), takeOwn(curlArgs)
	for _, x := range runArgs {
		if isHelpArg(x) {
			a.showHelp(curlHelp)
			return ExitOK
		}
	}

	if len(curlArgs) == 1 && (curlArgs[0] == "-" || strings.ContainsAny(curlArgs[0], " \t\n")) {
		text := curlArgs[0]
		if text == "-" {
			b, err := io.ReadAll(io.LimitReader(a.stdin, 4<<20))
			if err != nil {
				fmt.Fprintf(a.stderr, "brench curl: read stdin: %v\n", err)
				return ExitUsage
			}
			text = string(b)
		}
		split, err := importer.SplitCommand(text)
		if err != nil {
			fmt.Fprintf(a.stderr, "brench curl: %v\n", err)
			return ExitUsage
		}
		curlArgs = takeOwn(split)
	}
	if len(curlArgs) > 0 && importer.IsCurlWord(curlArgs[0]) {
		curlArgs = curlArgs[1:]
	}
	req, notes, err := importer.ParseCurl(curlArgs, importer.CurlOptions{})
	if err != nil {
		fmt.Fprintf(a.stderr, "brench curl: %v\n", err)
		if f := brenchFlagAmongCurl(err); f != "" {
			// brench curl --allow-private URL -H ...: with no -- every word
			// is curl's, so a brench flag lands in the curl command
			fmt.Fprintf(a.stderr, "%s is a brench flag: put brench flags before -- and the curl command after it, for example brench curl %s -- curl URL ...\n", f, f)
		}
		fmt.Fprintln(a.stderr, "Run 'brench help curl' for usage.")
		return ExitUsage
	}
	for _, n := range notes {
		if strings.HasPrefix(n, "-k/--insecure ignored") {
			// curl -k maps to brench --insecure (a flag of brench run).
			n = "curl -k/--insecure: TLS certificates are not checked in this run (brench --insecure)"
			runArgs = append([]string{"--insecure"}, runArgs...)
		}
		fmt.Fprintf(a.stderr, "note: %s\n", n)
	}
	cfg := importer.FromRequest(req)

	// The request comes from curl; a URL or config file among the run flags
	// would silently replace it.
	if _, rest, err := splitDistFlags(runArgs); err == nil {
		if o, err := parseRunArgs(rest, "print-config", "show-secrets"); err == nil {
			switch {
			case o.url != "":
				fmt.Fprintf(a.stderr, "brench curl: the URL comes from the curl command; %q is extra (put brench flags before --)\n", o.url)
				return ExitUsage
			case o.configPath != "":
				fmt.Fprintln(a.stderr, "brench curl: the config comes from the curl command: drop -f/--config")
				return ExitUsage
			}
			if printCfg {
				o.base = &cfg
				full, _, n2, err := o.testConfig(a.getenv)
				if err != nil {
					fmt.Fprintf(a.stderr, "brench curl: %v\n", err)
					return ExitUsage
				}
				for _, n := range n2 {
					fmt.Fprintf(a.stderr, "note: %s\n", n)
				}
				return a.printImported(full, "Generated by brench curl.", showSecrets, "")
			}
		} else if printCfg {
			fmt.Fprintf(a.stderr, "brench curl: %v\n", err)
			return ExitUsage
		}
	}
	a.baseConfig = &cfg
	defer func() { a.baseConfig = nil }()
	return a.runOrDist(runArgs)
}

// printImported replaces secrets in cfg (unless show) and writes it.
func (a *App) printImported(cfg models.TestConfig, header string, show bool, out string) int {
	names := importer.Secrets(&cfg, !show)
	return a.writeImported(cfg, header, out, names, importer.EnvNote(names))
}

// writeImported writes cfg as YAML to out ("" or "-" = stdout) under a
// comment header and tells the user how to run it and which environment
// variables (names) it needs. note goes to stderr when not empty.
func (a *App) writeImported(cfg models.TestConfig, header, out string, names []string, note string) int {
	return a.writeImportedRun(cfg, header, out, names, note, privateRunFlag(cfg))
}

// writeImportedRun is writeImported with extra flags (" --allow-private")
// on the command it suggests.
func (a *App) writeImportedRun(cfg models.TestConfig, header, out string, names []string, note, extra string) int {
	run := "brench run -f FILE" + extra
	if out != "" && out != "-" {
		run = "brench run -f " + filepath.ToSlash(out) + extra
	}
	h := header + "\nRun it: " + run + " (flags such as -c, -d and --rate override the file)."
	if len(names) > 0 {
		h += "\nSet these environment variables first: " + strings.Join(names, ", ") + "."
	}
	data, err := importer.YAML(cfg, h)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitRunFailed
	}
	data = append([]byte(schemaModeline), data...) // editor autocomplete (brench help schema)
	if out == "" || out == "-" {
		if _, err := a.stdout.Write(data); err != nil {
			return ExitRunFailed
		}
	} else {
		if err := os.WriteFile(out, data, 0o600); err != nil {
			fmt.Fprintf(a.stderr, "brench: write %s: %v\n", out, err)
			return ExitRunFailed
		}
		steps := 1
		if cfg.Scenario != nil {
			steps = len(cfg.Scenario.Steps)
		}
		fmt.Fprintf(a.stderr, "wrote %s (%d %s); run it with: %s\n", out, steps, plural(steps, "step", "steps"), run)
	}
	if note != "" {
		fmt.Fprintf(a.stderr, "note: %s\n", note)
	}
	return ExitOK
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func isHelpArg(s string) bool { return s == "-h" || s == "--help" || s == "-help" || s == "help" }

func indexOf(list []string, s string) int {
	for i, x := range list {
		if x == s {
			return i
		}
	}
	return -1
}

func indexFunc(list []string, f func(string) bool) int {
	for i, x := range list {
		if f(x) {
			return i
		}
	}
	return -1
}

// listFlag collects repeated or comma-separated values.
type listFlag []string

func (l *listFlag) String() string { return strings.Join(*l, ",") }
func (l *listFlag) Kind() string   { return "a list, for example a,b (or repeat the flag)" }
func (l *listFlag) Set(v string) error {
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			*l = append(*l, p)
		}
	}
	return nil
}

// paramFlag collects --param name=value.
type paramFlag map[string]string

func (p paramFlag) String() string { return "" }
func (p paramFlag) Kind() string   { return "name=value, for example --param id=42" }
func (p paramFlag) Set(v string) error {
	name, val, ok := strings.Cut(v, "=")
	if !ok || strings.TrimSpace(name) == "" {
		return fmt.Errorf("want name=value, got %q", v)
	}
	p[strings.TrimSpace(name)] = val
	return nil
}

// importFormats are the formats brench import reads.
var importFormats = []string{"har", "openapi", "http", "postman", "bruno", "mcp"}

// importCmd is `brench import har|openapi|http|postman|bruno|mcp`.
func (a *App) importCmd(args []string) int {
	if len(args) == 0 || isHelpArg(args[0]) {
		a.showHelp(importHelpText())
		return ExitOK
	}
	kind := args[0]
	switch kind {
	case "rest", "jetbrains", "vscode":
		kind = "http"
	case "bru":
		kind = "bruno"
	}
	if kind == "http" || kind == "postman" || kind == "bruno" {
		return a.importAPI(kind, args[1:])
	}
	if kind == "mcp" {
		return a.importMCP(args[1:])
	}
	if kind != "har" && kind != "openapi" {
		msg := fmt.Sprintf("brench import: unknown format %q", kind)
		if s := flagx.Suggest(kind, importFormats); len(s) > 0 {
			msg += fmt.Sprintf(" (did you mean 'brench import %s'?)", s[0])
		} else if kind == "swagger" || kind == "oas" {
			msg += " (did you mean 'brench import openapi'?)"
		} else if kind == "insomnia" || kind == "k6" {
			msg += " (brench imports har, openapi, http, postman and bruno; export to OpenAPI or HAR, or see docs/guide/import.md)"
		}
		// one write per line, so the terminal wrapper can wrap it on words
		fmt.Fprintln(a.stderr, msg)
		fmt.Fprintln(a.stderr, "Run 'brench help import' for usage.")
		return ExitUsage
	}

	fs := flag.NewFlagSet("import "+kind, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	var (
		out, name                       string
		showSecrets                     bool
		maxSteps                        int
		weighted, keepBrowser, noDedupe bool
		noThink, noCorrelate            bool
		keepRedirects, noChecks         bool
		keepPreflight, keepFailed       bool
		keepCached                      bool
		excludeStatic                   = true
		hosts, methods                  listFlag
		baseURL                         string
		params                          = paramFlag{}
		seed                            uint64
		noGenerate, allowRemote         bool
		allowPrivate                    bool
	)
	fs.StringVar(&out, "output", "", "")
	fs.StringVar(&out, "o", "", "")
	fs.StringVar(&name, "name", "", "")
	fs.IntVar(&maxSteps, "max-steps", importer.MaxSteps, "")
	if kind == "har" {
		fs.BoolVar(&showSecrets, "show-secrets", false, "")
		fs.BoolVar(&weighted, "weighted", false, "")
		fs.Var(&hosts, "include-host", "")
		fs.BoolVar(&excludeStatic, "exclude-static", true, "")
		fs.BoolVar(&keepBrowser, "keep-browser-headers", false, "")
		fs.BoolVar(&noDedupe, "no-dedupe", false, "")
		fs.BoolVar(&noThink, "no-think-time", false, "")
		fs.BoolVar(&noCorrelate, "no-correlate", false, "")
		fs.BoolVar(&keepRedirects, "keep-redirects", false, "")
		fs.BoolVar(&noChecks, "no-checks", false, "")
		fs.BoolVar(&keepPreflight, "keep-preflight", false, "")
		fs.BoolVar(&keepFailed, "keep-failed", false, "")
		fs.BoolVar(&keepCached, "keep-cached", false, "")
	} else {
		fs.Var(&methods, "methods", "")
		fs.StringVar(&baseURL, "base-url", "", "")
		fs.Var(params, "param", "")
		fs.Uint64Var(&seed, "seed", 0, "")
		fs.BoolVar(&noGenerate, "no-generate", false, "")
		fs.BoolVar(&allowRemote, "allow-remote-refs", false, "")
		fs.BoolVar(&allowPrivate, "allow-private", false, "")
	}
	var positional []string
	rest := args[1:]
	for {
		if err := fs.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				a.showHelp(importHelp)
				return ExitOK
			}
			fmt.Fprintf(a.stderr, "brench import %s: %v\nRun 'brench help import' for usage.\n", kind, flagx.Explain(err, fs))
			return ExitUsage
		}
		if fs.NArg() == 0 {
			break
		}
		positional = append(positional, fs.Arg(0))
		rest = fs.Args()[1:]
	}
	if len(positional) != 1 {
		fmt.Fprintf(a.stderr, "brench import %s: want one file, got %d arguments\nRun 'brench help import' for usage.\n", kind, len(positional))
		return ExitUsage
	}
	if maxSteps < 1 || maxSteps > importer.MaxSteps {
		fmt.Fprintf(a.stderr, "brench import %s: --max-steps must be between 1 and %d (a scenario holds at most %d steps)\n", kind, importer.MaxSteps, importer.MaxSteps)
		return ExitUsage
	}
	file := positional[0]
	remote := isURLArg(file)
	var data []byte
	var err error
	switch {
	case remote && kind == "har":
		fmt.Fprintf(a.stderr, "brench import har: %s is a URL: save the recording from your browser's Network tab and pass the file\n", file)
		return ExitUsage
	case remote:
		// The user named this URL, so it is fetched, with the run's safety
		// rules (private and loopback addresses need --allow-private).
		if data, err = refFetcher(allowPrivate)(file); err != nil {
			fmt.Fprintf(a.stderr, "brench import openapi: fetching %s: %v\n", file, err)
			return ExitUsage
		}
	default:
		if data, err = readInputFile(file); err != nil {
			fmt.Fprintf(a.stderr, "brench import %s: %v\n", kind, err)
			return ExitUsage
		}
	}

	var (
		cfg     models.TestConfig
		skipped []importer.Skipped
		env     []string
		corr    []importer.Correlation
		harRes  importer.HARResult
	)
	base := filepath.Base(file)
	if remote {
		base = urlBase(file)
	}
	if kind == "har" {
		var res importer.HARResult
		res, err = importer.ImportHARWith(data, importer.HAROptions{
			Weighted: weighted, IncludeHosts: hosts, KeepStatic: !excludeStatic, NoDedupe: noDedupe,
			NoThinkTime: noThink, MaxSteps: maxSteps, KeepBrowserHd: keepBrowser, NoCorrelate: noCorrelate,
			KeepRedirects: keepRedirects, NoChecks: noChecks,
			KeepPreflight: keepPreflight, KeepFailed: keepFailed, KeepCached: keepCached,
		})
		cfg, skipped, corr = res.Config, res.Skipped, res.Correlations
		harRes = res
		for _, n := range res.Notes {
			fmt.Fprintf(a.stderr, "note: %s\n", n)
		}
		if cfg.Name == "" {
			cfg.Name = strings.TrimSuffix(base, filepath.Ext(base))
		}
	} else {
		cfg, env, skipped, err = importer.ImportOpenAPI(data, importer.OpenAPIOptions{
			Methods: methods, BaseURL: baseURL, Params: params, MaxSteps: maxSteps,
			Path: file, AllowRemoteRefs: allowRemote || remote, Fetch: specRefFetcher(file, remote, allowRemote, allowPrivate),
			NoGenerate: noGenerate, Seed: seed,
			OnNote: func(n string) { fmt.Fprintf(a.stderr, "note: %s\n", n) },
		})
	}
	for _, s := range skipped {
		fmt.Fprintf(a.stderr, "skipped %s: %s\n", s.What, s.Why)
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench import %s: %s: %v\n", kind, base, err)
		return ExitUsage
	}
	if name != "" {
		cfg.Name = name
	}
	cfg.Workers = defaultConcurrency
	cfg.DurationSeconds = 30
	header := fmt.Sprintf("Imported by brench import %s from %s: %d %s, %s mode.", kind, base,
		len(cfg.Scenario.Steps), plural(len(cfg.Scenario.Steps), "step", "steps"), cfg.Scenario.Mode)
	if len(skipped) > 0 {
		header += fmt.Sprintf("\n%d skipped (listed on stderr when imported).", len(skipped))
	}
	if len(corr) > 0 {
		header += fmt.Sprintf("\n\nCorrelated automatically (%d; --no-correlate turns this off):", len(corr))
		for _, c := range corr {
			fmt.Fprintf(a.stderr, "correlated %s\n", c)
			header += "\n  " + c.String()
		}
		if cfg.Scenario.Cookies && cfg.Scenario.Mode == models.ScenarioWeighted {
			header += "\ncookies: true gives every virtual user its own cookie jar, kept for the whole run."
		} else if cfg.Scenario.Cookies {
			header += "\ncookies: true gives every virtual user its own cookie jar, emptied each iteration."
		}
		header += "\n"
	}
	if kind == "har" && err == nil {
		a.harSummary(cfg, harRes)
		if harRes.Checked > 0 {
			header += "\nEach step checks the status the recording got (--no-checks leaves them out); a replay that drifts from the recording shows as failed checks."
		}
	}
	if kind == "openapi" {
		// Example values in a spec are not secrets, and the placeholders for
		// its security schemes are final, so no redaction pass here.
		note := ""
		if len(env) > 0 {
			note = "the spec's security schemes became ${env:NAME} placeholders; set " + strings.Join(env, ", ") + " before running the config"
		}
		return a.writeImported(cfg, header, out, env, note)
	}
	return a.printImported(cfg, header, showSecrets, out)
}

// harSummary sums up what correlation did, so the user can check it before
// trusting the replay (the correlated lines above list each value): how many
// values and cookies are chained, the status checks, and values that look
// made by the server but could not be chained.
func (a *App) harSummary(cfg models.TestConfig, res importer.HARResult) {
	if cfg.Scenario == nil {
		return
	}
	vars, cookies := 0, 0
	from := map[int]bool{}
	for _, c := range res.Correlations {
		if c.Var == "" {
			cookies++
			continue
		}
		vars++
		from[c.From] = true
	}
	var parts []string
	if vars > 0 {
		parts = append(parts, fmt.Sprintf("%d %s chained from %d %s", vars, plural(vars, "value", "values"), len(from), plural(len(from), "response", "responses")))
	}
	if cookies > 0 {
		parts = append(parts, fmt.Sprintf("%d %s in the cookie jar", cookies, plural(cookies, "cookie", "cookies")))
	}
	if res.Checked > 0 {
		parts = append(parts, fmt.Sprintf("%d of %d steps check the recorded status (--no-checks leaves them out)", res.Checked, len(cfg.Scenario.Steps)))
	}
	if len(parts) > 0 {
		fmt.Fprintf(a.stderr, "summary: %s; try it once with brench run -f FILE -n 1 -c 1 and read the checks\n", strings.Join(parts, ", "))
	}
	for _, s := range res.Suggestions {
		fmt.Fprintf(a.stderr, "suggestion: %s\n", s)
	}
}

func isURLArg(s string) bool {
	l := strings.ToLower(s)
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://")
}

// urlBase names a fetched spec in the config header: the last path segment
// (openapi.yaml), else the host.
func urlBase(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	if b := path.Base(u.Path); b != "/" && b != "." && b != "" {
		return b
	}
	return u.Hostname()
}

// specRefFetcher fetches remote $refs. A spec fetched from a URL may load
// $refs on its own scheme and host without --allow-remote-refs (that is
// where its other files live); any other host needs the flag. Both go
// through refFetcher's safety rules.
func specRefFetcher(spec string, remote, allowRemote, allowPrivate bool) func(string) ([]byte, error) {
	fetch := refFetcher(allowPrivate)
	if !remote || allowRemote {
		return fetch
	}
	origin := func(raw string) string {
		u, err := url.Parse(raw)
		if err != nil {
			return ""
		}
		return strings.ToLower(u.Scheme + "://" + u.Host)
	}
	own := origin(spec)
	return func(u string) ([]byte, error) {
		if origin(u) != own {
			return nil, fmt.Errorf("it is on another host than the spec: brench does not fetch it unless you pass --allow-remote-refs")
		}
		return fetch(u)
	}
}

// refFetcher fetches remote $refs with the run's safety rules: http(s)
// only, private and loopback addresses refused (also after redirects and
// DNS) unless allowPrivate, 10 s timeout, at most 4 MiB.
func refFetcher(allowPrivate bool) func(string) ([]byte, error) {
	return func(u string) ([]byte, error) {
		if err := loadtest.ValidateTargetURL(u, allowPrivate); err != nil {
			return nil, err
		}
		resp, err := loadtest.NewGuardedClient(allowPrivate, 1, 10*time.Second).Get(u)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20+1))
		if err == nil && len(b) > 4<<20 {
			return nil, fmt.Errorf("larger than 4 MiB")
		}
		return b, err
	}
}

// quotedCurl is the index of an argument that holds a whole curl command in
// one string ("curl https://... -H ..."), or -1.
func quotedCurl(args []string) int {
	if indexFunc(args, importer.IsCurlWord) >= 0 {
		return -1 // curl given as words: a later "curl ..." string is a value
	}
	for i, a := range args {
		t := strings.TrimSpace(a)
		if w, _, ok := strings.Cut(t, " "); ok && importer.IsCurlWord(w) && strings.ContainsAny(t, " \t") {
			return i
		}
	}
	return -1
}

// brenchFlagAmongCurl is the flag a curl parse error names ("unknown curl
// option --allow-private") when it is a brench run flag, else "".
func brenchFlagAmongCurl(err error) string {
	rest, ok := strings.CutPrefix(err.Error(), "unknown curl option ")
	if !ok {
		return ""
	}
	f, _, _ := strings.Cut(rest, ":")
	f, _, _ = strings.Cut(f, " ")
	name := strings.TrimLeft(f, "-")
	if len([]rune(name)) < 2 {
		return "" // -c, -d, -n mean something else to curl
	}
	for _, n := range runFlagNames() {
		if n == name {
			return f
		}
	}
	return ""
}
