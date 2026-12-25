package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	share "github.com/samanx10/brench/internal/render"
)

func (a *App) run(args []string) int {
	opts, err := parseRunArgs(args)
	if errors.Is(err, errHelp) {
		fmt.Fprint(a.stdout, runHelp)
		return ExitOK
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\nRun 'brench help run' for usage.\n", err)
		return ExitUsage
	}
	opts.base = a.baseConfig
	cfg, limits, notes, err := opts.testConfig(a.getenv)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	if err := loadtest.ValidateConfig(cfg, limits); err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}

	// Where things go. "-" sends a machine output to stdout; the human report
	// then moves to stderr so the two never mix.
	targets, err := opts.outputTargets()
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	setup, err := opts.engineSetup(cfg)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	human := a.stdout
	if toStdout(targets) {
		human = a.stderr
	}
	color := a.colorFor(human, opts.noColor)

	for _, n := range notes {
		fmt.Fprintf(a.stderr, "note: %s\n", n)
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
	started := time.Now()
	if err := eng.Start(context.Background()); err != nil {
		fmt.Fprintf(a.stderr, "brench: run failed to start: %v\n", err)
		return ExitRunFailed
	}

	prog := a.newRunDisplay(opts, eng, started)
	prog.start()

	done := make(chan struct{})
	go func() {
		eng.Wait()
		close(done)
	}()

	interrupted := false
	tick := time.NewTicker(prog.every())
	defer tick.Stop()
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
		case <-tick.C:
			prog.tick()
		}
	}
	prog.clear()

	res := eng.FinalResult()
	if res.Environment != nil && (res.Environment.BrenchVersion == "" || res.Environment.BrenchVersion == "dev") {
		res.Environment.BrenchVersion = a.build.Version
	}
	evaluateSLO(&res)
	if opts.insecure && res.Environment != nil && isTLSURL(cfg.URL) {
		env := *res.Environment
		env.InsecureTLS = true
		res.Environment = &env
	}
	if opts.set["requests"] && res.Test.Status == models.StatusCompleted && effectiveExecutor(cfg) == models.ExecutorClosed && res.Metrics.TotalRequests < int64(opts.requests) {
		fmt.Fprintf(a.stderr, "note: -n %d: the %ds duration ended the run after %d requests (raise -d to send them all)\n", opts.requests, cfg.DurationSeconds, res.Metrics.TotalRequests)
	}
	safe := redactResult(res)

	code := a.writeRunOutputs(targets, safe)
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
		fmt.Fprintln(human, quietLine(res))
	} else {
		RenderReport(human, res, ReportOptions{Color: color, Interrupted: interrupted})
	}
	for _, h := range runHints(res, opts) {
		fmt.Fprintf(a.stderr, "hint: %s\n", h)
	}
	return exitFor(res, code, interrupted)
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
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	if err != nil {
		return false
	}
	return st.Mode()&os.ModeCharDevice != 0
}
