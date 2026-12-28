package find

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

// WriteText prints the terminal report: the steps (unless steps is false:
// they are on the screen already), the verdict, the capacity model when it
// fits and the caveats. width wraps long lines (0: 80 columns).
func WriteText(w io.Writer, r Result, width int, steps bool) {
	if width <= 0 {
		width = 80
	}
	fmt.Fprintf(w, "\nbrench find  %s\n", r.URL)
	fmt.Fprintf(w, "SLO %s · %d s per step after %d s warmup%s\n", r.SLO, r.StepSeconds, r.WarmupSec, fromAgents(r))
	fmt.Fprintf(w, "start %s %s, max %s, stop within %.0f%%\n\n", fmtInt(r.Start), r.unit(), fmtInt(r.Max), 100*r.Precision)
	if len(r.Steps) > 0 && steps {
		fmt.Fprintln(w, StepHeader())
		for _, s := range r.Steps {
			fmt.Fprintln(w, StepLine(s))
		}
		fmt.Fprintln(w)
		if r.unit() == "req/s" {
			fmt.Fprintln(w, "  rate: requests per second sent on a fixed schedule; reached: the rate measured.")
		} else {
			fmt.Fprintln(w, "  rate: iterations per second (each sends every step) on a fixed schedule;")
			fmt.Fprintln(w, "  reached: the iterations per second measured.")
		}
		fmt.Fprintln(w, "  p50/p99 from each request's scheduled send time (queueing counts).")
		fmt.Fprintln(w, "  in flight: requests/s x mean service time (Little's law).")
		fmt.Fprintln(w)
	}
	for _, l := range wrap("Verdict: "+r.Verdict, width-2) {
		fmt.Fprintln(w, l)
	}
	if c := r.Capacity; c != nil {
		fmt.Fprintln(w)
		for _, l := range wrap(c.Title+". "+c.Detail, width-2) {
			fmt.Fprintln(w, l)
		}
	}
	for _, c := range r.Caveats {
		fmt.Fprintln(w)
		for _, l := range wrap("Note: "+c, width-2) {
			fmt.Fprintln(w, l)
		}
	}
}

// StepHeader and StepLine are the table's rows (also the live progress).
func StepHeader() string {
	return fmt.Sprintf("  %4s %8s %9s %9s %9s %7s %9s %6s  %s", "step", "rate", "reached", "p50", "p99", "errors", "in flight", "cpu", "result")
}

func StepLine(s Step) string {
	res := "pass"
	if !s.Pass {
		res = "FAIL " + s.Why
		if s.ClientLimited {
			// the verdict blames brench for this step: so does its row
			res = "FAIL, brench-limited: " + lowerFirst(s.Cause)
		}
	}
	if s.Repeated {
		res = "brench-limited, run again: " + lowerFirst(s.Cause)
	}
	cpu := "-"
	if s.ClientCPUPct > 0 {
		cpu = fmt.Sprintf("%.0f%%", s.ClientCPUPct)
	}
	return fmt.Sprintf("  %4d %8s %9s %9s %9s %7s %9s %6s  %s", s.N, fmtInt(s.Rate), fmtRate(s.Achieved), fmtMs(s.P50Ms), fmtMs(s.P99Ms),
		fmtPct(s.ErrorPct), strconv.FormatFloat(s.InFlight, 'f', 1, 64), cpu, res)
}

// WriteMarkdown writes the search as a Markdown table and verdict (PRs,
// capacity docs).
func WriteMarkdown(w io.Writer, r Result) {
	fmt.Fprintf(w, "### brench find: `%s`\n\n", md(r.URL))
	fmt.Fprintf(w, "SLO `%s`, %d s per step after %d s warmup%s.\n\n", md(r.SLO), r.StepSeconds, r.WarmupSec, fromAgents(r))
	fmt.Fprintf(w, "| Step | Rate | Reached %s | p50 | p99 | Errors | In flight | brench CPU | Result |\n", r.unit())
	fmt.Fprintln(w, "|---:|---:|---:|---:|---:|---:|---:|---:|---|")
	for _, s := range r.Steps {
		res := "pass"
		if !s.Pass {
			res = "**fail**: " + md(s.Why)
			if s.ClientLimited {
				res = "**fail**, brench-limited: " + md(lowerFirst(s.Cause))
			}
		}
		if s.Repeated {
			res = "brench-limited, run again: " + md(lowerFirst(s.Cause))
		}
		cpu := ""
		if s.ClientCPUPct > 0 {
			cpu = fmt.Sprintf("%.0f%%", s.ClientCPUPct)
		}
		fmt.Fprintf(w, "| %d | %s | %s | %s | %s | %s | %.1f | %s | %s |\n", s.N, fmtInt(s.Rate), fmtRate(s.Achieved), fmtMs(s.P50Ms), fmtMs(s.P99Ms), fmtPct(s.ErrorPct), s.InFlight, cpu, res)
	}
	fmt.Fprintf(w, "\n**%s**\n", md(r.Verdict))
	if c := r.Capacity; c != nil {
		fmt.Fprintf(w, "\n%s. %s\n", md(c.Title), md(c.Detail))
	}
	for _, c := range r.Caveats {
		fmt.Fprintf(w, "\n> %s\n", md(c))
	}
	if e := r.Environment; e != nil && e.BrenchVersion != "" {
		fmt.Fprintf(w, "\n<sub>brench %s, %s, %s/%s, %d CPUs.</sub>\n", md(e.BrenchVersion), md(e.GoVersion), e.OS, e.Arch, e.CPUs)
	}
}

// fromAgents is " · from 3 agents" for a distributed search, else "".
func fromAgents(r Result) string {
	if r.Agents <= 0 {
		return ""
	}
	if r.Agents == 1 {
		return " · from 1 agent"
	}
	return fmt.Sprintf(" · from %d agents", r.Agents)
}

// WriteJSON writes the result as indented JSON.
func WriteJSON(w io.Writer, r Result) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}

func md(s string) string {
	return strings.NewReplacer("|", "\\|", "<", "&lt;", ">", "&gt;", "`", "'").Replace(s)
}

func wrap(s string, n int) []string {
	var out []string
	line := ""
	for _, word := range strings.Fields(s) {
		if line != "" && len(line)+1+len(word) > n {
			out = append(out, line)
			line = "  " + word
			continue
		}
		if line == "" {
			line = word
		} else {
			line += " " + word
		}
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}

func fmtMs(v float64) string {
	switch {
	case math.IsNaN(v) || v < 0:
		return "n/a"
	case v == 0:
		return "0 ms"
	case v < 1:
		return strconv.FormatFloat(v, 'f', 3, 64) + " ms"
	case v < 10:
		return strconv.FormatFloat(v, 'f', 2, 64) + " ms"
	case v < 100:
		return strconv.FormatFloat(v, 'f', 1, 64) + " ms"
	case v < 1000:
		return strconv.FormatFloat(v, 'f', 0, 64) + " ms"
	case v < 10000:
		return strconv.FormatFloat(v/1000, 'f', 2, 64) + " s"
	}
	return strconv.FormatFloat(v/1000, 'f', 1, 64) + " s"
}

func fmtRate(v float64) string {
	if v < 100 {
		return strconv.FormatFloat(v, 'f', 1, 64)
	}
	return fmtInt(int(math.Round(v)))
}

func fmtPct(v float64) string {
	switch {
	case v == 0:
		return "0%"
	case v < 0.1:
		return "<0.1%"
	case v < 10 && v != math.Trunc(v):
		return strconv.FormatFloat(v, 'f', 1, 64) + "%"
	}
	return strconv.FormatFloat(v, 'f', 0, 64) + "%"
}

func fmtInt(n int) string {
	s := strconv.Itoa(n)
	if n < 0 {
		return "-" + fmtInt(-n)
	}
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return b.String()
}
