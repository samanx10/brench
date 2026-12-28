package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/demotarget"
	"github.com/samanx10/brench/internal/flagx"
	"github.com/samanx10/brench/internal/models"
)

const quickstartHelp = `Usage:
  brench quickstart [flags]     (also: brench demo)

Your first benchmark in about 10 seconds, with nothing to set up. brench
starts a small demo server inside itself on 127.0.0.1 (a random free port),
benchmarks it, and then explains the result in plain English: what p50 and
p99 mean, why they differ, what coordinated omission is, and whether the
numbers can be trusted.

The demo server answers at once, except that it pauses for --stall-ms every 2
seconds, like a garbage-collection pause or a database lock. Nothing leaves
your machine.

Flags:
  -d, --duration D   how long to measure (default 5s)
  -r, --rate N       requests per second on a fixed schedule (default 200)
      --stall-ms MS  how long the demo server pauses every 2 s (default 200;
                     0 = never)
      --both         also run the same server closed-loop (10 connections,
                     each waits for its answer) and compare the two p99s:
                     coordinated omission, measured
      --port P       demo server port on 127.0.0.1 (default 0 = any free port)
      --json PATH    also save the full report (schema v2) as JSON
      --no-color     no ANSI colours
      --no-live      plain progress line instead of the live dashboard

Exit codes: 0 done, 2 bad flags, 3 the demo could not run.

Examples:
  brench quickstart                     5 seconds at 200 req/s, explained
  brench quickstart --both              closed-loop too: compare the p99s
  brench quickstart -r 500 --stall-ms 0 --json demo.json

Next: brench init (a config for your own service), brench doctor URL.
`

type quickstartOpts struct {
	duration time.Duration
	rate     int
	stallMs  int
	both     bool
	port     int
	jsonOut  string
	noColor  bool
	noLive   bool
}

func parseQuickstart(args []string) (quickstartOpts, error) {
	o := quickstartOpts{duration: 5 * time.Second, rate: 200, stallMs: 200}
	fs := flag.NewFlagSet("quickstart", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	dur := "5s"
	fs.StringVar(&dur, "d", dur, "")
	fs.StringVar(&dur, "duration", dur, "")
	fs.IntVar(&o.rate, "r", o.rate, "")
	fs.IntVar(&o.rate, "rate", o.rate, "")
	fs.IntVar(&o.stallMs, "stall-ms", o.stallMs, "")
	fs.BoolVar(&o.both, "both", false, "")
	fs.IntVar(&o.port, "port", 0, "")
	fs.StringVar(&o.jsonOut, "json", "", "")
	fs.BoolVar(&o.noColor, "no-color", false, "")
	fs.BoolVar(&o.noLive, "no-live", false, "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return o, errHelp
		}
		return o, flagx.Explain(err, fs)
	}
	if fs.NArg() > 0 {
		return o, fmt.Errorf("quickstart takes no URL (it benchmarks its own demo server); to test your service: brench %s", fs.Arg(0))
	}
	d, err := parseDurationArg(dur)
	if err != nil || d < time.Second || d > 5*time.Minute {
		return o, fmt.Errorf("invalid --duration %q: want 1s to 5m, e.g. 5s", dur)
	}
	o.duration = d
	if o.rate < 1 || o.rate > 5000 {
		return o, fmt.Errorf("invalid --rate %d: want 1 to 5000 requests per second for the demo", o.rate)
	}
	if o.stallMs < 0 || o.stallMs > 1900 {
		return o, fmt.Errorf("invalid --stall-ms %d: want 0 to 1900 (the pause repeats every 2 s)", o.stallMs)
	}
	if o.port < 0 || o.port > 65535 {
		return o, fmt.Errorf("invalid --port %d", o.port)
	}
	return o, nil
}

// parseDurationArg accepts 10s, 1m or plain seconds, like -d on brench run.
func parseDurationArg(s string) (time.Duration, error) {
	if n, err := strconv.Atoi(s); err == nil {
		return time.Duration(n) * time.Second, nil
	}
	return time.ParseDuration(s)
}

func (a *App) quickstart(args []string) int {
	a.noSave = true // demo runs on a built-in server stay out of the run history
	o, err := parseQuickstart(args)
	if errors.Is(err, errHelp) {
		a.showHelp(quickstartHelp)
		return ExitOK
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench quickstart: %v\nRun 'brench help quickstart' for usage.\n", err)
		return ExitUsage
	}
	srv, err := demotarget.Start(fmt.Sprintf("127.0.0.1:%d", o.port))
	if err != nil {
		fmt.Fprintf(a.stderr, "brench quickstart: could not start the demo server: %v\n", err)
		return ExitRunFailed
	}
	defer srv.Close()
	dir, err := os.MkdirTemp("", "brench-quickstart-")
	if err != nil {
		fmt.Fprintf(a.stderr, "brench quickstart: %v\n", err)
		return ExitRunFailed
	}
	defer os.RemoveAll(dir)
	// the runs' JSON in dir is read back here and deleted at the end: do not
	// tell the user it was written
	a.hideWrote = dir
	defer func() { a.hideWrote = "" }()

	target := fmt.Sprintf("%s/stall?every=2&for=%d", srv.URL, o.stallMs)
	secs := strconv.Itoa(int(o.duration / time.Second))
	common := []string{target, "--allow-private", "-d", secs, "--name", "quickstart", "--no-ci-output"}
	if o.noColor {
		common = append(common, "--no-color")
	}
	if o.noLive {
		common = append(common, "--no-live")
	}

	// say prints to the terminal re-wrapped on words when it is narrower
	// than a line (reflow), so nothing breaks mid-word at 60 columns.
	say := func(format string, args ...any) { a.printReflowed(a.stdout, fmt.Sprintf(format, args...)) }
	say("brench quickstart\n\n")
	say("  Started a demo server at %s (only this machine can reach it).\n", srv.URL)
	if o.stallMs > 0 {
		say("  It answers at once, but pauses for %d ms every 2 s, like a garbage-collection pause.\n", o.stallMs)
	} else {
		say("  It answers at once, every time.\n")
	}

	var closed *models.FinalResult
	if o.both {
		say("\n  Run 1 of 2: closed loop, 10 connections, each waits for its answer before asking again.\n")
		say("  Same as:\n    brench \"%s\" -c 10 -d %s --allow-private\n\n", target, secs)
		path := filepath.Join(dir, "closed.json")
		if code := a.run(append(append([]string{}, common...), "-c", "10", "-q", "--json", path)); code != ExitOK {
			return quickstartFailed(a, code)
		}
		r, err := readResultFile(path)
		if err != nil {
			fmt.Fprintf(a.stderr, "brench quickstart: %v\n", err)
			return ExitRunFailed
		}
		closed = &r
	}
	lead := "Now: "
	if closed != nil {
		lead = "Run 2 of 2: "
	}
	say("\n  %s%d requests per second on a fixed schedule for %s, whether or not earlier ones came back.\n", lead, o.rate, secs+" s")
	say("  Same as:\n    brench \"%s\" --rate %d -d %s --allow-private\n\n", target, o.rate, secs)

	path := filepath.Join(dir, "open.json")
	if o.jsonOut != "" {
		path = o.jsonOut
	}
	if code := a.run(append(append([]string{}, common...), "--rate", strconv.Itoa(o.rate), "--json", path)); code != ExitOK {
		return quickstartFailed(a, code)
	}
	r, err := readResultFile(path)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench quickstart: %v\n", err)
		return ExitRunFailed
	}
	var b strings.Builder
	explainQuickstart(&b, r, closed, o)
	a.printReflowed(a.stdout, b.String())
	return ExitOK
}

func quickstartFailed(a *App, code int) int {
	if code == ExitInterrupted {
		return code
	}
	fmt.Fprintln(a.stderr, "brench quickstart: the demo run did not finish cleanly; run 'brench doctor' to check this machine")
	return ExitRunFailed
}

func readResultFile(path string) (models.FinalResult, error) {
	var r models.FinalResult
	b, err := os.ReadFile(path)
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return r, fmt.Errorf("read %s: %w", path, err)
	}
	return r, nil
}

// explainQuickstart prints the plain-English reading of a quickstart run.
// Every sentence is about the numbers in r, never a canned claim.
func explainQuickstart(w io.Writer, r models.FinalResult, closed *models.FinalResult, o quickstartOpts) {
	n := r.Latency.Count
	if n == 0 {
		n = r.Metrics.TotalRequests
	}
	fmt.Fprintf(w, "\nWhat these numbers mean\n\n")
	// label, value and meaning in fixed columns, so the meanings line up
	// (and re-wrap under their own column on a narrow terminal)
	row := func(label, value, text string) {
		fmt.Fprintf(w, "  %-13s%-10s%s\n", label, value, text)
	}
	row("p50", fmtMs(r.Latency.P50), fmt.Sprintf("half of the %s requests finished faster than this: the typical request.", fmtInt(n)))
	row("p99", fmtMs(r.Latency.P99), "99 in 100 finished faster; 1 in 100 waited longer. This is the")
	row("", "", "slow end users notice: one page load makes dozens of requests.")
	row("req/s", strconv.FormatFloat(r.Throughput, 'f', 1, 64), fmt.Sprintf("requests completed per second (throughput). brench aimed for %d.", o.rate))
	if r.ServiceTime != nil {
		row("service p99", fmtMs(r.ServiceTime.P99), "the same p99 timed from when each request was actually sent.")
	}

	fmt.Fprintf(w, "\nWhy p99 is not p50\n\n")
	switch {
	case o.stallMs > 0 && r.Latency.P99 > 5*r.Latency.P50 && r.Latency.P99 > 20:
		fmt.Fprintf(w, "  The demo server pauses %d ms every 2 s. brench kept sending %d requests per second\n", o.stallMs, o.rate)
		fmt.Fprintf(w, "  on schedule and timed each one from when it was due, so every request that arrived\n")
		fmt.Fprintf(w, "  during a pause counts its wait. That is why p99 is %s while p50 is %s.\n", fmtMs(r.Latency.P99), fmtMs(r.Latency.P50))
	case o.stallMs > 0:
		fmt.Fprintf(w, "  The demo server paused %d ms every 2 s, but p99 stayed close to p50 here. With a\n", o.stallMs)
		fmt.Fprintf(w, "  short run or a low rate only a few requests land in a pause; try --rate 500 -d 10s.\n")
	default:
		fmt.Fprintf(w, "  The demo server never paused (--stall-ms 0), so p99 stays close to p50.\n")
	}
	fmt.Fprintf(w, "\n  Coordinated omission is the mistake this avoids. A tool that waits for each answer\n")
	fmt.Fprintf(w, "  before sending the next request stops sending while the server is paused, so the\n")
	fmt.Fprintf(w, "  requests real users would have sent during the pause are never measured, and p99\n")
	fmt.Fprintf(w, "  looks far better than what users get.\n")
	if closed != nil {
		fmt.Fprintf(w, "\n  Measured just now on the same server:\n")
		fmt.Fprintf(w, "    %-30sp99 %s\n", "closed loop, 10 connections", fmtMs(closed.Latency.P99))
		fmt.Fprintf(w, "    %-30sp99 %s\n", fmt.Sprintf("fixed rate, %d req/s", o.rate), fmtMs(r.Latency.P99))
		if closed.Latency.P99 > 0 && r.Latency.P99 > 2*closed.Latency.P99 {
			fmt.Fprintf(w, "    The closed-loop p99 is %s lower than what users waited: it sent fewer requests\n", fmtRatio(r.Latency.P99/closed.Latency.P99))
			fmt.Fprintf(w, "    during each pause, so it barely saw them. Use --rate to ask \"what do users wait?\".\n")
		} else {
			fmt.Fprintf(w, "    The two are close this time; a longer run or a higher rate shows the gap more often.\n")
		}
	} else {
		fmt.Fprintf(w, "  See it for yourself: brench quickstart --both\n")
	}

	fmt.Fprintf(w, "\nCan you trust this result?\n\n")
	for _, c := range trustChecks(r) {
		fmt.Fprintf(w, "  %s %s\n", c.mark, c.text)
	}

	fmt.Fprintf(w, "\nNext steps\n\n")
	fmt.Fprintf(w, "  brench init                          answer a few questions, get a config for your service\n")
	fmt.Fprintf(w, "  brench doctor https://your.service   check this machine and the target first\n")
	fmt.Fprintf(w, "  brench https://your.service --rate 50 -d 30s\n")
	fmt.Fprintf(w, "      the same test on your own service (add --allow-private for localhost)\n")
	fmt.Fprintf(w, "  brench help glossary                 p50, p99, open and closed load in one page\n")
	if o.jsonOut != "" {
		fmt.Fprintf(w, "\n  Saved the full report to %s (open it with: brench report %s --html report.html)\n", o.jsonOut, o.jsonOut)
	}
}

type trustCheck struct{ mark, text string }

// trustChecks are the honest caveats for a run, in plain words.
func trustChecks(r models.FinalResult) []trustCheck {
	var out []trustCheck
	ok := func(s string) { out = append(out, trustCheck{"[ok]", s}) }
	warn := func(s string) { out = append(out, trustCheck{"[! ]", s}) }
	n := r.Latency.Count
	if n == 0 {
		n = r.Metrics.TotalRequests
	}
	switch {
	case n >= 10000:
		ok(fmt.Sprintf("%s requests: enough for a stable p99 and p99.9.", fmtInt(n)))
	case n >= 1000:
		ok(fmt.Sprintf("%s requests: enough for p99 (p99.9 wants 10,000 or more).", fmtInt(n)))
	default:
		warn(fmt.Sprintf("only %s requests: p99 rests on fewer than 10 slow ones. Run longer or faster.", fmtInt(n)))
	}
	if failed := r.Metrics.FailedRequests; failed > 0 {
		warn(fmt.Sprintf("%s requests failed (%.2f%%): latency of failures can look fast. Fix errors first.", fmtInt(failed), 100-r.SuccessRate))
	} else {
		ok("no failed requests.")
	}
	if r.Omission != nil && r.Omission.DroppedIterations > 0 {
		warn(fmt.Sprintf("%s requests were due but could not be sent (too many open): the server could not keep up with the rate.", fmtInt(r.Omission.DroppedIterations)))
	} else if r.Omission != nil {
		ok("every scheduled request was sent; none were dropped.")
	}
	if r.TargetRPS > 0 && r.Throughput < 0.9*r.TargetRPS {
		warn(fmt.Sprintf("throughput %.0f req/s is below the %.0f req/s asked for.", r.Throughput, r.TargetRPS))
	}
	warn("the server ran on this machine, so it shared CPUs with brench. Fine for learning; for real numbers run brench on a different machine than the server.")
	if r.DurationSec < 20 {
		warn(fmt.Sprintf("%.0f s is short. Real tests run 30 s to a few minutes, with --warmup 5s, and more than once.", r.DurationSec))
	}
	return out
}

func fmtRatio(x float64) string {
	if x >= 10 {
		return strconv.FormatFloat(x, 'f', 0, 64) + "x"
	}
	return strconv.FormatFloat(x, 'f', 1, 64) + "x"
}
