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
	// Data is this step's own test data: a row is taken each time the step
	// runs, and its columns join (and override) the run's data in
	// {{.Data.<column>}}. See DataSource.
	Data *DataSource `json:"data,omitempty" yaml:"data,omitempty"`
	// Check lists response checks for this step (see Check); they are
	// counted per check in FinalResult.Checks.
	Check []Check `json:"check,omitempty" yaml:"check,omitempty"`
	// Once runs the step once per virtual user, before its other steps:
	// set-up such as a login or an MCP initialize whose extracted values
	// the other steps use. Weighted mode leaves once steps out of the pick;
	// sequence mode runs them on the first iteration only. Their requests
	// are measured and reported under their own step name.
	Once bool `json:"once,omitempty" yaml:"once,omitempty"`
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
	Name            string            `json:"name,omitempty" yaml:"name,omitempty"` // free label shown in history and reports
	URL             string            `json:"url" yaml:"url"`
	Method          string            `json:"method" yaml:"method"`
	Headers         map[string]string `json:"headers" yaml:"headers"`
	Body            string            `json:"body" yaml:"body"`
	DurationSeconds int               `json:"durationSeconds" yaml:"durationSeconds"`
	// Requests is the run's -n count (brench run -n, bench Options.Requests):
	// it ended after that many measured requests (iterations of a sequence
	// scenario), and durationSeconds was then only a cap. Recorded by the
	// engine so history and trends tell a -n 5 run from a -n 100000 one; a
	// JSON config that carries it (a rerun of a stored run) runs that many
	// again. Not a YAML key: use -n. 0 or absent: no count.
	Requests          int64 `json:"requests,omitempty" yaml:"-"`
	Workers           int   `json:"workers" yaml:"workers"`                     // closed: concurrent workers; constant-rate: default maxInFlight
	RequestsPerSecond int   `json:"requestsPerSecond" yaml:"requestsPerSecond"` // 0 = unlimited (closed executor only)
	RampUpSeconds     int   `json:"rampUpSeconds" yaml:"rampUpSeconds"`         // closed: workers start gradually; constant-rate: rate ramps 0 -> target
	TimeoutSeconds    int   `json:"timeoutSeconds" yaml:"timeoutSeconds"`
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
	// AbortOnFail stops the run early once an SLO check has clearly failed
	// (enough requests measured, after AbortAfterSeconds of the measured
	// window); the result then carries FinalResult.Aborted. brench run
	// --abort-on-fail.
	AbortOnFail bool `json:"abortOnFail,omitempty" yaml:"abortOnFail,omitempty"`
	// AbortAfterSeconds is how much of the measured window runs before
	// AbortOnFail may stop the run (0: the default, 10 s). --abort-after.
	AbortAfterSeconds int `json:"abortAfterSeconds,omitempty" yaml:"abortAfterSeconds,omitempty"`
	// Stages shape a constant-rate run's arrival rate: each stage moves the
	// rate linearly from the previous stage's rate (0 before the first) to
	// its own over its duration, like k6 stages. durationSeconds is then the
	// sum of the stages and requestsPerSecond the highest stage rate.
	// No ramp-up or warmup with stages. CLI: --stages 30s:100,1m:100,30s:0.
	//
	// Worker stages (Stage.Workers, CLI --stages 30s:10w,1m:50w,30s:0w)
	// shape a closed-loop run's concurrency instead: executor is closed,
	// workers is the highest stage's workers and requestsPerSecond is 0.
	// Worker i runs while the staged worker count is above i, so workers
	// start and stop at evenly spaced moments within a ramping stage.
	// A run's stages are all rate stages or all worker stages.
	Stages []Stage `json:"stages,omitempty" yaml:"stages,omitempty"`
	// TLS, HTTP and Connection configure the client that sends the load
	// (brench run --cacert, -k, --http2, --resolve, ...). Absent = the
	// defaults. File paths (tls.caFile, certFile, keyFile; relative to the
	// config file) and connection.proxy "env" are local-only: the serve API,
	// MCP and agents refuse them (loadtest.CheckRemoteConfig); a proxy URL
	// is accepted. CLI flags override these values.
	TLS        *TLSOptions        `json:"tls,omitempty" yaml:"tls,omitempty"`
	HTTP       *HTTPOptions       `json:"http,omitempty" yaml:"http,omitempty"`
	Connection *ConnectionOptions `json:"connection,omitempty" yaml:"connection,omitempty"`
	// Data is the run's test data: each iteration takes one row (Mode) and
	// templates read it as {{.Data.<column>}} (CLI --data FILE). HTTP only.
	Data *DataSource `json:"data,omitempty" yaml:"data,omitempty"`
	// Check lists response checks applied to every request (every step of a
	// scenario, before the step's own). See Check.
	Check []Check `json:"check,omitempty" yaml:"check,omitempty"`
	// Trace adds a W3C traceparent header (a random trace id, sampled) to
	// every HTTP request and gRPC call, and keeps the trace ids of the
	// slowest and the failed requests in FinalResult.Exemplars (brench run
	// --trace).
	Trace bool `json:"trace,omitempty" yaml:"trace,omitempty"`
	// TraceURL turns exemplar trace ids into links: {trace_id} is replaced
	// by the id, for example https://tempo.example/trace/{trace_id}
	// (brench run --trace-url; implies Trace).
	TraceURL string `json:"traceUrl,omitempty" yaml:"traceUrl,omitempty"`
	// Arrival is how a constant-rate run spaces its arrivals: "" or
	// ArrivalUniform (evenly), ArrivalPoisson (random, exponential gaps) or
	// "burst:N" (N at once, every N/rate seconds). Latency still counts
	// from each arrival's intended time (brench run --arrival).
	Arrival string `json:"arrival,omitempty" yaml:"arrival,omitempty"`
	// ArrivalSeed seeds a poisson arrival process, so a run can repeat its
	// exact arrivals. 0: from --seed, or random. The CLI and a distributed
	// run's controller fill it in; the result records the seed used.
	ArrivalSeed uint64 `json:"arrivalSeed,omitempty" yaml:"arrivalSeed,omitempty"`
}

// Arrival processes (TestConfig.Arrival).
const (
	ArrivalUniform = "uniform"
	ArrivalPoisson = "poisson"
	ArrivalBurst   = "burst"
)

// TLSOptions is the client TLS part of a TestConfig.
type TLSOptions struct {
	// Insecure skips certificate checks (self-signed test servers only).
	Insecure bool `json:"insecure,omitempty" yaml:"insecure,omitempty"`
	// SNI is the server name sent in the TLS handshake and checked against
	// the certificate (default: the URL's host).
	SNI string `json:"sni,omitempty" yaml:"sni,omitempty"`
	// MinVersion is the lowest TLS version accepted: "1.0", "1.1", "1.2"
	// (default) or "1.3".
	MinVersion string `json:"minVersion,omitempty" yaml:"minVersion,omitempty"`
	// CAFile is a PEM file of extra trusted CAs (added to the system roots).
	// Local runs only.
	CAFile string `json:"caFile,omitempty" yaml:"caFile,omitempty"`
	// CAPEM holds the same as inline PEM text; the API, MCP and agents take
	// it (capped at 64 KiB).
	CAPEM string `json:"caPem,omitempty" yaml:"caPem,omitempty"`
	// CertFile and KeyFile are a client certificate and its key (mTLS); a
	// CertFile holding both needs no KeyFile. Local runs only.
	CertFile string `json:"certFile,omitempty" yaml:"certFile,omitempty"`
	KeyFile  string `json:"keyFile,omitempty" yaml:"keyFile,omitempty"`
}

// HTTPOptions is the HTTP protocol part of a TestConfig.
type HTTPOptions struct {
	// Version forces a protocol: "auto" or "" (HTTP/2 when TLS negotiates
	// it), "1.1" or "2" (h2 over TLS, h2c with prior knowledge over http://).
	Version string `json:"version,omitempty" yaml:"version,omitempty"`
}

// ConnectionOptions is the connection part of a TestConfig.
type ConnectionOptions struct {
	// Proxy sends HTTP requests through this proxy URL, or "env" for
	// HTTP_PROXY/HTTPS_PROXY/NO_PROXY ("env" is local runs only). Without
	// --allow-private, targets are resolved by brench and private addresses
	// refused before the proxy is asked.
	Proxy string `json:"proxy,omitempty" yaml:"proxy,omitempty"`
	// Resolve entries are "host:port:address" (curl --resolve); ConnectTo
	// entries are "host:port:host2:port2" (curl --connect-to). The URL,
	// Host header and TLS name keep the original host. The address dialled
	// follows the private-address rule like a target.
	Resolve   []string `json:"resolve,omitempty" yaml:"resolve,omitempty"`
	ConnectTo []string `json:"connectTo,omitempty" yaml:"connectTo,omitempty"`
	// ConnectTimeoutMs bounds each TCP connect (0 = 10 s).
	ConnectTimeoutMs int `json:"connectTimeoutMs,omitempty" yaml:"connectTimeoutMs,omitempty"`
	// MaxConns caps connections per host (0 = no cap beyond the workers).
	// HTTP only; per agent in a distributed run.
	MaxConns int `json:"maxConns,omitempty" yaml:"maxConns,omitempty"`
	// DisableKeepAlive opens a new connection for every request. HTTP only.
	DisableKeepAlive bool `json:"disableKeepAlive,omitempty" yaml:"disableKeepAlive,omitempty"`
}

// Stage is one part of a staged arrival rate or worker count
// (TestConfig.Stages).
type Stage struct {
	DurationSeconds int `json:"durationSeconds" yaml:"durationSeconds"`
	Rate            int `json:"rate" yaml:"rate"` // requests per second at the end of the stage
	// Workers is the closed-loop worker count at the end of the stage
	// (worker stages; Rate is then 0).
	Workers int `json:"workers,omitempty" yaml:"workers,omitempty"`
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
	// AllowLoopback allows this machine only (127.0.0.0/8, ::1, localhost)
	// while other private ranges stay blocked (--allow-loopback). Not stored.
	AllowLoopback bool
	// EnvHosts, when set, lists the only hosts a redirect may lead to
	// (comma-separated --env-hosts entries): brench serve and brench mcp set
	// it for a run whose config was filled from ${env:NAME}, so a listed host
	// cannot pass a filled header or body on to another. "": no such limit.
	// A string keeps Limits comparable. Not stored.
	EnvHosts string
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
	// Workers is the average number of closed-loop workers scheduled to
	// run during the window (worker stages only; summed across agents).
	Workers float64 `json:"workers,omitempty"`
	// Heat counts this window's requests by latency band, from the
	// window's histogram (every request, not samples): Heat[i] is band
	// HeatBand0+i, which holds latencies in [10^(k/4), 10^((k+1)/4)) ms for
	// k = HeatBand0+i (4 bands per decade; under 1 µs counts as 1 µs).
	// The counts add up to Requests. Absent in older reports and in
	// distributed windows that could not be merged exactly.
	HeatBand0 int     `json:"heatBand0,omitempty"`
	Heat      []int64 `json:"heat,omitempty"`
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
	// Tail compares the slowest requests with typical ones, phase by phase
	// ("where did the p99 go"). Optional: older results and runs with too
	// few requests leave it out.
	Tail *TailCause `json:"tail,omitempty"`
}

// TailCause splits the mean time of two groups of requests into where it
// went: the slowest ~1% (every request at or above FromMs) and typical
// requests (those around the median, p40-p60). Groups are formed from
// latency buckets about 9% wide, so the tail group holds at least 1% of
// requests and its Requests says how many exactly.
type TailCause struct {
	FromMs  float64    `json:"fromMs"`  // the tail group's lowest latency
	Tail    PhaseShare `json:"tail"`    // the slowest ~1%
	Typical PhaseShare `json:"typical"` // around the median (p40-p60)
}

// PhaseShare is one group's mean time per part, in ms. The parts add up to
// LatencyMs: Queue (intended send to actual send, constant-rate only), DNS,
// Connect and TLS (requests that opened a connection pay them, the mean
// is over every request of the group), TTFB (request written to first
// byte: server wait plus network), Transfer (first byte to body read) and
// Other (the rest: waiting for a pooled connection, writing the request,
// a failure before any response).
type PhaseShare struct {
	Requests   int64   `json:"requests"`
	Failed     int64   `json:"failed,omitempty"`
	NewConns   int64   `json:"newConns"` // requests of the group that opened a connection
	LatencyMs  float64 `json:"latencyMs"`
	QueueMs    float64 `json:"queueMs"`
	DNSMs      float64 `json:"dnsMs"`
	ConnectMs  float64 `json:"connectMs"`
	TLSMs      float64 `json:"tlsMs"`
	TTFBMs     float64 `json:"ttfbMs"`
	TransferMs float64 `json:"transferMs"`
	OtherMs    float64 `json:"otherMs"`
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
	// SessionRenewals counts the times this step got a 404 for the MCP
	// session it sent (Mcp-Session-Id): the session had expired, so that
	// virtual user ran its once steps (initialize) again before its next
	// request. The 404s themselves count as failed requests.
	SessionRenewals int64 `json:"sessionRenewals,omitempty"`
	// ExtractMisses counts, per variable of this step's extract, the
	// responses in which it found nothing (a JSON path, header, cookie or
	// regex missing from that response). The variable then stays unset (a
	// later step's {{.Vars.x}} sends "<no value>") or keeps an earlier
	// response's value (weighted scenarios). Absent when none missed.
	ExtractMisses map[string]int64 `json:"extractMisses,omitempty"`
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
	// Seed is the --seed the run used: every worker's random choices
	// (weighted steps, {{randInt}}, {{randString}}, {{uuid}}, {{randItem}},
	// {{.RandInt}}) repeat from worker index and this seed. Absent when the
	// run was not seeded (random each time).
	Seed *uint64 `json:"seed,omitempty"`
	// ClientCPUPct is how busy brench's own process was during the measured
	// window: its CPU time (user + system) over the window's wall time times
	// the CPUs it may use (GOMAXPROCS, which follows a container's limit),
	// 0-100. Near 100 the load generator, not the target, may have set the
	// pace. Absent when not measured (a failed run, a window under 0.5 s, a
	// platform without process times, a merged distributed run: see
	// Agents[].clientCpuPct). The whole process counts, so runs sharing one
	// brench serve add up.
	ClientCPUPct float64 `json:"clientCpuPct,omitempty"`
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
	// Schedule describes a staged share: which slots (rate stages) or
	// workers (worker stages) of the run's schedule this agent ran, for
	// example "every 2nd slot from slot 1 of 2s:500,1s:0".
	Schedule string `json:"schedule,omitempty"`
	Requests int64  `json:"requests"` // requests this agent measured
	Status   string `json:"status"`   // the agent's run status, or "failed"
	Error    string `json:"error,omitempty"`
	// ClientCPUPct is this agent's own Environment.ClientCPUPct (absent
	// for agents that do not report it).
	ClientCPUPct float64 `json:"clientCpuPct,omitempty"`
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
	// Aborted is set when TestConfig.AbortOnFail stopped the run because an
	// SLO check had clearly failed; every number covers the time that ran.
	Aborted *AbortInfo `json:"aborted,omitempty"`
	// Checks counts every response check (TestConfig.Check, Step.Check)
	// over the measured window, in config order; absent without checks.
	Checks []CheckStat `json:"checks,omitempty"`
	// Data describes the run's test-data sources (name, rows, mode, use);
	// never row values. Absent without data.
	Data []DataReport `json:"data,omitempty"`
	// Baseline compares this run with a saved result (brench run
	// --baseline FILE); absent when no baseline was given.
	Baseline *BaselineComparison `json:"baseline,omitempty"`
	// Controls lists every live change of the load during the run (keys
	// in the terminal, POST /api/tests/{id}/control), in order; absent
	// when the load was never changed.
	Controls []ControlEvent `json:"controls,omitempty"`
	// Segments splits the measured window at those changes: each segment
	// is a stretch of whole 1 s windows that ran one load. The window a
	// change happened in belongs to no segment (it mixes two loads); it
	// still counts in the whole-run totals. Absent without Controls.
	Segments []LoadSegment `json:"segments,omitempty"`
	// Exemplars are the trace ids of the slowest requests and of failed
	// ones (TestConfig.Trace), slowest first; absent without --trace.
	Exemplars []Exemplar `json:"exemplars,omitempty"`
	// ServerTiming aggregates the target's Server-Timing response headers;
	// absent when no response carried one.
	ServerTiming *ServerTimingReport `json:"serverTiming,omitempty"`
	// Resent counts measured requests that brench's HTTP/1.1 client sent a
	// second time, as net/http does: the request had been written on a
	// reused keep-alive connection that then failed (closed or reset)
	// before any response byte, and the method may be replayed (GET, HEAD,
	// OPTIONS, TRACE, or an Idempotency-Key). The server may have seen the
	// first try, and its failure is not in the error counts. Absent when
	// none, and for requests sent through net/http (HTTP/2, a proxy,
	// --max-conns, BRENCH_HTTP_CLIENT=nethttp), which resends the same way
	// without telling.
	Resent int64 `json:"resent,omitempty"`
}

// ControlEvent is one live change of a running test's load.
type ControlEvent struct {
	// AtSec is when the change took effect, in seconds from the start of
	// the measured window.
	AtSec  float64 `json:"atSec"`
	Action string  `json:"action"` // rate, workers, pause, resume, stop
	// Rate (constant-rate) or Workers (closed loop) is the load from then
	// on; 0 while paused.
	Rate    int    `json:"rate,omitempty"`
	Workers int    `json:"workers,omitempty"`
	Source  string `json:"source,omitempty"` // keys (terminal) or api
}

// LoadSegment is a stretch of a run that ran one load (see
// FinalResult.Segments). Its numbers come from the windows it spans only:
// the latency percentiles are read from those windows' merged histograms.
type LoadSegment struct {
	Index   int    `json:"index"`
	FromSec int    `json:"fromSec"` // first whole window, seconds from the measured start
	ToSec   int    `json:"toSec"`   // end of the last window (exclusive)
	Label   string `json:"label"`   // "rate 1000/s", "workers 20" or "paused"
	Rate    int    `json:"rate,omitempty"`
	Workers int    `json:"workers,omitempty"`
	Paused  bool   `json:"paused,omitempty"`
	// Windows is how many 1 s windows the segment spans; 0 when the load
	// changed again within two seconds (nothing to measure).
	Windows    int           `json:"windows"`
	Requests   int64         `json:"requests"`
	Failed     int64         `json:"failed"`
	Dropped    int64         `json:"dropped,omitempty"`
	Throughput float64       `json:"throughput"`
	ErrorRate  float64       `json:"errorRate"` // percent
	Latency    *LatencyStats `json:"latency,omitempty"`
}

// Exemplar is one traced request worth a look: among the slowest of the
// run, or failed. TraceID and SpanID are what brench sent in traceparent
// (random, never personal data).
type Exemplar struct {
	TraceID   string  `json:"traceId"`
	SpanID    string  `json:"spanId"`
	Kind      string  `json:"kind"`      // ExemplarSlowest or ExemplarFailed
	T         float64 `json:"t"`         // seconds into the measured window (intended start)
	LatencyMs float64 `json:"latencyMs"` // as in latency: from the intended start
	Status    int     `json:"status"`    // HTTP status; 0 = no response, -1 = none (gRPC)
	Error     string  `json:"error,omitempty"`
	Step      string  `json:"step,omitempty"`
}

// Exemplar kinds.
const (
	ExemplarSlowest = "slowest"
	ExemplarFailed  = "failed"
)

// ServerTimingReport is what the target said about its own time in
// Server-Timing headers (W3C Server Timing), over the measured window.
type ServerTimingReport struct {
	// Responses counts responses that carried a Server-Timing header.
	Responses int64 `json:"responses"`
	// Total is the server's own time per response: its "total" metric when
	// it sends one (TotalFrom "total"), else the sum of every metric's dur
	// (TotalFrom "sum").
	Total     LatencyStats `json:"total"`
	TotalFrom string       `json:"totalFrom"`
	// Metrics are the metric names seen (at most 16; Dropped counts entries
	// of names past that cap), by share of server time, largest first.
	Metrics []ServerTimingMetric `json:"metrics"`
	Dropped int64                `json:"dropped,omitempty"`
}

// ServerTimingMetric is one Server-Timing metric name.
type ServerTimingMetric struct {
	Name  string `json:"name"`
	Count int64  `json:"count"` // entries seen, with or without dur
	// Dur covers the entries that had a dur (Dur.Count of them), in ms.
	Dur LatencyStats `json:"dur"`
	// SharePct is this metric's summed dur over the summed Total, 0-100.
	SharePct float64 `json:"sharePct"`
	// P99SharePct is this metric's p99 over Total's p99, 0-100 (absent for
	// the total metric itself).
	P99SharePct float64 `json:"p99SharePct,omitempty"`
	// Desc counts desc values (cache;desc=hit), at most 8 per metric; a
	// value that looks like a host, address or path is counted as "other".
	Desc map[string]int64 `json:"desc,omitempty"`
}

// BaselineComparison is the outcome of brench run --baseline FILE: this run
// against one or more saved runs of the same benchmark. Changes are computed
// from the whole-run numbers (HDR percentiles, throughput, error rate);
// significance, when it can be tested, comes from a Mann-Whitney U test over
// the per-second windows of both sides.
type BaselineComparison struct {
	Source string `json:"source"`        // the baseline file's base name
	Ref    string `json:"ref,omitempty"` // label stored in the baseline (brench gate --ref)
	Runs   int    `json:"runs"`          // baseline runs compared against
	Method string `json:"method"`        // "windows" (per-second windows tested) or "percentiles" (deltas only)
	// Confidence is "medium" when significance was tested over per-second
	// windows (two runs measured at different times: drift is not
	// excluded) and "low" when only the deltas could be computed.
	Confidence string           `json:"confidence"`
	Alpha      float64          `json:"alpha"`
	FailOn     string           `json:"failOn,omitempty"` // --fail-on-regression, normalised
	Metrics    []BaselineMetric `json:"metrics"`
	// Regressed is true when a metric named in FailOn regressed; brench
	// run then exits 1.
	Regressed bool     `json:"regressed"`
	Notes     []string `json:"notes,omitempty"`
}

// BaselineMetric is one metric of a BaselineComparison.
type BaselineMetric struct {
	Name          string  `json:"name"` // p50, p95, p99, rps, errorRate
	Unit          string  `json:"unit"` // ms, req/s, %
	LowerIsBetter bool    `json:"lowerIsBetter"`
	Baseline      float64 `json:"baseline"` // the baseline's value (median over its runs)
	Current       float64 `json:"current"`
	// Change is current/baseline - 1 (0.12 = 12% higher); for errorRate it
	// is the difference in percentage points.
	Change float64 `json:"change"`
	// P and PAdjusted (Holm over the tested metrics) are absent when the
	// metric could not be tested (fewer than 5 per-second windows a side).
	P         *float64 `json:"p,omitempty"`
	PAdjusted *float64 `json:"pAdjusted,omitempty"`
	// CILow and CIHigh bound the median per-second ratio current/baseline
	// (bootstrap 95%); absent when not tested or for errorRate.
	CILow       float64 `json:"ciLow,omitempty"`
	CIHigh      float64 `json:"ciHigh,omitempty"`
	Significant bool    `json:"significant"`
	// Threshold is the tolerated worsening from --fail-on-regression (a
	// fraction, or percentage points for errorRate); absent when the metric
	// cannot fail the run.
	Threshold *float64 `json:"threshold,omitempty"`
	// Status: regression (worse than Threshold, and significant or not
	// testable), worse, better, unchanged, or untested.
	Status string `json:"status"`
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
	// Step and Status narrow the check to one scenario step and/or one
	// status code or class ("503", "5xx"): p99{step=login}<200ms,
	// error-rate{status=5xx}<0.1%. Absent for a whole-run check.
	Step   string `json:"step,omitempty"`
	Status string `json:"status,omitempty"`
	// Reason says why a check was not measured when it is not "no requests"
	// (for example a step that sent no request).
	Reason string `json:"reason,omitempty"`
}

// AbortInfo records why a run was stopped early by --abort-on-fail.
type AbortInfo struct {
	Check     string  `json:"check"`     // the check that failed, canonical: p99<200ms
	Actual    float64 `json:"actual"`    // its value when the run stopped, in Unit
	Unit      string  `json:"unit"`      // ms, %, rps or "" for counts
	AtSeconds float64 `json:"atSeconds"` // into the measured window
	Requests  int64   `json:"requests"`  // requests measured when it was judged
	Reason    string  `json:"reason"`    // one plain sentence
}
