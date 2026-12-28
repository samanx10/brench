package cli

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// brench run --watch [PATHS]: run, then run again each time a watched file
// changes, printing a compact result and the change against the previous
// run. It polls modification times and sizes (standard library only, no
// file-system events), waits for the files to settle (watchSettle), and
// stops on Ctrl-C.

// Watch timing; tests shorten them.
var (
	watchPoll   = 500 * time.Millisecond
	watchSettle = 300 * time.Millisecond
)

// watchMaxFiles bounds a watched folder (a node_modules or a build output
// would make each poll slow).
const watchMaxFiles = 20000

// watchSkipDirs are folders --watch never looks into.
var watchSkipDirs = map[string]bool{".git": true, "node_modules": true, ".hg": true, ".svn": true, ".idea": true, ".vscode": true}

type fileStamp struct {
	size int64
	mod  time.Time
}

// watchSet is what --watch polls.
type watchSet struct {
	roots   []string
	exclude map[string]bool // absolute paths brench itself writes
}

// snapshot stamps every file under the roots.
func (w watchSet) snapshot() map[string]fileStamp {
	out := map[string]fileStamp{}
	for _, root := range w.roots {
		st, err := os.Stat(root)
		if err != nil {
			out[root] = fileStamp{size: -1} // missing: appearing is a change
			continue
		}
		if !st.IsDir() {
			out[root] = fileStamp{st.Size(), st.ModTime()}
			continue
		}
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if p != root && (watchSkipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".brench")) {
					return filepath.SkipDir
				}
				return nil
			}
			if len(out) >= watchMaxFiles {
				return filepath.SkipAll
			}
			if abs, err := filepath.Abs(p); err == nil && w.exclude[abs] {
				return nil
			}
			if info, err := d.Info(); err == nil {
				out[p] = fileStamp{info.Size(), info.ModTime()}
			}
			return nil
		})
	}
	return out
}

// changed lists the files that differ between two snapshots, sorted.
func changed(a, b map[string]fileStamp) []string {
	var out []string
	for p, s := range b {
		if o, ok := a[p]; !ok || o.size != s.size || !o.mod.Equal(s.mod) {
			out = append(out, p)
		}
	}
	for p := range a {
		if _, ok := b[p]; !ok {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// watchTargets is what a run's arguments read from disk (the config file,
// --env-file, data files of the run and of each step, TLS files, body and
// header files) plus the --watch paths, and the files the run
// writes, which are never watched (a --json in a watched folder would start
// the next run by itself).
func (a *App) watchTargets(lo loopOptions, args []string) (watchSet, error) {
	ws := watchSet{exclude: map[string]bool{}}
	seen := map[string]bool{}
	add := func(p string) {
		if p == "" || p == "-" || seen[p] {
			return
		}
		seen[p] = true
		ws.roots = append(ws.roots, p)
	}
	for _, p := range lo.watchPaths {
		if _, err := os.Stat(p); err != nil {
			return ws, usagef("--watch %s: %v", p, err)
		}
		add(p)
	}
	_, rest, _ := splitDistFlags(args)
	o, err := parseRunArgs(rest)
	if err == nil {
		o.base = a.baseConfig
		_ = a.resolveBenchmark(&o)
		o.discoverConfig()
		add(o.configPath)
		add(o.dataFile)
		add(o.bodyFile)
		add(o.headerFile)
		if strings.HasPrefix(o.body, "@") {
			add(o.body[1:])
		}
		add(o.envFile)
		add(o.cert)
		add(o.key)
		for _, c := range o.caCert {
			add(c)
		}
		if cfg, ok := a.peekConfig(args); ok {
			if cfg.Data != nil {
				add(cfg.Data.File)
			}
			if cfg.Scenario != nil {
				for _, st := range cfg.Scenario.Steps {
					if st.Data != nil {
						add(st.Data.File)
					}
				}
			}
			if t := cfg.TLS; t != nil {
				add(t.CAFile)
				add(t.CertFile)
				add(t.KeyFile)
			}
		}
		for _, out := range []string{o.jsonOut, o.junitOut, o.mdOut, o.htmlOut, o.csvOut, o.output, o.saveBaseline, o.historyPath, o.githubSummary} {
			if abs, err := filepath.Abs(out); err == nil && out != "" && out != "-" {
				ws.exclude[abs] = true
			}
		}
		if o.shareDir != "" {
			for _, n := range []string{"report.html", "poster.svg", "poster.png", "og.svg", "og.png", "badge.svg", "badge.png", "summary.md", "result.json"} {
				if abs, err := filepath.Abs(filepath.Join(o.shareDir, n)); err == nil {
					ws.exclude[abs] = true
				}
			}
		}
	}
	if p := a.defaultStore().Path; p != "" {
		for _, f := range []string{p, metaPath(p), p + ".lock", metaPath(p) + ".lock"} {
			if abs, err := filepath.Abs(f); err == nil {
				ws.exclude[abs] = true
			}
		}
	}
	if len(ws.roots) == 0 {
		return ws, usagef("--watch: nothing to watch. Name the files or folders (--watch src/ or --watch=bin/server), or run a config file (-f brench.yaml)")
	}
	return ws, nil
}

// watchLoop is brench run --watch.
func (a *App) watchLoop(lo loopOptions, args []string) int {
	if argsHaveFlag(args, "agents") {
		fmt.Fprintln(a.stderr, "brench: --watch reruns a local run; it does not work with --agents")
		return ExitUsage
	}
	ws, err := a.watchTargets(lo, args)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	if !argsHaveFlag(args, "live") && !argsHaveFlag(args, "no-live") {
		args = insertFlags(args, "--no-live")
	}
	sig := make(chan os.Signal, 4)
	a.notify(sig)
	defer a.stop(sig)

	a.compact = true
	defer func() { a.compact = false }()
	var prev *models.FinalResult
	what := watchedWords(ws.roots)
	for n := 1; ; n++ {
		snap := ws.snapshot()
		a.lastResult = nil
		code := a.withPrevious(prev, func() int { return a.runWithExec(lo, args) })
		if code == ExitInterrupted {
			return code
		}
		if r := a.lastResult; r != nil && r.Test.Status != models.StatusFailed {
			prev = r
		}
		select {
		case <-sig:
			return a.watchStopped()
		default:
		}
		fmt.Fprintf(a.stderr, "\nwatch: run %d done (exit %d). Watching %s for changes; Ctrl-C to stop.\n", n, code, what)
		files, stop := a.waitForChange(ws, snap, sig)
		if stop {
			return a.watchStopped()
		}
		fmt.Fprintf(a.stderr, "\nwatch: %s changed, running again\n", watchedWords(files))
	}
}

func (a *App) watchStopped() int {
	fmt.Fprintln(a.stderr, "\nwatch: stopped")
	return ExitOK
}

// waitForChange polls until a file differs from base and then stays the
// same for watchSettle (an editor's save, a build writing a binary), or a
// signal arrives.
func (a *App) waitForChange(ws watchSet, base map[string]fileStamp, sig chan os.Signal) ([]string, bool) {
	t := time.NewTicker(watchPoll)
	defer t.Stop()
	for {
		select {
		case <-sig:
			return nil, true
		case <-t.C:
		}
		cur := ws.snapshot()
		files := changed(base, cur)
		if len(files) == 0 {
			continue
		}
		for {
			select {
			case <-sig:
				return nil, true
			case <-time.After(watchSettle):
			}
			next := ws.snapshot()
			if len(changed(cur, next)) == 0 {
				return changed(base, next), false
			}
			cur = next
		}
	}
}

// watchedWords names a few files: "brench.yaml", "src/ and 2 more".
func watchedWords(paths []string) string {
	switch len(paths) {
	case 0:
		return "nothing"
	case 1:
		return paths[0]
	case 2:
		return paths[0] + " and " + paths[1]
	}
	return fmt.Sprintf("%s, %s and %d more", paths[0], paths[1], len(paths)-2)
}
