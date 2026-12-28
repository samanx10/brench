package cli

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/samanx10/brench/internal/flagx"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/store"
	"github.com/samanx10/brench/internal/trend"
)

const historyHelp = `Usage:
  brench history [list] [--last N] [-o json]   the newest runs (default 20)
  brench history show RUN [-o json|md|html] [--open]
  brench history rm RUN...
  brench history trend [TARGET] [flags]

The run history is one file shared by every command: brench run (and curl,
ws, grpc) adds each run to it, redacted (no secrets, headers or bodies),
brench serve shows it under History, brench mcp saves into it. It is
<user config dir>/brench/runs.json (%AppData%\brench on Windows,
~/Library/Application Support/brench on macOS, ~/.config/brench elsewhere),
or STORE_PATH; a data/runs.json in the current folder (brench serve's old
default) is still used when it exists. It keeps the newest 1000 runs
(MAX_HISTORY). brench run --no-save or BRENCH_NO_SAVE=1 leaves a run out.

RUN is an id from brench history list (a prefix is enough), last, or last~N
(N runs before the newest; ~N too, where the shell leaves it). See also
brench last, brench again, brench diff.

history list flags:
      --last N            how many runs (default 20); --all for every run
  -o, --output F          text (default) or json

history show flags:
  -o, --output F          text (default), json, md or html
      --open              write the HTML report and open it in the browser
  -q, --quiet             one summary line

Every history subcommand takes --history, --store-path P (another history
file) and --no-color.

history trend shows how one target's numbers moved from run to run: a table,
a sparkline, the change of each step with its significance test, and the
trend in plain words. Only runs
with the latest run's load shape (load model, rate, workers, duration) are
compared; runs with another shape are listed and named. Without TARGET it
lists the targets in the history (one target is picked by itself).

TARGET is a URL as the runs used it, or "METHOD URL" as the list prints it.

history trend flags:
      --name N            the runs labelled N (--name on brench run, the Name
                          field in the web UI) in place of TARGET
      --metric M          p50, p95, p99 (default), rps or errors
      --last N            the newest N runs of the target (default 20)
      --latest            the target of the newest completed run (the one a CI
                          step just added) in place of TARGET
  -o, --output F          text (default), json, csv or md
      --history, --store-path P  history file (default: the run history above)
      --dir D             read the brench results saved in D instead: files from
                          -o json / --json, --save-baseline or brench gate
      --no-color          no ANSI colours (also: NO_COLOR=1)

Each step is tested like brench run --baseline: over the per-second windows of
the two runs (Mann-Whitney, Holm-adjusted), medium confidence because they
ran at different times; runs with fewer than 5 windows are not tested.

Examples:
  brench history
  brench history show 1a2b3c4d --open
  brench history rm 1a2b3c4d
  brench history trend
  brench history trend http://127.0.0.1:8080/api --metric p99
  brench history trend --name checkout --metric rps --last 10 -o md
  brench history trend https://api.example.com/ -o json --store-path runs.json
  brench history trend --history bench-history.json --latest -o md
  brench history trend --dir results/ --metric rps

See also: brench help trends, docs/guide/trends.md
`

type historyOptions struct {
	target, name, metric, output, storePath, dir string
	last                                         int
	noColor, latest                              bool
}

func parseHistoryTrendArgs(args []string) (historyOptions, error) {
	o := historyOptions{metric: "p99", output: "text", last: trend.DefaultLast}
	fs := flag.NewFlagSet("history trend", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	fs.StringVar(&o.name, "name", "", "")
	fs.StringVar(&o.metric, "metric", o.metric, "")
	fs.IntVar(&o.last, "last", o.last, "")
	fs.StringVar(&o.output, "output", o.output, "")
	fs.StringVar(&o.output, "o", o.output, "")
	fs.StringVar(&o.storePath, "store-path", "\x00", "")
	fs.StringVar(&o.storePath, "history", "\x00", "")
	fs.StringVar(&o.dir, "dir", "", "")
	fs.BoolVar(&o.noColor, "no-color", false, "")
	fs.BoolVar(&o.latest, "latest", false, "")
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return o, errHelp
			}
			return o, usageError{flagx.Explain(err, fs)}
		}
		rest := fs.Args()
		if len(rest) == 0 {
			break
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
	switch len(positional) {
	case 0:
	case 1:
		o.target = positional[0]
	case 2:
		// "GET http://..." as the target list prints it, unquoted
		o.target = positional[0] + " " + positional[1]
	default:
		return o, usagef("expected one TARGET, got %d: %s", len(positional), strings.Join(positional, " "))
	}
	if o.target != "" && o.name != "" {
		return o, usagef("give TARGET or --name, not both")
	}
	if o.latest && (o.target != "" || o.name != "") {
		return o, usagef("--latest picks the target of the newest run: give it without TARGET or --name")
	}
	if o.dir != "" && o.storePath != "\x00" {
		return o, usagef("give --dir or --history/--store-path, not both")
	}
	m, err := trend.ParseMetric(o.metric)
	if err != nil {
		return o, usageError{err}
	}
	o.metric = m
	switch o.output {
	case "text", "json", "csv", "md", "markdown":
	default:
		return o, usagef("-o must be text, json, csv or md, got %q", o.output)
	}
	if o.last <= 0 || o.last > trend.MaxLast {
		return o, usagef("--last must be between 1 and %d, got %d", trend.MaxLast, o.last)
	}
	return o, nil
}

func (a *App) history(args []string) int {
	if len(args) == 0 || (strings.HasPrefix(args[0], "-") && !isHelpArg(args[0])) {
		return a.historyList(args) // brench history [--last N]
	}
	if isHelpArg(args[0]) || args[0] == "help" {
		a.showHelp(historyHelp)
		return ExitOK
	}
	switch args[0] {
	case "list", "ls":
		return a.historyList(args[1:])
	case "show":
		return a.historyShow(args[1:])
	case "rm", "remove", "delete":
		return a.historyRm(args[1:])
	case "trend", "trends":
	default:
		fmt.Fprintf(a.stderr, "brench history: unknown subcommand %q (list, show, rm or trend)\nRun 'brench help history' for usage.\n", args[0])
		return ExitUsage
	}
	o, err := parseHistoryTrendArgs(args[1:])
	if errors.Is(err, errHelp) {
		a.showHelp(historyHelp)
		return ExitOK
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\nRun 'brench help history' for usage.\n", err)
		return ExitUsage
	}
	var path string
	var runs []models.FinalResult
	if o.dir != "" {
		path = o.dir
		runs, err = loadResultDir(a, o.dir)
	} else {
		path, err = a.historyPath(o.storePath)
		if err == nil {
			runs, err = loadHistory(path)
		}
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	sel := trend.Selector{Target: o.target, Name: o.name}
	if o.target == "" && o.name == "" {
		groups := trend.Groups(runs) // the most recently run target first
		if o.latest && len(groups) > 0 {
			groups = groups[:1]
		}
		if len(groups) != 1 {
			return a.printTargets(o, path, groups)
		}
		sel.Target = groups[0].Target
	}
	tr, err := trend.Build(runs, sel, trend.Options{Metric: o.metric, Last: o.last})
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v in %s\n", err, path)
		if groups := trend.Groups(runs); len(groups) > 0 {
			fmt.Fprintln(a.stderr, "Run 'brench history trend' without a target to list the targets it holds.")
		}
		return ExitUsage
	}
	if err := a.writeTrend(a.stdout, o, path, tr); err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitRunFailed
	}
	return ExitOK
}

// historyPath picks the history file for history trend: the flag, else the
// default history (storepath.go).
func (a *App) historyPath(flagPath string) (string, error) {
	if flagPath != "\x00" {
		if flagPath == "" {
			return "", errors.New("--store-path is empty: give the history file (brench serve --store-path, brench mcp --store-path)")
		}
		return flagPath, nil
	}
	c := a.defaultStore()
	if c.Path == "" {
		return "", errors.New("no run history: this system has no user config folder; pass --store-path FILE or set STORE_PATH")
	}
	if _, err := os.Stat(c.Path); err != nil {
		return "", fmt.Errorf("no run history yet (%s does not exist): brench run, brench serve and brench mcp save every run there; pass --store-path FILE for another history", c.Path)
	}
	if n := c.legacyNote(); n != "" {
		a.printWrapped(a.stderr, n)
	}
	return c.Path, nil
}

// loadResultDir reads the brench results in dir (not recursive): files
// written by brench run -o json / --json, --save-baseline and brench gate
// baseline files, and history files. Other JSON files are skipped with a
// note; a run found twice (same id) counts once.
func loadResultDir(a *App, dir string) ([]models.FinalResult, error) {
	names, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("--dir %s is not a directory", dir)
	}
	seen := map[string]bool{}
	var out []models.FinalResult
	skipped := 0
	for _, n := range names {
		var got []models.FinalResult
		if b, err := readBaselineFile(n); err == nil {
			got = b.Runs
		} else if st, err := store.NewFileStore(n, math.MaxInt32); err == nil && st.Count() > 0 {
			got = store.All(st)
		} else {
			skipped++
			continue
		}
		for _, r := range got {
			if r.Test.ID == "" {
				r.Test.ID = filepath.Base(n)
			}
			if seen[r.Test.ID] {
				continue
			}
			seen[r.Test.ID] = true
			out = append(out, r)
		}
	}
	if skipped > 0 {
		fmt.Fprintf(a.stderr, "note: %d JSON file(s) in %s are not brench results and were skipped\n", skipped, dir)
	}
	return out, nil
}

// loadHistory reads every run of a history file.
func loadHistory(path string) ([]models.FinalResult, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, readErr(path, "history", err)
	}
	st, err := store.NewFileStore(path, math.MaxInt32)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	return store.All(st), nil
}

func (a *App) printTargets(o historyOptions, path string, groups []trend.Group) int {
	if o.output == "json" {
		enc := json.NewEncoder(a.stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{"kind": "brench.trend.targets", "version": trend.Version, "targets": groups})
		return ExitOK
	}
	if len(groups) == 0 {
		fmt.Fprintf(a.stderr, "brench: %s holds no completed runs yet. Runs from brench serve and brench mcp are saved there.\n", path)
		return ExitUsage
	}
	s := style{on: a.colorFor(a.stdout, o.noColor)}
	fmt.Fprintf(a.stdout, "%s (%s)\n\n", s.head("Targets in the history"), path)
	fmt.Fprintf(a.stdout, "  %s  %s  %s\n", padLeft("runs", 4), padRight("last run", 16), "target")
	for _, g := range groups {
		extra := ""
		if g.Shapes > 1 {
			extra = s.dim(fmt.Sprintf("  (%d load shapes)", g.Shapes))
		}
		if g.Name != "" {
			extra = "  " + g.Name + extra
		}
		fmt.Fprintf(a.stdout, "  %s  %s  %s%s\n", padLeft(strconv.Itoa(g.Runs), 4), g.Latest.Format("2006-01-02 15:04"), g.Target, extra)
	}
	fmt.Fprintf(a.stdout, "\nPick one: brench history trend %s\n", shellQuote(targetURL(groups[0].Target)))
	return ExitOK
}

// targetURL is the URL part of a target ("GET http://x/ (scenario...)").
func targetURL(t string) string {
	_, u, ok := strings.Cut(t, " ")
	if !ok {
		return t
	}
	u, _, _ = strings.Cut(u, " ")
	return u
}

func (a *App) writeTrend(w io.Writer, o historyOptions, path string, tr trend.Trend) error {
	switch o.output {
	case "json":
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(tr)
	case "csv":
		return trendCSV(w, tr)
	case "md", "markdown":
		return trendMarkdown(w, tr)
	}
	a.trendText(w, o, path, tr)
	return nil
}

// trendCSV writes one row per run.
func trendCSV(w io.Writer, tr trend.Trend) error {
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"id", "createdAt", "name", "shape", "comparable", "metric", "value", "unit", "change", "direction", "status", "p"})
	for _, p := range tr.Points {
		ch, pv := "", ""
		if p.Change != nil {
			ch = strconv.FormatFloat(*p.Change, 'f', 4, 64)
		}
		if p.P != nil {
			pv = strconv.FormatFloat(*p.P, 'g', 4, 64)
		}
		_ = cw.Write([]string{p.ID, p.CreatedAt.Format("2006-01-02T15:04:05Z07:00"), p.Name, p.Shape, strconv.FormatBool(p.Comparable),
			tr.Metric, strconv.FormatFloat(p.Value, 'f', 3, 64), tr.Unit, ch, p.Direction, p.Status, pv})
	}
	cw.Flush()
	return cw.Error()
}

func mdCell(s string) string { return strings.ReplaceAll(s, "|", `\|`) }

// trendMarkdown writes the trend for a PR comment or a step summary.
func trendMarkdown(w io.Writer, tr trend.Trend) error {
	var b strings.Builder
	fmt.Fprintf(&b, "### %s trend: `%s`\n\n", tr.Metric, mdCell(tr.Target))
	fmt.Fprintf(&b, "%s\n\n", tr.Reading)
	fmt.Fprintf(&b, "Load: %s · %d runs, %d comparable · %s\n\n", tr.Shape, len(tr.Points), tr.Comparable, trendSpark(comparableValues(tr)))
	b.WriteString("| # | When | Run | " + tr.Metric + " | Change | Test |\n|---:|---|---|---:|---:|---|\n")
	for i, p := range tr.Points {
		ch, test := "", ""
		if !p.Comparable {
			test = "other load: " + p.Shape
		} else if p.Change != nil {
			ch, test = trend.ChangeText(tr.Metric, *p.Change), trend.TestText(p)
		}
		fmt.Fprintf(&b, "| %d | %s | `%s` | %s | %s | %s |\n", i+1, p.CreatedAt.Format("2006-01-02 15:04"), trend.ShortID(p.ID), trend.ValueText(tr.Metric, p.Value), ch, mdCell(test))
	}
	if len(tr.Notes) > 0 {
		b.WriteString("\n")
		for _, n := range tr.Notes {
			fmt.Fprintf(&b, "- %s\n", n)
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func comparableValues(tr trend.Trend) []float64 {
	var v []float64
	for _, p := range tr.Points {
		if p.Comparable {
			v = append(v, p.Value)
		}
	}
	return v
}

// trendSpark maps values onto eight block heights between their minimum and
// maximum (a flat series sits in the middle).
func trendSpark(vals []float64) string {
	if len(vals) == 0 {
		return ""
	}
	lo, hi := vals[0], vals[0]
	for _, v := range vals {
		lo, hi = math.Min(lo, v), math.Max(hi, v)
	}
	var b strings.Builder
	for _, v := range vals {
		i := 3
		if hi > lo {
			i = int(math.Round((v - lo) / (hi - lo) * float64(len(sparkRunes)-1)))
		}
		b.WriteRune(sparkRunes[i])
	}
	return b.String()
}

// trendText is the terminal view: header, table, sparkline, reading, notes.
func (a *App) trendText(w io.Writer, o historyOptions, path string, tr trend.Trend) {
	s := style{on: a.colorFor(w, o.noColor)}
	width := a.lineWidth(w)
	fmt.Fprintf(w, "%s %s\n", s.head(tr.Metric+" trend"), tr.Target)
	a.printWrapped(w, fmt.Sprintf("%s · %d runs, %d comparable", tr.Shape, len(tr.Points), tr.Comparable))
	fmt.Fprintln(w, s.dim(path)) // the history file, alone: a long path cannot wrap
	fmt.Fprintln(w)
	narrow := width > 0 && width < 64
	if narrow {
		trendRowsNarrow(w, s, tr)
	} else {
		trendRows(w, s, tr)
	}
	vals := comparableValues(tr)
	if len(vals) > 1 {
		if width > 0 && len(vals) > width-30 && width > 40 {
			vals = vals[len(vals)-(width-30):]
		}
		fmt.Fprintf(w, "\n  %s  %s -> %s\n", trendSpark(vals), trend.ValueText(tr.Metric, vals[0]), trend.ValueText(tr.Metric, vals[len(vals)-1]))
	}
	fmt.Fprintln(w)
	// wrapped lines stay plain: an SGR code would not survive the line breaks
	a.printWrapped(w, tr.Reading)
	for _, n := range tr.Notes {
		a.printWrapped(w, "Note: "+n)
	}
}

func trendRows(w io.Writer, s style, tr trend.Trend) {
	fmt.Fprintln(w, s.dim("  "+padLeft("#", 3)+"  "+padRight("when", 16)+"  "+padRight("run", 8)+"  "+padLeft(tr.Metric, 12)+"  "+padLeft("change", 9)+"  test"))
	for i, p := range tr.Points {
		line := "  " + padLeft(strconv.Itoa(i+1), 3) + "  " + padRight(p.CreatedAt.Format("2006-01-02 15:04"), 16) +
			"  " + padRight(trend.ShortID(p.ID), 8) + "  " + padLeft(trend.ValueText(tr.Metric, p.Value), 12)
		switch {
		case !p.Comparable:
			fmt.Fprintln(w, s.dim(line+"  "+padLeft("", 9)+"  other load: "+p.Shape))
		case p.Change == nil:
			fmt.Fprintln(w, line)
		default:
			ch, test := stepCells(s, tr, p, trend.TestText(p), 9)
			fmt.Fprintln(w, line+"  "+ch+"  "+test)
		}
	}
}

// trendRowsNarrow fits about 48 columns: date only, a short test word.
func trendRowsNarrow(w io.Writer, s style, tr trend.Trend) {
	fmt.Fprintln(w, s.dim("  "+padRight("when", 10)+"  "+padLeft(tr.Metric, 9)+"  "+padLeft("change", 7)+"  test"))
	for _, p := range tr.Points {
		line := "  " + padRight(p.CreatedAt.Format("2006-01-02"), 10) + "  " + padLeft(trend.ValueText(tr.Metric, p.Value), 9)
		switch {
		case !p.Comparable:
			fmt.Fprintln(w, s.dim(line+"  "+padLeft("", 7)+"  other load"))
		case p.Change == nil:
			fmt.Fprintln(w, line)
		default:
			short := "not tested"
			if p.P != nil {
				short = strings.ReplaceAll(trend.PText(*p.P), " ", "")
				if p.Status == "worse" || p.Status == "better" || p.Status == "regression" {
					short = "sig " + short
				} else {
					short = "noise " + short
				}
			}
			ch, test := stepCells(s, tr, p, short, 7)
			fmt.Fprintln(w, line+"  "+ch+"  "+test)
		}
	}
}

// stepCells colours a step: a significant worsening red, an untested or
// noise-level worsening yellow, the rest plain.
func stepCells(s style, tr trend.Trend, p trend.Point, test string, n int) (string, string) {
	ch := padLeft(trend.ChangeText(tr.Metric, *p.Change), n)
	switch {
	case p.Status == "worse" || p.Status == "regression":
		return s.red(ch), s.red(test)
	case p.Direction == trend.DirWorse:
		return s.yellow(ch), s.dim(test)
	}
	return ch, s.dim(test)
}
