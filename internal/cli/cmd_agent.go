package cli

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/samanx10/brench/internal/dist"
	"github.com/samanx10/brench/internal/flagx"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/metrics"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/protowords"
	share "github.com/samanx10/brench/internal/render"
	"github.com/samanx10/brench/internal/tui"
)

const agentHelp = `Usage:
  brench agent --stdio [--allow-private]
  brench agent --listen 127.0.0.1:PORT --token T [--tls-cert F --tls-key K]
               [--insecure] [--listen-public] [--allow-private]

Runs a load agent for distributed runs. A controller (brench run --agents ...)
sends it a share of the load and a start time; the agent runs the normal engine
and sends back exact histograms that the controller merges into one report.

Flags:
  --stdio            speak the agent protocol on stdin/stdout (used over ssh;
                     ssh already authenticated the caller, so no token)
  --listen ADDR      accept controllers on TCP ADDR (one session at a time),
                     over TLS 1.3; the certificate fingerprint is printed at
                     start for the controller to pin (--agent-fingerprint)
  --token T          shared secret a TCP controller must send, only after TLS
                     (or BRENCH_AGENT_TOKEN)
  --tls-cert F       PEM certificate to present; with --tls-key, created if
  --tls-key K        both files are missing, so the fingerprint survives
                     restarts (default: a new self-signed cert every start)
  --insecure         plaintext TCP instead of TLS: the token travels in clear
                     text (controller needs --agent-insecure)
  --listen-public    allow a non-loopback --listen address (prefer ssh instead)
  --allow-private    let this agent load private and loopback targets

The agent applies its own safety limits (MAX_WORKERS, MAX_REQUESTS_PER_SECOND,
MAX_DURATION_SECONDS and private-address blocking); a controller cannot raise
them. See docs/distributed.md.

Examples:
  brench run https://example.com/ --rate 2000 -d 1m --agents ssh://l1,ssh://l2
  brench agent --listen 127.0.0.1:7070 --token "$BRENCH_AGENT_TOKEN" \
      --tls-cert agent.pem --tls-key agent-key.pem
  brench run -c 100 --agents 10.0.0.5:7070#sha256:AB12... \
      https://api.example.com/ --agent-token "$BRENCH_AGENT_TOKEN"
`

const distRunHelp = `
Distributed runs (see docs/distributed.md):
  --agents LIST        comma-separated agents: ssh://[user@]host[:port] starts
                       'brench agent --stdio' over ssh (preferred, no open
                       ports); host:port dials 'brench agent --listen'
  --agent-token T      token for TCP agents (or BRENCH_AGENT_TOKEN)
  --agent-fingerprint FP
                       pin TCP agents' TLS certificates (sha256:..., printed by
                       brench agent; comma-separated); host:port#sha256:... in
                       --agents pins one agent
  --agent-insecure     talk plaintext TCP to agents started with --insecure
  --agent-cmd CMD      remote command for ssh agents
                       (default: brench agent --stdio)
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
	insecure := fs.Bool("insecure", false, "")
	certFile := fs.String("tls-cert", "", "")
	keyFile := fs.String("tls-key", "", "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			a.showHelp(agentHelp)
			return ExitOK
		}
		fmt.Fprintf(a.stderr, "brench agent: %v\nRun 'brench help agent' for usage.\n", flagx.Explain(err, fs))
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
	if (*certFile == "") != (*keyFile == "") {
		fmt.Fprintln(a.stderr, "brench agent: pass both --tls-cert and --tls-key, or neither")
		return ExitUsage
	}
	if *insecure && *certFile != "" {
		fmt.Fprintln(a.stderr, "brench agent: --insecure turns TLS off; drop --tls-cert/--tls-key or --insecure")
		return ExitUsage
	}
	if loop, err := dist.CheckListenAddr(*listen); err != nil {
		fmt.Fprintf(a.stderr, "brench agent: bad --listen: %v\n", err)
		return ExitUsage
	} else if !loop {
		if !*public {
			fmt.Fprintf(a.stderr, "brench agent: %v\nPrefer ssh (--stdio) or an ssh tunnel to a loopback listener.\n", dist.ErrPublicListen)
			return ExitUsage
		}
		fmt.Fprintln(a.stderr, "warning: listening on a non-loopback address: anyone who has the token can make this machine send load. Prefer ssh.")
	}
	lo := dist.ListenOptions{Addr: *listen, Public: *public, Insecure: *insecure}
	fingerprint := ""
	if *insecure {
		fmt.Fprintln(a.stderr, "warning: --insecure: plaintext TCP. The token and every message travel in clear text and anyone on the path can read or change them. Use it only on loopback or inside an ssh tunnel.")
	} else {
		var cert tls.Certificate
		var err error
		if *certFile != "" {
			var created bool
			cert, created, err = dist.LoadOrCreateCert(*certFile, *keyFile)
			if err == nil && created {
				fmt.Fprintf(a.stderr, "brench agent: created a self-signed certificate in %s and %s\n", *certFile, *keyFile)
			}
		} else {
			cert, err = dist.NewAgentCert()
		}
		if err != nil {
			fmt.Fprintf(a.stderr, "brench agent: %v\n", err)
			return ExitRunFailed
		}
		lo.Cert = &cert
		fingerprint = dist.CertFingerprint(cert)
	}
	opts.Token = *token
	lo.AgentOptions = opts
	lo.Ready = func(addr net.Addr) {
		if fingerprint == "" {
			fmt.Fprintf(a.stderr, "brench agent listening on %s (plaintext, --insecure)\n", addr)
			return
		}
		fmt.Fprintf(a.stderr, "brench agent listening on %s (TLS)\nfingerprint %s\nController: brench run URL --agents %s#%s --agent-token \"$BRENCH_AGENT_TOKEN\"\n", addr, fingerprint, addr, fingerprint)
	}
	err := dist.ListenAndServe(ctx, lo)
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
	agents, token, cmd, fingerprint string
	insecure                        bool
}

// distFlagNames are the flags splitDistFlags takes out of `brench run`.
var distFlagNames = []string{"agents", "agent-token", "agent-cmd", "agent-fingerprint", "agent-insecure"}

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
		if strings.HasPrefix(arg, "-") && name == "agent-insecure" {
			d.insecure = true
			if hasVal {
				b, err := strconv.ParseBool(val)
				if err != nil {
					return d, nil, fmt.Errorf("flag --agent-insecure: bad value %q", val)
				}
				d.insecure = b
			}
			continue
		}
		if strings.HasPrefix(arg, "-") {
			switch name {
			case "agent-fingerprint":
				dst = &d.fingerprint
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

// runOrDistOnce is one run: local, or distributed with --agents.
func (a *App) runOrDistOnce(args []string) int {
	d, rest, err := splitDistFlags(args)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	if d.agents == "" {
		for _, x := range args {
			if x == "-h" || x == "--help" || x == "-help" {
				code := a.run(args)
				a.showHelp(distRunHelp)
				return code
			}
		}
		return a.run(rest)
	}
	return a.runDist(rest, d)
}

// distConnect reads the agent flags: the agents, the token (or
// BRENCH_AGENT_TOKEN) and how to dial TCP agents. It warns about
// --agent-insecure on stderr.
func (a *App) distConnect(d *distFlags) ([]dist.AgentSpec, dist.DialOptions, error) {
	specs, err := dist.ParseAgents(d.agents)
	if err != nil {
		return nil, dist.DialOptions{}, err
	}
	if d.token == "" {
		d.token = a.getenv("BRENCH_AGENT_TOKEN")
	}
	dial := dist.DialOptions{Insecure: d.insecure}
	for _, f := range strings.Split(d.fingerprint, ",") {
		if strings.TrimSpace(f) == "" {
			continue
		}
		fp, err := dist.NormalizeFingerprint(f)
		if err != nil {
			return nil, dial, fmt.Errorf("--agent-fingerprint: %v", err)
		}
		dial.Pins = append(dial.Pins, fp)
	}
	if d.insecure {
		if len(dial.Pins) > 0 {
			return nil, dial, errors.New("--agent-insecure turns TLS off; drop it or --agent-fingerprint")
		}
		for _, s := range specs {
			if s.Fingerprint != "" {
				return nil, dial, fmt.Errorf("--agent-insecure turns TLS off, but agent %s has a fingerprint pin", s.Addr)
			}
		}
		a.printWrapped(a.stderr, "warning: --agent-insecure: TCP agents are reached in plaintext; the token and the run config travel in clear text. Use it only on loopback or inside an ssh tunnel.")
	}
	return specs, dial, nil
}

// distConfig makes cfg ready to travel to n agents: proto descriptors,
// the TLS and connection flags, CA files and data files are read here and
// inlined (agents never read a path from the network); a client key or a
// proxy is refused before any agent is dialled.
func distConfig(opts runOptions, cfg models.TestConfig, limits models.Limits, n int) (models.TestConfig, error) {
	cfg, err := loadtest.InlineDescriptors(context.Background(), cfg)
	if err != nil {
		return cfg, err
	}
	// Data files travel as rows, dealt out per agent by the controller
	// (loadtest.PartitionData); the largest share must fit an agent's limit.
	if cfg, err = opts.withClientFlags(cfg); err != nil {
		return cfg, err
	}
	if cfg, err = inlineClientFiles(cfg); err != nil {
		return cfg, err
	}
	sets, err := loadtest.LoadDataSets(cfg)
	if err == nil {
		cfg, err = loadtest.InlineDataFiles(cfg, sets)
	}
	if err == nil {
		var first models.TestConfig
		if first, err = loadtest.PartitionData(cfg, 0, n, 0); err == nil {
			err = loadtest.CheckAgentConfig(first)
		}
	}
	if err == nil {
		err = loadtest.ValidateConfig(cfg, limits)
	}
	return cfg, err
}

func (a *App) runDist(args []string, d distFlags) int {
	specs, dial, err := a.distConnect(&d)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	opts, err := parseRunArgs(args)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\nRun 'brench help run' for usage.\n", err)
		return ExitUsage
	}
	opts.base = a.baseConfig
	opts.stdin = a.stdin
	if err := a.resolveBenchmark(&opts); err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	if found := opts.discoverConfig(); found != "" {
		a.printWrapped(a.stderr, "note: "+found)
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
	// Agents never read a path from the network: --proto and --protoset are
	// compiled here and travel inline (grpc.descriptorSet), and so do the
	// TLS, connection and data files.
	if cfg, err = distConfig(opts, cfg, limits, len(specs)); err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	var seed *uint64
	if opts.set["seed"] {
		s, _ := strconv.ParseUint(opts.seed, 10, 64) // checked by testConfig
		seed = &s
	}
	var maxRequests int64
	if opts.set["requests"] {
		maxRequests = int64(opts.requests)
	}
	if _, err := dist.SplitConfig(cfg, len(specs)); err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	if err := dist.CheckRequests(cfg, maxRequests, len(specs)); err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	targets, err := opts.outputTargets()
	if err == nil {
		err = checkStepsTargets(targets, cfg)
	}
	if err == nil {
		err = opts.checkMetricsFlags()
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	bl, err := loadRunBaseline(opts)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	hist, err := loadRunHistory(opts)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	a.runHist = hist.earlier()
	ci := a.ciTargets(opts.githubSummary, opts.noCIOutput, mdPaths(targets)...)
	human := a.stdout
	if toStdout(targets) {
		human = a.stderr
	}
	for _, n := range notes {
		fmt.Fprintf(a.stderr, "note: %s\n", n)
	}
	if bl != nil && bl.missing {
		fmt.Fprintf(a.stderr, "note: %s\n", bl.missingNote())
		ci.annotation("warning", "brench baseline", bl.missingNote())
	}
	// The controller exports the merged view of every agent (agents export
	// nothing). It binds before any agent is dialled.
	var lastLive atomic.Pointer[metrics.Snapshot]
	mx, err := a.startMetrics(opts, cfg, func() metrics.Snapshot {
		if s := lastLive.Load(); s != nil {
			return *s
		}
		return metrics.Snapshot{Time: time.Now(), Phase: dist.AgentConnecting, Executor: effectiveExecutor(cfg)}
	})
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitRunFailed
	}
	defer mx.close()
	var lingering atomic.Bool
	lingerSig := make(chan os.Signal, 1)
	slog.SetDefault(slog.New(slog.NewTextHandler(a.stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var eps []dist.Endpoint
	for _, s := range specs {
		ep, err := dist.Connect(ctx, s, d.cmd, a.stderr, dial)
		if err != nil {
			ep = dist.UnreachableEndpoint(s.String(), err)
		}
		eps = append(eps, ep)
	}

	// The live dashboard, under the same rules as a single-process run.
	var dash *distDashboard
	if caps, ok := a.liveChoice(opts.live, opts.noLive, opts.quiet, toStdout(targets)); ok {
		dash = newDistDashboard(a.stderr, caps, caps.Color && !opts.noColor, cfg)
	}

	var progressDrawn atomic.Bool // a progress line is on screen
	sig := make(chan os.Signal, 2)
	a.notify(sig)
	defer a.stop(sig)
	go func() {
		n := 0
		for s := range sig {
			if lingering.Load() {
				select {
				case lingerSig <- s:
				default:
				}
				continue
			}
			n++
			if n == 1 {
				if dash != nil {
					dash.interrupt()
				} else {
					if progressDrawn.Swap(false) {
						fmt.Fprint(a.stderr, "\r\x1b[2K") // the progress line, so the note starts at column 0
					}
					fmt.Fprintln(a.stderr, "Stopping agents… (Ctrl-C again to quit now)")
				}
				cancel()
				continue
			}
			if dash != nil {
				dash.close()
			}
			os.Exit(ExitInterrupted)
		}
	}()

	id := fmt.Sprintf("dist-%d", time.Now().UnixNano())
	runOpts := dist.Options{Token: d.token, Seed: seed, MaxRequests: maxRequests}
	if dash != nil {
		runOpts.OnLive = dash.update
		dash.start()
	} else {
		a.printWrapped(a.stderr, fmt.Sprintf("brench: %s from %d %s", methodURL(cfg), len(eps), plural(len(eps), "agent", "agents")))
		every := 5 * time.Second
		// On a terminal too narrow for the dashboard, one line redrawn in
		// place and cut to the width (a wrapped line stacks on every redraw).
		width := a.lineWidth(a.stderr)
		if !a.termCaps(a.stderr).TTY {
			width = 0 // TERM=dumb: a width to wrap at, but no redraw
		}
		if a.isTTY(a.stderr) {
			every = time.Second
		}
		var last time.Time
		runOpts.OnProgress = func(p dist.Progress, n int) {
			if opts.quiet || time.Since(last) < every {
				return
			}
			last = time.Now()
			var st *models.StreamStats
			if p.Stream != nil {
				st = &models.StreamStats{Kind: p.Stream.Kind}
			}
			w := protowords.Of(cfg, nil, st)
			line := fmt.Sprintf("brench: %s %.0fs  %.0f %s  %d %s  %d errors%s  (%d %s)", p.Phase, p.Elapsed, p.RPS, w.Rate, p.Requests, w.Many, p.Failed, checksProgress(p.Checks), n, plural(n, "agent", "agents"))
			if width > 0 {
				fmt.Fprintf(a.stderr, "\r\x1b[2K%s", tui.TruncatePlain(line, width))
				progressDrawn.Store(true)
				return
			}
			fmt.Fprintln(a.stderr, line)
		}
	}
	if mx != nil {
		show := runOpts.OnLive
		runOpts.OnLive = func(l dist.Live) {
			s := metrics.FromDist(l, effectiveExecutor(cfg))
			lastLive.Store(&s)
			if show != nil {
				show(l)
			}
		}
	}
	abort := newDistAbort(cfg, cancel)
	if abort != nil {
		show := runOpts.OnLive
		runOpts.OnLive = func(l dist.Live) {
			abort.judge(l)
			if show != nil {
				show(l)
			}
		}
	}
	res, err := dist.Run(ctx, id, abort.agentConfig(cfg), eps, runOpts)
	interrupted := ctx.Err() != nil && abort.aborted() == nil
	if mx != nil {
		var last metrics.Snapshot
		if s := lastLive.Load(); s != nil {
			last = *s
		}
		if err == nil && res != nil {
			mx.finish(a.stderr, metrics.FinalDist(res, last))
		} else {
			last.Phase, last.Done = "done", true
			mx.finish(a.stderr, last)
		}
	}
	if dash != nil {
		dash.close()
	}
	if progressDrawn.Load() {
		fmt.Fprint(a.stderr, "\r\x1b[2K")
	}
	if res != nil {
		w := wordsOf(res.Final)
		if res.Final.Test.Config.Protocol == "" {
			w = protowords.Of(cfg, nil, nil) // no merged result (a failed run)
		}
		for _, ag := range res.Agents {
			state := ag.Status
			if ag.Error != "" {
				state += ": " + ag.Error
			}
			cpu := ""
			if ag.CPUPct > 0 {
				cpu = "  cpu " + cpuText(ag.CPUPct)
			}
			fmt.Fprintf(a.stderr, "  %s  %-28s  share %s  clock %+.1f ms  rtt %.1f ms  %d %s  %s%s\n",
				ag.Label, ag.Name, agentShareText(ag, w.Rate), ag.OffsetMs, ag.RTTMs, ag.Requests, w.Many, state, cpu)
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
	fr.Test.Config.SLO = cfg.SLO
	fr.Test.Config.AbortOnFail, fr.Test.Config.AbortAfterSeconds = cfg.AbortOnFail, cfg.AbortAfterSeconds
	fr.Aborted = abort.aborted()
	evaluateSLO(&fr)
	bl.apply(&fr)
	safe := redactResult(fr)
	code := a.writeRunOutputs(targets, safe)
	if c := a.writeSave(bl, safe); c != ExitOK {
		code = c
	}
	if c := a.saveHistory(hist, safe); c != ExitOK {
		code = c
	}
	a.saveRunLog(safe, opts.historyPath)
	if opts.shareDir != "" {
		if _, err := WriteShareDirRun(opts.shareDir, safe); err != nil {
			fmt.Fprintf(a.stderr, "brench: --share-dir %s: %v\n", opts.shareDir, err)
			code = ExitRunFailed
		}
	}
	if c := a.shareAfterRun(opts.share, share.Doc{Kind: share.KindRun, Run: &safe}); c != ExitOK {
		code = c
	}
	if opts.quiet {
		fmt.Fprintln(human, quietLine(fr))
	} else {
		RenderReport(human, fr, ReportOptions{Color: a.colorFor(human, opts.noColor), Interrupted: interrupted, Width: a.lineWidth(human), History: a.runHist})
	}
	a.printBaseline(human, fr, opts.quiet)
	final := distExit(fr, code, res.Partial, interrupted)
	a.ciRun(ci, safe, final)
	if ctx.Err() == nil {
		lingering.Store(true)
		mx.lingerAndClose(a.stderr, lingerSig)
	}
	return final
}

// distExit is the exit code of a finished distributed run.
func distExit(fr models.FinalResult, code int, partial, interrupted bool) int {
	switch {
	case code != ExitOK:
		return code
	case partial:
		return ExitRunFailed
	case fr.Aborted != nil: // --abort-on-fail: an SLO check failed
		return ExitAssertions
	case interrupted:
		return ExitInterrupted
	case fr.Assertions != nil && !fr.Assertions.Passed:
		return ExitAssertions
	case fr.SLO != nil && !fr.SLO.Pass:
		return ExitAssertions
	case fr.Baseline != nil && fr.Baseline.Regressed:
		return ExitAssertions
	}
	return ExitOK
}

// agentShareText says what one agent was asked to run. A constant-rate share
// names its target rate; a closed-loop share has no target rate, so it names
// its workers and the rate the agent measured ("0 req/s" was the unset
// config field, not a measurement).
func agentShareText(ag dist.AgentReport, rate string) string {
	if ag.Schedule != "" {
		return ag.Schedule
	}
	if ag.Share.RequestsPerSecond > 0 {
		s := fmt.Sprintf("%d %s", ag.Share.RequestsPerSecond, rate)
		if ag.Share.Workers > 0 {
			s = fmt.Sprintf("%d workers, %s", ag.Share.Workers, s)
		}
		return s
	}
	if ag.RPS > 0 {
		return fmt.Sprintf("%d workers, %.1f %s measured", ag.Share.Workers, ag.RPS, rate)
	}
	return fmt.Sprintf("%d workers", ag.Share.Workers)
}

// checksProgress is the plain progress line's check part: "  checks 98.5%
// passed (12 failed)", "" without checks or before any was evaluated. A
// failure never rounds up to 100%.
func checksProgress(cs []models.CheckStat) string {
	var pass, fail int64
	for _, c := range cs {
		pass += c.Passes
		fail += c.Fails
	}
	n := pass + fail
	if n == 0 {
		return ""
	}
	if fail == 0 {
		return fmt.Sprintf("  checks all %d passed", n)
	}
	return fmt.Sprintf("  checks %s passed (%d failed)", fmtCheckPct(float64(pass)/float64(n)*100, fail), fail)
}
