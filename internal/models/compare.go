package models

import "time"

// Comparison is the result of `brench vs A B`: two targets measured on the same
// machine with interleaved rounds (A, B, A, B, ...) so drift and noise hit both.
// Written by --json, served at GET /api/compare/{id}, rendered by the UI, the
// terminal, Markdown and the SVG poster. Documented in docs/report-schema.md.
type Comparison struct {
	SchemaVersion int        `json:"schemaVersion"` // = SchemaVersion
	ID            string     `json:"id"`
	Name          string     `json:"name,omitempty"`
	CreatedAt     time.Time  `json:"createdAt"`
	Status        string     `json:"status"` // same lifecycle as Test
	Config        VsConfig   `json:"config"`
	A             VsSide     `json:"a"`
	B             VsSide     `json:"b"`
	Metrics       []VsMetric `json:"metrics"` // p50, p95, p99, p999, throughput, errorRate (+ ttft etc. for llm)
	// Verdict is one plain sentence: "B is 2.9x faster at p99 (95% CI 2.7x–3.1x, p < 0.001)".
	Verdict     string       `json:"verdict"`
	Winner      string       `json:"winner"` // "a", "b" or "" (no significant difference)
	Environment *Environment `json:"environment,omitempty"`
	Error       string       `json:"error,omitempty"`
	// Sequential describes an adaptive comparison (brench vs
	// --until-confident): how many looks it took and why it stopped.
	// Absent for a fixed number of rounds.
	Sequential *VsSequential `json:"sequential,omitempty"`
}

// VsSequential is the stopping record of a sequential comparison. The
// rounds run in batches of Batch per side; after each batch (a "look") p99
// is tested at that look's share of alpha (Pocock-type alpha spending,
// Bonferroni over looks), so stopping early never raises the chance of
// calling noise a difference above alpha.
type VsSequential struct {
	Batch        int     `json:"batch"`        // rounds per side between looks (= config.rounds)
	MaxRounds    int     `json:"maxRounds"`    // rounds per side at most
	RoundsUsed   int     `json:"roundsUsed"`   // rounds per side finished on both sides
	Looks        int     `json:"looks"`        // looks taken
	LooksPlanned int     `json:"looksPlanned"` // looks up to maxRounds
	Spending     string  `json:"spending"`     // "pocock": alpha * ln(1 + (e-1) t)
	NominalAlpha float64 `json:"nominalAlpha"` // alpha the last look's test used
	// Stopped: "difference" (p99 differs clearly), "equivalent" (p99 is
	// within minChange either way), "max-rounds" (no clear answer by
	// maxRounds) or "interrupted".
	Stopped  string   `json:"stopped"`
	Reason   string   `json:"reason"`           // one plain sentence
	Schedule []VsLook `json:"schedule"`         // every planned look
	CILow    float64  `json:"ciLow,omitempty"`  // equivalence interval of p99 B/A at the last look
	CIHigh   float64  `json:"ciHigh,omitempty"` // (level 1 - 2 x nominalAlpha)
}

// VsLook is one planned look of a sequential comparison.
type VsLook struct {
	Rounds int     `json:"rounds"` // rounds per side at this look
	Alpha  float64 `json:"alpha"`  // nominal significance level of this look's test
}

// VsConfig is what both sides share. Each round runs RoundSeconds of load on A,
// then on B (order alternates every round to cancel ordering bias).
type VsConfig struct {
	Base         TestConfig `json:"base"` // executor, rate/concurrency, headers, body, warmup, timeout
	TargetA      string     `json:"targetA"`
	TargetB      string     `json:"targetB"`
	LabelA       string     `json:"labelA"`
	LabelB       string     `json:"labelB"`
	Rounds       int        `json:"rounds"`       // default 6
	RoundSeconds int        `json:"roundSeconds"` // default 10
	Alpha        float64    `json:"alpha"`        // default 0.05
	MinChange    float64    `json:"minChange"`    // default 0.05 (5%)
	// UntilConfident runs Rounds per side at a time and stops as soon as
	// p99 differs clearly or is shown to be within MinChange, up to
	// MaxRounds per side (brench vs --until-confident).
	UntilConfident bool `json:"untilConfident,omitempty"`
	MaxRounds      int  `json:"maxRounds,omitempty"` // default 30 with UntilConfident
}

// VsSide holds one target's merged result plus its per-round summaries.
type VsSide struct {
	Label  string        `json:"label"`
	Target string        `json:"target"`
	Result FinalResult   `json:"result"` // all rounds merged (histograms merged, not averaged)
	Rounds []RoundResult `json:"rounds"`
}

// RoundResult summarises one round of one side.
type RoundResult struct {
	Index      int          `json:"index"`
	StartedAt  time.Time    `json:"startedAt"`
	Throughput float64      `json:"throughput"`
	ErrorRate  float64      `json:"errorRate"` // percent
	Latency    LatencyStats `json:"latency"`
}

// VsMetric compares one metric across rounds with Mann–Whitney U and a bootstrap
// CI of the median ratio B/A. LowerIsBetter decides which side "wins".
type VsMetric struct {
	Name          string    `json:"name"` // "p50", "p95", "p99", "p999", "throughput", "errorRate", ...
	Unit          string    `json:"unit"` // "ms", "req/s", "%"
	LowerIsBetter bool      `json:"lowerIsBetter"`
	A             float64   `json:"a"` // value from the merged result
	B             float64   `json:"b"`
	Ratio         float64   `json:"ratio"` // B / A (median of rounds)
	CILow         float64   `json:"ciLow"`
	CIHigh        float64   `json:"ciHigh"`
	P             float64   `json:"p"`
	Significant   bool      `json:"significant"`
	Better        string    `json:"better"`            // "a", "b" or ""
	RoundsA       []float64 `json:"roundsA,omitempty"` // per-round values used for the test
	RoundsB       []float64 `json:"roundsB,omitempty"`
}
