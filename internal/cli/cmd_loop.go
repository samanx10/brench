package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/samanx10/brench/internal/baseline"
	"github.com/samanx10/brench/internal/flagx"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/server"
	"github.com/samanx10/brench/internal/store"
	"github.com/samanx10/brench/internal/trend"
)

// brench last, history list/show/rm, again and diff: the run history from
// the command line (runlog.go keeps it).

const lastHelp = `Usage:
  brench last [flags]

Shows the newest run in the run history: brench run (and curl, ws, grpc)
adds every run there, redacted, unless --no-save or BRENCH_NO_SAVE=1.

Flags:
  -o, --output F          text (default), json, md or html
      --open              write the HTML report and open it in the browser
  -q, --quiet             one summary line
      --history, --store-path P  history file (default: the run history,
                          see brench help history)
      --no-color          no ANSI colours (also: NO_COLOR=1)

The run history keeps percentiles, the histogram and the per-second windows
of each run, not the raw latency samples (use --json on the run for those).

Examples:
  brench last
  brench last --open
  brench last -o md >> "$GITHUB_STEP_SUMMARY"
  brench last -o json | jq .latency.p99

See also: brench history list, brench again, brench diff
`

const againHelp = `Usage:
  brench again [RUN] [flags]

Runs the newest run (or RUN, an id from brench history list) again with the
same command line, from the folder it ran in, and compares the new run with
it: the report's Baseline section (and --json) carries the change of p50,
p95, p99, rps and the error rate, tested over the per-second windows.
Flags you add override the saved ones:

  brench again --rate 400          the same run at 400 requests/s
  brench again -d 30s --md -       longer, with a Markdown summary

Secrets are never saved (bearer tokens, -u passwords, sensitive -H headers,
inline -b bodies, credentials in URLs). A run that used one needs it again:

  brench again --bearer "$TOKEN"
  brench again -H "Authorization: Bearer $TOKEN"

A config file (-f) is read again, so ${env:NAME} values come from the
environment as it is now. Runs that read stdin cannot be repeated.

Flags:
      --history, --store-path P  history file (default: the run history)

Examples:
  brench again
  brench again --rate 200 -d 20s
  brench again 1a2b3c4d --exec "go run ./cmd/api"

See also: brench last, brench diff, brench history list
`

const diffHelp = `Usage:
  brench diff [A] [B] [flags]

Compares two runs from the run history: p50, p95, p99, rps and the error
rate, each with its change and a significance test over the per-second
windows (Mann-Whitney, Holm-adjusted; medium confidence, since the runs ran
at different times). Runs with fewer than 5 windows are compared without a
test (low confidence).

Without A and B: the newest run against the run before it with the same
target (and load shape, when there is one). With A only: A against the
newest run. A and B are ids from brench history list (a prefix is enough),
last, last~N (N runs before the newest; ~N too, where the shell leaves it),
or result files (--json, --save-baseline).

Flags:
  -o, --output F          text (default), json or md
      --history, --store-path P  history file (default: the run history)
      --no-color          no ANSI colours (also: NO_COLOR=1)

Examples:
  brench diff
  brench diff ~3
  brench diff 1a2b3c4d 5e6f7a8b -o md
  brench diff before.json last

See also: brench again, brench history trend, brench vs (an interleaved A/B
that holds up better than two runs at different times)
`

// histFlags are the flags every run-history command takes.
type histFlags struct {
	output    string
	storePath string
	open      bool
	quiet     bool
	noColor   bool
	all       bool
	last      int
}

// parseHistFlags parses args for cmd; it returns the positional words.
func parseHistFlags(cmd string, args []string, open, quiet bool) (histFlags, []string, error) {
	o := histFlags{output: "text", storePath: "\x00", last: 20}
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	fs.StringVar(&o.output, "output", o.output, "")
	fs.StringVar(&o.output, "o", o.output, "")
	fs.StringVar(&o.storePath, "history", o.storePath, "")
	fs.StringVar(&o.storePath, "store-path", o.storePath, "")
	fs.BoolVar(&o.noColor, "no-color", false, "")
	if open {
		fs.BoolVar(&o.open, "open", false, "")
	}
	if quiet {
		fs.BoolVar(&o.quiet, "quiet", false, "")
		fs.BoolVar(&o.quiet, "q", false, "")
	}
	if cmd == "history list" {
		fs.IntVar(&o.last, "last", o.last, "")
		fs.BoolVar(&o.all, "all", false, "")
	}
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return o, nil, errHelp
			}
			return o, nil, usageError{flagx.Explain(err, fs)}
		}
		rest := fs.Args()
		if len(rest) == 0 {
			break
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
	return o, pos, nil
}

// historyFile is the history a run-history command reads: the flag, else
// the default (with the old-folder note).
func (a *App) historyFile(flagPath string) (string, error) {
	if flagPath != "\x00" {
		if flagPath == "" {
			return "", usagef("--history is empty: give the history file")
		}
		return flagPath, nil
	}
	c := a.defaultStore()
	if c.Path == "" {
		return "", errors.New("no place for the run history: this system has no user config folder; set STORE_PATH=FILE")
	}
	if n := c.legacyNote(); n != "" {
		a.printWrapped(a.stderr, n)
	}
	return c.Path, nil
}

// errNoRun is returned by findRun for a ref that names no run.
var errNoRun = errors.New("no such run")

// findRun picks a run: "" or last (the newest), last~N or ~N (N before the
// newest), an id, or the start of one (the short id brench history list
// prints). last~N exists because shells expand a word that starts with ~:
// bash and zsh turn ~0 into the current folder, zsh refuses ~1 without a
// directory stack.
func findRun(entries []runLogEntry, ref string) (int, error) {
	if len(entries) == 0 {
		return -1, errors.New("the run history is empty")
	}
	for _, p := range []string{"last~", "latest~"} {
		if n, ok := strings.CutPrefix(ref, p); ok {
			ref = "~" + n
		}
	}
	switch {
	case ref == "" || ref == "last" || ref == "latest":
		return 0, nil
	case strings.HasPrefix(ref, "~"):
		n, err := strconv.Atoi(ref[1:])
		if err != nil || n < 0 {
			return -1, usagef("%s: want last~N, the run N before the newest (last~1 is the one before it)", ref)
		}
		if n >= len(entries) {
			return -1, usagef("%s: the history holds %d runs", ref, len(entries))
		}
		return n, nil
	}
	var hits []int
	for i, e := range entries {
		id := e.Run.Test.ID
		if id == ref || trend.ShortID(id) == ref {
			return i, nil
		}
		if strings.HasPrefix(id, ref) || strings.HasPrefix(trend.ShortID(id), ref) || strings.HasPrefix(strings.TrimPrefix(id, "cli-"), ref) {
			hits = append(hits, i)
		}
	}
	switch len(hits) {
	case 0:
		if strings.ContainsAny(ref, `/\`) && isDir(ref) {
			// ~0 (or ~+, ~-) after the shell expanded it into a folder
			return -1, fmt.Errorf("%w %q in the history: your shell turned ~N into a folder; write last~N (last~1 is the run before the newest)", errNoRun, ref)
		}
		return -1, fmt.Errorf("%w %q in the history (brench history list shows the ids)", errNoRun, ref)
	case 1:
		return hits[0], nil
	}
	return -1, usagef("%q matches %d runs: give more of the id", ref, len(hits))
}

// last is `brench last`.
func (a *App) last(args []string) int {
	o, pos, err := parseHistFlags("last", args, true, true)
	if errors.Is(err, errHelp) {
		a.showHelp(lastHelp)
		return ExitOK
	}
	if err == nil && len(pos) > 0 {
		err = usagef("brench last takes no arguments (brench history show ID shows another run)")
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\nRun 'brench help last' for usage.\n", err)
		return ExitUsage
	}
	return a.showRunCmd(o, "")
}

// showRunCmd shows the run ref names (brench last, brench history show).
func (a *App) showRunCmd(o histFlags, ref string) int {
	switch o.output {
	case "text", "json", "md", "markdown", "html":
	default:
		fmt.Fprintf(a.stderr, "brench: -o must be text, json, md or html, got %q\n", o.output)
		return ExitUsage
	}
	path, err := a.historyFile(o.storePath)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	entries, err := loadRunLog(path)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	i, err := findRun(entries, ref)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	e := entries[i]
	r := e.Run
	earlier := runsOf(entries[i+1:])
	switch o.output {
	case "json":
		if err := WriteJSON(a.stdout, r); err != nil {
			return ExitRunFailed
		}
	case "md", "markdown":
		if err := writeMarkdown(a.stdout, r, earlier); err != nil {
			return ExitRunFailed
		}
	case "html":
		if err := server.RenderReportWith(a.stdout, r, earlier); err != nil {
			return ExitRunFailed
		}
	default:
		if o.quiet {
			fmt.Fprintln(a.stdout, quietLine(r))
		} else {
			color := a.colorFor(a.stdout, o.noColor)
			RenderReport(a.stdout, r, ReportOptions{Color: color, Width: a.lineWidth(a.stdout), History: earlier})
			a.runFooter(a.stdout, e, color)
		}
	}
	if o.open {
		file := a.reportFile(trend.ShortID(r.Test.ID))
		if err := a.writeOutput(file, func(w io.Writer) error { return server.RenderReportWith(w, r, earlier) }); err != nil {
			fmt.Fprintf(a.stderr, "brench: %v\n", writeErr("--open", file, err))
			return ExitRunFailed
		}
		a.open(file)
	}
	return ExitOK
}

// runFooter names the run, its command line and how to repeat it.
func (a *App) runFooter(w io.Writer, e runLogEntry, color bool) {
	s := style{on: color}
	short := trend.ShortID(e.Run.Test.ID)
	fmt.Fprintln(w)
	a.printWrapped(w, s.dim(fmt.Sprintf("  run %s · %s", short, e.Run.Test.CreatedAt.Local().Format("2006-01-02 15:04:05"))))
	if len(e.Meta.Args) > 0 {
		a.printWrapped(w, s.dim("  command: brench "+joinArgs(e.Meta.Args)))
		a.printWrapped(w, s.dim("  run it again and compare: brench again "+short))
	}
}

// joinArgs quotes a command line for display.
func joinArgs(args []string) string {
	q := make([]string, len(args))
	for i, x := range args {
		q[i] = shellQuote(x)
	}
	return strings.Join(q, " ")
}

func runsOf(entries []runLogEntry) []models.FinalResult {
	out := make([]models.FinalResult, len(entries))
	for i, e := range entries {
		out[i] = e.Run
	}
	return out
}

// historyList is `brench history list` (and `brench history` alone).
func (a *App) historyList(args []string) int {
	o, pos, err := parseHistFlags("history list", args, false, false)
	if errors.Is(err, errHelp) {
		a.showHelp(historyHelp)
		return ExitOK
	}
	if err == nil && len(pos) > 0 {
		err = usagef("history list takes no arguments, got %s", strings.Join(pos, " "))
	}
	if err == nil && o.output != "text" && o.output != "json" {
		err = usagef("-o must be text or json, got %q", o.output)
	}
	if err == nil && o.last < 1 {
		err = usagef("--last must be at least 1")
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\nRun 'brench help history' for usage.\n", err)
		return ExitUsage
	}
	path, err := a.historyFile(o.storePath)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	entries, err := loadRunLog(path)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	shown := entries
	if !o.all && len(shown) > o.last {
		shown = shown[:o.last]
	}
	if o.output == "json" {
		type row struct {
			ID        string   `json:"id"`
			ShortID   string   `json:"shortId"`
			CreatedAt string   `json:"createdAt"`
			Name      string   `json:"name,omitempty"`
			Target    string   `json:"target"`
			Shape     string   `json:"shape"`
			Status    string   `json:"status"`
			Requests  int64    `json:"requests"`
			RPS       float64  `json:"rps"`
			P50       float64  `json:"p50Ms"`
			P99       float64  `json:"p99Ms"`
			ErrorRate float64  `json:"errorRate"`
			Command   []string `json:"command,omitempty"`
			Benchmark string   `json:"benchmark,omitempty"`
		}
		rows := make([]row, 0, len(shown))
		for _, e := range shown {
			r := e.Run
			rows = append(rows, row{ID: r.Test.ID, ShortID: trend.ShortID(r.Test.ID), CreatedAt: r.Test.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
				Name: r.Test.Config.Name, Target: trend.Target(r), Shape: trend.Shape(r), Status: r.Test.Status,
				Requests: r.Metrics.TotalRequests, RPS: sane(r.Throughput), P50: sane(r.Latency.P50), P99: sane(r.Latency.P99),
				ErrorRate: sane(errorRateOf(r)), Command: e.Meta.Args, Benchmark: e.Meta.Benchmark})
		}
		enc := json.NewEncoder(a.stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{"kind": "brench.history.list", "version": 1, "path": path, "total": len(entries), "runs": rows})
		return ExitOK
	}
	s := style{on: a.colorFor(a.stdout, o.noColor)}
	fmt.Fprintf(a.stdout, "%s (%d of %d, newest first)\n", s.head("Runs"), len(shown), len(entries))
	fmt.Fprintln(a.stdout, s.dim(path))
	fmt.Fprintln(a.stdout)
	narrow := a.lineWidth(a.stdout) > 0 && a.lineWidth(a.stdout) < 100
	head := "  " + padRight("run", 8) + "  " + padRight("when", 16) + "  " + padLeft("p99", 9) + "  " + padLeft("rps", 9) + "  " + padLeft("errors", 7) + "  target"
	fmt.Fprintln(a.stdout, s.dim(head))
	for _, e := range shown {
		r := e.Run
		label := trend.Target(r)
		if n := r.Test.Config.Name; n != "" {
			label = n + "  " + label
		}
		if narrow {
			label = runLabel(r)
			if n := r.Test.Config.Name; n != "" {
				label = n
			}
		}
		line := "  " + padRight(trend.ShortID(r.Test.ID), 8) + "  " + padRight(r.Test.CreatedAt.Local().Format("2006-01-02 15:04"), 16) +
			"  " + padLeft(fmtMs(r.Latency.P99), 9) + "  " + padLeft(fmtRate(r.Throughput), 9) + "  " + padLeft(fmtPct(errorRateOf(r)), 7) + "  " + label
		if r.Test.Status != models.StatusCompleted && r.Test.Status != "" {
			line += "  " + s.yellow("("+r.Test.Status+")")
		}
		fmt.Fprintln(a.stdout, line)
	}
	if len(shown) < len(entries) {
		fmt.Fprintln(a.stdout, s.dim(fmt.Sprintf("  ... %d older (--last N or --all)", len(entries)-len(shown))))
	}
	fmt.Fprintln(a.stdout)
	if len(shown) > 0 {
		fmt.Fprintf(a.stdout, "Show one: brench history show %s · again: brench again · compare: brench diff\n", trend.ShortID(shown[0].Run.Test.ID))
	}
	return ExitOK
}

// errorRateOf is the share of failed requests, in percent.
func errorRateOf(r models.FinalResult) float64 {
	if r.Metrics.TotalRequests == 0 {
		return 0
	}
	return 100 * float64(r.Metrics.FailedRequests) / float64(r.Metrics.TotalRequests)
}

func sane(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

// historyShow is `brench history show ID`.
func (a *App) historyShow(args []string) int {
	o, pos, err := parseHistFlags("history show", args, true, true)
	if errors.Is(err, errHelp) {
		a.showHelp(historyHelp)
		return ExitOK
	}
	if err == nil && len(pos) != 1 {
		err = usagef("history show takes one run id (brench history list shows them), got %d", len(pos))
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\nRun 'brench help history' for usage.\n", err)
		return ExitUsage
	}
	return a.showRunCmd(o, pos[0])
}

// historyRm is `brench history rm ID...`.
func (a *App) historyRm(args []string) int {
	o, pos, err := parseHistFlags("history rm", args, false, false)
	if errors.Is(err, errHelp) {
		a.showHelp(historyHelp)
		return ExitOK
	}
	if err == nil && len(pos) == 0 {
		err = usagef("history rm needs the run ids to remove (brench history list shows them)")
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\nRun 'brench help history' for usage.\n", err)
		return ExitUsage
	}
	path, err := a.historyFile(o.storePath)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	entries, err := loadRunLog(path)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	var ids []string
	for _, ref := range pos {
		i, err := findRun(entries, ref)
		if err != nil {
			fmt.Fprintf(a.stderr, "brench: %v\n", err)
			return ExitUsage
		}
		ids = append(ids, entries[i].Run.Test.ID)
	}
	st, err := store.NewFileStore(path, math.MaxInt32)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %s: %v\n", path, err)
		return ExitRunFailed
	}
	for _, id := range ids {
		if err := st.Delete(id); err != nil {
			fmt.Fprintf(a.stderr, "brench: removing %s from %s: %v\n", trend.ShortID(id), path, err)
			return ExitRunFailed
		}
		fmt.Fprintf(a.stdout, "removed run %s\n", trend.ShortID(id))
	}
	return ExitOK
}

// diffSide is one run of brench diff.
type diffSide struct {
	ID        string `json:"id"`
	ShortID   string `json:"shortId"`
	CreatedAt string `json:"createdAt"`
	Target    string `json:"target"`
	Shape     string `json:"shape"`
	Source    string `json:"source"`
	run       models.FinalResult
}

func sideOf(r models.FinalResult, source string) diffSide {
	return diffSide{ID: r.Test.ID, ShortID: trend.ShortID(r.Test.ID), CreatedAt: r.Test.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
		Target: trend.Target(r), Shape: trend.Shape(r), Source: source, run: r}
}

// diffRef reads a diff argument: a run of the history, or a result file.
func diffRef(entries []runLogEntry, ref, path string) (diffSide, int, error) {
	i, err := findRun(entries, ref)
	if err == nil {
		return sideOf(entries[i].Run, path), i, nil
	}
	if st, serr := os.Stat(ref); serr == nil && !st.IsDir() {
		b, ferr := readBaselineFile(ref)
		if ferr != nil || len(b.Runs) == 0 {
			return diffSide{}, -1, usagef("%s is not a brench result (a --json, --save-baseline or brench gate file)", ref)
		}
		return sideOf(b.Runs[0], ref), -1, nil
	}
	return diffSide{}, -1, err
}

// diff is `brench diff [A] [B]`.
func (a *App) diff(args []string) int {
	o, pos, err := parseHistFlags("diff", args, false, false)
	if errors.Is(err, errHelp) {
		a.showHelp(diffHelp)
		return ExitOK
	}
	if err == nil && len(pos) > 2 {
		err = usagef("brench diff compares two runs, got %d: %s", len(pos), strings.Join(pos, " "))
	}
	if err == nil {
		switch o.output {
		case "text", "json", "md", "markdown":
		default:
			err = usagef("-o must be text, json or md, got %q", o.output)
		}
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\nRun 'brench help diff' for usage.\n", err)
		return ExitUsage
	}
	path, err := a.historyFile(o.storePath)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	var entries []runLogEntry
	if _, serr := os.Stat(path); serr == nil || len(pos) < 2 {
		if entries, err = loadRunLog(path); err != nil {
			fmt.Fprintf(a.stderr, "brench: %v\n", err)
			return ExitUsage
		}
	}
	var sa, sb diffSide
	switch len(pos) {
	case 2:
		if sa, _, err = diffRef(entries, pos[0], path); err == nil {
			sb, _, err = diffRef(entries, pos[1], path)
		}
	case 1:
		var ia int
		if sa, ia, err = diffRef(entries, pos[0], path); err == nil {
			if len(entries) == 0 || ia == 0 {
				err = usagef("%s is the newest run: give the run to compare it with (brench diff %s ID)", pos[0], pos[0])
			} else {
				sb = sideOf(entries[0].Run, path)
			}
		}
	default:
		sa, sb, err = defaultDiffPair(entries, path)
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	cmp := baseline.Compare([]models.FinalResult{sa.run}, sb.run, baseline.Options{Source: "run " + sa.ShortID})
	return a.writeDiff(o, sa, sb, cmp)
}

// defaultDiffPair is the newest run and the newest earlier run of its
// target, of the same load shape when there is one.
func defaultDiffPair(entries []runLogEntry, path string) (diffSide, diffSide, error) {
	if len(entries) < 2 {
		return diffSide{}, diffSide{}, usagef("the history holds %d run: brench diff needs two (run something, then run it again or use brench again)", len(entries))
	}
	newest := entries[0].Run
	target, shape := trend.Target(newest), trend.Shape(newest)
	other := -1
	for i := 1; i < len(entries); i++ {
		r := entries[i].Run
		if trend.Target(r) != target {
			continue
		}
		if trend.Shape(r) == shape {
			other = i
			break
		}
		if other < 0 {
			other = i
		}
	}
	if other < 0 {
		return diffSide{}, diffSide{}, usagef("no earlier run of %s to compare the newest run with: name two runs, brench diff A B (brench history list shows the ids)", target)
	}
	return sideOf(entries[other].Run, path), sideOf(newest, path), nil
}

func (a *App) writeDiff(o histFlags, sa, sb diffSide, cmp models.BaselineComparison) int {
	switch o.output {
	case "json":
		enc := json.NewEncoder(a.stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(map[string]any{"kind": "brench.diff", "version": 1, "a": sa, "b": sb, "comparison": cmp}); err != nil {
			return ExitRunFailed
		}
		return ExitOK
	case "md", "markdown":
		var b strings.Builder
		fmt.Fprintf(&b, "### brench diff: `%s` → `%s`\n\n", sa.ShortID, sb.ShortID)
		fmt.Fprintf(&b, "- A `%s` %s: %s, %s\n- B `%s` %s: %s, %s\n\n", sa.ShortID, sa.CreatedAt, mdCell(sa.Target), sa.Shape, sb.ShortID, sb.CreatedAt, mdCell(sb.Target), sb.Shape)
		_, _ = io.WriteString(a.stdout, b.String())
		diffMarkdown(a.stdout, cmp, "A", "B")
		fmt.Fprintf(a.stdout, "\n%s\n", diffFooter(cmp.Confidence, cmp.Notes))
		return ExitOK
	}
	s := style{on: a.colorFor(a.stdout, o.noColor)}
	fmt.Fprintf(a.stdout, "%s  %s\n", s.head("brench diff"), sb.Target)
	for _, x := range []struct {
		tag string
		d   diffSide
	}{{"A", sa}, {"B", sb}} {
		when := x.d.run.Test.CreatedAt.Local().Format("2006-01-02 15:04:05")
		line := fmt.Sprintf("  %s  %s  %s  %s", x.tag, padRight(x.d.ShortID, 8), when, x.d.Shape)
		if x.d.Target != sb.Target {
			line += "  " + x.d.Target
		}
		fmt.Fprintln(a.stdout, line)
	}
	fmt.Fprintln(a.stdout)
	writeDiffRows(a.stdout, s, cmp, "A", "B")
	fmt.Fprintln(a.stdout)
	a.printWrapped(a.stdout, diffFooter(cmp.Confidence, cmp.Notes))
	return ExitOK
}

// diffFooter is the confidence line under a diff: "Medium confidence."
// and the notes, said once when a note already starts with the confidence
// ("Low confidence: ...").
func diffFooter(confidence string, notes []string) string {
	head := confidence + " confidence"
	if head != "" {
		head = strings.ToUpper(head[:1]) + head[1:]
	}
	if len(notes) > 0 && strings.HasPrefix(strings.ToLower(notes[0]), strings.ToLower(head)) {
		return strings.Join(notes, " ")
	}
	return strings.TrimSpace(head + ". " + strings.Join(notes, " "))
}
