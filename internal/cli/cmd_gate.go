package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/gate"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

const gateHelp = `Usage:
  brench gate --baseline base.json --current cur.json [flags]
  brench gate --baseline base.json [--runs N] <run flags: URL or -f config ...>
  brench gate --baseline-url URL   [--runs N] <run flags ...>
  brench gate --save-baseline out.json [--runs N] <run flags ...>

Compares per-run p50, p95, p99, throughput and error rate of the current build
against a baseline with a Mann-Whitney U test and a bootstrap CI of the median
ratio. A metric regresses only when the change is significant AND bigger than
--max-regression, so one noisy run does not fail a pull request.

Gate flags:
      --baseline PATH         baseline file (repeatable; brench run --json files also work)
      --baseline-url URL      download the baseline over HTTP(S)
      --current PATH          current runs instead of running (repeatable)
      --runs N                runs to make when benchmarking (default 5; 4 is the
                              minimum that can ever be significant at alpha 0.05)
      --save-baseline PATH    run N times and write a baseline file, no comparison
      --max-regression F      relative change that fails (default 0.10 = 10%; "10%" works)
      --max-error-increase F  error rate increase in percentage points that fails (default 1)
      --alpha F               significance level (default 0.05)
      --json PATH             write the gate report as JSON (- for stdout)
      --md PATH               write a Markdown PR comment (- for stdout)
      --ref S                 label stored in a saved baseline (for example a commit)

Every other flag is a run flag (see 'brench help run'); each of the N runs
uses the same configuration. Output flags of 'run' (--junit) are not used.

Exit codes: 0 no regression, 1 regression, 2 usage error, 3 a run failed.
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
}

var gateValueFlags = map[string]bool{
	"baseline": true, "baseline-url": true, "current": true, "runs": true, "save-baseline": true,
	"max-regression": true, "max-error-increase": true, "alpha": true, "json": true, "md": true, "ref": true,
}

// parseGateArgs pulls gate flags out of args; everything else is left for
// parseRunArgs so `brench gate` accepts every run flag unchanged.
func parseGateArgs(args []string) (gateOptions, error) {
	g := gateOptions{runs: 5, opts: gate.DefaultOptions()}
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
		case "save-baseline":
			g.saveBaseline = val
		case "max-regression":
			g.opts.MaxRegression, err = parseFraction(val)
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
		}
		if err != nil {
			return g, usagef("invalid value %q for --%s: %v", val, name, err)
		}
	}
	nb := len(g.baselines)
	if g.baselineURL != "" {
		nb++
	}
	switch {
	case g.saveBaseline != "" && (nb > 0 || len(g.currents) > 0):
		return g, usagef("--save-baseline cannot be combined with --baseline, --baseline-url or --current")
	case g.saveBaseline == "" && nb == 0:
		return g, usagef("need --baseline, --baseline-url or --save-baseline")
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
		fmt.Fprint(a.stdout, gateHelp)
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

	// Baseline first: a missing baseline should fail before minutes of load.
	var base []models.FinalResult
	if g.saveBaseline == "" {
		for _, p := range g.baselines {
			b, err := readBaselineFile(p)
			if err != nil {
				fmt.Fprintf(a.stderr, "brench: baseline %s: %v\n", p, err)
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
				fmt.Fprintf(a.stderr, "brench: current %s: %v\n", p, err)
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
			fmt.Fprintf(a.stderr, "brench: write baseline %s: %v\n", g.saveBaseline, err)
			return ExitRunFailed
		}
		fmt.Fprintf(human, "brench gate: saved %d runs to %s\n", len(cur), g.saveBaseline)
		if need := gate.MinRunsForSignificance(g.opts.Alpha); len(cur) < need {
			fmt.Fprintf(a.stderr, "note: %d runs cannot show a significant difference at alpha %.2g; save at least %d\n", len(cur), g.opts.Alpha, need)
		}
		return ExitOK
	}

	rep := gate.Evaluate(base, cur, g.opts)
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
			fmt.Fprintf(a.stderr, "brench: write %s %s: %v\n", out.flag, out.path, err)
			code = ExitRunFailed
		}
	}
	_ = gate.WriteText(human, rep)
	if code != ExitOK {
		return code
	}
	if rep.Regressed {
		return ExitAssertions
	}
	return ExitOK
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
		return gate.Baseline{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return gate.Decode(io.LimitReader(resp.Body, 64<<20))
}

// gateRuns runs the configured benchmark g.runs times, one after another, and
// returns every result. Ctrl-C stops the current run and abandons the gate.
func (a *App) gateRuns(g gateOptions) ([]models.FinalResult, int) {
	opts, err := parseRunArgs(g.runArgs)
	if errors.Is(err, errHelp) {
		fmt.Fprint(a.stdout, gateHelp)
		return nil, ExitUsage
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\nRun 'brench help gate' for usage.\n", err)
		return nil, ExitUsage
	}
	if opts.jsonOut != "" || opts.junitOut != "" || opts.mdOut != "" {
		fmt.Fprintln(a.stderr, "note: run output flags are ignored by gate; use the gate --json/--md")
	}
	cfg, limits, notes, err := opts.testConfig(a.getenv)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return nil, ExitUsage
	}
	if err := loadtest.ValidateConfig(cfg, limits); err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		if msg := strings.ToLower(err.Error()); !limits.AllowPrivate && (strings.Contains(msg, "private") || strings.Contains(msg, "localhost")) {
			fmt.Fprintln(a.stderr, "If this is a server you own (for example in your CI job), add --allow-private.")
		}
		return nil, ExitUsage
	}
	for _, n := range notes {
		fmt.Fprintf(a.stderr, "note: %s\n", n)
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(a.stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))

	sig := make(chan os.Signal, 2)
	a.notify(sig)
	defer a.stop(sig)

	var out []models.FinalResult
	for i := 1; i <= g.runs; i++ {
		eng := loadtest.NewEngine(fmt.Sprintf("gate-%d-%d", time.Now().UnixNano(), i), cfg, limits)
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
			fmt.Fprintf(a.stderr, "brench gate: run %d/%d  %s\n", i, g.runs, quietLine(res))
		}
		out = append(out, res)
	}
	return out, ExitOK
}
