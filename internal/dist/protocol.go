// Package dist runs one benchmark from several machines. A controller sends
// each agent its share of the load and a common start time; agents run the
// normal engine and send back exact, mergeable totals (loadtest.Partial).
//
// The protocol is line-delimited JSON over any io.ReadWriter, so the same code
// serves `brench agent --stdio` (spawned over ssh) and a TCP listener.
package dist

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// ProtocolVersion is bumped on any incompatible message change. Version 2
// added live histograms to progress messages and TLS for TCP agents; a peer
// speaking another version is refused with a VersionError. Per-window
// histograms (Progress.WindowLatency, Partial.WindowLatency) and live
// stream totals (Progress.Stream) were added later as optional fields, so
// they did not need a new version. So were
// hello capabilities (Caps) and Partial.Stream: a controller refuses a
// WebSocket or gRPC run on an agent whose hello lacks CapProto, so an older
// agent fails with a clear message instead of running a config it does not
// fully understand.
const ProtocolVersion = 2

// Agent capabilities, announced in hello.
const (
	// CapProto: the agent runs WebSocket and gRPC configs (unary and
	// streaming, inline descriptor sets) and reports stream totals.
	CapProto = "proto1"
)

// Message types.
const (
	MsgHello    = "hello"    // agent -> controller, first message
	MsgAuth     = "auth"     // controller -> agent, token (TCP only)
	MsgReady    = "ready"    // agent -> controller, auth accepted
	MsgPing     = "ping"     // controller -> agent, clock probe
	MsgPong     = "pong"     // agent -> controller, agent clock
	MsgRun      = "run"      // controller -> agent, config share and start time
	MsgProgress = "progress" // agent -> controller, live counters
	MsgResult   = "result"   // agent -> controller, final totals
	MsgStop     = "stop"     // controller -> agent, stop early
	MsgError    = "error"    // either way, fatal for this session
)

// Message is one protocol line. Unused fields are omitted.
type Message struct {
	V      int      `json:"v"`
	Type   string   `json:"type"`
	Seq    int      `json:"seq,omitempty"`
	Token  string   `json:"token,omitempty"`
	Error  string   `json:"error,omitempty"`
	Agent  string   `json:"agent,omitempty"`  // agent's brench version (hello)
	NeedAu bool     `json:"auth,omitempty"`   // hello: a token is required
	Caps   []string `json:"caps,omitempty"`   // hello: agent capabilities (Cap*)
	TimeNs int64    `json:"timeNs,omitempty"` // pong: agent clock, Unix ns
	// Run
	RunID     string             `json:"runId,omitempty"`
	Config    *models.TestConfig `json:"config,omitempty"`
	StartAtNs int64              `json:"startAtNs,omitempty"` // in the agent's clock
	// Progress
	Snapshot *Progress `json:"snapshot,omitempty"`
	// Result
	Partial *loadtest.Partial `json:"partial,omitempty"`
}

// Progress is the live view an agent streams about once a second. The
// counters are cumulative; Latency, Service and Intervals are increments
// since the previous progress message, so a message stays small (a few KB)
// however long the run is.
type Progress struct {
	Phase    string  `json:"phase,omitempty"`
	Elapsed  float64 `json:"elapsed"`
	Requests int64   `json:"requests"`
	Failed   int64   `json:"failed"`
	RPS      float64 `json:"rps"`
	InFlight int64   `json:"inFlight"`
	// Backlog is constant-rate slots due but not yet sent; TargetRPS is this
	// agent's share of the rate (both 0 for closed-loop runs).
	Backlog     int64            `json:"backlog,omitempty"`
	TargetRPS   float64          `json:"targetRps,omitempty"`
	Errors      map[string]int64 `json:"errors,omitempty"`
	StatusCodes map[int]int64    `json:"statusCodes,omitempty"`
	// Latency (from the intended send) and Service (from the actual send)
	// hold what the agent's histograms gained since the previous message.
	// Reset means they are the full histograms: replace, do not add.
	Latency *loadtest.EncodedHistogram `json:"latency,omitempty"`
	Service *loadtest.EncodedHistogram `json:"service,omitempty"`
	Reset   bool                       `json:"reset,omitempty"`
	// Intervals are the per-second windows published since the previous message.
	Intervals []models.IntervalStat `json:"intervals,omitempty"`
	// WindowLatency holds those windows' latency histograms, aligned with
	// Intervals, so the controller merges each second exactly. WindowOffset
	// is the common window index of the agent's first window (0 unless it
	// started a second or more after the synchronized start). Both were added
	// within protocol v2: a controller treats a progress without them as
	// "percentiles of these seconds are the worst agent's".
	WindowLatency []loadtest.EncodedHistogram `json:"windowLatency,omitempty"`
	WindowOffset  int                         `json:"windowOffset,omitempty"`
	// Stream is the agent's gRPC streaming totals so far (cumulative, with
	// full histograms; small): streams, messages, first-message, gap and
	// after-close latency. Added within protocol v2 like WindowLatency: an
	// older controller ignores it, and a progress without it (an older agent,
	// or a run with no streams) just shows no stream rows.
	Stream *loadtest.PartialStream `json:"stream,omitempty"`
}

// Line caps. Before authentication an agent reads at most maxLinePreAuth
// bytes per line, so an unauthenticated peer cannot make it buffer much.
// Controller -> agent messages (a run config with headers and body) are
// capped at maxLineControl; agent -> controller results carry histograms and
// samples and are capped at maxLine.
const (
	maxLine        = 64 << 20
	maxLineControl = 16 << 20
	maxLinePreAuth = 64 << 10
)

// VersionError is a peer speaking another protocol version.
type VersionError struct {
	Got, Want int
	Peer      string // peer's brench version, when known (hello)
}

func (e *VersionError) Error() string {
	peer := ""
	if e.Peer != "" {
		peer = " (brench " + e.Peer + ")"
	}
	return fmt.Sprintf("protocol mismatch: peer speaks agent protocol v%d%s, this brench speaks v%d: install the same brench version on the controller and every agent", e.Got, peer, e.Want)
}

// conn wraps a stream with a line reader and a locked writer.
type conn struct {
	r   *bufio.Reader
	w   io.Writer
	mu  sync.Mutex
	max int // line cap for recv (maxLine when 0)
}

func newConn(rw io.ReadWriter) *conn {
	return &conn{r: bufio.NewReaderSize(rw, 64<<10), w: rw}
}

func (c *conn) limit() int {
	if c.max > 0 {
		return c.max
	}
	return maxLine
}

func (c *conn) send(m Message) error {
	m.V = ProtocolVersion
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err = c.w.Write(b)
	return err
}

func (c *conn) recv() (Message, error) {
	var line []byte
	for {
		chunk, isPrefix, err := c.r.ReadLine()
		if err != nil {
			return Message{}, err
		}
		line = append(line, chunk...)
		if len(line) > c.limit() {
			return Message{}, fmt.Errorf("protocol: message longer than %d bytes", c.limit())
		}
		if !isPrefix {
			break
		}
	}
	// Read the version first, so a future message shape that does not parse
	// as this version's Message still gives a version error.
	var head struct {
		V     int    `json:"v"`
		Agent string `json:"agent"`
	}
	if err := json.Unmarshal(line, &head); err != nil {
		return Message{}, fmt.Errorf("protocol: bad message (is the peer a brench agent of the same version?): %w", err)
	}
	if head.V != ProtocolVersion {
		return Message{}, &VersionError{Got: head.V, Want: ProtocolVersion, Peer: head.Agent}
	}
	var m Message
	if err := json.Unmarshal(line, &m); err != nil {
		return Message{}, fmt.Errorf("protocol: bad message: %w", err)
	}
	return m, nil
}

func nowNs() int64 { return time.Now().UnixNano() }
