package models

import "time"

// LLMRun is the result of `brench llm`: benchmarking an OpenAI-compatible
// streaming endpoint (POST /v1/chat/completions, stream=true) such as vLLM,
// Ollama, llama.cpp server, OpenRouter, Groq or OpenAI. Served at
// GET /api/llm/{id}. API keys are never stored.
type LLMRun struct {
	SchemaVersion int          `json:"schemaVersion"`
	ID            string       `json:"id"`
	Name          string       `json:"name,omitempty"`
	CreatedAt     time.Time    `json:"createdAt"`
	Status        string       `json:"status"`
	Config        LLMConfig    `json:"config"`
	Levels        []LLMLevel   `json:"levels"` // one per concurrency level in the sweep
	Verdict       string       `json:"verdict"`
	Environment   *Environment `json:"environment,omitempty"`
	Error         string       `json:"error,omitempty"`
	// Goodput is the SLO reading of the sweep (LLMConfig.SLO set). Optional.
	Goodput *LLMGoodput `json:"goodput,omitempty"`
}

// LLMGoodput says which concurrency levels met the per-request SLO.
type LLMGoodput struct {
	Spec       string  `json:"spec"`       // the SLO, canonical
	Attainment float64 `json:"attainment"` // percent of requests that must be good
	// BestConcurrency is the highest level that met the SLO, 0 when none
	// did; BestGoodPerSec its good requests per second.
	BestConcurrency int     `json:"bestConcurrency"`
	BestGoodPerSec  float64 `json:"bestGoodPerSec,omitempty"`
	// PeakGoodPerSec and PeakConcurrency: the level with the most good
	// requests per second, met or not.
	PeakGoodPerSec  float64 `json:"peakGoodPerSec,omitempty"`
	PeakConcurrency int     `json:"peakConcurrency,omitempty"`
}

type LLMConfig struct {
	BaseURL          string  `json:"baseUrl"` // e.g. http://127.0.0.1:11434/v1
	Model            string  `json:"model"`
	Prompt           string  `json:"prompt,omitempty"`    // or a built-in prompt set
	PromptSet        string  `json:"promptSet,omitempty"` // "short", "medium", "long"
	MaxTokens        int     `json:"maxTokens"`
	Concurrency      []int   `json:"concurrency"`                // sweep, e.g. [1, 4, 16]
	DurationSeconds  int     `json:"durationSeconds"`            // per level
	RequestsPerLevel int     `json:"requestsPerLevel,omitempty"` // alternative to duration
	TimeoutSeconds   int     `json:"timeoutSeconds"`
	Temperature      float64 `json:"temperature"`
	// SLO is the per-request goodput objective, e.g. "ttft<500ms,itl<50ms"
	// (canonical form). A request is good when it succeeded and met every
	// check. Optional.
	SLO string `json:"slo,omitempty"`
	// SLOAttainment is the share of good requests, in percent, a level
	// needs to count as meeting the SLO (default 99). Set with SLO.
	SLOAttainment float64 `json:"sloAttainment,omitempty"`
}

// LLMLevel is one concurrency level. Token counts come from the server's usage
// field when present, otherwise from counting streamed content chunks
// (TokensEstimated = true).
type LLMLevel struct {
	Concurrency           int          `json:"concurrency"`
	Requests              int64        `json:"requests"`
	Failed                int64        `json:"failed"`
	TTFT                  LatencyStats `json:"ttft"`                  // request sent -> first content token
	ITL                   LatencyStats `json:"itl"`                   // gap between consecutive tokens
	E2E                   LatencyStats `json:"e2e"`                   // request sent -> stream done
	OutputTokensPerSec    float64      `json:"outputTokensPerSec"`    // aggregate across all streams
	PerStreamTokensPerSec LatencyStats `json:"perStreamTokensPerSec"` // distribution over requests (not ms)
	PromptTokens          int64        `json:"promptTokens"`
	OutputTokens          int64        `json:"outputTokens"`
	TokensEstimated       bool         `json:"tokensEstimated"`
	// Chunks counts streamed content chunks of successful requests. ITL is the
	// gap between chunks, so when Chunks < OutputTokens the server batches
	// several tokens per chunk and ITL is a per-chunk gap.
	Chunks int64 `json:"chunks"`
	// WallSeconds is the level's wall time (start to last stream finished), the
	// denominator of OutputTokensPerSec.
	WallSeconds float64          `json:"wallSeconds"`
	StatusCodes map[int]int64    `json:"statusCodes"`
	Errors      map[string]int64 `json:"errors,omitempty"`
	// Goodput fields, with an SLO only (LLMConfig.SLO). Good counts the
	// requests that succeeded and met every check; GoodPerSec and
	// GoodTokensPerSec divide by WallSeconds like OutputTokensPerSec.
	Good             int64   `json:"good,omitempty"`
	GoodPct          float64 `json:"goodPct,omitempty"` // Good / Requests, percent
	GoodPerSec       float64 `json:"goodPerSec,omitempty"`
	GoodTokensPerSec float64 `json:"goodTokensPerSec,omitempty"`
	MeetsSLO         bool    `json:"meetsSlo,omitempty"` // GoodPct >= SLOAttainment
}
