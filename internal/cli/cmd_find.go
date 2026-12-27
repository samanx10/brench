package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/find"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/slo"
)

const findHelp = `Usage: brench find URL --slo LIST [flags]

Finds the highest request rate the target sustains while meeting an SLO.
brench runs short fixed-rate steps (latency from each request's scheduled
send time, so queueing counts): it doubles the rate from --start until a
step misses the SLO, then halves the gap between the last rate that passed
and the first that failed until they are within --precision. Each step is
judged on the SLO and on reaching 95% of its rate; a failing step is
explained with the run's findings (queueing, errors, where the p99 went).

The search stops early when most requests fail (the target is down, not
slow) and when brench itself is the limit (its CPU, or it could not send on
schedule): then the verdict says the target's limit is above what this
machine can send. With 6 or more steps a capacity model (Universal
Scalability Law) is fitted and shown when the fit is good.

Find flags:
      --slo LIST          the objective every step must meet (required), e.g.
                          'p99<200ms,error-rate<1%'; latency, error-rate,
                          success-rate and checks (see brench help slo)
      --start N           first rate in req/s (default 50)
      --max N             highest rate tried (default the rate limit, 10000)
      --step-duration D   measured time per step (default 10s)
      --precision F       stop when the gap between pass and fail is within
                          F of the passing rate (default 5%; 1%-50%)
      --max-steps N       most steps (default 20)
      --warmup D          load before each step, not measured (default 2s)

Output:
  -o, --output F          print json, md or text to stdout, or write FILE.json or .md
      --json FILE         write the search as JSON (- for stdout)
      --md FILE           write a Markdown summary (- for stdout)
  -q, --quiet             print only the verdict

Every other flag is a request or connection flag of brench run (method,
headers, body, TLS, -c / --max-in-flight, --allow-private, ...). Refused:
--rate, --max-rate, -d, -n, --executor, --ramp, --stages and run's report,
export and baseline flags.

Exit codes: 0 a rate met the SLO (also when every rate up to --max did, or
brench was the limit above a passing rate), 1 no rate met the SLO, 2 usage
error, 3 a step could not run or the target failed from the first step,
130 interrupted.

Takes about (warmup + step) x steps: 12 s x 8-14 steps, 2-3 minutes with the
defaults. One client machine: confirm the verdict with a longer run at that
rate (the verdict prints the command).

Examples:
  brench find http://127.0.0.1:8080/api --allow-private --slo 'p99<200ms,error-rate<1%'
  brench find https://staging.example.com/search --slo 'p95<100ms' --start 100 --max 5000
  brench find https://staging.example.com/ --slo 'p99<300ms' --step-duration 20s -o md
`

// findValueFlags are the flags only find has (they take a value).
var findValueFlags = map[string]bool{"start": true, "max": true, "step-duration": true, "precision": true, "max-steps": true}

// findRefusedFlags are the run flags find does not take: find sets the rate,
// the executor and every step's length, and writes its own report.
var findRefusedFlags = []string{"print-curl", "show-secrets", "abort-on-fail", "abort-after", "no-keys", "dry-run", "once", "body-limit", "rate", "max-rate", "duration", "requests", "executor", "ramp", "stages", "html", "csv", "junit", "share", "share-dir",
	"baseline", "save-baseline", "fail-on-regression", "history", "github-summary", "no-ci-output", "live", "no-live",
	"prometheus", "prometheus-public", "otlp", "influx", "metrics-buckets", "metrics-header", "metrics-interval", "metrics-label", "metrics-linger"}

const findRefusedWhy = "is a brench run flag find does not use: find sets the rate and the length of each step (--start, --max, --step-duration) and writes its report with -o, --json and --md"

var findOutputFormats = map[string]string{"json": "json", "md": "md", "markdown": "md", "text": "text"}

const findOutputUsage = "give a format (json, md, text) to print it, or a file ending in .json or .md"

type findArgs struct {
	opts      find.Options
	stepSec   int
	stepSet   bool
	maxSet    bool
	rest      []string
	stepRound bool
}

// parseFindArgs pulls find's own flags out of args; the rest are run flags.
func parseFindArgs(args []string) (findArgs, error) {
	var f findArgs
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			f.rest = append(f.rest, args[i:]...)
			break
		}
		name, val, hasVal := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if !strings.HasPrefix(a, "-") || !findValueFlags[name] {
			f.rest = append(f.rest, a)
			continue
		}
		if !hasVal {
			if i+1 >= len(args) {
				return f, usagef("flag --%s needs a value", name)
			}
			i++
			val = args[i]
		}
		var err error
		switch name {
		case "start":
			f.opts.Start, err = strconv.Atoi(val)
			if err == nil && f.opts.Start < 1 {
				err = errors.New("must be at least 1")
			}
		case "max":
			f.opts.Max, err = strconv.Atoi(val)
			f.maxSet = true
		case "max-steps":
			f.opts.MaxSteps, err = strconv.Atoi(val)
		case "precision":
			f.opts.Precision, err = parseFraction(val)
		case "step-duration":
			f.stepSec, f.stepRound, err = parseSeconds(val)
			f.stepSet = true
			if err == nil && f.stepSec < 1 {
				err = errors.New("must be at least 1s")
			}
		}
		if err != nil {
			return f, usagef("invalid value %q for --%s: %v", val, name, err)
		}
	}
	return f, nil
}

func findFlagNames() []string {
	names := make([]string, 0, len(findValueFlags))
	for n := range findValueFlags {
		names = append(names, n)
	}
	return names
}

func (a *App) findCmd(args []string) int {
	fa, err := parseFindArgs(args)
	var opts runOptions
	if err == nil {
		opts, err = parseRunArgs(fa.rest, findFlagNames()...)
		if errors.Is(err, errHelp) {
			a.showHelp(findHelp)
			return ExitOK
		}
	}
	if err == nil {
		err = opts.rejectFlags(findRefusedFlags, findRefusedWhy)
	}
	if err == nil && opts.metrics.any() {
		err = usagef("--prometheus, --otlp and --influx export one run: use them with brench run")
	}
	var targets []outputTarget
	quiet := false
	if err == nil {
		targets, _, err = docTargets([]outputTarget{{"--json", "json", opts.jsonOut}, {"--md", "md", opts.mdOut}},
			opts.output, opts.set["output"], findOutputFormats, false, findOutputUsage)
		quiet = opts.quiet
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench find: %v\nRun 'brench help find' for usage.\n", err)
		return ExitUsage
	}
	// --slo is a run flag; find reads it before the config gets it.
	spec := strings.Join(opts.slo, ",")
	opts.slo = nil
	cfg, limits, notes, err := opts.testConfig(a.getenv)
	if err == nil && spec == "" {
		spec = cfg.SLO // slo: in a config file
	}
	cfg.SLO = ""
	if err == nil {
		fa.opts.SLO, err = slo.Parse(spec)
		if err != nil {
			err = usagef("--slo: %v", err)
		}
	}
	if err == nil && cfg.Protocol != "" && cfg.Protocol != models.ProtocolHTTP {
		err = usagef("find measures HTTP targets; use brench ws or brench grpc with --rate for %s", cfg.Protocol)
	}
	if err == nil {
		if !fa.maxSet {
			fa.opts.Max = limits.MaxRPS
		}
		if fa.opts.Max > limits.MaxRPS {
			err = usagef("--max %d is over the rate limit of %d req/s (BRENCH_MAX_RPS raises it)", fa.opts.Max, limits.MaxRPS)
		} else if err = fa.opts.Validate(); err != nil {
			err = usageError{err}
		}
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench find: %v\n", err)
		return ExitUsage
	}
	if !fa.stepSet {
		fa.stepSec = 10
	}
	if fa.stepRound {
		notes = append(notes, fmt.Sprintf("step duration rounded up to %ds (brench measures whole seconds)", fa.stepSec))
	}
	cfg.Executor = models.ExecutorConstantRate
	cfg.RequestsPerSecond = fa.opts.Start
	cfg.DurationSeconds = fa.stepSec
	cfg.RampUpSeconds = 0
	if !opts.set["warmup"] && cfg.WarmupSeconds == 0 {
		cfg.WarmupSeconds = 2
	}
	if cfg.MaxInFlight == 0 && !opts.set["concurrency"] {
		cfg.MaxInFlight = min(defaultMaxInFlight, limits.MaxWorkers)
	}
	setup, err := opts.engineSetup(cfg)
	if err == nil {
		err = loadtest.ValidateConfig(cfg, limits)
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench find: %v\n", err)
		return ExitUsage
	}
	human := a.stdout
	if toStdout(targets) {
		human = a.stderr
	}
	for _, n := range notes {
		a.printWrapped(a.stderr, "note: "+n)
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(a.stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sig := make(chan os.Signal, 2)
	a.notify(sig)
	defer a.stop(sig)
	go func() {
		select {
		case <-sig:
			cancel()
		case <-ctx.Done():
		}
	}()

	url := loadtest.RedactURL(cfg.URL)
	if !quiet {
		fmt.Fprintf(a.stderr, "brench find: %s  SLO %s\n  %d s per step after %d s warmup, about %d s per step · Ctrl-C to stop\n",
			url, slo.Spec(fa.opts.SLO), cfg.DurationSeconds, cfg.WarmupSeconds, cfg.DurationSeconds+cfg.WarmupSeconds)
		fmt.Fprintln(a.stderr, find.StepHeader())
	}
	probe := func(ctx context.Context, rate int) (models.FinalResult, error) {
		c := cfg
		c.RequestsPerSecond = rate
		if err := loadtest.ValidateConfig(c, limits); err != nil {
			return models.FinalResult{}, err
		}
		eng := loadtest.NewEngine(fmt.Sprintf("find-%d-%d", time.Now().UnixNano(), rate), c, limits)
		if setup != nil {
			setup(eng)
		}
		if err := eng.Start(context.Background()); err != nil {
			return models.FinalResult{}, err
		}
		done := make(chan struct{})
		go func() { eng.Wait(); close(done) }()
		select {
		case <-done:
		case <-ctx.Done():
			eng.Stop()
			<-done
		}
		return redactResult(eng.FinalResult()), nil
	}
	var progress func(find.Step)
	if !quiet {
		progress = func(s find.Step) { fmt.Fprintln(a.stderr, find.StepLine(s)) }
	}
	res := find.Search(ctx, fa.opts, probe, progress)
	res.URL, res.StepSeconds, res.WarmupSec = url, cfg.DurationSeconds, cfg.WarmupSeconds
	res.Caveats = findCaveats(res)
	if res.Environment != nil && (res.Environment.BrenchVersion == "" || res.Environment.BrenchVersion == "dev") {
		env := *res.Environment
		env.BrenchVersion = a.build.Version
		res.Environment = &env
	}

	if quiet {
		fmt.Fprintln(human, res.Verdict)
	} else {
		fmt.Fprintln(a.stderr)
		// The steps were printed as they finished; on one screen (stderr,
		// or a terminal on both streams) they are not printed again.
		again := human != a.stderr && (!a.isTTY(a.stdout) || !a.isTTY(a.stderr))
		find.WriteText(human, res, a.lineWidth(human), again)
	}
	for _, t := range targets {
		if err := a.writeOutput(t.path, func(w io.Writer) error { return writeFindOutput(w, t.format, res) }); err != nil {
			fmt.Fprintf(a.stderr, "brench find: %v\n", writeErr(t.flag, t.path, err))
			return ExitRunFailed
		}
	}
	return findExit(res)
}

// findCaveats recomputes the caveats once the step length is known.
func findCaveats(r find.Result) []string {
	r.Caveats = nil
	return find.Caveats(r)
}

func writeFindOutput(w io.Writer, format string, r find.Result) error {
	switch format {
	case "json":
		return find.WriteJSON(w, r)
	case "md":
		find.WriteMarkdown(w, r)
		return nil
	}
	find.WriteText(w, r, 80, true)
	return nil
}

func findExit(r find.Result) int {
	switch r.Status {
	case find.StatusCancelled:
		return ExitInterrupted
	case find.StatusFailed:
		if r.Sustains > 0 {
			return ExitOK
		}
		return ExitRunFailed
	}
	if r.Sustains == 0 {
		return ExitAssertions
	}
	return ExitOK
}
