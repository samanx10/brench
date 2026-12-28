package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/samanx10/brench/internal/compare"
	"github.com/samanx10/brench/internal/flagx"
	"github.com/samanx10/brench/internal/gate"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

const gateHelp = `Usage:
  brench gate --baseline-target URL [--rounds N] <run flags: current URL ...>
  brench gate --baseline base.json --current cur.json [flags]
  brench gate --baseline base.json [--runs N] <run flags: URL or -f config ...>
  brench gate --baseline-url URL   [--runs N] <run flags ...>
  brench gate --save-baseline out.json [--runs N] <run flags ...>

Interleaved mode (recommended): --baseline-target runs the baseline build and
the current build side by side in alternating rounds (like brench vs), so
drift on a shared CI runner slows both sides of a round and cancels out. Each
metric is tested on the paired per-round ratios current/baseline with an exact
Wilcoxon signed-rank test. Default --max-regression 10%.

Sequential mode: compares against runs measured at another time (a saved
baseline or --current files) with a Mann-Whitney U test and a bootstrap CI of
the median ratio. Drift between the two times cannot be told apart from a code
change, so the default --max-regression is 25% and the report warns. Drift of
50% or more (seen on shared runners) still beats any threshold: only
interleaving fixes that.

Either way a metric regresses only when the change is significant AND bigger
than --max-regression. Only the gated metrics (--metrics, default p50,
throughput and errorRate) can fail the gate, and their p-values are adjusted
together with the Holm-Bonferroni correction, so an unchanged build fails at
most alpha of the time however many metrics are gated. p95 and p99 are
reported but not gated by default: they scatter more from run to run, and
the report warns when one of them would have failed on its own. If nothing
regressed but p50 scatters more than --max-noise, the result is "too noisy to
judge" (exit 0 with a warning, or 1 with --fail-on-noise).

Interleaved flags:
      --baseline-target URL   URL of the baseline build (for example the base
                              branch, started next to the PR build)
      --current-target URL    URL of the current build (or give it as the URL)
      --rounds N              paired rounds (default 8 with the default metrics:
                              one more than the 7 that can reach significance
                              after the Holm correction); each round lasts
                              --duration

Gate flags:
      --baseline PATH         baseline file (repeatable; brench run --json files
                              also work)
      --baseline-url URL      download the baseline over HTTP(S)
      --current PATH          current runs instead of running (repeatable)
      --runs N                runs to make when benchmarking (default 5, the
                              minimum that can be significant at alpha 0.05
                              over the 3 default gated metrics)
      --save-baseline PATH    run N times and write a baseline file, no
                              comparison
      --max-regression F      relative change that fails (default 0.10 = 10%;
                              "10%" works)
      --max-error-increase F  error rate increase in percentage points that
                              fails (default 1)
      --alpha F               significance level (default 0.05) for the whole
                              gate: an unchanged build fails at most this often
      --metrics LIST          metrics that can fail the gate (default
                              p50,throughput,errorRate; also p95, p99 or all).
                              Every metric is reported either way
      --max-noise F           noise limit, coefficient of variation of p50
                              (default 0.20 = 20%)
      --fail-on-noise         exit 1 when the result is too noisy to judge
      --json PATH             write the gate report as JSON (- for stdout)
      --md PATH               write a Markdown PR comment (- for stdout)
      --ref S                 label stored in a saved baseline (for example a
                              commit)
      --github-summary FILE   append the Markdown report to FILE (default
                              $GITHUB_STEP_SUMMARY inside GitHub Actions)
      --no-ci-output          no job summary, step outputs or annotations in CI
                              (also BRENCH_CI_OUTPUT=off)

Every other flag is a run flag (see 'brench help run'); each of the N runs
uses the same configuration. Refused: run's report and export flags (-o,
--html, --csv, --junit, --share, --share-dir, --slo, --fail-on-regression,
--history, --prometheus, --otlp, --influx, --metrics-*), -n, --stages and
--live.

Exit codes: 0 no regression (or too noisy without --fail-on-noise),
1 regression (or too noisy with --fail-on-noise), 2 usage error, 3 a run failed
or a target could not be reached (the connect check before the first run;
nothing was sent; --no-preflight skips it).

Examples:
  brench gate --baseline-target http://127.0.0.1:3000/ http://127.0.0.1:3001/ \
      --allow-private -c 10 -d 5s
  brench gate --save-baseline base.json https://staging.example.com/api \
      --rate 200 -d 10s
  brench gate --baseline base.json https://staging.example.com/api --rate 200 \
      -d 10s --md - >> "$GITHUB_STEP_SUMMARY"
  brench gate --baseline base.json --current cur1.json --current cur2.json \
      --metrics p50,p99
`

type gateOptions struct {
	baselines    []string
	baselineURL  string
	currents     []string
	runs         int
	saveBaseline string
	jsonOut      string
	mdOut        string
	ref          string
	opts         gate.Options
	runArgs      []string

	baselineTarget string
	currentTarget  string
	rounds         int
	failOnNoise    bool
	maxRegSet      bool

	githubSummary string // --github-summary FILE (ci.go)
	noCI          bool   // --no-ci-output
}

func (g gateOptions) interleaved() bool { return g.baselineTarget != "" }

var gateValueFlags = map[string]bool{
	"baseline": true, "baseline-url": true, "current": true, "runs": true, "save-baseline": true,
	"max-regression": true, "max-error-increase": true, "alpha": true, "json": true, "md": true, "ref": true,
	"baseline-target": true, "current-target": true, "rounds": true, "max-noise": true, "metrics": true,
	"github-summary": true,
}

// gateRefusedFlags are the run flags gate refuses: they shape or write one
// run's report (gate writes its own --json/--md), upload or export it, or
// drive the live view gate does not show. Completion and the man pages
// leave them out of gate (cmd_completion.go), so the list is kept here.
var gateRefusedFlags = append(withoutFlag(runOnlyFlags, "no-preflight"),
	"junit", "share", "share-dir", "live", "no-live", "no-keys", "dry-run", "once", "body-limit",
	"prometheus", "prometheus-public", "otlp", "influx", "metrics-buckets", "metrics-header", "metrics-interval", "metrics-label", "metrics-linger")

const gateRefusedWhy = "is a brench run flag gate does not use; gate judges a regression with --max-regression and --metrics and writes its report with --json, --md and --github-summary"

// gateFlagNames are every flag gate parses itself, for "did you mean".
func gateFlagNames() []string {
	names := []string{"fail-on-noise", "no-ci-output"}
	for n := range gateValueFlags {
		names = append(names, n)
	}
	return names
}

// parseGateArgs pulls gate flags out of args; everything else is left for
// parseRunArgs so `brench gate` accepts every run flag unchanged.
func parseGateArgs(args []string) (gateOptions, error) {
	g := gateOptions{runs: 5, opts: gate.DefaultOptions()}
	runsSet, roundsSet := false, false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-h" || a == "--help" || a == "-help" {
			return g, errHelp
		}
		if a == "--" {
			g.runArgs = append(g.runArgs, args[i:]...)
			break
		}
		name, val, hasVal := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if strings.HasPrefix(a, "-") && (name == "fail-on-noise" || name == "no-ci-output") {
			on := true
			if hasVal {
				b, err := strconv.ParseBool(val)
				if err != nil {
					return g, usagef("invalid value %q for --%s", val, name)
				}
				on = b
			}
			if name == "fail-on-noise" {
				g.failOnNoise = on
			} else {
				g.noCI = on
			}
			continue
		}
		if !strings.HasPrefix(a, "-") || !gateValueFlags[name] {
			g.runArgs = append(g.runArgs, a)
			continue
		}
		if !hasVal {
			if i+1 >= len(args) {
				return g, usagef("flag --%s needs a value", name)
			}
			i++
			val = args[i]
		}
		var err error
		switch name {
		case "baseline":
			g.baselines = append(g.baselines, val)
		case "baseline-url":
			g.baselineURL = val
		case "current":
			g.currents = append(g.currents, val)
		case "runs":
			g.runs, err = strconv.Atoi(val)
			if err == nil && (g.runs < 1 || g.runs > 100) {
				err = errors.New("must be 1-100")
			}
			runsSet = true
		case "rounds":
			g.rounds, err = strconv.Atoi(val)
			if err == nil && (g.rounds < 2 || g.rounds > 100) {
				err = errors.New("must be 2-100")
			}
			roundsSet = true
		case "metrics":
			g.opts.GatedMetrics, err = gate.ParseMetrics(val)
		case "baseline-target":
			g.baselineTarget = val
		case "current-target":
			g.currentTarget = val
		case "max-noise":
			g.opts.MaxNoise, err = parseFraction(val)
		case "save-baseline":
			g.saveBaseline = val
		case "max-regression":
			g.opts.MaxRegression, err = parseFraction(val)
			g.maxRegSet = true
		case "max-error-increase":
			g.opts.MaxErrorIncrease, err = strconv.ParseFloat(val, 64)
		case "alpha":
			g.opts.Alpha, err = strconv.ParseFloat(val, 64)
			if err == nil && (g.opts.Alpha <= 0 || g.opts.Alpha >= 1) {
				err = errors.New("must be between 0 and 1")
			}
		case "json":
			g.jsonOut = val
		case "md":
			g.mdOut = val
		case "ref":
			g.ref = val
		case "github-summary":
			g.githubSummary = val
		}
		if err != nil {
			return g, usagef("invalid value %q for --%s: %v", val, name, err)
		}
	}
	// An unknown flag is reported now, with suggestions from both the gate
	// and the run flags, instead of after the baseline was read (or as
	// "run flags are not used" next to --current).
	if ro, err := parseRunArgs(g.runArgs, gateFlagNames()...); err != nil {
		err = dropRefused(err, append(append([]string{}, gateRefusedFlags...), loopFlagNames...), gateFlagNames()...)
		var u *flagx.UnknownFlagError
		if errors.As(err, &u) {
			return g, err
		}
	} else if ro.metrics.any() {
		return g, usagef("--prometheus, --otlp and --influx export one run: use them with brench run, ws or grpc")
	}
	nb := len(g.baselines)
	if g.baselineURL != "" {
		nb++
	}
	if !g.maxRegSet {
		g.opts.MaxRegression = gate.DefaultSequentialMaxRegression
		if g.interleaved() {
			g.opts.MaxRegression = gate.DefaultInterleavedMaxRegression
		}
	}
	if g.interleaved() {
		switch {
		case nb > 0 || len(g.currents) > 0 || g.saveBaseline != "":
			return g, usagef("--baseline-target measures both builds now; it cannot be combined with --baseline, --baseline-url, --current or --save-baseline")
		case runsSet:
			return g, usagef("--runs is for sequential mode; use --rounds with --baseline-target")
		case g.currentTarget == "" && len(g.runArgs) == 0:
			return g, usagef("give the current build's URL (--current-target URL or as the URL argument)")
		}
		need := gate.MinPairsFor(g.opts)
		if g.rounds == 0 {
			g.rounds = gate.DefaultRounds(g.opts)
		} else if g.rounds < need {
			return g, usagef("--rounds %d is too few: with %d gated metrics (%s) at alpha %g no difference can be significant with fewer than %d paired rounds; use --rounds %d or more (or gate fewer metrics with --metrics)",
				g.rounds, g.opts.FamilySize(), strings.Join(g.opts.GatedMetrics, ","), g.opts.Alpha, need, gate.DefaultRounds(g.opts))
		}
		return g, nil
	}
	switch {
	case roundsSet:
		return g, usagef("--rounds needs --baseline-target (interleaved mode); sequential mode uses --runs")
	case g.currentTarget != "":
		return g, usagef("--current-target needs --baseline-target")
	case g.saveBaseline != "" && (nb > 0 || len(g.currents) > 0):
		return g, usagef("--save-baseline cannot be combined with --baseline, --baseline-url or --current")
	case g.saveBaseline == "" && nb == 0:
		return g, usagef("need a baseline: --baseline FILE or --baseline-url URL to compare against, --save-baseline FILE to record one, or --baseline-target URL to measure the base build side by side")
	case len(g.currents) > 0 && len(g.runArgs) > 0:
		return g, usagef("--current compares files; run flags (%s) are not used with it", strings.Join(g.runArgs, " "))
	case len(g.currents) == 0 && len(g.runArgs) == 0:
		return g, usagef("nothing to measure: give --current files or a URL / -f config to run")
	}
	return g, nil
}

// parseFraction accepts "0.1", "10%" (both 10%).
func parseFraction(v string) (float64, error) {
	pct := strings.HasSuffix(v, "%")
	f, err := strconv.ParseFloat(strings.TrimSuffix(v, "%"), 64)
	if err != nil {
		return 0, err
	}
	if pct || f >= 1 {
		f /= 100
	}
	if f <= 0 || f >= 10 {
		return 0, errors.New("must be a positive fraction such as 0.1 or 10%")
	}
	return f, nil
}

func (a *App) gate(args []string) int {
	g, err := parseGateArgs(args)
	if errors.Is(err, errHelp) {
		a.showHelp(gateHelp)
		return ExitOK
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\nRun 'brench help gate' for usage.\n", err)
		return ExitUsage
	}
	if g.jsonOut == "-" && g.mdOut == "-" {
		fmt.Fprintln(a.stderr, "brench: only one of --json and --md can be - (stdout)")
		return ExitUsage
	}
	human := a.stdout
	if g.jsonOut == "-" || g.mdOut == "-" {
		human = a.stderr
	}

	if g.interleaved() {
		return a.gateInterleaved(g, human)
	}

	// Baseline first: a missing baseline should fail before minutes of load.
	var base []models.FinalResult
	if g.saveBaseline == "" {
		for _, p := range g.baselines {
			b, err := readBaselineFile(p)
			if err != nil {
				fmt.Fprintf(a.stderr, "brench: %v\n", gateFileErr(p, "baseline", err))
				return ExitUsage
			}
			base = append(base, b.Runs...)
		}
		if g.baselineURL != "" {
			b, err := fetchBaseline(g.baselineURL)
			if err != nil {
				fmt.Fprintf(a.stderr, "brench: baseline %s: %v\n", g.baselineURL, err)
				return ExitUsage
			}
			base = append(base, b.Runs...)
		}
		if len(base) == 0 {
			fmt.Fprintln(a.stderr, "brench: the baseline has no runs")
			return ExitUsage
		}
	}

	var cur []models.FinalResult
	if len(g.currents) > 0 {
		for _, p := range g.currents {
			b, err := readBaselineFile(p)
			if err != nil {
				fmt.Fprintf(a.stderr, "brench: %v\n", gateFileErr(p, "current", err))
				return ExitUsage
			}
			cur = append(cur, b.Runs...)
		}
	} else {
		var code int
		cur, code = a.gateRuns(g)
		if code != ExitOK {
			return code
		}
	}

	if g.saveBaseline != "" {
		b := gate.Baseline{SchemaVersion: gate.BaselineSchemaVersion, CreatedAt: time.Now().UTC(), Ref: g.ref, Runs: cur}
		if err := a.writeOutput(g.saveBaseline, func(w io.Writer) error { return gate.Encode(w, b) }); err != nil {
			fmt.Fprintf(a.stderr, "brench: %v\n", writeErr("--save-baseline", g.saveBaseline, err))
			return ExitRunFailed
		}
		fmt.Fprintf(human, "brench gate: saved %d runs to %s\n", len(cur), g.saveBaseline)
		if need := gate.MinRunsFor(g.opts); len(cur) < need {
			fmt.Fprintf(a.stderr, "note: %d runs cannot show a significant difference at alpha %.2g over %d gated metrics; save at least %d\n", len(cur), g.opts.Alpha, g.opts.FamilySize(), need)
		}
		return ExitOK
	}

	rep := gate.Evaluate(base, cur, g.opts)
	return a.gateReport(g, rep, human)
}

// gateReport writes the report outputs and returns the exit code.
func (a *App) gateReport(g gateOptions, rep gate.Report, human io.Writer) int {
	code := ExitOK
	for _, out := range []struct {
		flag, path string
		render     func(io.Writer) error
	}{
		{"--json", g.jsonOut, func(w io.Writer) error { return gate.WriteJSON(w, rep) }},
		{"--md", g.mdOut, func(w io.Writer) error { return gate.WriteMarkdown(w, rep) }},
	} {
		if out.path == "" {
			continue
		}
		if err := a.writeOutput(out.path, out.render); err != nil {
			fmt.Fprintf(a.stderr, "brench: %v\n", writeErr(out.flag, out.path, err))
			code = ExitRunFailed
		}
	}
	_ = gate.WriteText(human, rep)
	if code == ExitOK && (rep.Regressed || (rep.Noisy && g.failOnNoise)) {
		code = ExitAssertions
	}
	a.ciGate(a.ciTargets(g.githubSummary, g.noCI, g.mdOut), rep, code)
	return code
}

// gateFileErr explains a baseline or current file that cannot be used: a
// read error in plain words, or a decode error with what the file must be.
func gateFileErr(path, what string, err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return readErr(path, what, err)
	}
	return fmt.Errorf("%s %s: %v; it must be a file from 'brench gate --save-baseline' or 'brench run --json'", what, path, err)
}

func readBaselineFile(path string) (gate.Baseline, error) {
	f, err := os.Open(path)
	if err != nil {
		return gate.Baseline{}, err
	}
	defer f.Close()
	return gate.Decode(f)
}

func fetchBaseline(url string) (gate.Baseline, error) {
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return gate.Baseline{}, errors.New("--baseline-url must be http:// or https://")
	}
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return gate.Baseline{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return gate.Baseline{}, fmt.Errorf("the server answered HTTP %d %s; check the URL and that the file is reachable without login from this machine", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	return gate.Decode(io.LimitReader(resp.Body, 64<<20))
}

// gateRuns runs the configured benchmark g.runs times, one after another, and
// returns every result. Ctrl-C stops the current run and abandons the gate.
func (a *App) gateRuns(g gateOptions) ([]models.FinalResult, int) {
	opts, err := parseRunArgs(g.runArgs, gateFlagNames()...)
	if errors.Is(err, errHelp) {
		a.showHelp(gateHelp)
		return nil, ExitUsage
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\nRun 'brench help gate' for usage.\n", err)
		return nil, ExitUsage
	}
	if err := opts.rejectFlags(gateRefusedFlags, gateRefusedWhy); err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return nil, ExitUsage
	}
	opts.stdin = a.stdin
	if found := opts.discoverConfig(); found != "" {
		a.printWrapped(a.stderr, "note: "+found)
	}
	cfg, limits, notes, err := opts.testConfig(a.getenv)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return nil, ExitUsage
	}
	setup, err := opts.engineSetup(cfg)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return nil, ExitUsage
	}
	if err := loadtest.ValidateConfig(cfg, limits); err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return nil, ExitUsage
	}
	for _, n := range notes {
		fmt.Fprintf(a.stderr, "note: %s\n", n)
	}
	if !a.preflightCheck(opts, limits, cfg) {
		return nil, ExitRunFailed
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(a.stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))

	sig := make(chan os.Signal, 2)
	a.notify(sig)
	defer a.stop(sig)

	var out []models.FinalResult
	for i := 1; i <= g.runs; i++ {
		eng := loadtest.NewEngine(fmt.Sprintf("gate-%d-%d", time.Now().UnixNano(), i), cfg, limits)
		if setup != nil {
			setup(eng)
		}
		if err := eng.Start(context.Background()); err != nil {
			fmt.Fprintf(a.stderr, "brench: run %d failed to start: %v\n", i, err)
			return nil, ExitRunFailed
		}
		done := make(chan struct{})
		go func() { eng.Wait(); close(done) }()
		select {
		case <-done:
		case <-sig:
			fmt.Fprintln(a.stderr, "brench: interrupted, stopping the gate")
			eng.Stop()
			<-done
			return nil, ExitInterrupted
		}
		res := redactResult(eng.FinalResult())
		if res.Environment != nil && (res.Environment.BrenchVersion == "" || res.Environment.BrenchVersion == "dev") {
			res.Environment.BrenchVersion = a.build.Version
		}
		if res.Test.Status == models.StatusFailed {
			fmt.Fprintf(a.stderr, "brench: run %d failed: %s\n", i, res.Test.Error)
			return nil, ExitRunFailed
		}
		if !opts.quiet {
			fmt.Fprintf(a.stderr, "brench gate: run %d/%d  %s\n", i, g.runs, gateProgress(res))
		}
		out = append(out, res)
	}
	return out, ExitOK
}

// gateInterleaved runs the baseline and current targets side by side in
// alternating rounds with the brench vs runner and gates the paired rounds.
func (a *App) gateInterleaved(g gateOptions, human io.Writer) int {
	opts, err := parseRunArgs(g.runArgs, gateFlagNames()...)
	if errors.Is(err, errHelp) {
		a.showHelp(gateHelp)
		return ExitUsage
	}
	if err == nil && g.currentTarget != "" && opts.url != "" {
		err = usagef("current URL given twice (%q and --current-target %q)", loadtest.RedactTarget(opts.url), loadtest.RedactTarget(g.currentTarget))
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\nRun 'brench help gate' for usage.\n", err)
		return ExitUsage
	}
	if g.currentTarget != "" {
		opts.url = g.currentTarget
	}
	if err := opts.rejectFlags(gateRefusedFlags, gateRefusedWhy); err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	base, limits, notes, err := opts.testConfig(a.getenv)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	setup, err := opts.engineSetup(base)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	if base.URL == "" {
		fmt.Fprintln(a.stderr, "brench: give the current build's URL (--current-target URL or as the URL argument)")
		return ExitUsage
	}
	roundSec := base.DurationSeconds
	if roundSec == 0 {
		roundSec = 10
	}
	cfg := models.VsConfig{
		Base:    base,
		TargetA: g.baselineTarget, TargetB: base.URL,
		LabelA: "baseline", LabelB: "current",
		Rounds: g.rounds, RoundSeconds: roundSec,
		Alpha: g.opts.Alpha, MinChange: g.opts.MaxRegression,
	}
	if cfg.MinChange >= 1 {
		cfg.MinChange = 0.99 // only the vs verdict uses it; the gate uses its own threshold
	}
	runner, err := compare.New(fmt.Sprintf("gate-%d", time.Now().UnixNano()), cfg, limits)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err) // a private-target error already says how to allow it
		return ExitUsage
	}
	if setup != nil {
		runner.SetEngineSetup(setup)
	}
	cfg = runner.Config()
	for _, n := range notes {
		fmt.Fprintf(a.stderr, "note: %s\n", n)
	}
	if !a.preflightCheck(opts, limits, sideConfig(base, cfg.TargetA), sideConfig(base, cfg.TargetB)) {
		return ExitRunFailed
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(a.stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))

	sig := make(chan os.Signal, 2)
	a.notify(sig)
	defer a.stop(sig)

	var mu sync.Mutex
	baseRounds := make([]*models.FinalResult, cfg.Rounds)
	curRounds := make([]*models.FinalResult, cfg.Rounds)
	runner.OnRunEnd(func(side string, round int, fr models.FinalResult) {
		fr = redactResult(fr)
		mu.Lock()
		if side == "a" {
			baseRounds[round-1] = &fr
		} else {
			curRounds[round-1] = &fr
		}
		mu.Unlock()
		if !opts.quiet {
			label := cfg.LabelA
			if side == "b" {
				label = cfg.LabelB
			}
			fmt.Fprintf(a.stderr, "brench gate: round %d/%d  %-8s  %s\n", round, cfg.Rounds, label, gateProgress(fr))
		}
	})
	if !opts.quiet {
		fmt.Fprintf(a.stderr, "brench gate: interleaved, baseline %s vs current %s\n  %d rounds x %ds per side, about %s\n",
			cfg.TargetA, cfg.TargetB, cfg.Rounds, cfg.RoundSeconds, humanSeconds(compare.TotalSeconds(cfg)))
	}
	runner.Start(context.Background())
	select {
	case <-runner.Done():
	case <-sig:
		fmt.Fprintln(a.stderr, "brench: interrupted, stopping the gate")
		runner.Stop()
		runner.Wait()
		return ExitInterrupted
	}
	res := runner.Result()
	if res.Status != models.StatusCompleted {
		msg := res.Error
		if msg == "" {
			msg = res.Status
		}
		fmt.Fprintf(a.stderr, "brench: the interleaved gate did not complete: %s\n", msg)
		return ExitRunFailed
	}
	mu.Lock()
	var bs, cs []models.FinalResult
	for i := range baseRounds {
		if baseRounds[i] != nil && curRounds[i] != nil {
			bs = append(bs, *baseRounds[i])
			cs = append(cs, *curRounds[i])
		}
	}
	mu.Unlock()
	rep := gate.EvaluatePaired(bs, cs, g.opts)
	return a.gateReport(g, rep, human)
}

// gateProgress is one run or round of a gate in a line: "25,812 req/s
// p50 0.336 ms  p99 0.910 ms  0 errors". The gate's own prefix names the
// round; quietLine's "brench: <label> completed, ..." would repeat it.
func gateProgress(r models.FinalResult) string {
	w := wordsOf(r)
	parts := []string{
		fmt.Sprintf("%s %s", fmtRate(r.Throughput), w.Rate),
		"p50 " + fmtMs(r.Latency.P50),
		"p99 " + fmtMs(r.Latency.P99),
		fmtInt(r.Metrics.FailedRequests) + " " + plural(int(min(r.Metrics.FailedRequests, 2)), "error", "errors"),
	}
	if v := failVerdict(r); v != "" {
		parts = append(parts, "FAILED: "+v)
	}
	return strings.Join(parts, "  ")
}

// withoutFlag is names without one flag.
func withoutFlag(names []string, drop string) []string {
	var out []string
	for _, n := range names {
		if n != drop {
			out = append(out, n)
		}
	}
	return out
}
