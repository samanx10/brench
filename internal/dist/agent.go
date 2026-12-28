package dist

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// AgentOptions configure one agent.
type AgentOptions struct {
	// Token, when set, must be the first thing the controller sends. Required
	// for TCP; empty for --stdio, where ssh already authenticated the caller.
	Token string
	// Limits are the agent's own safety limits. The controller cannot raise
	// them: private targets need --allow-private on the agent too.
	Limits  models.Limits
	Version string
	// Progress is how often live counters are sent (default 1 s).
	Progress time.Duration
	// HandshakeTimeout bounds hello, auth and ready on connections that
	// support deadlines (TCP, TLS); default 10 s.
	HandshakeTimeout time.Duration
	// Logger receives agent warnings; nil means slog.Default().
	Logger *slog.Logger

	// session, set by ListenAndServe, is called once the controller has
	// authenticated and before ready: it waits for the agent's one session
	// slot and returns its release.
	session func(context.Context) (func(), error)
}

// testAgentTLS, set only by tests, is the TLS config agents' engines trust.
var testAgentTLS *tls.Config

func (o AgentOptions) logger() *slog.Logger {
	if o.Logger != nil {
		return o.Logger
	}
	return slog.Default()
}

type deadliner interface{ SetDeadline(time.Time) error }

// maxStartAhead bounds how far in the future a start time may be.
const maxStartAhead = 2 * time.Minute

// Serve runs one controller session over rw until the controller hangs up.
func Serve(ctx context.Context, rw io.ReadWriter, opts AgentOptions) error {
	if opts.Progress <= 0 {
		opts.Progress = time.Second
	}
	if opts.HandshakeTimeout <= 0 {
		opts.HandshakeTimeout = 10 * time.Second
	}
	c := newConn(rw)
	c.max = maxLinePreAuth
	dl, hasDeadline := rw.(deadliner)
	if hasDeadline {
		_ = dl.SetDeadline(time.Now().Add(opts.HandshakeTimeout))
	}
	if err := c.send(Message{Type: MsgHello, Agent: opts.Version, NeedAu: opts.Token != "", Caps: agentCaps}); err != nil {
		return err
	}
	if opts.Token != "" {
		m, err := c.recv()
		if err != nil {
			var ve *VersionError
			if errors.As(err, &ve) {
				_ = c.send(Message{Type: MsgError, Error: ve.Error()})
			}
			return err
		}
		if m.Type != MsgAuth || subtle.ConstantTimeCompare([]byte(m.Token), []byte(opts.Token)) != 1 {
			_ = c.send(Message{Type: MsgError, Error: "authentication failed"})
			return errors.New("agent: authentication failed")
		}
	}
	if opts.session != nil {
		// Authenticated: wait (without the handshake deadline) for the
		// session slot, so only a controller with the token can hold it.
		if hasDeadline {
			_ = dl.SetDeadline(time.Time{})
		}
		release, err := opts.session(ctx)
		if err != nil {
			return err
		}
		defer release()
		if hasDeadline {
			_ = dl.SetDeadline(time.Now().Add(opts.HandshakeTimeout))
		}
	}
	if err := c.send(Message{Type: MsgReady}); err != nil {
		return err
	}
	if hasDeadline {
		_ = dl.SetDeadline(time.Time{})
	}
	c.max = maxLineControl

	msgs := make(chan Message)
	readErr := make(chan error, 1)
	go func() {
		for {
			m, err := c.recv()
			if err != nil {
				var ve *VersionError
				if errors.As(err, &ve) {
					_ = c.send(Message{Type: MsgError, Error: ve.Error()})
				}
				readErr <- err
				return
			}
			select {
			case msgs <- m:
			case <-ctx.Done():
				return
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-readErr:
			if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) || errors.Is(err, io.ErrClosedPipe) {
				return nil
			}
			return err
		case m := <-msgs:
			switch m.Type {
			case MsgPing:
				if err := c.send(Message{Type: MsgPong, Seq: m.Seq, TimeNs: agentNow()}); err != nil {
					return err
				}
			case MsgRun:
				if err := runOne(ctx, c, m, opts, msgs, readErr); err != nil {
					return err
				}
			case MsgStop:
				// Nothing running: ignore.
			default:
				_ = c.send(Message{Type: MsgError, Error: fmt.Sprintf("unexpected message %q", m.Type)})
			}
		}
	}
}

// runOne runs the engine for one run message and sends the result.
func runOne(ctx context.Context, c *conn, m Message, opts AgentOptions, msgs <-chan Message, readErr chan error) error {
	fail := func(msg string) error { return c.send(Message{Type: MsgError, RunID: m.RunID, Error: msg}) }
	if m.Config == nil {
		return fail("run without a config")
	}
	cfg := *m.Config
	if err := loadtest.CheckAgentConfig(cfg); err != nil {
		return fail("agent refused the config: " + err.Error())
	}
	if err := loadtest.ValidateConfig(cfg, opts.Limits); err != nil {
		msg := err.Error()
		if !opts.Limits.AllowPrivate && (strings.Contains(strings.ToLower(msg), "private") || strings.Contains(strings.ToLower(msg), "localhost")) {
			msg += " (start the agent with --allow-private to allow it)"
		}
		return fail("agent refused the config: " + msg)
	}
	startAt := time.Unix(0, m.StartAtNs)
	wait := time.Until(startAt)
	if wait > maxStartAhead {
		return fail(fmt.Sprintf("start time is %s ahead (max %s): check clocks", wait.Round(time.Second), maxStartAhead))
	}
	stopEarly := false
	if wait > 0 {
		timer := time.NewTimer(wait)
	waitLoop:
		for {
			select {
			case <-timer.C:
				break waitLoop
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case err := <-readErr:
				timer.Stop()
				readErr <- err
				return nil
			case mm := <-msgs:
				if mm.Type == MsgStop {
					timer.Stop()
					stopEarly = true
					break waitLoop
				}
				if mm.Type == MsgPing {
					_ = c.send(Message{Type: MsgPong, Seq: mm.Seq, TimeNs: agentNow()})
				}
			}
		}
	}
	if stopEarly {
		return fail("stopped before start")
	}

	eng := loadtest.NewEngine(m.RunID, cfg, opts.Limits)
	if testAgentTLS != nil {
		eng.SetTLSConfig(testAgentTLS)
	}
	eng.KeepWindowHistograms()
	if m.Share != nil {
		shareable := len(cfg.Stages) > 0 || fixedRate(cfg) && (m.MaxRequests > 0 || cfg.RampUpSeconds > 0)
		if !shareable || m.Share.Of < 1 || m.Share.Index < 0 || m.Share.Index >= m.Share.Of {
			return fail(fmt.Sprintf("agent refused the config: bad share %d of %d", m.Share.Index, m.Share.Of))
		}
		eng.SetShare(m.Share.Index, m.Share.Of)
	}
	if m.Seed != nil {
		eng.SetSeed(*m.Seed)
	}
	if m.MaxRequests > 0 {
		eng.SetMaxRequests(m.MaxRequests)
	}
	if err := eng.Start(ctx); err != nil {
		return fail("engine failed to start: " + err.Error())
	}
	// Windows are numbered from this engine's start. If it starts a second or
	// more after the synchronized start (the run message arrived late, or the
	// https protocol probe that Start makes before its clock waited on a slow
	// host), say so, and the controller lines its windows up with the other
	// agents'. Measured after Start, so the probe's time is included.
	winOffset := 0
	if late := time.Since(startAt); late >= time.Second {
		winOffset = int(late / time.Second)
	}
	done := make(chan struct{})
	go func() { eng.Wait(); close(done) }()
	tick := time.NewTicker(opts.Progress)
	defer tick.Stop()
	pt := progressTracker{offset: winOffset}
	for running := true; running; {
		select {
		case <-done:
			running = false
		case <-ctx.Done():
			eng.Stop()
		case err := <-readErr:
			// Controller is gone: stop and finish quietly.
			eng.Stop()
			<-done
			readErr <- err
			return nil
		case mm := <-msgs:
			switch mm.Type {
			case MsgStop:
				go eng.Stop()
			case MsgPing:
				_ = c.send(Message{Type: MsgPong, Seq: mm.Seq, TimeNs: agentNow()})
			}
		case <-tick.C:
			p := pt.next(eng)
			if err := c.send(Message{Type: MsgProgress, RunID: m.RunID, Snapshot: p}); err != nil {
				eng.Stop()
				<-done
				return err
			}
		}
	}
	// A last progress message carries the final windows and histograms, so
	// the controller's live view ends on the agent's complete numbers.
	if err := c.send(Message{Type: MsgProgress, RunID: m.RunID, Snapshot: pt.next(eng)}); err != nil {
		return err
	}
	part := eng.Partial()
	part.WindowOffset = winOffset
	if err := c.send(Message{Type: MsgResult, RunID: m.RunID, Partial: part}); err != nil {
		opts.logger().Warn("agent: could not send result", "err", err)
		return err
	}
	return nil
}

// agentCaps are the capabilities this agent announces in hello.
var agentCaps = []string{CapProto, CapStages, CapConn, CapSeedCount, CapData, CapStageCap, CapProxy, CapLiveChecks, CapTrace, CapArrival, CapOnce, CapRampShare}

// progressTracker builds progress messages: cumulative counters plus what
// the histograms and the published windows gained since the last message.
type progressTracker struct {
	lat, svc  *loadtest.Histogram
	intervals int
	offset    int // common window index of the first window
}

func (t *progressTracker) next(eng *loadtest.Engine) *Progress {
	v := eng.Live()
	s := v.Snapshot
	p := &Progress{Phase: s.Phase, Elapsed: s.ElapsedSeconds, Requests: s.TotalRequests, Failed: s.FailedRequests, RPS: s.RequestsPerSecond, InFlight: s.InFlight,
		Backlog: v.Backlog, TargetRPS: v.TargetRPS, Errors: s.Errors, StatusCodes: s.StatusCodes,
		Stream: eng.LiveStream()}
	if s.Interval != nil {
		p.RPS = s.Interval.RPS
	}
	p.Checks, p.Data = eng.LiveChecks()
	if lat, svc := eng.LiveHistograms(); lat != nil {
		dl, ok1 := lat.EncodeSince(t.lat)
		ds, ok2 := svc.EncodeSince(t.svc)
		if !ok1 || !ok2 {
			dl, ds, p.Reset = lat.Encode(), svc.Encode(), true
		}
		if dl.Count > 0 || p.Reset {
			p.Latency = &dl
		}
		if ds.Count > 0 || p.Reset {
			p.Service = &ds
		}
		t.lat, t.svc = lat, svc
	}
	if len(v.Intervals) > t.intervals {
		p.Intervals = v.Intervals[t.intervals:]
		// Histograms of exactly these windows: the engine appends both under
		// one lock, but Live and WindowHistograms take it separately, so cut
		// to the shorter (the rest goes out with the next message).
		hs := eng.WindowHistograms(t.intervals)
		if len(hs) < len(p.Intervals) {
			p.Intervals = p.Intervals[:len(hs)]
		}
		p.WindowLatency = hs[:len(p.Intervals)]
		p.WindowOffset = t.offset
		t.intervals += len(p.Intervals)
	}
	return p
}

// ListenOptions configure a TCP agent.
type ListenOptions struct {
	Addr string
	// Public allows a non-loopback listen address. Off by default.
	Public bool
	// Cert is the agent's TLS certificate. Every session is TLS 1.3 unless
	// Insecure is set; ListenAndServe refuses to start with neither.
	Cert *tls.Certificate
	// Insecure serves plaintext TCP: the token travels in clear text.
	Insecure bool
	AgentOptions
	// Ready, if set, receives the bound address once listening.
	Ready func(net.Addr)
}

// ErrPublicListen is returned for a non-loopback address without Public.
var ErrPublicListen = errors.New("refusing to listen on a non-loopback address without --listen-public")

// CheckListenAddr reports whether addr is loopback-only.
func CheckListenAddr(addr string) (loopback bool, err error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false, err
	}
	if host == "localhost" {
		return true, nil
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback(), nil
}

// maxPendingHandshakes bounds connections still in TLS, hello or auth; more
// are closed at once.
const maxPendingHandshakes = 32

// ListenAndServe serves one controller session at a time until ctx is
// cancelled. Handshakes (TLS, hello, auth) run concurrently, each within
// HandshakeTimeout, and only an authenticated controller takes the session
// slot: a peer without the token cannot keep a controller out.
func ListenAndServe(ctx context.Context, opts ListenOptions) error {
	if opts.Token == "" {
		return errors.New("a TCP agent needs --token (or BRENCH_AGENT_TOKEN)")
	}
	loop, err := CheckListenAddr(opts.Addr)
	if err != nil {
		return err
	}
	if !loop && !opts.Public {
		return ErrPublicListen
	}
	if opts.Cert == nil && !opts.Insecure {
		return errors.New("a TCP agent needs a TLS certificate (or explicitly --insecure)")
	}
	if opts.HandshakeTimeout <= 0 {
		opts.HandshakeTimeout = 10 * time.Second
	}
	ln, err := net.Listen("tcp", opts.Addr)
	if err != nil {
		return err
	}
	defer ln.Close()
	go func() { <-ctx.Done(); ln.Close() }()
	if opts.Ready != nil {
		opts.Ready(ln.Addr())
	}
	// One session at a time: a load generator should not run two tests.
	slot := make(chan struct{}, 1)
	pending := make(chan struct{}, maxPendingHandshakes)
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		nc, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		select {
		case pending <- struct{}{}:
		default:
			opts.logger().Warn("agent: too many connections still authenticating; closing a new one")
			nc.Close()
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			var once sync.Once
			donePending := func() { once.Do(func() { <-pending }) }
			defer donePending()
			sctx, cancel := context.WithCancel(ctx)
			defer cancel()
			go func() { <-sctx.Done(); nc.Close() }()
			var rw io.ReadWriter = nc
			if opts.Cert != nil && !opts.Insecure {
				tc := tls.Server(nc, serverTLS(*opts.Cert))
				_ = nc.SetDeadline(time.Now().Add(opts.HandshakeTimeout))
				if err := tc.HandshakeContext(sctx); err != nil {
					opts.logger().Warn("agent: TLS handshake failed (a controller without TLS needs this agent to run with --insecure)", "err", err)
					return
				}
				rw = tc
			}
			ao := opts.AgentOptions
			ao.session = func(ctx context.Context) (func(), error) {
				donePending()
				select {
				case slot <- struct{}{}:
					return func() { <-slot }, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			if err := Serve(sctx, rw, ao); err != nil {
				opts.logger().Warn("agent session ended", "err", err)
			}
		}()
	}
}

// agentNow is the agent's clock for clock probes (tests skew it).
var agentNow = nowNs
