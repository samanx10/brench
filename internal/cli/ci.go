package cli

import (
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/samanx10/brench/internal/baseline"
	"github.com/samanx10/brench/internal/compare"
	"github.com/samanx10/brench/internal/gate"
	"github.com/samanx10/brench/internal/insights"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/slo"
)

// CI output: inside GitHub Actions brench run, vs and gate append their
// Markdown summary to $GITHUB_STEP_SUMMARY, write key numbers to
// $GITHUB_OUTPUT and print ::error/::warning annotations for SLO misses,
// regressions and critical findings. --github-summary FILE writes the
// summary to FILE anywhere; --no-ci-output or BRENCH_CI_OUTPUT=off turns it
// all off. Nothing is written outside CI unless asked for.

// ciEnvOff is the environment switch for --no-ci-output.
const ciEnvOff = "BRENCH_CI_OUTPUT"

// ciOut is where a command's CI output goes; the zero value writes nothing.
type ciOut struct {
	summary  string // append the Markdown summary here
	output   string // append key=value lines here ($GITHUB_OUTPUT)
	annotate bool   // print GitHub workflow-command annotations on stderr
	w        io.Writer
}

// ciOff reports whether v turns CI output off.
func ciOff(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "off", "0", "false", "no", "none":
		return true
	}
	return false
}

// ciTargets decides the CI output of one command. mdPaths are the --md
// paths the user gave: a summary they already send to the job summary
// (--md "$GITHUB_STEP_SUMMARY", or --md - >> "$GITHUB_STEP_SUMMARY") is not
// appended twice.
func (a *App) ciTargets(githubSummary string, off bool, mdPaths ...string) ciOut {
	if off || ciOff(a.getenv(ciEnvOff)) {
		return ciOut{}
	}
	c := ciOut{
		summary:  a.getenv("GITHUB_STEP_SUMMARY"),
		output:   a.getenv("GITHUB_OUTPUT"),
		annotate: a.getenv("GITHUB_ACTIONS") == "true",
		w:        a.stderr,
	}
	if githubSummary != "" {
		c.summary = githubSummary
	}
	if c.summary == "" && c.output == "" && !c.annotate {
		return ciOut{}
	}
	if c.summary != "" {
		for _, p := range mdPaths {
			if p == "" {
				continue
			}
			if p == "-" && a.stdoutIs(c.summary) || p != "-" && (p == c.summary || samePath(p, c.summary)) {
				c.summary = ""
				break
			}
		}
	}
	return c
}

// stdoutIs reports whether stdout is the file at path (brench ... >> path).
func (a *App) stdoutIs(path string) bool {
	f, ok := a.stdout.(*os.File)
	if !ok {
		return false
	}
	si, err := f.Stat()
	if err != nil {
		return false
	}
	pi, err := os.Stat(path)
	return err == nil && os.SameFile(si, pi)
}

// writeSummary appends a Markdown summary. A failure is a warning: the
// result is already in the report and the other outputs.
func (c ciOut) writeSummary(render func(io.Writer) error) {
	if c.summary == "" {
		return
	}
	f, err := os.OpenFile(c.summary, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err == nil {
		err = render(f)
		if err == nil {
			_, err = io.WriteString(f, "\n")
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil && c.w != nil {
		fmt.Fprintf(c.w, "warning: could not write the job summary %s: %v\n", c.summary, err)
	}
}

// setOutputs appends key=value lines ($GITHUB_OUTPUT). Values are single
// line: numbers, true/false and short words.
func (c ciOut) setOutputs(kv [][2]string) {
	if c.output == "" || len(kv) == 0 {
		return
	}
	var b strings.Builder
	for _, p := range kv {
		v := strings.NewReplacer("\r", " ", "\n", " ").Replace(p[1])
		fmt.Fprintf(&b, "%s=%s\n", p[0], v)
	}
	f, err := os.OpenFile(c.output, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err == nil {
		_, err = io.WriteString(f, b.String())
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil && c.w != nil {
		fmt.Fprintf(c.w, "warning: could not write the step outputs %s: %v\n", c.output, err)
	}
}

// annotation prints one GitHub annotation (level error, warning or notice).
func (c ciOut) annotation(level, title, msg string) {
	if !c.annotate || c.w == nil {
		return
	}
	fmt.Fprintln(c.w, annotationLine(level, title, msg))
}

// annotationLine formats ::level title=T::message with the escaping the
// runner expects: % CR LF in the message, plus : and , in properties.
func annotationLine(level, title, msg string) string {
	data := strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A")
	prop := strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A", ":", "%3A", ",", "%2C")
	return fmt.Sprintf("::%s title=%s::%s", level, prop.Replace(title), data.Replace(msg))
}

// num formats a number for $GITHUB_OUTPUT: at most 3 decimals, no exponent.
func num(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "0"
	}
	return strconv.FormatFloat(math.Round(v*1000)/1000, 'f', -1, 64)
}

// ciRun writes the CI output of a finished run with exit code code.
func (a *App) ciRun(c ciOut, safe models.FinalResult, code int) {
	if c == (ciOut{}) {
		return
	}
	c.writeSummary(func(w io.Writer) error { return writeMarkdown(w, safe, a.runHist) })
	errRate := 0.0
	if safe.Metrics.TotalRequests > 0 {
		errRate = 100 * float64(safe.Metrics.FailedRequests) / float64(safe.Metrics.TotalRequests)
	}
	sloPass := ""
	if safe.SLO != nil {
		sloPass = strconv.FormatBool(safe.SLO.Pass)
	}
	// checks_pass_rate is the percent of response-check evaluations that
	// passed (the --slo checks metric); empty without checks.
	checksRate := ""
	var passes, fails int64
	for _, ck := range safe.Checks {
		passes, fails = passes+ck.Passes, fails+ck.Fails
	}
	if passes+fails > 0 {
		checksRate = num(100 * float64(passes) / float64(passes+fails))
		if fails > 0 && checksRate == "100" {
			checksRate = "99.999" // never round a failed check away
		}
	}
	result := "pass"
	if code != ExitOK {
		result = "fail"
	}
	kv := [][2]string{
		{"p50_ms", num(safe.Latency.P50)}, {"p95_ms", num(safe.Latency.P95)}, {"p99_ms", num(safe.Latency.P99)},
		{"rps", num(safe.Throughput)}, {"error_rate", num(errRate)}, {"requests", strconv.FormatInt(safe.Metrics.TotalRequests, 10)},
		{"slo_pass", sloPass}, {"checks_pass_rate", checksRate},
	}
	if safe.Aborted != nil {
		kv = append(kv, [2]string{"slo_aborted", "true"})
	}
	if safe.Baseline != nil {
		kv = append(kv, [2]string{"baseline_regressed", strconv.FormatBool(safe.Baseline.Regressed)})
		for _, m := range safe.Baseline.Metrics {
			if m.Name == baseline.P99 {
				kv = append(kv, [2]string{"baseline_p99_change", num(m.Change)})
			}
		}
	}
	kv = append(kv, [2]string{"result", result}, [2]string{"exit_code", strconv.Itoa(code)})
	c.setOutputs(kv)

	if !c.annotate {
		return
	}
	if safe.Test.Status == models.StatusFailed {
		msg := "the run failed"
		if safe.Test.Error != "" {
			msg += ": " + safe.Test.Error
		}
		c.annotation("error", "brench", msg)
	}
	if a := safe.Aborted; a != nil {
		c.annotation("error", "brench SLO", a.Reason)
	}
	if safe.SLO != nil {
		for _, ch := range safe.SLO.Checks {
			if !ch.Pass {
				c.annotation("error", "brench SLO", "SLO missed: "+slo.Describe(ch))
			}
		}
	}
	if safe.Assertions != nil && !safe.Assertions.Passed {
		for _, f := range safe.Assertions.Failures {
			c.annotation("error", "brench assertion", f)
		}
	}
	if safe.Baseline != nil {
		for _, l := range baseline.Regressions(*safe.Baseline) {
			c.annotation("error", "brench baseline", l)
		}
	}
	for _, f := range insights.AnalyzeWith(safe, insights.Extra{History: a.runHist}).Findings {
		switch f.ID {
		case "slo", "assertions", "baseline", "run-failed":
			continue // annotated above, one line per check
		}
		if f.Severity == insights.Critical {
			msg := f.Title
			if f.Next != "" {
				msg += ". Next: " + f.Next
			}
			c.annotation("warning", "brench insight", msg)
		}
	}
}

// ciVs writes the CI output of brench vs (it never fails a build).
func (a *App) ciVs(c ciOut, safe models.Comparison) {
	if c == (ciOut{}) {
		return
	}
	c.writeSummary(func(w io.Writer) error { return compare.WriteMarkdown(w, safe) })
	winner := safe.Winner
	if winner == "" {
		winner = "none"
	}
	c.setOutputs([][2]string{{"vs_winner", winner}, {"vs_verdict", safe.Verdict}})
	if safe.Verdict != "" {
		c.annotation("notice", "brench vs", safe.Verdict)
	}
}

// ciGate writes the CI output of brench gate.
func (a *App) ciGate(c ciOut, rep gate.Report, code int) {
	if c == (ciOut{}) {
		return
	}
	c.writeSummary(func(w io.Writer) error { return gate.WriteMarkdown(w, rep) })
	c.setOutputs([][2]string{
		{"gate_status", rep.Status}, {"regressed", strconv.FormatBool(rep.Regressed)},
		{"noisy", strconv.FormatBool(rep.Noisy)}, {"exit_code", strconv.Itoa(code)},
	})
	switch {
	case rep.Regressed:
		c.annotation("error", "brench gate", "performance regression: "+rep.Verdict)
	case rep.Noisy:
		c.annotation("warning", "brench gate", "too noisy to judge: "+rep.Verdict)
	}
}
