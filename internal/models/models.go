// Package models holds the data contract shared by the engine, the CLI, the HTTP API,
// the web UI and stored history. docs/report-schema.md documents every field.
//
// Contract rules (see AGENTS.md "Contract changes"):
//   - Additive changes only inside a schema version. Renaming or removing a JSON field
//     bumps SchemaVersion and needs a store migration note.
//   - Only the orchestrator edits this file during a multi-agent sprint. Workstreams
//     that need a field ask for it in .agents/board.md.
package models

import "time"

// SchemaVersion of FinalResult as written by this build.
// 1 = original api-benchmark format (cumulative time series, sampled percentiles).
// 2 = honest report: HDR percentiles, per-interval series, CO correction, phase timings.
const SchemaVersion = 2

// TestStatus lifecycle
const (
	StatusIdle      = "idle"
	StatusStarting  = "starting"
	StatusRunning   = "running"
	StatusStopping  = "stopping"
	StatusCompleted = "completed" // ran for the full duration (or finished its iterations)
	StatusFailed    = "failed"    // could not start or aborted on an internal error
	StatusCancelled = "cancelled" // stopped early by a user (UI, API, CLI signal)
)

// Executors decide how load is generated.
const (
	// ExecutorClosed: N workers, each sends the next request when the previous one
	// finishes (optionally throttled). Measures "how fast can N clients go".
	// Latency is service time only; it hides queueing (coordinated omission).
	ExecutorClosed = "closed"
	// ExecutorConstantRate: requests arrive on a fixed schedule (requestsPerSecond),
	// whether or not earlier ones finished, up to maxInFlight. Latency is measured
	// from the intended send time, so queueing delay is counted. This is how real
	// traffic behaves and is the default whenever a rate is set.
	ExecutorConstantRate = "constant-rate"
)

// Scenario modes.
const (
	ScenarioWeighted = "weighted" // each iteration picks one step at random by weight
	ScenarioSequence = "sequence" // each iteration runs every step in order (login -> create -> fetch)
)

// Assertions defines SLO gates for CI
type Assertions struct {
	MaxP95Ms       float64      `json:"maxP95Ms,omitempty" yaml:"maxP95Ms,omitempty"`
	MaxP99Ms       float64      `json:"maxP99Ms,omitempty" yaml:"maxP99Ms,omitempty"`
	MaxP999Ms      float64      `json:"maxP999Ms,omitempty" yaml:"maxP999Ms,omitempty"`
	MaxAvgMs       float64      `json:"maxAvgMs,omitempty" yaml:"maxAvgMs,omitempty"`
	MaxErrorRate   float64      `json:"maxErrorRate,omitempty" yaml:"maxErrorRate,omitempty"`     // 0..100 percent
	MinSuccessRate float64      `json:"minSuccessRate,omitempty" yaml:"minSuccessRate,omitempty"` // 0..100
	MinRPS         float64      `json:"minRps,omitempty" yaml:"minRps,omitempty"`                 // achieved throughput floor
	RequireStatus  map[int]bool `json:"requireStatus,omitempty" yaml:"requireStatus,omitempty"`   // if set, all responses must be in this set
}

type AssertionResult struct {
	Passed   bool     `json:"passed" yaml:"passed"`
	Failures []string `json:"failures,omitempty" yaml:"failures,omitempty"`
}

// Step defines one endpoint in a scenario
type Step struct {
	Name      string            `json:"name,omitempty" yaml:"name,omitempty"` // shown in per-step stats; defaults to "METHOD path"
	Method    string            `json:"method" yaml:"method"`
	URL       string            `json:"url" yaml:"url"`
	Headers   map[string]string `json:"headers,omitempty" yaml:"headers,omitempty"`
	Body      string            `json:"body,omitempty" yaml:"body,omitempty"`
	Weight    int               `json:"weight,omitempty" yaml:"weight,omitempty"`       // weighted mode: relative weight (default 1)
	Extractor string            `json:"extractor,omitempty" yaml:"extractor,omitempty"` // legacy: one dot path, stored as {{.Prev.<path>}}
	// Extract maps a variable name to where its value comes from in the
	// response: a JSON path (data.token, items.0.id), header:NAME, cookie:NAME
	// or regex:PATTERN (first capture group). The value is available to later
	// steps of the same iteration as {{.Vars.<name>}}.
	Extract     map[string]string `json:"extract,omitempty" yaml:"extract,omitempty"`
	ThinkTimeMs int               `json:"thinkTimeMs,omitempty" yaml:"thinkTimeMs,omitempty"` // pause after this step (sequence mode)
	// NeedsCookies names cookies this step needs from the scenario's cookie
	// jar (scenario.cookies: true). Weighted mode only: a pick of the step
	// waits, like a step whose template uses a value another step extracts,
	// until the virtual user's jar holds every named cookie (set by any
	// step, any path). Sequence mode runs steps in order and ignores it.
	NeedsCookies []string `json:"needsCookies,omitempty" yaml:"needsCookies,omitempty"`
}

// Scenario groups multiple steps (login → create → fetch)
type Scenario struct {
	Name string `json:"name,omitempty" yaml:"name,omitempty"`
	Mode string `json:"mode,omitempty" yaml:"mode,omitempty"` // ScenarioWeighted (default) or ScenarioSequence
	// Cookies gives every virtual user a cookie jar: Set-Cookie responses are
	// stored and sent back on later requests. Sequence mode empties it at the
	// start of each iteration.
	Cookies bool   `json:"cookies,omitempty" yaml:"cookies,omitempty"`
	Steps   []Step `json:"steps" yaml:"steps"`
}

// TestConfig mirrors spec + safety limits
type TestConfig struct {
	Name              string            `json:"name,omitempty" yaml:"name,omitempty"` // free label shown in history and reports
	URL               string            `json:"url" yaml:"url"`
	Method            string            `json:"method" yaml:"method"`
	Headers           map[string]string `json:"headers" yaml:"headers"`
	Body              string            `json:"body" yaml:"body"`
	DurationSeconds   int               `json:"durationSeconds" yaml:"durationSeconds"`
	Workers           int               `json:"workers" yaml:"workers"`                     // closed: concurrent workers; constant-rate: default maxInFlight
	RequestsPerSecond int               `json:"requestsPerSecond" yaml:"requestsPerSecond"` // 0 = unlimited (closed executor only)
	RampUpSeconds     int               `json:"rampUpSeconds" yaml:"rampUpSeconds"`         // closed: workers start gradually; constant-rate: rate ramps 0 -> target
	TimeoutSeconds    int               `json:"timeoutSeconds" yaml:"timeoutSeconds"`
	// Executor: "" picks constant-rate when requestsPerSecond > 0, else closed.
	Executor string `json:"executor,omitempty" yaml:"executor,omitempty"`
	// MaxInFlight caps concurrent requests for constant-rate (0 = workers, or 1000).
	// When the cap is hit, arrivals are counted in DroppedIterations, never silently skipped.
	MaxInFlight int `json:"maxInFlight,omitempty" yaml:"maxInFlight,omitempty"`
	// WarmupSeconds runs load first but leaves it out of every reported number.
	WarmupSeconds int         `json:"warmupSeconds,omitempty" yaml:"warmupSeconds,omitempty"`
	Assertions    *Assertions `json:"assertions,omitempty" yaml:"assertions,omitempty"`
	Scenario      *Scenario   `json:"scenario,omitempty" yaml:"scenario,omitempty"`
	// MaxDialsPerSec paces new connections: 0 (absent) = the platform default
	// (on Windows a burst of 50, then 500/s; elsewhere no limit), -1 = no
	// limit, N = N new connections per second. The wait counts in latency. A
	// distributed run splits a set value across agents like the rate.
	MaxDialsPerSec int `json:"maxDialsPerSec,omitempty" yaml:"maxDialsPerSec,omitempty"`
	// Protocol is what the run speaks: "" or ProtocolHTTP (url is http/https),
	// ProtocolWebSocket (url is ws/wss, options in WebSocket) or ProtocolGRPC
	// (url is host:port, options in GRPC). Non-HTTP runs have no scenario.
	Protocol  string           `json:"protocol,omitempty" yaml:"protocol,omitempty"`
	WebSocket *WebSocketConfig `json:"websocket,omitempty" yaml:"websocket,omitempty"`
	GRPC      *GRPCConfig      `json:"grpc,omitempty" yaml:"grpc,omitempty"`
	// SLO is a list of service-level checks evaluated once the run has
	// finished, for example "p99<200ms,error-rate<1%,rps>1000" (brench run
	// --slo). The engine ignores it; the CLI writes the outcome to
	// FinalResult.SLO. See docs/report-schema.md.
	SLO string `json:"slo,omitempty" yaml:"slo,omitempty"`
	// Stages shape a constant-rate run's arrival rate: each stage moves the
	// rate linearly from the previous stage's rate (0 before the first) to
	// its own over its duration, like k6 stages. durationSeconds is then the
	// sum of the stages and requestsPerSecond the highest stage rate.
	// No ramp-up or warmup with stages. CLI: --stages 30s:100,1m:100,30s:0.
	Stages []Stage `json:"stages,omitempty" yaml:"stages,omitempty"`
}

// Stage is one part of a staged arrival rate (TestConfig.Stages).
type Stage struct {
	DurationSeconds int `json:"durationSeconds" yaml:"durationSeconds"`
	Rate            int `json:"rate" yaml:"rate"` // requests per second at the end of the stage
}

// Protocols a run can speak.
const (
	ProtocolHTTP      = "http"
	ProtocolWebSocket = "websocket"
	ProtocolGRPC      = "grpc"
)

// WebSocket modes.
const (
	// WSModeEcho: each worker keeps one connection open and each iteration
	// sends Message and waits for the next message back (round trip).
	WSModeEcho = "echo"
	// WSModeConnect: each iteration opens a connection (TCP, TLS, upgrade
	// handshake), then closes it. Latency is the handshake.
	WSModeConnect = "connect"
	// WSModeSubscribe: each worker opens one connection (optionally sends
	// Message once) and records every received message. Throughput is
	// messages per second and latency is the gap between messages.
	WSModeSubscribe = "subscribe"
)

// WebSocketConfig is the WebSocket part of a TestConfig.
type WebSocketConfig struct {
	Mode    string `json:"mode,omitempty" yaml:"mode,omitempty"`       // WSModeEcho (default), WSModeConnect or WSModeSubscribe
	Message string `json:"message,omitempty" yaml:"message,omitempty"` // text frame sent per iteration (echo) or once after connecting (subscribe)
	Binary  bool   `json:"binary,omitempty" yaml:"binary,omitempty"`   // send Message as a binary frame
	// Expect, when set, is a substring every reply must contain; a reply
	// without it counts as the error "unexpected response".
	Expect string `json:"expect,omitempty" yaml:"expect,omitempty"`
}

// GRPCConfig is the gRPC part of a TestConfig. Headers are sent as metadata.
type GRPCConfig struct {
	Method string `json:"method" yaml:"method"`                 // package.Service/Method
	Data   string `json:"data,omitempty" yaml:"data,omitempty"` // request message as protobuf JSON ("" = empty message)
	// Plaintext talks HTTP/2 without TLS (h2c). Default is TLS.
	Plaintext bool `json:"plaintext,omitempty" yaml:"plaintext,omitempty"`
	// Insecure skips TLS certificate verification (self-signed test servers).
	Insecure bool `json:"insecure,omitempty" yaml:"insecure,omitempty"`
	// Protoset is a FileDescriptorSet file (protoc --descriptor_set_out
	// --include_imports, or buf build -o) used instead of server reflection.
	Protoset string `json:"protoset,omitempty" yaml:"protoset,omitempty"`
	// Connections is how many HTTP/2 connections workers share (default 1).
	Connections int `json:"connections,omitempty" yaml:"connections,omitempty"`
	// ProtoFiles are .proto sources compiled locally (CLI only), with
	// ImportPaths as the search path for them and their imports.
	ProtoFiles  []string `json:"protoFiles,omitempty" yaml:"protoFiles,omitempty"`
	ImportPaths []string `json:"importPaths,omitempty" yaml:"importPaths,omitempty"`
	// DescriptorSet is an inline, binary FileDescriptorSet (base64 in JSON).
	// A distributed controller compiles --proto/--protoset into it, so agents
	// never read a file path from the network.
	DescriptorSet []byte `json:"descriptorSet,omitempty" yaml:"-"`
	// StreamMessages: client streaming sends this many messages per call
	// (default 10); server streaming stops reading after this many (0 = until
	// the server ends the stream); bidi closes and reopens the stream after
	// this many round trips (0 = one stream for the whole run).
	StreamMessages int `json:"streamMessages,omitempty" yaml:"streamMessages,omitempty"`
	// StreamRate paces client-streaming sends inside one call (messages per
	// second, 0 = as fast as possible).
	StreamRate int `json:"streamRate,omitempty" yaml:"streamRate,omitempty"`
}

// gRPC call kinds, from the method descriptor.
const (
	GRPCUnary        = "unary"
	GRPCServerStream = "server-streaming"
	GRPCClientStream = "client-streaming"
	GRPCBidi         = "bidi-streaming"
)

// StreamStats is the streaming part of a gRPC report. The main latency
// rows are one whole call for server and client streaming (from the
// intended start) and one round trip for bidi.
type StreamStats struct {
	Kind string `json:"kind"` // GRPCServerStream, GRPCClientStream or GRPCBidi
	// Streams is how many calls (streams) were measured; Messages how many
	// messages they carried (received for server streaming, sent for client
	// streaming, round trips for bidi).
	Streams           int64   `json:"streams"`
	Messages          int64   `json:"messages"`
	MessagesPerSecond float64 `json:"messagesPerSecond"`
	// FirstMessage: server streaming, intended start to first message.
	FirstMessage *LatencyStats `json:"firstMessage,omitempty"`
	// Gap: server streaming, between consecutive messages of one stream.
	Gap *LatencyStats `json:"gap,omitempty"`
	// AfterClose: client streaming, half-close to the server's reply.
	AfterClose *LatencyStats `json:"afterClose,omitempty"`
}

// Limits holds safety guardrails (from env)
type Limits struct {
	MaxWorkers            int
	MaxDurationSeconds    int
	MaxRPS                int
	MaxBodyBytes          int
	MaxResponseBodyBytes  int64
	DefaultTimeoutSeconds int
	AllowPrivate          bool
}

// DefaultLimits sensible defaults per spec
func DefaultLimits() Limits {
	return Limits{
		MaxWorkers:            1000,
		MaxDurationSeconds:    3600,
		MaxRPS:                10000,
		MaxBodyBytes:          1 << 20, // 1MB request body
		MaxResponseBodyBytes:  1 << 20, // 1MB response body cap
		DefaultTimeoutSeconds: 10,
		AllowPrivate:          false,
	}
}

// Test holds state for one benchmark run
type Test struct {
	ID        string     `json:"id"`
	Config    TestConfig `json:"config"`
	Status    string     `json:"status"`
	CreatedAt time.Time  `json:"createdAt"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`
	Error     string     `json:"error,omitempty"`
}

// MetricsSnapshot live metrics pushed over WS every 500ms-1s.
// Totals and percentiles are cumulative since the measured window began (after warmup).
// Interval holds the most recent closed 1 s window: that is what live charts plot.
type MetricsSnapshot struct {
	TestID             string           `json:"testId"`
	Status             string           `json:"status"`
	Phase              string           `json:"phase,omitempty"` // "warmup" or "measure"
	ElapsedSeconds     float64          `json:"elapsedSeconds"`
	TotalRequests      int64            `json:"totalRequests"`
	SuccessfulRequests int64            `json:"successfulRequests"`
	FailedRequests     int64            `json:"failedRequests"`
	RequestsPerSecond  float64          `json:"requestsPerSecond"` // cumulative average
	AvgLatencyMs       float64          `json:"avgLatencyMs"`
	P50LatencyMs       float64          `json:"p50LatencyMs"`
	P90LatencyMs       float64          `json:"p90LatencyMs"`
	P95LatencyMs       float64          `json:"p95LatencyMs"`
	P99LatencyMs       float64          `json:"p99LatencyMs"`
	P999LatencyMs      float64          `json:"p999LatencyMs"`
	MinLatencyMs       float64          `json:"minLatencyMs"`
	MaxLatencyMs       float64          `json:"maxLatencyMs"`
	ActiveWorkers      int              `json:"activeWorkers"`
	InFlight           int64            `json:"inFlight"`
	DroppedIterations  int64            `json:"droppedIterations"`
	StatusCodes        map[int]int64    `json:"statusCodes"`
	Errors             map[string]int64 `json:"errors"`
	Interval           *IntervalStat    `json:"interval,omitempty"`
	Timestamp          time.Time        `json:"timestamp"`
}

// IntervalStat is one fixed window (1 s) of the measured run. Never cumulative.
type IntervalStat struct {
	T        float64 `json:"t"` // window end, seconds since the measured window began
	Requests int64   `json:"requests"`
	RPS      float64 `json:"rps"`
	OK       int64   `json:"ok"`
	Failed   int64   `json:"failed"`
	P50Ms    float64 `json:"p50Ms"`
	P95Ms    float64 `json:"p95Ms"`
	P99Ms    float64 `json:"p99Ms"`
	MaxMs    float64 `json:"maxMs"`
	InFlight int64   `json:"inFlight"`
	Dropped  int64   `json:"dropped"`
}

// LatencyStats summarises one latency distribution in milliseconds.
// Computed from an HDR histogram over every recorded request (not a sample):
// values are exact to within the histogram precision (3 significant digits).
type LatencyStats struct {
	Count  int64   `json:"count,omitempty"`
	Min    float64 `json:"min"`
	Avg    float64 `json:"avg"`
	StdDev float64 `json:"stdDev,omitempty"`
	P50    float64 `json:"p50"`
	P90    float64 `json:"p90"`
	P95    float64 `json:"p95"`
	P99    float64 `json:"p99"`
	P999   float64 `json:"p999,omitempty"`
	Max    float64 `json:"max"`
}

// HistogramBucket is one bar of the latency distribution (log-spaced buckets).
type HistogramBucket struct {
	LeMs  float64 `json:"leMs"` // upper bound, inclusive
	Count int64   `json:"count"`
}

// Sample is one request picked by uniform reservoir sampling, for scatter plots.
type Sample struct {
	T         float64 `json:"t"`         // seconds since the measured window began (intended start)
	LatencyMs float64 `json:"latencyMs"` // corrected latency (from intended start)
	Status    int     `json:"status"`    // 0 = network error, -1 = no HTTP status (WebSocket message, gRPC call)
	Step      string  `json:"step,omitempty"`
	// OK is the outcome of a WebSocket or gRPC sample, which has no HTTP
	// status to read it from: true = succeeded, false = failed. Absent on
	// HTTP samples (use status) and on samples saved before Sprint 8.
	OK *bool `json:"ok,omitempty"`
	// Error is a failed WebSocket or gRPC sample's error category, as in
	// FinalResult.errors (e.g. "grpc Unavailable").
	Error string `json:"error,omitempty"`
}

// PhaseStats breaks request time down with net/http/httptrace. Phases that did not
// happen on a request (DNS, connect and TLS on a reused connection) are skipped
// for that request, so each phase's Count says how many requests paid for it.
type PhaseStats struct {
	DNS          LatencyStats `json:"dns"`
	Connect      LatencyStats `json:"connect"`
	TLS          LatencyStats `json:"tls"`
	TTFB         LatencyStats `json:"ttfb"`     // request written -> first response byte (server think time + network)
	Transfer     LatencyStats `json:"transfer"` // first byte -> body fully read
	ConnReusePct float64      `json:"connReusePct"`
	NewConns     int64        `json:"newConns"`
}

// OmissionReport explains coordinated omission for this run in plain numbers.
// For constant-rate runs Latency is measured from the intended send time and
// ServiceLatency from the actual send time; the gap is queueing the target caused.
// For closed runs only service time exists, so Corrected is false and the UI
// warns that queueing is not visible.
type OmissionReport struct {
	Executor          string  `json:"executor"`
	Corrected         bool    `json:"corrected"`
	ServiceP99Ms      float64 `json:"serviceP99Ms"`   // service time p99, send to response (a closed-loop tool would typically report lower)
	CorrectedP99Ms    float64 `json:"correctedP99Ms"` // what users actually waited
	HiddenP99Ms       float64 `json:"hiddenP99Ms"`    // corrected - service
	MaxQueueDelayMs   float64 `json:"maxQueueDelayMs"`
	LateStartsPct     float64 `json:"lateStartsPct"` // requests that started >1 ms after their slot
	DroppedIterations int64   `json:"droppedIterations"`
	Verdict           string  `json:"verdict"` // one human sentence, e.g. "p99 is 4.1x worse than service time shows"
}

// StepStats are per-step numbers for scenario runs.
type StepStats struct {
	Name        string           `json:"name"`
	Requests    int64            `json:"requests"`
	Failed      int64            `json:"failed"`
	Latency     LatencyStats     `json:"latency"`
	StatusCodes map[int]int64    `json:"statusCodes"`
	Errors      map[string]int64 `json:"errors,omitempty"`
	// Skipped (weighted scenarios) counts the times this step was picked
	// before a value it uses ({{.Vars.x}} that another step extracts) was
	// set for that virtual user: a step that was ready ran instead. Not a
	// request and not a failure.
	Skipped int64 `json:"skipped,omitempty"`
}

// Environment records where a run happened, so results are comparable.
// Never record hostnames, usernames, IPs or anything else that identifies a person.
type Environment struct {
	BrenchVersion string `json:"brenchVersion"`
	GoVersion     string `json:"goVersion"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	CPUs          int    `json:"cpus"`
	GOMAXPROCS    int    `json:"gomaxprocs"`
	// Protocol is what the run spoke when it was not plain HTTP, with the
	// mode: "websocket echo", "websocket connect", "websocket subscribe",
	// "grpc unary", "grpc server-streaming", "grpc client-streaming",
	// "grpc bidi-streaming".
	Protocol string `json:"protocol,omitempty"`
	// Agents describes each load generator of a distributed run (brench run
	// --agents); the fields above then describe the controller. Never hostnames.
	Agents []AgentEnv `json:"agents,omitempty"`
	// InsecureTLS is true when certificate checks were off (brench run -k/
	// --insecure against https or wss): TLS still ran, but the numbers are
	// not comparable with a run that verified the certificate.
	InsecureTLS bool `json:"insecureTls,omitempty"`
}

// AgentEnv is one agent of a distributed run.
type AgentEnv struct {
	Label         string  `json:"label"` // "agent 1", "agent 2", ... (never a host name)
	BrenchVersion string  `json:"brenchVersion,omitempty"`
	OS            string  `json:"os,omitempty"`
	Arch          string  `json:"arch,omitempty"`
	CPUs          int     `json:"cpus,omitempty"`
	ClockOffsetMs float64 `json:"clockOffsetMs"`     // agent clock minus controller clock
	RTTMs         float64 `json:"rttMs"`             // controller <-> agent round trip
	Rate          int     `json:"rate,omitempty"`    // this agent's share of requestsPerSecond
	Workers       int     `json:"workers,omitempty"` // this agent's share of workers
	Requests      int64   `json:"requests"`          // requests this agent measured
	Status        string  `json:"status"`            // the agent's run status, or "failed"
	Error         string  `json:"error,omitempty"`
}

// FinalResult complete summary for export
type FinalResult struct {
	SchemaVersion int               `json:"schemaVersion"`
	Test          Test              `json:"test"`
	Metrics       MetricsSnapshot   `json:"metrics"`
	DurationSec   float64           `json:"durationSec"` // measured window only (warmup excluded)
	WarmupSec     float64           `json:"warmupSec,omitempty"`
	SuccessRate   float64           `json:"successRate"`
	Throughput    float64           `json:"throughput"`
	TargetRPS     float64           `json:"targetRps,omitempty"`   // constant-rate only
	Latency       LatencyStats      `json:"latency"`               // corrected (intended start) for constant-rate; service time for closed
	ServiceTime   *LatencyStats     `json:"serviceTime,omitempty"` // actual send -> response, constant-rate only
	Omission      *OmissionReport   `json:"omission,omitempty"`
	Phases        *PhaseStats       `json:"phases,omitempty"`
	Histogram     []HistogramBucket `json:"histogram,omitempty"`
	Samples       []Sample          `json:"samples,omitempty"` // <= 5000, uniform reservoir
	Steps         []StepStats       `json:"steps,omitempty"`
	StatusCodes   map[int]int64     `json:"statusCodes"`
	Errors        map[string]int64  `json:"errors"`
	// TimeSeries: schema 2 stores per-second IntervalStat in Intervals and leaves
	// TimeSeries empty. TimeSeries is kept only so schema-1 history still loads.
	TimeSeries  []MetricsSnapshot `json:"timeSeries,omitempty"`
	Intervals   []IntervalStat    `json:"intervals,omitempty"`
	Environment *Environment      `json:"environment,omitempty"`
	Assertions  *AssertionResult  `json:"assertions,omitempty"`
	// Partial is true when a distributed run is missing one or more agents:
	// totals, throughput and percentiles cover only the agents that reported.
	Partial bool `json:"partial,omitempty"`
	// Stream is set for gRPC streaming runs.
	Stream *StreamStats `json:"stream,omitempty"`
	// SLO is the outcome of TestConfig.SLO (brench run --slo); absent when
	// no SLO was given.
	SLO *SLOResult `json:"slo,omitempty"`
}

// SLOResult is the outcome of the service-level checks of a run.
type SLOResult struct {
	Pass   bool       `json:"pass"`   // every check passed
	Spec   string     `json:"spec"`   // the checks as written, normalised
	Checks []SLOCheck `json:"checks"` // one per check, in the order written
}

// SLOCheck is one service-level check such as p99<200ms.
type SLOCheck struct {
	Metric    string  `json:"metric"`    // p50, p90, p95, p99, p999, avg, min, max, error-rate, success-rate, rps, requests, failed, dropped
	Op        string  `json:"op"`        // <, <=, >, >=
	Threshold float64 `json:"threshold"` // in Unit
	Unit      string  `json:"unit"`      // ms for latency, % for rates, rps, or "" for counts
	Actual    float64 `json:"actual"`    // the run's value in Unit (0 when Measured is false)
	Measured  bool    `json:"measured"`  // false when the run had no requests to measure: the check fails
	Pass      bool    `json:"pass"`
}
