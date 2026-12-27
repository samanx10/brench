package cli

import (
	"fmt"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// runOrDist is `brench run` (and curl, ws, grpc after they built their
// config): the loop flags (--watch, --no-save, --exec) wrap one run, or a
// run that repeats on every file change.
func (a *App) runOrDist(args []string) int {
	for _, x := range args {
		if isHelpArg(x) {
			return a.runOrDistOnce(args)
		}
	}
	lo, rest, err := takeLoopFlags(args, false, isBenchmarkName)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\nRun 'brench help run' for usage.\n", err)
		return ExitUsage
	}
	if lo.noSave {
		a.noSave = true
	}
	if lo.watch {
		return a.watchLoop(lo, rest)
	}
	return a.runWithExec(lo, rest)
}

// runWithExec runs once, inside the server --exec starts when it is given.
func (a *App) runWithExec(lo loopOptions, args []string) int {
	if lo.exec == "" {
		return a.runOrDistOnce(args)
	}
	target := a.peekTarget(args)
	if target == "" {
		// the run itself explains what is wrong, before any server starts
		return a.runOrDistOnce(args)
	}
	if isLoopbackTarget(target) && !argsHaveFlag(args, "allow-private") {
		args = insertFlags(args, "--allow-private")
		a.printWrapped(a.stderr, "note: --exec starts the server on this machine, so the loopback target is allowed (as --allow-private)")
	}
	proc, code := a.startServer(lo, lo.exec, lo.waitFor, target, lo.execLog, "server")
	if proc == nil {
		return code
	}
	defer a.stopServer(proc)
	return a.runOrDistOnce(args)
}

// startServer starts command and waits until it is ready: waitFor, or a
// TCP connect to target's host and port. It returns nil and an exit code
// when the server could not start or never became ready (stopped then).
func (a *App) startServer(lo loopOptions, command, waitFor, target, logPath, label string) (*execProc, int) {
	var ready readyTarget
	if waitFor != "" {
		r, err := parseReady(waitFor)
		if err != nil {
			fmt.Fprintf(a.stderr, "brench: %v\n", err)
			return nil, ExitUsage
		}
		ready = r
	} else {
		r, ok := readyFromTarget(target)
		if !ok {
			fmt.Fprintf(a.stderr, "brench: --exec cannot tell when %s is ready: give --wait-for host:port or a health URL\n", target)
			return nil, ExitUsage
		}
		ready = r
	}
	if logPath == "" {
		logPath = execLogPath(label)
	}
	p, err := startExec(command, logPath)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		if _, ok := err.(usageError); ok {
			return nil, ExitUsage
		}
		return nil, ExitRunFailed
	}
	a.printWrapped(a.stderr, fmt.Sprintf("exec: started %s (pid %d), output in %s; waiting for %s", command, p.cmd.Process.Pid, logPath, ready))
	start := time.Now()
	if err := waitReady(ready, p, lo.execTimeout); err != nil {
		p.stop()
		fmt.Fprintf(a.stderr, "brench: --exec: %v\n", err)
		if lines := p.tail(15); len(lines) > 0 {
			fmt.Fprintf(a.stderr, "Last lines of %s:\n", logPath)
			for _, l := range lines {
				fmt.Fprintf(a.stderr, "  %s\n", l)
			}
		}
		return nil, ExitRunFailed
	}
	a.printWrapped(a.stderr, fmt.Sprintf("exec: ready after %s", fmtDuration(time.Since(start))))
	return p, ExitOK
}

// stopServer stops a server --exec started and says so.
func (a *App) stopServer(p *execProc) {
	running := p.running()
	p.stop()
	if running {
		fmt.Fprintf(a.stderr, "exec: stopped pid %d\n", p.cmd.Process.Pid)
	} else {
		a.printWrapped(a.stderr, fmt.Sprintf("note: the --exec server exited during the run; see %s", p.logPath))
	}
}

// fmtDuration is a short duration: 1.2s, 350ms.
func fmtDuration(d time.Duration) string {
	if d < time.Second {
		return d.Round(time.Millisecond).String()
	}
	return d.Round(100 * time.Millisecond).String()
}

// argsHaveFlag reports whether args hold --name (or -name, --name=v) before --.
func argsHaveFlag(args []string, name string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		n, _, _ := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if strings.HasPrefix(a, "-") && n == name {
			return true
		}
	}
	return false
}

// peekTarget is the URL (or host:port) a run's arguments point at, "" when
// they do not parse (the run then reports why).
func (a *App) peekTarget(args []string) string {
	cfg, ok := a.peekConfig(args)
	if !ok {
		return ""
	}
	return cfg.URL
}

// peekConfig is the config a run's arguments build, without running it.
func (a *App) peekConfig(args []string) (models.TestConfig, bool) {
	_, rest, err := splitDistFlags(args)
	if err != nil {
		return models.TestConfig{}, false
	}
	o, err := parseRunArgs(rest)
	if err != nil {
		return models.TestConfig{}, false
	}
	o.base = a.baseConfig
	if err := a.resolveBenchmark(&o); err != nil {
		return models.TestConfig{}, false
	}
	o.discoverConfig()
	cfg, _, _, err := o.testConfig(a.getenv)
	if err != nil {
		return models.TestConfig{}, false
	}
	return cfg, true
}

// withPrevious runs fn with prev as the run to compare against (brench again
// and --watch): the report gets a Baseline section against it, unless the
// user gave --baseline.
func (a *App) withPrevious(prev *models.FinalResult, fn func() int) int {
	old := a.prevRun
	a.prevRun = prev
	defer func() { a.prevRun = old }()
	return fn()
}

// insertFlags adds flags to args, before a "--" when there is one (the
// words after it are not flags).
func insertFlags(args []string, flags ...string) []string {
	out := make([]string, 0, len(args)+len(flags))
	for i, x := range args {
		if x == "--" {
			out = append(out, flags...)
			return append(out, args[i:]...)
		}
		out = append(out, x)
	}
	return append(out, flags...)
}
