package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/samanx10/brench/internal/flagx"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/trend"
)

const lsHelp = `Usage:
  brench ls [flags]

Lists the named benchmarks of the project file: brench.yaml, brench.yml or
brench.json in this folder (or -f FILE), with each one's target, load and
newest run from the run history.

A project file holds several runs under benchmarks:. The other top-level
fields are defaults every benchmark starts from; a benchmark's own fields
beat them (headers merge name by name):

  url: http://127.0.0.1:8080/
  durationSeconds: 10
  headers: {Accept: application/json}
  benchmarks:
    home: {}
    api:
      url: http://127.0.0.1:8080/api/items
      requestsPerSecond: 200
      slo: p99<50ms

Run one with brench run NAME (or brench NAME); flags still override it.

Flags:
  -f, --config FILE       the project file (default: ./brench.yaml, .yml, .json)
  -o, --output F          text (default) or json
      --names             only the names, one per line (for scripts and
                          completion)
      --no-color          no ANSI colours (also: NO_COLOR=1)

Examples:
  brench ls
  brench run api --rate 400
  brench run api --watch
`

// ls is `brench ls`.
func (a *App) ls(args []string) int {
	var file, output = "", "text"
	var names, noColor bool
	fs := flag.NewFlagSet("ls", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	fs.StringVar(&file, "config", "", "")
	fs.StringVar(&file, "f", "", "")
	fs.StringVar(&output, "output", output, "")
	fs.StringVar(&output, "o", output, "")
	fs.BoolVar(&names, "names", false, "")
	fs.BoolVar(&noColor, "no-color", false, "")
	err := fs.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		a.showHelp(lsHelp)
		return ExitOK
	}
	if err != nil {
		err = flagx.Explain(err, fs)
	} else if fs.NArg() > 0 {
		err = fmt.Errorf("brench ls takes no arguments, got %s", strings.Join(fs.Args(), " "))
	} else if output != "text" && output != "json" {
		err = fmt.Errorf("-o must be text or json, got %q", output)
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\nRun 'brench help ls' for usage.\n", err)
		return ExitUsage
	}
	path := findProjectFile(file)
	if path == "" {
		if names {
			return ExitOK
		}
		fmt.Fprintf(a.stderr, "brench: no project file here (looked for %s). Write one with brench init, then add benchmarks: (brench help ls shows the shape)\n", strings.Join(projectFileNames, ", "))
		return ExitUsage
	}
	p, err := readProject(path)
	if err != nil {
		if names {
			return ExitOK
		}
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	if p == nil {
		if names {
			return ExitOK
		}
		fmt.Fprintf(a.stderr, "brench: %s has no benchmarks: section, so it is one run: brench run -f %s. To name several runs, see brench help ls\n", path, path)
		return ExitUsage
	}
	if names {
		for _, n := range p.names {
			fmt.Fprintln(a.stdout, n)
		}
		return ExitOK
	}
	var entries []runLogEntry
	if c := a.defaultStore(); c.Path != "" {
		entries, _ = loadRunLog(c.Path) // no history yet: "never run"
	}
	type row struct {
		Name    string  `json:"name"`
		Target  string  `json:"target"`
		Load    string  `json:"load"`
		LastRun string  `json:"lastRun,omitempty"`
		LastAt  string  `json:"lastAt,omitempty"`
		P99     float64 `json:"lastP99Ms,omitempty"`
		RPS     float64 `json:"lastRps,omitempty"`
		Error   string  `json:"error,omitempty"`
	}
	var rows []row
	for _, n := range p.names {
		cfg, err := p.rawConfig(n, a.getenv)
		r := row{Name: n}
		if err != nil {
			r.Error = err.Error()
			rows = append(rows, r)
			continue
		}
		r.Target = methodURL(cfg)
		r.Load = benchLoad(cfg)
		if e, ok := lastRunOf(entries, n, cfg, absPath(path)); ok {
			r.LastRun, r.LastAt = trend.ShortID(e.Run.Test.ID), e.Run.Test.CreatedAt.Local().Format("2006-01-02 15:04")
			r.P99, r.RPS = sane(e.Run.Latency.P99), sane(e.Run.Throughput)
		}
		rows = append(rows, r)
	}
	if output == "json" {
		enc := json.NewEncoder(a.stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{"kind": "brench.benchmarks", "version": 1, "file": path, "benchmarks": rows})
		return ExitOK
	}
	s := style{on: a.colorFor(a.stdout, noColor)}
	fmt.Fprintf(a.stdout, "%s in %s\n\n", s.head("Benchmarks"), path)
	wn, wt, wl := 4, 6, 4
	for _, r := range rows {
		wn, wt, wl = max(wn, width(r.Name)), max(wt, width(r.Target)), max(wl, width(r.Load))
	}
	fmt.Fprintln(a.stdout, s.dim("  "+padRight("name", wn)+"  "+padRight("target", wt)+"  "+padRight("load", wl)+"  last run"))
	for _, r := range rows {
		if r.Error != "" {
			fmt.Fprintf(a.stdout, "  %s  %s\n", padRight(r.Name, wn), s.red(r.Error))
			continue
		}
		last := s.dim("never run")
		if r.LastRun != "" {
			last = fmt.Sprintf("p99 %s, %s  %s", fmtMs(r.P99), r.LastAt, s.dim(r.LastRun))
		}
		fmt.Fprintf(a.stdout, "  %s  %s  %s  %s\n", padRight(r.Name, wn), padRight(r.Target, wt), padRight(r.Load, wl), last)
	}
	if file != "" {
		fmt.Fprintf(a.stdout, "\nRun one: brench run -f %s %s\n", shellQuote(path), p.names[0])
	} else {
		fmt.Fprintf(a.stdout, "\nRun one: brench run %s\n", p.names[0])
	}
	return ExitOK
}

// benchLoad is a config's load in a few words: "200 req/s, 10s",
// "10 workers, 30s", "stages, 2m".
func benchLoad(c models.TestConfig) string {
	d := c.DurationSeconds
	if d == 0 {
		d = defaultDurationSeconds
	}
	var load string
	switch {
	case len(c.Stages) > 0:
		load = fmt.Sprintf("%d stages", len(c.Stages))
	case c.RequestsPerSecond > 0 && c.Executor != models.ExecutorClosed:
		load = fmt.Sprintf("%d req/s", c.RequestsPerSecond)
	default:
		w := c.Workers
		if w == 0 {
			w = defaultConcurrency
		}
		load = fmt.Sprintf("%d workers", w)
		if w == 1 {
			load = "1 worker"
		}
	}
	return fmt.Sprintf("%s, %ds", load, d)
}

// lastRunOf is the newest run of benchmark name of the project file
// (absolute) in the history: saved as that benchmark of that file, or (a
// run saved without its file) a run with its name and target.
func lastRunOf(entries []runLogEntry, name string, cfg models.TestConfig, project string) (runLogEntry, bool) {
	for _, e := range entries {
		if e.Meta.Benchmark == name && e.Meta.Project != "" {
			if samePath(e.Meta.Project, project) {
				return e, true
			}
			continue
		}
		if e.Run.Test.Config.Name == name && e.Run.Test.Config.URL == cfg.URL {
			return e, true
		}
	}
	return runLogEntry{}, false
}
