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

// ProtocolVersion is bumped on any incompatible message change.
const ProtocolVersion = 1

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
	V      int    `json:"v"`
	Type   string `json:"type"`
	Seq    int    `json:"seq,omitempty"`
	Token  string `json:"token,omitempty"`
	Error  string `json:"error,omitempty"`
	Agent  string `json:"agent,omitempty"`  // agent's brench version (hello)
	NeedAu bool   `json:"auth,omitempty"`   // hello: a token is required
	TimeNs int64  `json:"timeNs,omitempty"` // pong: agent clock, Unix ns
	// Run
	RunID     string             `json:"runId,omitempty"`
	Config    *models.TestConfig `json:"config,omitempty"`
	StartAtNs int64              `json:"startAtNs,omitempty"` // in the agent's clock
	// Progress
	Snapshot *Progress `json:"snapshot,omitempty"`
	// Result
	Partial *loadtest.Partial `json:"partial,omitempty"`
}

// Progress is the small live view an agent streams about once a second.
type Progress struct {
	Phase    string  `json:"phase,omitempty"`
	Elapsed  float64 `json:"elapsed"`
	Requests int64   `json:"requests"`
	Failed   int64   `json:"failed"`
	RPS      float64 `json:"rps"`
	InFlight int64   `json:"inFlight"`
}

// maxLine caps one protocol line (results carry histograms and samples).
const maxLine = 64 << 20

// conn wraps a stream with a line reader and a locked writer.
type conn struct {
	r  *bufio.Reader
	w  io.Writer
	mu sync.Mutex
}

func newConn(rw io.ReadWriter) *conn {
	return &conn{r: bufio.NewReaderSize(rw, 64<<10), w: rw}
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
		if len(line) > maxLine {
			return Message{}, fmt.Errorf("protocol: line longer than %d bytes", maxLine)
		}
		if !isPrefix {
			break
		}
	}
	var m Message
	if err := json.Unmarshal(line, &m); err != nil {
		return Message{}, fmt.Errorf("protocol: bad message: %w", err)
	}
	if m.V != ProtocolVersion {
		return Message{}, fmt.Errorf("protocol: version %d, this brench speaks %d", m.V, ProtocolVersion)
	}
	return m, nil
}

func nowNs() int64 { return time.Now().UnixNano() }
