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
	cfg, limits, notes, err := opts.testConfig(a.getenv)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	if err := loadtest.ValidateConfig(cfg, limits); err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		if msg := strings.ToLower(err.Error()); !limits.AllowPrivate && (strings.Contains(msg, "private") || strings.Contains(msg, "localhost")) {
			fmt.Fprintln(a.stderr, "If this is a server you own (for example on your laptop), add --allow-private.")
		}
		return ExitUsage
	}

	// Where things go. "-" sends a machine output to stdout; the human report
	// then moves to stderr so the two never mix.
	toStdout := 0
	for _, p := range []string{opts.jsonOut, opts.junitOut, opts.mdOut} {
		if p == "-" {
			toStdout++
		}
	}
	if toStdout > 1 {
		fmt.Fprintln(a.stderr, "brench: only one of --json, --junit and --md can be - (stdout)")
		return ExitUsage
	}
	human := a.stdout
	if toStdout == 1 {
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
	started := time.Now()
	if err := eng.Start(context.Background()); err != nil {
		fmt.Fprintf(a.stderr, "brench: run failed to start: %v\n", err)
		return ExitRunFailed
	}

	prog := a.newProgress(cfg, opts.quiet, started)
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
			prog.clear()
			fmt.Fprintln(a.stderr, "Stopping… finishing in-flight requests (Ctrl-C again to quit now)")
			go eng.Stop()
		case <-tick.C:
			prog.update(eng.MetricsSnapshot())
		}
	}
	prog.clear()

	res := eng.FinalResult()
	if res.Environment != nil && (res.Environment.BrenchVersion == "" || res.Environment.BrenchVersion == "dev") {
		res.Environment.BrenchVersion = a.build.Version
	}
	safe := redactResult(res)

	code := ExitOK
	writes := []struct {
		flag, path string
		render     func(io.Writer) error
	}{
		{"--json", opts.jsonOut, func(w io.Writer) error { return WriteJSON(w, safe) }},
		{"--junit", opts.junitOut, func(w io.Writer) error { return WriteJUnit(w, safe) }},
		{"--md", opts.mdOut, func(w io.Writer) error { return WriteMarkdown(w, safe) }},
	}
	for _, out := range writes {
		if out.path == "" {
			continue
		}
		if err := a.writeOutput(out.path, out.render); err != nil {
			fmt.Fprintf(a.stderr, "brench: write %s %s: %v\n", out.flag, out.path, err)
			code = ExitRunFailed
		}
	}

	if opts.shareDir != "" {
		if _, err := WriteShareDirRun(opts.shareDir, safe); err != nil {
			fmt.Fprintf(a.stderr, "brench: --share-dir %s: %v\n", opts.shareDir, err)
			code = ExitRunFailed
		}
	}

	if opts.quiet {
		fmt.Fprintln(human, quietLine(res))
	} else {
		RenderReport(human, res, ReportOptions{Color: color, Interrupted: interrupted})
	}

	switch {
	case res.Test.Status == models.StatusFailed:
		return ExitRunFailed
	case code != ExitOK:
		return code
	case interrupted:
		return ExitInterrupted
	case res.Assertions != nil && !res.Assertions.Passed:
		return ExitAssertions
	}
	return ExitOK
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
