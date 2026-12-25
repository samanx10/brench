package llm

import (
	"fmt"
	"sort"

	"github.com/samanx10/brench/internal/models"
)

// scalingGain is the minimum throughput gain over the previous level, as a
// fraction, for a level to count as "still scaling".
const scalingGain = 0.10

// Knee returns the concurrency after which aggregate throughput stops
// scaling: the last level before the first one that gained less than 10%
// over its predecessor. ok is false when throughput scales across the sweep
// (or there are fewer than two usable levels).
func Knee(levels []models.LLMLevel) (concurrency int, ok bool) {
	ls := usable(levels)
	for i := 1; i < len(ls); i++ {
		if ls[i].OutputTokensPerSec < ls[i-1].OutputTokensPerSec*(1+scalingGain) {
			return ls[i-1].Concurrency, true
		}
	}
	return 0, false
}

func usable(levels []models.LLMLevel) []models.LLMLevel {
	var ls []models.LLMLevel
	for _, l := range levels {
		if l.Requests > l.Failed {
			ls = append(ls, l)
		}
	}
	sort.Slice(ls, func(i, j int) bool { return ls[i].Concurrency < ls[j].Concurrency })
	return ls
}

// Verdict is a one-paragraph plain-English reading of the sweep.
func Verdict(levels []models.LLMLevel) string {
	ls := usable(levels)
	if len(ls) == 0 {
		if len(levels) == 0 {
			return "No level finished."
		}
		return "Every request failed; no latency or throughput could be measured."
	}
	best := ls[0]
	for _, l := range ls {
		if l.OutputTokensPerSec > best.OutputTokensPerSec {
			best = l
		}
	}
	first := ls[0]
	s := fmt.Sprintf("At concurrency %d: TTFT p50 %s, %.1f tokens/s per stream.", first.Concurrency, ms(first.TTFT.P50), first.PerStreamTokensPerSec.P50)
	if len(ls) > 1 {
		if k, ok := Knee(ls); ok {
			var next models.LLMLevel
			for _, l := range ls {
				if l.Concurrency > k {
					next = l
					break
				}
			}
			s += fmt.Sprintf(" Throughput stops scaling after concurrency %d (%.0f tok/s; %.0f tok/s at %d) while TTFT p50 goes to %s.",
				k, levelAt(ls, k).OutputTokensPerSec, next.OutputTokensPerSec, next.Concurrency, ms(next.TTFT.P50))
		} else {
			s += fmt.Sprintf(" Throughput still scales at concurrency %d (%.0f tok/s); try higher levels to find the knee.", ls[len(ls)-1].Concurrency, ls[len(ls)-1].OutputTokensPerSec)
		}
		s += fmt.Sprintf(" Peak: %.0f output tokens/s at concurrency %d.", best.OutputTokensPerSec, best.Concurrency)
	}
	var failed, total int64
	estimated := false
	for _, l := range levels {
		failed += l.Failed
		total += l.Requests
		estimated = estimated || l.TokensEstimated
	}
	if failed > 0 {
		s += fmt.Sprintf(" %d of %d requests failed.", failed, total)
	}
	if estimated {
		s += " Token counts are estimated from streamed chunks (the server sent no usage)."
	}
	return s
}

func levelAt(ls []models.LLMLevel, c int) models.LLMLevel {
	for _, l := range ls {
		if l.Concurrency == c {
			return l
		}
	}
	return models.LLMLevel{}
}

func ms(v float64) string {
	switch {
	case v >= 10000:
		return fmt.Sprintf("%.1f s", v/1000)
	case v >= 100:
		return fmt.Sprintf("%.0f ms", v)
	default:
		return fmt.Sprintf("%.1f ms", v)
	}
}
