package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/compare"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	share "github.com/samanx10/brench/internal/render"
	"github.com/samanx10/brench/internal/tui"
)

// vsOptions are the flags only `brench vs` has; every other flag is a run flag
// and builds the shared base config.
type vsOptions struct {
	rounds       int
	roundSec     int
	labelA       string
	labelB       string
	alpha        float64
	minChange    float64
	targets      []string
	roundRounded bool
}

// vsRefusedFlags are the run flags vs refuses (run's -o, --html and --csv
// are vs outputs too). Completion and the man pages leave them out of vs
// (cmd_completion.go), so the list is kept in one place.
var vsRefusedFlags = []string{"slo", "requests", "stages", "baseline", "save-baseline", "fail-on-regression", "junit",
	"prometheus", "prometheus-public", "otlp", "influx", "metrics-buckets", "metrics-header", "metrics-interval", "metrics-label", "metrics-linger"}

// vsFlagNames are the flags only vs has (see splitVsArgs).
var vsFlagNames = []string{"rounds", "round", "label-a", "label-b", "alpha", "min-change"}

// vsFlagKinds says what each vs flag takes, for error messages.
var vsFlagKinds = map[string]string{
	"rounds": "a whole number of rounds per side, for example 6", "round": "a duration per round, for example 10s",
	"label-a": "a name for the first target", "label-b": "a name for the second target",
	"alpha": "a significance level between 0 and 1, for example 0.05", "min-change": "a fraction or percentage, for example 0.05 or 5%",
}

// runBoolFlags are run flags that take no value, so the argument after them is
// not their value.
var runBoolFlags = func() map[string]bool {
	// Every boolean run flag (-k, --http1, --disable-keepalive, ...), from
	// the run flag set itself so a new one cannot be missed.
	m := map[string]bool{"h": true, "help": true}
	var o runOptions
	fs, _ := newRunFlags(&o)
	fs.VisitAll(func(f *flag.Flag) {
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
			m[f.Name] = true
		}
	})
	return m
}()

// splitVsArgs pulls the vs-only flags and the two target URLs out of args and
// returns the rest for the run flag parser.
func splitVsArgs(args []string) (vsOptions, []string, error) {
	var o vsOptions
	var rest []string
	vsFlags := map[string]func(string) error{
		"rounds": func(v string) (err error) { o.rounds, err = strconv.Atoi(v); return },
		"round": func(v string) error {
			n, rounded, err := parseSeconds(v)
			o.roundSec, o.roundRounded = n, rounded
			return err
		},
		"label-a":    func(v string) error { o.labelA = v; return nil },
		"label-b":    func(v string) error { o.labelB = v; return nil },
		"alpha":      func(v string) (err error) { o.alpha, err = strconv.ParseFloat(v, 64); return },
		"min-change": func(v string) (err error) { o.minChange, err = parseVsFraction(v); return },
	}
	expectValue := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if expectValue {
			rest = append(rest, arg)
			expectValue = false
			continue
		}
		if arg == "--" {
			o.targets = append(o.targets, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			o.targets = append(o.targets, arg)
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if set, ok := vsFlags[name]; ok {
			if !hasValue {
				if i+1 >= len(args) {
					return o, nil, usagef("flag --%s needs a value: %s", name, vsFlagKinds[name])
				}
				i++
				value = args[i]
			}
			if err := set(value); err != nil {
				return o, nil, usagef("invalid value %q for --%s: want %s", value, name, vsFlagKinds[name])
			}
			continue
		}
		if name == "junit" {
			return o, nil, usagef("--junit is not available for vs (it has no pass/fail); use brench gate in CI")
		}
		rest = append(rest, arg)
		expectValue = !hasValue && !runBoolFlags[name]
	}
	return o, rest, nil
}

// parseVsFraction accepts 0.05 or 5%.
func parseVsFraction(v string) (float64, error) {
	if p, ok := strings.CutSuffix(strings.TrimSpace(v), "%"); ok {
		f, err := strconv.ParseFloat(p, 64)
		return f / 100, err
	}
	return strconv.ParseFloat(v, 64)
}

func (a *App) vs(args []string) int {
	vo, rest, err := splitVsArgs(args)
	if err == nil {
		for _, r := range rest {
			if r == "-h" || r == "--help" || r == "-help" {
				a.showHelp(vsHelp)
				return ExitOK
			}
		}
	}
	if err == nil && len(vo.targets) != 2 {
		err = usagef("vs needs exactly two URLs, got %d: brench vs URL_A URL_B", len(vo.targets))
	}
	var opts runOptions
	if err == nil {
		opts, err = parseRunArgs(rest, vsFlagNames...)
		if errors.Is(err, errHelp) {
			a.showHelp(vsHelp)
			return ExitOK
		}
	}
	if err == nil && opts.set["url"] {
		err = usagef("give the two targets as arguments, not with --url")
	}
	if err == nil && opts.metrics.any() {
		err = usagef("--prometheus, --otlp and --influx export one run: use them with brench run, ws or grpc")
	}
	if err == nil && opts.junitOut != "" {
		err = usagef("--junit is not available for vs (it has no pass/fail); use brench gate in CI")
	}
	if err == nil {
		err = opts.rejectFlags(vsRefusedFlags, "is a brench run flag; vs compares two targets (use -o, --json, --md, --html or --csv for its report, brench gate to fail CI)")
	}
	var targets []outputTarget
	if err == nil {
		var quiet bool
		targets, quiet, err = docTargets([]outputTarget{{"--json", "json", opts.jsonOut}, {"--md", "md", opts.mdOut}, {"--html", "html", opts.htmlOut}, {"--csv", "csv", opts.csvOut}},
			opts.output, opts.set["output"], vsOutputFormats, true, vsOutputUsage)
		opts.quiet = opts.quiet || quiet
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\nRun 'brench help vs' for usage.\n", err)
		return ExitUsage
	}
	opts.url = vo.targets[0]
	base, limits, notes, err := opts.testConfig(a.getenv)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	if opts.set["duration"] && vo.roundSec == 0 {
		notes = append(notes, "--duration is ignored by vs: each round lasts --round (default 10s)")
	}
	if vo.roundRounded {
		notes = append(notes, fmt.Sprintf("round rounded up to %ds (brench measures whole seconds)", vo.roundSec))
	}
	cfg := models.VsConfig{
		Base:    base,
		TargetA: vo.targets[0], TargetB: vo.targets[1],
		LabelA: vo.labelA, LabelB: vo.labelB,
		Rounds: vo.rounds, RoundSeconds: vo.roundSec,
		Alpha: vo.alpha, MinChange: vo.minChange,
	}
	if opts.name != "" {
		cfg.Base.Name = opts.name
	}
	id := fmt.Sprintf("vs-%d", time.Now().UnixNano())
	runner, err := compare.New(id, cfg, limits)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	setup, err := opts.engineSetup(base)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	if setup != nil {
		runner.SetEngineSetup(setup)
	}
	cfg = runner.Config()

	human := a.stdout
	if toStdout(targets) {
		human = a.stderr
	}
	color := a.colorFor(human, opts.noColor)
	for _, n := range notes {
		a.printWrapped(a.stderr, "note: "+n)
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(a.stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))

	sig := make(chan os.Signal, 2)
	a.notify(sig)
	defer a.stop(sig)

	dash := a.startVsLive(opts, toStdout(targets), runner) // nil unless the live view is on (live_vs.go)
	if dash == nil && !opts.quiet {
		// In a narrow terminal the lines are wrapped by hand: a line the
		// terminal wraps itself is harder to read and breaks the layout.
		width := a.lineWidth(a.stderr)
		head := fmt.Sprintf("brench vs: %s (%s) vs %s (%s)", cfg.LabelA, cfg.TargetA, cfg.LabelB, cfg.TargetB)
		sub := []string{compare.Method(cfg), "about " + humanSeconds(compare.TotalSeconds(cfg)), "Ctrl-C to stop"}
		if width > 0 && width < 100 {
			fmt.Fprintf(a.stderr, "brench vs\n")
			for _, side := range []string{"A " + cfg.LabelA + " " + cfg.TargetA, "B " + cfg.LabelB + " " + cfg.TargetB} {
				fmt.Fprintf(a.stderr, "  %s\n", tui.TruncatePlain(side, max(width-2, 20)))
			}
			for _, l := range wrapText(strings.Join(sub, " · "), max(width-2, 20)) {
				fmt.Fprintf(a.stderr, "  %s\n", l)
			}
		} else {
			fmt.Fprintf(a.stderr, "%s\n  %s\n", head, strings.Join(sub, " · "))
		}
		runner.OnRunEnd(func(side string, round int, fr models.FinalResult) {
			label := cfg.LabelA
			if side == "b" {
				label = cfg.LabelB
			}
			line := fmt.Sprintf("  round %d/%d  %-12s %10.1f req/s  p50 %8.3f ms  p99 %8.3f ms  %d errors",
				round, cfg.Rounds, label, fr.Throughput, fr.Latency.P50, fr.Latency.P99, fr.Metrics.FailedRequests)
			if width > 0 && tui.VisibleWidth(line) > width {
				parts := []string{fmt.Sprintf("round %d/%d %s", round, cfg.Rounds, label), fmt.Sprintf("%.1f req/s", fr.Throughput),
					fmt.Sprintf("p50 %.3f ms", fr.Latency.P50), fmt.Sprintf("p99 %.3f ms", fr.Latency.P99), fmt.Sprintf("%d errors", fr.Metrics.FailedRequests)}
				ls := joinWrapped(parts, "  ", max(width-4, 20))
				line = ""
				for i, l := range ls {
					indent := "  "
					if i > 0 {
						indent = "    "
					}
					line += indent + tui.TruncatePlain(l, max(width-len(indent), 16))
					if i < len(ls)-1 {
						line += "\n"
					}
				}
			}
			fmt.Fprintln(a.stderr, line)
		})
	}
	runner.Start(context.Background())

	interrupted := false
loop:
	for {
		select {
		case <-runner.Done():
			break loop
		case <-sig:
			if interrupted {
				dash.close()
				fmt.Fprintln(a.stderr, "brench: interrupted twice, exiting without a report")
				return ExitInterrupted
			}
			interrupted = true
			if !dash.interrupt() {
				fmt.Fprintln(a.stderr, "Stopping… the running round is discarded (Ctrl-C again to quit now)")
			}
			go runner.Stop()
		}
	}
	dash.close()

	res := runner.Result()
	if res.Environment != nil && (res.Environment.BrenchVersion == "" || res.Environment.BrenchVersion == "dev") {
		env := *res.Environment
		env.BrenchVersion = a.build.Version
		res.Environment = &env
		res.A.Result.Environment, res.B.Result.Environment = &env, &env
	}
	safe := redactComparison(res)

	code := ExitOK
	for _, t := range targets {
		if err := a.writeOutput(t.path, func(w io.Writer) error { return writeComparisonOutput(w, t.format, safe) }); err != nil {
			fmt.Fprintf(a.stderr, "brench: %v\n", writeErr(t.flag, t.path, err))
			code = ExitRunFailed
		}
	}
	if opts.shareDir != "" {
		if _, err := WriteShareDir(opts.shareDir, share.Doc{Kind: share.KindComparison, Comparison: &safe}); err != nil {
			fmt.Fprintf(a.stderr, "brench: --share-dir %s: %v\n", opts.shareDir, err)
			code = ExitRunFailed
		}
	}
	if c := a.shareAfterRun(opts.share, share.Doc{Kind: share.KindComparison, Comparison: &safe}); c != ExitOK {
		code = c
	}
	if opts.quiet {
		fmt.Fprintln(human, compare.QuietLine(res))
	} else {
		// laid out for the terminal's usable width (narrow table below 76),
		// then any longer prose re-wrapped on words
		var b strings.Builder
		width := a.lineWidth(human)
		compare.RenderText(&b, res, compare.TextOptions{Color: color, Interrupted: interrupted, Width: width})
		io.WriteString(human, reflow(b.String(), width))
	}
	if res.Status != models.StatusFailed {
		a.ciVs(a.ciTargets(opts.githubSummary, opts.noCIOutput, opts.mdOut), safe)
	}
	switch {
	case res.Status == models.StatusFailed:
		return ExitRunFailed
	case code != ExitOK:
		return code
	case interrupted:
		return ExitInterrupted
	}
	// vs reports; it never fails a build. brench gate decides pass/fail.
	return ExitOK
}

func writeComparisonJSON(w io.Writer, c models.Comparison) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(c)
}

// redactComparison strips secret-looking header values and the request body
// from every copy of the config, like run's written reports.
func redactComparison(c models.Comparison) models.Comparison {
	// The targets: URL userinfo and secret-looking query values.
	c.Config.TargetA, c.Config.TargetB = loadtest.RedactURL(c.Config.TargetA), loadtest.RedactURL(c.Config.TargetB)
	c.A.Target, c.B.Target = loadtest.RedactURL(c.A.Target), loadtest.RedactURL(c.B.Target)
	c.Config.Base = redactResult(models.FinalResult{Test: models.Test{Config: c.Config.Base}}).Test.Config
	c.A.Result = redactResult(c.A.Result)
	c.B.Result = redactResult(c.B.Result)
	return c
}

func humanSeconds(n int) string {
	if n < 120 {
		return fmt.Sprintf("%ds", n)
	}
	return fmt.Sprintf("%dm%02ds", n/60, n%60)
}

const vsHelp = `Usage:
  brench vs URL_A URL_B [flags]

Runs the same load against two targets in interleaved rounds (A,B then B,A,
alternating every round) so drift on the machine hits both sides. Each side's
rounds are merged exactly; each metric is compared across rounds with a
Mann–Whitney U test and a bootstrap 95% CI of the median ratio B/A.

Comparison:
      --rounds N          rounds per side (default 6; 4 is the minimum that can reach p < 0.05)
      --round D           load per side per round: 10s, 1m or seconds (default 10s)
      --label-a S         name for A in the report (default A)
      --label-b S         name for B in the report (default B)
      --alpha P           significance level (default 0.05)
      --min-change F      smallest change that counts: 0.05 or 5% (default 5%)

Every run flag (-c, --rate, --executor, --max-in-flight, --warmup, --timeout,
-m, -H, -b, --body-file, -f, --allow-private, ...) sets the shared load; see
'brench help run'. --warmup runs once per side before its first round.

Output:
  -o, --output F          print one format to stdout: json, md, html, csv (the
                          metrics), csv:rounds (one row per round), text or quiet;
                          or write FILE.json, .md, .html, .csv or .rounds.csv
      --json PATH         write the comparison as JSON (- for stdout)
      --md PATH           write a Markdown summary for a PR comment (- for stdout)
      --html PATH         write the self-contained HTML report (- for stdout)
      --csv PATH          write the metrics table as CSV (- for stdout)
      --share-dir DIR     write report.html, poster.svg/.png, og.svg/.png,
                          badge.svg/.png, summary.md and result.json into DIR (see brench help report)
      --share URL         upload the redacted result to a brench share server and
                          print the link (see brench help share)
  -q, --quiet             print only the verdict line
      --no-color          no ANSI colours
      --live / --no-live  live dashboard with A/B running medians (default on a terminal)

Exit codes: 0 finished (whatever the verdict), 2 usage error, 3 a round failed or
an output could not be written, 130 interrupted (finished rounds are reported).
Use brench gate to fail a build on a regression.

Examples:
  brench vs http://127.0.0.1:3000/ http://127.0.0.1:3001/ --allow-private \
      --label-a node --label-b rust --rate 2000 --round 10s --rounds 6
  brench vs https://old.example.com/api https://new.example.com/api -c 20 --md -
`
