package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/metrics"
	"github.com/samanx10/brench/internal/models"
	share "github.com/samanx10/brench/internal/render"
	"github.com/samanx10/brench/internal/tui"
)

func (a *App) run(args []string) int {
	opts, err := parseRunArgs(args)
	if errors.Is(err, errHelp) {
		a.showHelp(runHelp)
		return ExitOK
	}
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
	if opts.printCurl {
		return a.printCurl(cfg, opts)
	}
	if opts.set["body-limit"] && !opts.once {
		fmt.Fprintln(a.stderr, "brench: --body-limit goes with --once (or brench probe): it sets how much of each body is shown")
		return ExitUsage
	}
	if opts.set["body-limit"] && opts.bodyLimit < 0 {
		fmt.Fprintln(a.stderr, "brench: --body-limit must be 0 (show all) or more bytes")
		return ExitUsage
	}
	if opts.showSecrets {
		fmt.Fprintln(a.stderr, "brench: --show-secrets goes with --print-curl (reports never hold secrets)")
		return ExitUsage
	}
	if err := opts.info.fileWords(loadtest.ValidateConfig(cfg, limits)); err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		if errors.Is(err, loadtest.ErrPrivateAddress) && a.baseConfig == nil {
			a.privateRetry(args, loadtest.AllowFlag(err))
		}
		return ExitUsage
	}

	// Where things go. "-" sends a machine output to stdout; the human report
	// then moves to stderr so the two never mix.
	targets, err := opts.outputTargets()
	if err == nil {
		err = checkStepsTargets(targets, cfg)
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	setup, err := opts.engineSetup(cfg)
	if err == nil {
		err = opts.checkMetricsFlags()
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	if opts.dryRun && opts.once {
		fmt.Fprintln(a.stderr, "brench: --dry-run sends nothing and --once sends one request: pick one")
		return ExitUsage
	}
	if opts.dryRun {
		return a.dryRun(opts, cfg, limits, targets, notes)
	}
	if opts.once {
		return a.once(opts, cfg, limits, setup, notes)
	}
	bl, err := loadRunBaseline(opts)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	if bl == nil {
		bl = a.previousBaseline()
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
	color := a.colorFor(human, opts.noColor)

	for _, n := range notes {
		a.printWrapped(a.stderr, "note: "+n)
	}
	if bl != nil && bl.missing {
		a.printWrapped(a.stderr, "note: "+bl.missingNote())
		ci.annotation("warning", "brench baseline", bl.missingNote())
	}

	// The engine logs through slog; keep the terminal for the report.
	slog.SetDefault(slog.New(slog.NewTextHandler(a.stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))

	sig := make(chan os.Signal, 2)
	a.notify(sig)
	defer a.stop(sig)

	id := fmt.Sprintf("cli-%d", time.Now().UnixNano())
	eng := loadtest.NewEngine(id, cfg, limits)
	if setup != nil {
		setup(eng)
	}
	// Metric exporters bind before the load starts: a busy port stops the
	// run before any request is sent.
	mx, err := a.startMetrics(opts, cfg, func() metrics.Snapshot {
		return metrics.FromEngine(eng.MetricsView(), eng.Config().Executor)
	})
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitRunFailed
	}
	defer mx.close()
	keysOn := a.keysWanted(opts)
	if keysOn {
		eng.EnableControls()
	}
	if !a.preflightCheck(opts, limits, cfg) {
		return ExitRunFailed
	}
	started := time.Now()
	if err := eng.Start(context.Background()); err != nil {
		if hint, ok := grpcUsageError(err); ok {
			// the server answered, the flags were wrong: a usage error
			fmt.Fprintf(a.stderr, "brench: %v%s\n", err, hint)
			return ExitUsage
		}
		fmt.Fprintf(a.stderr, "brench: run failed to start: %v\n", err)
		if errors.Is(err, loadtest.ErrPrivateAddress) {
			return ExitUsage // a target the safety rules block, like the URL check
		}
		return ExitRunFailed
	}

	prog := a.newRunDisplay(opts, eng, started)
	var keys *keyInput
	if dash, ok := prog.(*runDashboard); ok && keysOn {
		if keys = a.startKeys(); keys != nil {
			defer keys.close() // every way out, panics included
			dash.keys = true
		}
	}
	prog.start()

	done := make(chan struct{})
	go func() {
		eng.Wait()
		close(done)
	}()

	interrupted, stoppedByKey := false, false
	stoppedEarly, earlyCause := "", ""
	tick := time.NewTicker(prog.every())
	defer tick.Stop()
	var watch <-chan time.Time
	if !opts.noPreflight {
		w := time.NewTicker(250 * time.Millisecond)
		defer w.Stop()
		watch = w.C
	}
loop:
	for {
		select {
		case <-done:
			break loop
		case <-sig:
			if interrupted {
				prog.clear()
				fmt.Fprintln(a.stderr, "brench: interrupted twice, exiting without a report")
				return ExitInterrupted
			}
			interrupted = true
			if !prog.interrupt() {
				prog.clear()
				fmt.Fprintln(a.stderr, "Stopping… finishing in-flight requests (Ctrl-C again to quit now)")
			}
			go eng.Stop()
		case act := <-keys.ch():
			dash := prog.(*runDashboard)
			switch act {
			case keyStop:
				if !interrupted {
					interrupted, stoppedByKey = true, true
					dash.interrupt()
					go eng.Control(loadtest.ControlStop, 0, "keys")
				}
			case keyHelp:
				dash.keyNote(keyHelpText)
			default:
				if n := applyKey(eng, act); n != "" {
					dash.keyNote(n)
				}
			}
		case <-tick.C:
			prog.tick()
		case <-watch:
			if top, dead := deadTarget(eng.MetricsSnapshot()); dead && stoppedEarly == "" && !interrupted {
				stoppedEarly = fmt.Sprintf("the first %.0f s were all connection errors", earlyStopAfter.Seconds())
				earlyCause = shortFailure(top)
				watch = nil
				go eng.Stop()
			}
		}
	}
	keys.close()
	prog.clear()

	res := eng.FinalResult()
	if res.Environment != nil && (res.Environment.BrenchVersion == "" || res.Environment.BrenchVersion == "dev") {
		res.Environment.BrenchVersion = a.build.Version
	}
	evaluateSLO(&res)
	mx.finish(a.stderr, metrics.FromEngine(eng.MetricsView(), res.Test.Config.Executor))
	if opts.insecure && res.Environment != nil && isTLSURL(cfg.URL) {
		env := *res.Environment
		env.InsecureTLS = true
		res.Environment = &env
	}
	if opts.set["requests"] && res.Test.Status == models.StatusCompleted && effectiveExecutor(cfg) == models.ExecutorClosed && res.Metrics.TotalRequests < int64(opts.requests) {
		fmt.Fprintf(a.stderr, "note: -n %d: the %ds duration ended the run after %d requests (raise -d to send them all)\n", opts.requests, cfg.DurationSeconds, res.Metrics.TotalRequests)
	}
	bl.apply(&res)
	safe := redactResult(res)

	code, wrote := a.writeRunOutputFiles(targets, safe)
	if stoppedEarly != "" {
		code = ExitRunFailed
	}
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

	if a.compact {
		a.printCompact(human, res, color)
	} else if opts.quiet {
		fmt.Fprintln(human, quietLine(res))
		for _, d := range res.Data {
			if d.Note != "" {
				a.printWrapped(a.stderr, "note: "+d.Note)
			}
		}
	} else {
		RenderReport(human, res, ReportOptions{Color: color, Interrupted: interrupted && !stoppedByKey, Width: a.lineWidth(human), History: a.runHist, StoppedEarly: stoppedEarly})
	}
	a.printBaseline(human, res, opts.quiet && !a.compact)
	if a.hideWrote != "" {
		wrote = slices.DeleteFunc(wrote, func(p string) bool { return filepath.Dir(p) == a.hideWrote })
	}
	if len(wrote) > 0 {
		a.printWrapped(a.stderr, "wrote "+strings.Join(wrote, ", "))
	}
	if stoppedEarly != "" {
		a.printWrapped(a.stderr, "brench: stopped early: "+stoppedEarly+" ("+earlyCause+"); the report covers the part that ran (--no-preflight keeps going)")
	}
	for _, h := range runHints(res, opts) {
		fmt.Fprintf(a.stderr, "hint: %s\n", h)
	}
	final := exitFor(res, code, interrupted)
	a.ciRun(ci, safe, final)
	if !interrupted {
		mx.lingerAndClose(a.stderr, sig)
	}
	return final
}

// runHints suggests the flag that fixes a common failure.
func runHints(res models.FinalResult, o runOptions) []string {
	var out []string
	for k := range res.Errors {
		if strings.Contains(k, "TLS") && !o.insecure && len(o.caCert) == 0 {
			out = append(out, "TLS failures: if the server has a self-signed or private-CA certificate, trust it with --cacert FILE (or skip checks on a test server with -k)")
			break
		}
	}
	return out
}

// colorFor decides whether to emit ANSI colours on w.
func (a *App) colorFor(w io.Writer, noColor bool) bool {
	if noColor || a.getenv("NO_COLOR") != "" || a.getenv("TERM") == "dumb" {
		return false
	}
	if a.getenv("FORCE_COLOR") != "" || a.getenv("CLICOLOR_FORCE") == "1" {
		return true
	}
	return a.isTTY(w)
}

// isTerminal reports whether w is a character device (a terminal), using only
// the standard library.
func isTerminal(w io.Writer) bool {
	f, ok := tui.File(w)
	if !ok {
		return false
	}
	st, err := f.Stat()
	if err != nil {
		return false
	}
	return st.Mode()&os.ModeCharDevice != 0
}

// privateRetry prints the same run with flag (--allow-loopback for this
// machine, else --allow-private), ready to copy, after a blocked private or
// loopback target: a beginner testing their own machine should not have to
// work out where the flag goes. --allow-private replaces --allow-loopback.
func (a *App) privateRetry(args []string, flag string) {
	q := make([]string, 0, len(args)+3)
	q = append(q, "brench", "run")
	for _, x := range args {
		if flag == "--allow-private" && (x == "--allow-loopback" || strings.HasPrefix(x, "--allow-loopback=")) {
			continue
		}
		q = append(q, shellQuote(x))
	}
	fmt.Fprintf(a.stderr, "If the server is yours:\n  %s %s\n", strings.Join(q, " "), flag)
}

// grpcUsageError reports a gRPC start error that is the user's flags, not
// the run: --method names no method of the service (by reflection or
// --proto), or --data does not fit the request message. Exit 2, as for
// any other bad flag; a server that cannot be reached stays exit 3. The
// engine words these errors in internal/loadtest/proto_grpc.go;
// TestGRPCUsageErrors pins them.
func grpcUsageError(err error) (hint string, ok bool) {
	msg := err.Error()
	switch {
	case strings.HasPrefix(msg, "grpc: service ") && (strings.Contains(msg, " has no method ") || strings.HasSuffix(msg, " not found")),
		strings.HasPrefix(msg, "grpc: ") && strings.HasSuffix(msg, " is not a service"):
		return " (brench grpc HOST:PORT --list shows the methods)", true
	case strings.HasPrefix(msg, "grpc: --data does not match "):
		return " (brench grpc HOST:PORT --list shows a --data template)", true
	}
	return "", false
}
