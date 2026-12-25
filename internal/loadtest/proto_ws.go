package loadtest

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/samanx10/brench/internal/clock"
	"github.com/samanx10/brench/internal/models"
)

// The WebSocket client. Three modes (models.WSMode*):
//
//   - echo: every sender keeps one connection; an iteration writes the
//     message and reads the next message back. The connection is opened by
//     the first iteration (that iteration's latency includes the handshake,
//     as an HTTP request pays its dial) and re-opened after an error.
//   - connect: an iteration is a full handshake (TCP, TLS, HTTP upgrade),
//     then the connection is closed.
//   - subscribe: not an iteration model at all, see runSubscribe.
type wsClient struct {
	url     string
	header  http.Header
	dialer  *websocket.Dialer
	mode    string
	msg     []byte
	msgType int
	expect  []byte
	limit   int64
	timeout time.Duration

	mu       sync.Mutex
	sessions []*wsSession
}

func newWSClient(e *Engine, cfg models.TestConfig) (*wsClient, error) {
	o := models.WebSocketConfig{}
	if cfg.WebSocket != nil {
		o = *cfg.WebSocket
	}
	h := make(http.Header, len(cfg.Headers)+1)
	for k, v := range cfg.Headers {
		h.Set(k, v)
	}
	if h.Get("User-Agent") == "" {
		h.Set("User-Agent", UserAgent())
	}
	dials := e.dialRate
	if dials == 0 {
		dials = cfg.MaxDialsPerSec
	}
	tlsCfg := e.tlsConfig
	if tlsCfg == nil {
		tlsCfg = &tls.Config{}
	}
	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	c := &wsClient{
		url:    cfg.URL,
		header: h,
		dialer: &websocket.Dialer{
			NetDialContext:   e.transportOpts.wrapDial(protoDialer(e.limits, dials)),
			TLSClientConfig:  tlsCfg,
			HandshakeTimeout: timeout,
			ReadBufferSize:   4096,
			WriteBufferSize:  4096,
			// Proxy stays nil: never route a benchmark through an ambient proxy.
		},
		mode:    wsMode(cfg),
		msg:     []byte(o.Message),
		msgType: websocket.TextMessage,
		expect:  []byte(o.Expect),
		limit:   e.limits.MaxResponseBodyBytes,
		timeout: timeout,
	}
	if o.Binary {
		c.msgType = websocket.BinaryMessage
	}
	if c.limit <= 0 {
		c.limit = 1 << 20
	}
	return c, nil
}

func wsMode(cfg models.TestConfig) string {
	if cfg.WebSocket == nil || cfg.WebSocket.Mode == "" {
		return models.WSModeEcho
	}
	return cfg.WebSocket.Mode
}

func (c *wsClient) describe() string { return "websocket " + c.mode }

func (c *wsClient) session(int) protoSession {
	s := &wsSession{c: c}
	c.mu.Lock()
	c.sessions = append(c.sessions, s)
	c.mu.Unlock()
	return s
}

func (c *wsClient) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range c.sessions {
		s.close()
	}
}

type wsSession struct {
	c *wsClient

	mu   sync.Mutex // guards conn against close() from the engine at the end
	conn *websocket.Conn
	buf  bytes.Buffer
}

func (s *wsSession) setConn(c *websocket.Conn) {
	s.mu.Lock()
	s.conn = c
	s.mu.Unlock()
}

func (s *wsSession) close() {
	s.mu.Lock()
	c := s.conn
	s.conn = nil
	s.mu.Unlock()
	if c != nil {
		_ = c.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(100*time.Millisecond))
		_ = c.Close()
	}
}

// drop closes a broken connection without the close handshake.
func (s *wsSession) drop() {
	s.mu.Lock()
	c := s.conn
	s.conn = nil
	s.mu.Unlock()
	if c != nil {
		_ = c.Close()
	}
}

// connect opens a connection; status is the HTTP status of a refused upgrade.
func (s *wsSession) connect(ctx context.Context) (int, string) {
	ctx, cancel := context.WithTimeout(ctx, s.c.timeout)
	defer cancel()
	conn, resp, err := s.c.dialer.DialContext(ctx, s.c.url, s.c.header)
	if err != nil {
		if resp != nil {
			if resp.Body != nil {
				resp.Body.Close()
			}
			if errors.Is(err, websocket.ErrBadHandshake) {
				return resp.StatusCode, "websocket upgrade refused"
			}
		}
		return noStatus, wsError(err)
	}
	conn.SetReadLimit(s.c.limit)
	s.setConn(conn)
	return noStatus, ""
}

func (s *wsSession) do(ctx context.Context, _ time.Time, _ bool) (int, string) {
	if s.c.mode == models.WSModeConnect {
		status, cat := s.connect(ctx)
		if cat != "" {
			return status, cat
		}
		s.close()
		return http.StatusSwitchingProtocols, ""
	}
	if s.conn == nil {
		if status, cat := s.connect(ctx); cat != "" {
			return status, cat
		}
	}
	conn := s.conn
	// A stopped run must not wait for the read deadline.
	stop := context.AfterFunc(ctx, func() { _ = conn.NetConn().Close() })
	defer stop()
	deadline := time.Now().Add(s.c.timeout)
	_ = conn.SetWriteDeadline(deadline)
	if err := conn.WriteMessage(s.c.msgType, s.c.msg); err != nil {
		s.drop()
		return noStatus, wsError(err)
	}
	_ = conn.SetReadDeadline(deadline)
	if err := s.read(conn); err != nil {
		s.drop()
		return noStatus, wsError(err)
	}
	if len(s.c.expect) > 0 && !bytes.Contains(s.buf.Bytes(), s.c.expect) {
		return noStatus, errUnexpected
	}
	return noStatus, ""
}

// errUnexpected is the category of a reply without the expected text.
const errUnexpected = "unexpected response"

// read reads one whole message into s.buf (bounded by the read limit).
func (s *wsSession) read(conn *websocket.Conn) error {
	_, r, err := conn.NextReader()
	if err != nil {
		return err
	}
	s.buf.Reset()
	_, err = s.buf.ReadFrom(r)
	return err
}

func wsError(err error) string {
	var ce *websocket.CloseError
	switch {
	case errors.As(err, &ce):
		return fmt.Sprintf("connection closed by server (close code %d)", ce.Code)
	case errors.Is(err, websocket.ErrReadLimit):
		return "message over the size limit"
	case errors.Is(err, websocket.ErrBadHandshake):
		return "websocket upgrade refused"
	case errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) || strings.Contains(err.Error(), "use of closed network connection"):
		return "network error: connection closed by server"
	}
	return categorizeError(err)
}

// runSubscribe starts one subscriber per worker. Each opens a connection,
// sends the message once if there is one, then records every message it
// receives. A record is one gap: it starts when the previous message on the
// same connection arrived and ends when this one did, so throughput is
// messages per second and the latency percentiles are inter-message gaps.
// The first message on each connection only starts the clock. A dropped
// connection is recorded as an error and re-opened after a 1 s pause.
func (e *Engine) runSubscribe(wg *sync.WaitGroup) {
	for _, s := range e.workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e.activeWorkers.Add(1)
			defer e.activeWorkers.Add(-1)
			s.subscribeLoop()
		}()
	}
}

func (s *sender) subscribeLoop() {
	e := s.e
	ws := s.ps.(*wsSession)
	fail := func(status int, cat string) {
		now := clock.Now()
		if now.Before(e.measureStart) || !now.Before(e.measureEnd) {
			return
		}
		s.state.sec.Store(e.windowOf(now))
		s.rec.phases = phaseTimes{d: [numPhases]time.Duration{-1, -1, -1, -1, -1}}
		s.finish(0, now, now, now, status, cat)
		s.state.sec.Store(idleSec)
	}
	defer s.state.sec.Store(idleSec)
	for s.ctx.Err() == nil && clock.Now().Before(e.measureEnd) {
		s.state.sec.Store(e.windowOf(clock.Now()))
		if status, cat := ws.connect(s.ctx); cat != "" {
			if s.ctx.Err() != nil {
				return
			}
			fail(status, cat)
			if !sleepUntil(s.ctx, clock.Now().Add(time.Second)) {
				return
			}
			continue
		}
		conn := ws.conn
		if len(ws.c.msg) > 0 {
			_ = conn.SetWriteDeadline(time.Now().Add(ws.c.timeout))
			if err := conn.WriteMessage(ws.c.msgType, ws.c.msg); err != nil {
				ws.drop()
				fail(noStatus, wsError(err))
				continue
			}
		}
		stop := context.AfterFunc(s.ctx, func() { _ = conn.NetConn().Close() })
		// The deadline is on the wall clock and measureEnd on the measurement
		// clock; they can disagree by a few ms (QPC on Windows), so a deadline
		// at exactly measureEnd sometimes fired just before it and was counted
		// as a timeout. Pad it: reads past measureEnd are not counted anyway.
		_ = conn.SetReadDeadline(time.Now().Add(clock.Until(e.measureEnd) + 100*time.Millisecond))
		var prev time.Time
		for {
			if prev.IsZero() {
				s.state.sec.Store(e.windowOf(clock.Now()))
			} else {
				s.state.sec.Store(e.windowOf(prev))
			}
			err := ws.read(conn)
			now := clock.Now()
			if err != nil {
				ws.drop()
				if s.ctx.Err() == nil && now.Before(e.measureEnd) {
					fail(noStatus, wsError(err))
					sleepUntil(s.ctx, now.Add(time.Second))
				}
				break
			}
			if !now.Before(e.measureEnd) {
				break
			}
			if !prev.IsZero() && !prev.Before(e.measureStart) {
				cat := ""
				if len(ws.c.expect) > 0 && !bytes.Contains(ws.buf.Bytes(), ws.c.expect) {
					cat = errUnexpected
				}
				s.rec.phases = phaseTimes{d: [numPhases]time.Duration{-1, -1, -1, -1, -1}}
				s.finish(0, prev, prev, now, noStatus, cat)
			}
			prev = now
		}
		stop()
	}
}
