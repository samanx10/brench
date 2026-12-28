package llm

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/samanx10/brench/internal/models"
)

// WriteText prints the terminal report.
func WriteText(w io.Writer, run models.LLMRun) {
	c := run.Config
	fmt.Fprintf(w, "\nbrench llm  %s  model %s\n", c.BaseURL, c.Model)
	src := "prompt set " + c.PromptSet
	if c.PromptSet == "" {
		src = "custom prompt"
	}
	per := fmt.Sprintf("%ds per level", c.DurationSeconds)
	if c.RequestsPerLevel > 0 {
		per = fmt.Sprintf("%d requests per level", c.RequestsPerLevel)
	}
	fmt.Fprintf(w, "%s, max_tokens %d, %s, status %s\n\n", src, c.MaxTokens, per, run.Status)
	if run.Error != "" {
		fmt.Fprintf(w, "error: %s\n", run.Error)
		return
	}
	fmt.Fprintf(w, "%5s %6s %6s  %9s %9s  %8s %8s  %9s  %10s %9s\n", "conc", "reqs", "fail", "TTFT p50", "TTFT p99", "ITL p50", "ITL p99", "E2E p50", "tok/s all", "tok/s 1x")
	for _, l := range run.Levels {
		est := ""
		if l.TokensEstimated {
			est = "*"
		}
		fmt.Fprintf(w, "%5d %6d %6d  %9s %9s  %8s %8s  %9s  %9s%s %9s\n", l.Concurrency, l.Requests, l.Failed,
			msOf(l.TTFT, l.TTFT.P50), msOf(l.TTFT, l.TTFT.P99), msOf(l.ITL, l.ITL.P50), msOf(l.ITL, l.ITL.P99), msOf(l.E2E, l.E2E.P50),
			tokRate(l, l.OutputTokensPerSec), est, tokRate(l, l.PerStreamTokensPerSec.P50))
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "  TTFT: request sent to the first content token (what a user waits before text appears).")
	fmt.Fprintln(w, "  ITL: gap between consecutive streamed tokens (how smooth the text flows).")
	fmt.Fprintln(w, "  tok/s all: output tokens of all streams per second of the level; tok/s 1x: median speed of one stream after its first token.")
	if anyEstimated(run.Levels) {
		fmt.Fprintln(w, "  * tokens estimated from streamed chunks; the server sent no usage.")
	}
	for _, l := range run.Levels {
		if len(l.Errors) > 0 {
			fmt.Fprintf(w, "  errors at concurrency %d: %s\n", l.Concurrency, errList(l.Errors))
		}
	}
	if g := run.Goodput; g != nil {
		fmt.Fprintf(w, "\nGoodput  SLO %s, met by a level when %s%% of its requests are good\n", g.Spec, strconv.FormatFloat(g.Attainment, 'f', -1, 64))
		fmt.Fprintf(w, "%5s %8s %7s %9s %11s  %s\n", "conc", "good", "good %", "good/s", "good tok/s", "meets SLO")
		for _, l := range run.Levels {
			meets := "no"
			if l.MeetsSLO {
				meets = "yes"
			}
			fmt.Fprintf(w, "%5d %8d %6s%% %9.2f %11.1f  %s\n", l.Concurrency, l.Good, strconv.FormatFloat(l.GoodPct, 'f', -1, 64), l.GoodPerSec, l.GoodTokensPerSec, meets)
		}
		fmt.Fprintln(w, "  good: a request that finished and met every check (ttft: its first token; itl: its mean gap between tokens; e2e: the whole stream).")
	}
	fmt.Fprintf(w, "\n%s\n", run.Verdict)
}

// WriteMarkdown writes a Markdown summary (for PRs, issues, READMEs).
func WriteMarkdown(w io.Writer, run models.LLMRun) {
	c := run.Config
	fmt.Fprintf(w, "### brench llm: `%s` on `%s`\n\n", mdEscape(c.Model), mdEscape(c.BaseURL))
	fmt.Fprintln(w, "| Concurrency | Requests | Failed | TTFT p50 | TTFT p99 | ITL p50 | ITL p99 | E2E p50 | Output tok/s | Per-stream tok/s (p50) |")
	fmt.Fprintln(w, "|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|")
	for _, l := range run.Levels {
		est := ""
		if l.TokensEstimated {
			est = " (est.)"
		}
		fmt.Fprintf(w, "| %d | %d | %d | %s | %s | %s | %s | %s | %s%s | %s |\n", l.Concurrency, l.Requests, l.Failed,
			msOf(l.TTFT, l.TTFT.P50), msOf(l.TTFT, l.TTFT.P99), msOf(l.ITL, l.ITL.P50), msOf(l.ITL, l.ITL.P99), msOf(l.E2E, l.E2E.P50),
			tokRate(l, l.OutputTokensPerSec), est, tokRate(l, l.PerStreamTokensPerSec.P50))
	}
	if g := run.Goodput; g != nil {
		fmt.Fprintf(w, "\nGoodput, SLO `%s` (a level meets it when %s%% of its requests are good):\n\n", mdEscape(g.Spec), strconv.FormatFloat(g.Attainment, 'f', -1, 64))
		fmt.Fprintln(w, "| Concurrency | Good | Good % | Good req/s | Good tok/s | Meets SLO |")
		fmt.Fprintln(w, "|---:|---:|---:|---:|---:|---|")
		for _, l := range run.Levels {
			meets := "no"
			if l.MeetsSLO {
				meets = "yes"
			}
			fmt.Fprintf(w, "| %d | %d | %s%% | %.2f | %.1f | %s |\n", l.Concurrency, l.Good, strconv.FormatFloat(l.GoodPct, 'f', -1, 64), l.GoodPerSec, l.GoodTokensPerSec, meets)
		}
	}
	fmt.Fprintf(w, "\n%s\n", mdEscape(run.Verdict))
	if e := run.Environment; e != nil {
		fmt.Fprintf(w, "\n<sub>brench %s, %s, %s/%s, %d CPUs. TTFT = request sent to first content token; ITL = gap between streamed tokens.</sub>\n", e.BrenchVersion, e.GoVersion, e.OS, e.Arch, e.CPUs)
	}
}

// msOf formats one quantile of a latency, or "-" when nothing was
// measured: a level where every request failed has no TTFT, and "0.0 ms"
// would read as instant.
func msOf(st models.LatencyStats, v float64) string {
	if st.Count == 0 {
		return "-"
	}
	return ms(v)
}

// tokRate formats a tokens-per-second figure, or "-" when no request of
// the level succeeded.
func tokRate(l models.LLMLevel, v float64) string {
	if l.Requests-l.Failed <= 0 {
		return "-"
	}
	return strconv.FormatFloat(v, 'f', 1, 64)
}

func anyEstimated(ls []models.LLMLevel) bool {
	for _, l := range ls {
		if l.TokensEstimated {
			return true
		}
	}
	return false
}

func errList(m map[string]int64) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s %d", k, m[k])
	}
	return strings.Join(parts, ", ")
}

func mdEscape(s string) string {
	return strings.NewReplacer("|", "\\|", "<", "&lt;", ">", "&gt;", "`", "'").Replace(s)
}
