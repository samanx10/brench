package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/dist"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

const agentHelp = `Usage:
  brench agent --stdio [--allow-private]
  brench agent --listen 127.0.0.1:PORT --token T [--listen-public] [--allow-private]

Runs a load agent for distributed runs. A controller (brench run --agents ...)
sends it a share of the load and a start time; the agent runs the normal engine
and sends back exact histograms that the controller merges into one report.

Flags:
  --stdio            speak the agent protocol on stdin/stdout (used over ssh;
                     ssh already authenticated the caller, so no token)
  --listen ADDR      accept controllers on TCP ADDR (one session at a time)
  --token T          shared secret a TCP controller must send (or BRENCH_AGENT_TOKEN)
  --listen-public    allow a non-loopback --listen address (prefer ssh instead)
  --allow-private    let this agent load private and loopback targets

The agent applies its own safety limits (MAX_WORKERS, MAX_REQUESTS_PER_SECOND,
MAX_DURATION_SECONDS and private-address blocking); a controller cannot raise
them. See docs/distributed.md.
`

const distRunHelp = `
Distributed runs (see docs/distributed.md):
  --agents LIST        comma-separated agents: ssh://[user@]host[:port] starts
                       'brench agent --stdio' over ssh (preferred, no open ports);
                       host:port dials 'brench agent --listen'
  --agent-token T      token for TCP agents (or BRENCH_AGENT_TOKEN)
  --agent-cmd CMD      remote command for ssh agents (default: brench agent --stdio)
`

// agent is the `brench agent` command.
func (a *App) agent(args []string) int {
	fs := flag.NewFlagSet("agent", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	stdio := fs.Bool("stdio", false, "")
	listen := fs.String("listen", "", "")
	token := fs.String("token", "", "")
	public := fs.Bool("listen-public", false, "")
	allowPrivate := fs.Bool("allow-private", false, "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(a.stdout, agentHelp)
			return ExitOK
		}
		fmt.Fprintf(a.stderr, "brench agent: %v\nRun 'brench help agent' for usage.\n", err)
		return ExitUsage
	}
	if *stdio == (*listen != "") {
		fmt.Fprintln(a.stderr, "brench agent: pass exactly one of --stdio or --listen ADDR")
		return ExitUsage
	}
	if *token == "" {
		*token = a.getenv("BRENCH_AGENT_TOKEN")
	}
	limits := agentLimits(a.getenv)
	if *allowPrivate {
		limits.AllowPrivate = true
	}
	// stdout carries the protocol: logs go to stderr only.
	slog.SetDefault(slog.New(slog.NewTextHandler(a.stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))
	opts := dist.AgentOptions{Limits: limits, Version: a.build.Version}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sig := make(chan os.Signal, 1)
	a.notify(sig)
	defer a.stop(sig)
	go func() {
		select {
		case <-sig:
			cancel()
		case <-ctx.Done():
		}
	}()

	if *stdio {
		rw := struct {
			io.Reader
			io.Writer
		}{os.Stdin, a.stdout}
		if err := dist.Serve(ctx, rw, opts); err != nil && !errors.Is(err, context.Canceled) {
			fmt.Fprintf(a.stderr, "brench agent: %v\n", err)
			return ExitRunFailed
		}
		return ExitOK
	}

	if *token == "" {
		fmt.Fprintln(a.stderr, "brench agent: --listen needs --token (or BRENCH_AGENT_TOKEN)")
		return ExitUsage
	}
	if loop, err := dist.CheckListenAddr(*listen); err != nil {
		fmt.Fprintf(a.stderr, "brench agent: bad --listen: %v\n", err)
		return ExitUsage
	} else if !loop {
		if !*public {
			fmt.Fprintf(a.stderr, "brench agent: %v\nThe protocol is not encrypted: prefer ssh (--stdio) or an ssh tunnel to a loopback listener.\n", dist.ErrPublicListen)
			return ExitUsage
		}
		fmt.Fprintln(a.stderr, "warning: listening on a non-loopback address. The token is sent in clear text and anyone who has it can make this machine send load. Prefer ssh.")
	}
	opts.Token = *token
	err := dist.ListenAndServe(ctx, dist.ListenOptions{
		Addr: *listen, Public: *public, AgentOptions: opts,
		Ready: func(addr net.Addr) { fmt.Fprintf(a.stderr, "brench agent listening on %s\n", addr) },
	})
	if err != nil {
		var oe *net.OpError
		if errors.As(err, &oe) && oe.Op == "listen" {
			_, port, _ := net.SplitHostPort(*listen)
			fmt.Fprintf(a.stderr, "brench agent: cannot listen on %s: %s\n", *listen, listenAdvice(err, port, "--listen 127.0.0.1:PORT"))
			return ExitRunFailed
		}
		fmt.Fprintf(a.stderr, "brench agent: %v\n", err)
		return ExitRunFailed
	}
	return ExitOK
}

// agentLimits are the default limits with the same env overrides as serve.
func agentLimits(getenv func(string) string) models.Limits {
	l := models.DefaultLimits()
	for _, v := range []struct {
		name string
		dst  *int
	}{{"MAX_WORKERS", &l.MaxWorkers}, {"MAX_REQUESTS_PER_SECOND", &l.MaxRPS}, {"MAX_DURATION_SECONDS", &l.MaxDurationSeconds}} {
		var n int
		if s := getenv(v.name); s != "" {
			if _, err := fmt.Sscanf(s, "%d", &n); err == nil && n > 0 {
				*v.dst = n
			}
		}
	}
	l.AllowPrivate = strings.EqualFold(getenv("ALLOW_PRIVATE"), "true")
	return l
}

// distFlags pulls the distributed-run flags out of run's arguments.
type distFlags struct {
	agents, token, cmd string
}

func splitDistFlags(args []string) (distFlags, []string, error) {
	var d distFlags
	var rest []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		name, val, hasVal := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		var dst *string
		if strings.HasPrefix(arg, "-") {
			switch name {
			case "agents":
				dst = &d.agents
			case "agent-token":
				dst = &d.token
			case "agent-cmd":
				dst = &d.cmd
			}
		}
		if dst == nil {
			rest = append(rest, arg)
			continue
		}
		if !hasVal {
			if i+1 >= len(args) {
				return d, nil, fmt.Errorf("flag --%s needs a value", name)
			}
			i++
			val = args[i]
		}
		*dst = val
	}
	return d, rest, nil
}

// runOrDist is `brench run`: a normal run, or a distributed one with --agents.
func (a *App) runOrDist(args []string) int {
	d, rest, err := splitDistFlags(args)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	if d.agents == "" {
		for _, x := range args {
			if x == "-h" || x == "--help" || x == "-help" {
				code := a.run(args)
				fmt.Fprint(a.stdout, distRunHelp)
				return code
			}
		}
		return a.run(rest)
	}
	return a.runDist(rest, d)
}

func (a *App) runDist(args []string, d distFlags) int {
	specs, err := dist.ParseAgents(d.agents)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	if d.token == "" {
		d.token = a.getenv("BRENCH_AGENT_TOKEN")
	}
	opts, err := parseRunArgs(args)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\nRun 'brench help run' for usage.\n", err)
		return ExitUsage
	}
	cfg, limits, notes, err := opts.testConfig(a.getenv)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	if err := loadtest.ValidateConfig(cfg, limits); err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	if _, err := dist.SplitConfig(cfg, len(specs)); err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	human := a.stdout
	for _, p := range []string{opts.jsonOut, opts.junitOut, opts.mdOut} {
		if p == "-" {
			human = a.stderr
		}
	}
	for _, n := range notes {
		fmt.Fprintf(a.stderr, "note: %s\n", n)
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(a.stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var eps []dist.Endpoint
	for _, s := range specs {
		ep, err := dist.Connect(ctx, s, d.cmd, a.stderr)
		if err != nil {
			ep = dist.UnreachableEndpoint(s.String(), err)
		}
		eps = append(eps, ep)
	}

	sig := make(chan os.Signal, 2)
	a.notify(sig)
	defer a.stop(sig)
	go func() {
		n := 0
		for range sig {
			n++
			if n == 1 {
				fmt.Fprintln(a.stderr, "Stopping agents… (Ctrl-C again to quit now)")
				cancel()
				continue
			}
			os.Exit(ExitInterrupted)
		}
	}()

	fmt.Fprintf(a.stderr, "brench: %s %s from %d agents\n", cfg.Method, cfg.URL, len(eps))
	every := 5 * time.Second
	if isTerminal(a.stderr) {
		every = time.Second
	}
	var last time.Time
	id := fmt.Sprintf("dist-%d", time.Now().UnixNano())
	res, err := dist.Run(ctx, id, cfg, eps, dist.Options{
		Token: d.token,
		OnProgress: func(p dist.Progress, n int) {
			if opts.quiet || time.Since(last) < every {
				return
			}
			last = time.Now()
			fmt.Fprintf(a.stderr, "brench: %s %.0fs  %.0f req/s  %d requests  %d errors  (%d agents)\n", p.Phase, p.Elapsed, p.RPS, p.Requests, p.Failed, n)
		},
	})
	if res != nil {
		for _, ag := range res.Agents {
			state := ag.Status
			if ag.Error != "" {
				state += ": " + ag.Error
			}
			fmt.Fprintf(a.stderr, "  %s  %-28s  share %d workers, %d req/s  clock %+.1f ms  rtt %.1f ms  %d requests  %s\n",
				ag.Label, ag.Name, ag.Share.Workers, ag.Share.RequestsPerSecond, ag.OffsetMs, ag.RTTMs, ag.Requests, state)
		}
		for _, w := range res.Warnings {
			fmt.Fprintf(a.stderr, "warning: %s\n", w)
		}
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: distributed run failed: %v\n", err)
		return ExitRunFailed
	}
	fr := res.Final
	if fr.Environment != nil && (fr.Environment.BrenchVersion == "" || fr.Environment.BrenchVersion == "dev") {
		fr.Environment.BrenchVersion = a.build.Version
	}
	if res.Partial {
		fmt.Fprintf(a.stderr, "warning: %s\n", fr.Test.Error)
	}
	safe := redactResult(fr)
	code := ExitOK
	for _, out := range []struct {
		flag, path string
		render     func(io.Writer) error
	}{
		{"--json", opts.jsonOut, func(w io.Writer) error { return WriteJSON(w, safe) }},
		{"--junit", opts.junitOut, func(w io.Writer) error { return WriteJUnit(w, safe) }},
		{"--md", opts.mdOut, func(w io.Writer) error { return WriteMarkdown(w, safe) }},
	} {
		if out.path == "" {
			continue
		}
		if err := a.writeOutput(out.path, out.render); err != nil {
			fmt.Fprintf(a.stderr, "brench: write %s %s: %v\n", out.flag, out.path, err)
			code = ExitRunFailed
		}
	}
	if opts.quiet {
		fmt.Fprintln(human, quietLine(fr))
	} else {
		RenderReport(human, fr, ReportOptions{Color: a.colorFor(human, opts.noColor), Interrupted: ctx.Err() != nil})
	}
	switch {
	case code != ExitOK:
		return code
	case res.Partial:
		return ExitRunFailed
	case ctx.Err() != nil:
		return ExitInterrupted
	case fr.Assertions != nil && !fr.Assertions.Passed:
		return ExitAssertions
	}
	return ExitOK
}
