package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/flagx"
	"github.com/samanx10/brench/internal/importer"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// importMCPSection documents brench import mcp inside brench help import.
const importMCPSection = `mcp (Model Context Protocol servers on the Streamable HTTP transport): connects
to the endpoint as a client (initialize, notifications/initialized,
tools/list) and writes a weighted scenario: initialize and the initialized
notification as once steps (each virtual user opens its own session; the
Mcp-Session-Id is extracted and sent back), then one "tools/call NAME" step
per tool. Each tool step checks status 2xx, a JSON-RPC result (not an error)
and no "isError": true. Private and loopback addresses need --allow-private.
      --args FILE             arguments per tool, JSON or YAML:
                              {echo: {text: hi}}; values may hold templates
                              ({{randInt 1 100}}); tools with required
                              arguments and no entry are skipped
      --tools LIST            tools to call (default: every tool), such as
                              echo,add
      --weight NAME=N         a tool's weight (default 1; repeat)
      --include-destructive   also call tools marked destructiveHint: true
  -H, --header 'K: V'         send a header at import and in the config (repeat)
      --bearer TOKEN          Authorization: Bearer TOKEN, the same way
      --show-secrets          keep auth values instead of ${env:NAME}
                              placeholders
      --protocol-version V    protocol revision to ask for (default ` + importer.MCPProtocolVersion + `)
      --allow-private         connect to private and loopback addresses
`

const importMCPHelp = `Usage:
  brench import mcp <URL> [flags]

` + importMCPSection + `      -o, --output PATH       write the config here instead of stdout
      --name S                name for the run (default: the server's name)
      --max-steps N           most steps to keep, the 2 set-up steps included
                              (default and maximum 20)

Examples:
  brench import mcp https://mcp.example.com/mcp --bearer "$TOKEN" -o mcp.yaml
  brench import mcp https://mcp.example.com/mcp --args mcp-args.yaml --weight search=5 -o mcp.yaml
  brench run -f mcp.yaml -c 20 -d 30s
`

// importHelpText is brench help import: the har and openapi help with the
// mcp section before its examples.
func importHelpText() string {
	i := strings.Index(importHelp, "\nExamples:")
	if i < 0 {
		return importHelp + "\n" + importMCPSection
	}
	return importHelp[:i] + "\n" + importMCPSection + importHelp[i:]
}

// headerFlag collects -H 'Name: value'.
type headerFlag map[string]string

func (h headerFlag) String() string { return "" }
func (h headerFlag) Kind() string   { return "'Name: value', for example -H 'X-Tenant: acme'" }
func (h headerFlag) Set(v string) error {
	name, val, ok := strings.Cut(v, ":")
	if !ok || strings.TrimSpace(name) == "" || strings.ContainsAny(strings.TrimSpace(name), " \t") {
		return fmt.Errorf("want 'Name: value', got %q", v)
	}
	h[strings.TrimSpace(name)] = strings.TrimSpace(val)
	return nil
}

// weightFlag collects --weight name=N.
type weightFlag map[string]int

func (w weightFlag) String() string { return "" }
func (w weightFlag) Kind() string   { return "name=N, for example --weight search=5" }
func (w weightFlag) Set(v string) error {
	name, n, ok := strings.Cut(v, "=")
	k, err := strconv.Atoi(strings.TrimSpace(n))
	if !ok || strings.TrimSpace(name) == "" || err != nil || k < 1 {
		return fmt.Errorf("want name=N with N a whole number of 1 or more, got %q", v)
	}
	w[strings.TrimSpace(name)] = k
	return nil
}

// importMCP is `brench import mcp URL`.
func (a *App) importMCP(args []string) int {
	fs := flag.NewFlagSet("import mcp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	var (
		out, name, argsFile, bearer, protocol string
		showSecrets, destructive, allowPriv   bool
		maxSteps                              int
		tools                                 listFlag
		headers                               = headerFlag{}
		weights                               = weightFlag{}
	)
	fs.StringVar(&out, "output", "", "")
	fs.StringVar(&out, "o", "", "")
	fs.StringVar(&name, "name", "", "")
	fs.IntVar(&maxSteps, "max-steps", importer.MaxSteps, "")
	fs.StringVar(&argsFile, "args", "", "")
	fs.Var(&tools, "tools", "")
	fs.Var(weights, "weight", "")
	fs.BoolVar(&destructive, "include-destructive", false, "")
	fs.Var(headers, "header", "")
	fs.Var(headers, "H", "")
	fs.StringVar(&bearer, "bearer", "", "")
	fs.BoolVar(&showSecrets, "show-secrets", false, "")
	fs.StringVar(&protocol, "protocol-version", importer.MCPProtocolVersion, "")
	fs.BoolVar(&allowPriv, "allow-private", false, "")
	usage := func(format string, v ...any) int {
		fmt.Fprintf(a.stderr, "brench import mcp: "+format+"\n", v...)
		fmt.Fprintln(a.stderr, "Run 'brench import mcp --help' for usage.")
		return ExitUsage
	}
	var positional []string
	rest := args
	for {
		if err := fs.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				a.showHelp(importMCPHelp)
				return ExitOK
			}
			return usage("%v", flagx.Explain(err, fs))
		}
		if fs.NArg() == 0 {
			break
		}
		positional = append(positional, fs.Arg(0))
		rest = fs.Args()[1:]
	}
	if len(positional) == 1 && isHelpArg(positional[0]) {
		a.showHelp(importMCPHelp)
		return ExitOK
	}
	if len(positional) != 1 {
		return usage("want the server's URL, such as https://mcp.example.com/mcp; got %d arguments", len(positional))
	}
	target := positional[0]
	if !isURLArg(target) {
		return usage("%q is not an http(s) URL: brench import mcp connects to a Streamable HTTP endpoint (a stdio server cannot be load tested over HTTP)", target)
	}
	if maxSteps < 3 || maxSteps > importer.MaxSteps {
		return usage("--max-steps must be between 3 and %d (the set-up takes 2 steps, a scenario holds at most %d)", importer.MaxSteps, importer.MaxSteps)
	}
	if bearer != "" {
		if _, ok := headers["Authorization"]; ok {
			return usage("--bearer and -H 'Authorization: ...' both set the Authorization header: keep one")
		}
		headers["Authorization"] = "Bearer " + bearer
	}
	var toolArgs map[string]importer.MCPArgs
	if argsFile != "" {
		data, err := os.ReadFile(argsFile)
		if err != nil {
			return usage("--args: %v", err)
		}
		if toolArgs, err = importer.ParseMCPArgs(data); err != nil {
			return usage("--args %s: %v", argsFile, err)
		}
	}
	if err := loadtest.ValidateTargetURL(target, allowPriv); err != nil {
		return usage("%v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	res, err := importer.ImportMCP(ctx, importer.MCPOptions{
		URL: target, Client: loadtest.NewGuardedClient(allowPriv, 1, 10*time.Second),
		Headers: headers, ProtocolVersion: protocol, Args: toolArgs, Tools: tools, Weights: weights,
		IncludeDestructive: destructive, MaxSteps: maxSteps, ClientVersion: clientVersion(a.build.Version),
	})
	for _, n := range res.Notes {
		fmt.Fprintf(a.stderr, "note: %s\n", n)
	}
	for _, s := range res.Skipped {
		fmt.Fprintf(a.stderr, "skipped %s: %s\n", s.What, s.Why)
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench import mcp: %s: %v\n", target, err)
		return ExitRunFailed
	}
	cfg := res.Config
	if name != "" {
		cfg.Name = name
	}
	cfg.Workers = defaultConcurrency
	cfg.DurationSeconds = 30

	srv := res.Server
	who := strings.TrimSpace(srv.Name + " " + srv.Version)
	if who == "" {
		who = urlBase(target)
	}
	session, answers := "stateless (no Mcp-Session-Id)", "JSON"
	if srv.Stateful {
		session = "stateful: each virtual user opens its own session"
	}
	if srv.SSE {
		answers = "text/event-stream"
	}
	tools0 := len(cfg.Scenario.Steps) - 2
	header := fmt.Sprintf("Imported by brench import mcp from %s, protocol %s: %d of %d %s, weighted mode.\n"+
		"The server is %s; it answers with %s.\n"+
		"initialize and notifications/initialized run once per virtual user (once: true).\n"+
		"Each tools/call step checks status 2xx, a JSON-RPC result (not an error) and\nno isError: true; failed checks are counted in the report, not as failed requests.",
		who, srv.ProtocolVersion, tools0, srv.Tools, plural(srv.Tools, "tool", "tools"), session, answers)
	if len(res.Skipped) > 0 {
		header += fmt.Sprintf("\n%d skipped (listed on stderr when imported).", len(res.Skipped))
	}
	return a.printMCPImported(cfg, header, showSecrets, out)
}

// printMCPImported redacts the auth headers (unless show) and writes cfg.
// The step bodies come from the server's tool names and the user's own
// args file, so they are kept as written: a ${env:NAME} there stays a
// placeholder for brench run to fill in.
func (a *App) printMCPImported(cfg models.TestConfig, header string, show bool, out string) int {
	bodies := make([]string, len(cfg.Scenario.Steps))
	for i := range cfg.Scenario.Steps {
		bodies[i], cfg.Scenario.Steps[i].Body = cfg.Scenario.Steps[i].Body, ""
	}
	names := importer.Secrets(&cfg, !show)
	for i := range cfg.Scenario.Steps {
		cfg.Scenario.Steps[i].Body = bodies[i]
	}
	return a.writeImported(cfg, header, out, names, importer.EnvNote(names))
}

// clientVersion is the clientInfo.version a config sends: the release
// (v1.4.0), or dev for a development build, so a config does not change
// with every commit.
func clientVersion(v string) string {
	v, _, _ = strings.Cut(v, "+")
	if v == "" || strings.HasPrefix(v, "v0.0.0-") || v == "(devel)" {
		return "dev"
	}
	return v
}
