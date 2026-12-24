package llm

import "time"

// Sample is one finished request as seen by Options.Observe: enough for a
// live view (TTFT percentiles, token rate) without exposing the internals.
type Sample struct {
	OK           bool
	TTFT         time.Duration // request sent to first content token (OK only)
	E2E          time.Duration // request sent to end of stream
	OutputTokens int64
}

func (r result) sample() Sample {
	return Sample{OK: r.ok, TTFT: r.ttft, E2E: r.e2e, OutputTokens: r.outTokens}
}
