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
	untilConf    bool
	maxRounds    int
}

// vsRefusedFlags are the run flags vs refuses (run's -o, --html and --csv
// are vs outputs too). Completion and the man pages leave them out of vs
// (cmd_completion.go), so the list is kept in one place.
var vsRefusedFlags = []string{"print-curl", "show-secrets", "dry-run", "once", "body-limit", "slo", "abort-on-fail", "abort-after", "requests", "stages", "no-keys", "baseline", "save-baseline", "fail-on-regression", "history", "junit",
	"prometheus", "prometheus-public", "otlp", "influx", "metrics-buckets", "metrics-header", "metrics-interval", "metrics-label", "metrics-linger"}

// vsFlagNames are the flags only vs has (see splitVsArgs).
var vsFlagNames = []string{"rounds", "round", "label-a", "label-b", "alpha", "min-change", "until-confident", "max-rounds"}

// vsFlagKinds says what each vs flag takes, for error messages.
var vsFlagKinds = map[string]string{
	"rounds": "a whole number of rounds per side, for example 6", "round": "a duration per round, for example 10s",
	"label-a": "a name for the first target", "label-b": "a name for the second target",
	"alpha": "a significance level between 0 and 1, for example 0.05", "min-change": "a fraction or percentage, for example 0.05 or 5%",
	"max-rounds": "the most rounds per side --until-confident runs, for example 30", "until-confident": "true or false (or no value)",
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
		// 0 would mean "the default" inside compare: an explicit 0 is refused
		// rather than running 6 rounds of 10 s per side
		"rounds": func(v string) (err error) { o.rounds, err = atLeastOne(v); return },
		"round": func(v string) error {
			n, rounded, err := parseSeconds(v)
			if err == nil && n < 1 {
				err = errors.New("not positive")
			}
			o.roundSec, o.roundRounded = n, rounded
			return err
		},
		"label-a":    func(v string) error { o.labelA = v; return nil },
		"label-b":    func(v string) error { o.labelB = v; return nil },
		"alpha":      func(v string) (err error) { o.alpha, err = strconv.ParseFloat(v, 64); return },
		"min-change": func(v string) (err error) { o.minChange, err = parseVsFraction(v); return },
		"max-rounds": func(v string) (err error) { o.maxRounds, err = atLeastOne(v); return },
	}
	// vsBoolFlags take no value: --until-confident, or --until-confident=false.
	vsBoolFlags := map[string]func(bool){
		"until-confident": func(b bool) { o.untilConf = b },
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
		if set, ok := vsBoolFlags[name]; ok {
			b := true
			if hasValue {
				var err error
				if b, err = strconv.ParseBool(value); err != nil {
					return o, nil, usagef("invalid value %q for --%s: want %s", value, name, vsFlagKinds[name])
				}
			}
			set(b)
			continue
		}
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

// vs is `brench vs`: --exec (one server for both targets) or --exec-a and
// --exec-b (one each) start the servers first and stop them after.
func (a *App) vs(args []string) int {
	for _, x := range args {
		if isHelpArg(x) {
			return a.vsOnce(args)
		}
	}
	lo, rest, err := takeLoopFlags(args, true, nil)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\nRun 'brench help vs' for usage.\n", err)
		return ExitUsage
	}
	if !lo.hasExec() {
		return a.vsOnce(rest)
	}
	vo, _, err := splitVsArgs(rest)
	if err != nil || len(vo.targets) != 2 {
		return a.vsOnce(rest) // it explains what is wrong
	}
	if isLoopbackTarget(vo.targets[0]) && isLoopbackTarget(vo.targets[1]) && !argsHaveFlag(rest, "allow-private") {
		rest = insertFlags(rest, "--allow-private")
		a.printWrapped(a.stderr, "note: --exec starts the servers on this machine, so the loopback targets are allowed (as --allow-private)")
	}
	type server struct{ command, target, label, log string }
	var servers []server
	if lo.exec != "" {
		servers = []server{{lo.exec, vo.targets[0], "server", lo.execLog}}
	} else {
		logA, logB := "", ""
		if lo.execLog != "" {
			logA, logB = lo.execLog+".a.log", lo.execLog+".b.log"
		}
		servers = []server{{lo.execA, vo.targets[0], "server-a", logA}, {lo.execB, vo.targets[1], "server-b", logB}}
	}
	for _, sv := range servers {
		p, code := a.startServer(lo, sv.command, lo.waitFor, sv.target, sv.log, sv.label)
		if p == nil {
			return code
		}
		defer a.stopServer(p)
	}
	if lo.exec != "" && lo.waitFor == "" {
		// one server for both targets: B must answer too
		if r, ok := readyFromTarget(vo.targets[1]); ok {
			if err := waitTCP(r, lo.execTimeout); err != nil {
				fmt.Fprintf(a.stderr, "brench: --exec: %v\n", err)
				return ExitRunFailed
			}
		}
	}
	return a.vsOnce(rest)
}

func (a *App) vsOnce(args []string) int {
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
		err = dropRefused(err, append(append([]string{}, vsRefusedFlags...), "watch", "no-save"), vsFlagNames...)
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
		targets, quiet, err = docTargetsAll([]outputTarget{{"--json", "json", opts.jsonOut}, {"--md", "md", opts.mdOut}, {"--html", "html", opts.htmlOut}, {"--csv", "csv", opts.csvOut}},
			opts.outputList(), vsOutputFormats, true, vsOutputUsage)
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
	switch {
	case opts.set["duration"] && vo.roundSec == 0:
		// -d is the run flag everyone types; in vs it can only mean how
		// long each side runs, so it sets the round
		vo.roundSec, vo.roundRounded = opts.duration.n, opts.duration.rounded
		notes = append(notes, fmt.Sprintf("-d sets each round in vs: %ds per side per round (same as --round %ds)", vo.roundSec, vo.roundSec))
	case opts.set["duration"] && opts.duration.n != vo.roundSec:
		notes = append(notes, "-d is ignored: --round sets each round's length")
	}
	if vo.roundRounded {
		notes = append(notes, fmt.Sprintf("round rounded up to %ds (brench measures whole seconds)", vo.roundSec))
	}
	if vo.rounds > 0 && vo.rounds < compare.MinCompareRounds && !vo.untilConf {
		// the comparison needs 3 rounds a side: refuse before sending load
		// rather than run and then say so
		fmt.Fprintf(a.stderr, "brench: --rounds %d is too few to compare: use 3 or more (4 can reach significance, 6 is the default)\n", vo.rounds)
		return ExitUsage
	}
	cfg := models.VsConfig{
		Base:    base,
		TargetA: vo.targets[0], TargetB: vo.targets[1],
		LabelA: vo.labelA, LabelB: vo.labelB,
		Rounds: vo.rounds, RoundSeconds: vo.roundSec,
		Alpha: vo.alpha, MinChange: vo.minChange,
		UntilConfident: vo.untilConf, MaxRounds: vo.maxRounds,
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
	if n := compare.SequentialNote(cfg); n != "" {
		notes = append(notes, n)
	}

	human := a.stdout
	if toStdout(targets) {
		human = a.stderr
	}
	color := a.colorFor(human, opts.noColor)
	for _, n := range notes {
		a.printWrapped(a.stderr, "note: "+n)
	}
	if !a.preflightCheck(opts, limits, sideConfig(base, cfg.TargetA), sideConfig(base, cfg.TargetB)) {
		return ExitRunFailed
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
		about := "about "
		if cfg.UntilConfident {
			about = "at most "
		}
		sub := []string{compare.Method(cfg), about + humanSeconds(compare.TotalSeconds(cfg)), "Ctrl-C to stop"}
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
			// the same numbers and wording as gate's progress lines;
			// "round 9/30 " lines up with "round 10/30"
			planned := compare.PlannedRounds(cfg)
			rw := 2*len(strconv.Itoa(planned)) + 1
			line := fmt.Sprintf("  round %-*s  %-12s %13s  p50 %9s  p99 %9s  %s",
				rw, fmt.Sprintf("%d/%d", round, planned), label, fmtRate(fr.Throughput)+" req/s", fmtMs(fr.Latency.P50), fmtMs(fr.Latency.P99),
				fmtInt(fr.Metrics.FailedRequests)+" "+plural(int(min(fr.Metrics.FailedRequests, 2)), "error", "errors"))
			if width > 0 && tui.VisibleWidth(line) > width {
				parts := []string{fmt.Sprintf("round %d/%d %s", round, planned, label), fmtRate(fr.Throughput) + " req/s",
					"p50 " + fmtMs(fr.Latency.P50), "p99 " + fmtMs(fr.Latency.P99), fmtInt(fr.Metrics.FailedRequests) + " errors"}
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
	if cfg.UntilConfident && dash == nil && !opts.quiet {
		runner.OnLook(func(l compare.LookInfo) {
			fmt.Fprintln(a.stderr, "  "+l.Line())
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

// sideConfig is the config one side of a comparison runs: the shared one
// pointed at that side's target (for the connect check).
func sideConfig(base models.TestConfig, target string) models.TestConfig {
	base.URL = target
	return base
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
      --rounds N          rounds per side, 3 or more (default 6; 4 is the
                          minimum that can reach p < 0.05)
      --round D           load per side per round: 10s, 1m or seconds (default
                          10s); -d D means the same in vs
      --label-a S         name for A in the report (default A)
      --label-b S         name for B in the report (default B)
      --alpha P           significance level (default 0.05)
      --min-change F      smallest change that counts: 0.05 or 5% (default 5%)
      --until-confident   run --rounds at a time and stop as soon as p99 clearly
                          differs, or is within --min-change either way; each
                          look tests at its share of --alpha, so peeking does
                          not raise the false-positive rate
      --max-rounds N      most rounds per side with --until-confident (default
                          30)

Servers:
      --exec CMD          start one server for both targets first, stop it after
      --exec-a CMD        start A's server (with --exec-b: two builds side by
                          side)
      --exec-b CMD        start B's server
      --wait-for T, --exec-timeout D, --exec-log FILE  as for brench run
                          (--exec-log F writes F.a.log and F.b.log with -a/-b)
  Each server must be ready (its target's port accepts a connection) before
  the first round; loopback targets are then allowed without --allow-private.

Every run flag (-c, --rate, --executor, --max-in-flight, --warmup, --timeout,
-m, -H, -b, --body-file, -f, --allow-private, ...) sets the shared load; see
'brench help run'. --warmup runs once per side before its first round.

Output:
  -o, --output F          print one format to stdout: json, md, html, csv (the
                          metrics), csv:rounds (one row per round), text or
                          quiet; or write FILE.json, .md, .html, .csv or
                          .rounds.csv
      --json PATH         write the comparison as JSON (- for stdout)
      --md PATH           write a Markdown summary for a PR comment (- for
                          stdout)
      --html PATH         write the self-contained HTML report (- for stdout)
      --csv PATH          write the metrics table as CSV (- for stdout)
      --share-dir DIR     write report.html, poster.svg/.png, og.svg/.png,
                          badge.svg/.png, summary.md and result.json into DIR
                          (see brench help report)
      --share URL         upload the redacted result to a brench share server
                          and print the link (see brench help share)
  -q, --quiet             print only the verdict line
      --no-color          no ANSI colours
      --live / --no-live  live dashboard with A/B running medians (default on a
                          terminal)

Before the first round brench opens one connection to each target (no request
is sent): a target it cannot reach exits 3 at once. --no-preflight skips it.

Exit codes: 0 finished (whatever the verdict), 2 usage error, 3 a target could
not be reached, a round failed or an output could not be written, 130
interrupted (finished rounds are reported).
Use brench gate to fail a build on a regression.

Examples:
  brench vs http://127.0.0.1:3000/ http://127.0.0.1:3001/ --allow-private \
      --label-a node --label-b rust --rate 2000 --round 10s --rounds 6
  brench vs https://old.example.com/api https://new.example.com/api -c 20 --md -
  brench vs http://127.0.0.1:3000/ http://127.0.0.1:3001/ \
      --exec-a "./old -port 3000" --exec-b "./new -port 3001"
  brench vs http://127.0.0.1:3000/ http://127.0.0.1:3001/ --allow-private \
      --rate 500 --round 5s --until-confident
`

// atLeastOne parses a whole number of at least 1.
func atLeastOne(v string) (int, error) {
	n, err := strconv.Atoi(v)
	if err == nil && n < 1 {
		err = errors.New("not positive")
	}
	return n, err
}
