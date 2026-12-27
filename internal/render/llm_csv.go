package render

import (
	"encoding/csv"
	"io"
	"sort"
	"strconv"

	"github.com/samanx10/brench/internal/models"
)

// LLMLevelsCSVHeader is the header row of LLMLevelsCSV: one row per
// concurrency level of a brench llm sweep. Times are milliseconds (TTFT
// from the request to the first content token, ITL between streamed
// tokens, E2E to the end of the stream); output_tok_per_s is all streams
// together over the level's wall time, stream_tok_per_s_p50 the median
// single stream after its first token.
var LLMLevelsCSVHeader = []string{"concurrency", "requests", "failed",
	"ttft_p50_ms", "ttft_p99_ms", "itl_p50_ms", "itl_p99_ms", "e2e_p50_ms", "e2e_p99_ms",
	"output_tok_per_s", "stream_tok_per_s_p50", "output_tokens", "prompt_tokens", "tokens_estimated", "wall_s"}

// LLMGoodputCSVColumns follow LLMLevelsCSVHeader when the run had an SLO
// (brench llm --slo): good requests, their share in percent, good requests
// and good output tokens per second, and whether the level met the SLO.
var LLMGoodputCSVColumns = []string{"good", "good_pct", "good_per_s", "good_tok_per_s", "meets_slo"}

// LLMLevelsCSV writes an LLM run's levels as CSV, lowest concurrency first.
func LLMLevelsCSV(w io.Writer, run models.LLMRun) error {
	if len(run.Levels) == 0 {
		return ErrNoCSVData
	}
	ls := append([]models.LLMLevel(nil), run.Levels...)
	sort.SliceStable(ls, func(i, j int) bool { return ls[i].Concurrency < ls[j].Concurrency })
	cw := csv.NewWriter(w)
	slo := run.Goodput != nil
	head := LLMLevelsCSVHeader
	if slo {
		head = append(append([]string(nil), head...), LLMGoodputCSVColumns...)
	}
	_ = cw.Write(head)
	for _, l := range ls {
		row := []string{strconv.Itoa(l.Concurrency), csvInt(l.Requests), csvInt(l.Failed),
			csvFloat(l.TTFT.P50), csvFloat(l.TTFT.P99), csvFloat(l.ITL.P50), csvFloat(l.ITL.P99), csvFloat(l.E2E.P50), csvFloat(l.E2E.P99),
			csvFloat(l.OutputTokensPerSec), csvFloat(l.PerStreamTokensPerSec.P50), csvInt(l.OutputTokens), csvInt(l.PromptTokens),
			strconv.FormatBool(l.TokensEstimated), csvFloat(l.WallSeconds)}
		if slo {
			row = append(row, csvInt(l.Good), csvFloat(l.GoodPct), csvFloat(l.GoodPerSec), csvFloat(l.GoodTokensPerSec), strconv.FormatBool(l.MeetsSLO))
		}
		_ = cw.Write(row)
	}
	cw.Flush()
	return cw.Error()
}
