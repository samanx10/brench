package dist

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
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
}

// maxStartAhead bounds how far in the future a start time may be.
const maxStartAhead = 2 * time.Minute

// Serve runs one controller session over rw until the controller hangs up.
func Serve(ctx context.Context, rw io.ReadWriter, opts AgentOptions) error {
	if opts.Progress <= 0 {
		opts.Progress = time.Second
	}
	c := newConn(rw)
	if err := c.send(Message{Type: MsgHello, Agent: opts.Version, NeedAu: opts.Token != ""}); err != nil {
		return err
	}
	if opts.Token != "" {
		m, err := c.recv()
		if err != nil {
			return err
		}
		if m.Type != MsgAuth || subtle.ConstantTimeCompare([]byte(m.Token), []byte(opts.Token)) != 1 {
			_ = c.send(Message{Type: MsgError, Error: "authentication failed"})
			return errors.New("agent: authentication failed")
		}
	}
	if err := c.send(Message{Type: MsgReady}); err != nil {
		return err
	}

	msgs := make(chan Message)
	readErr := make(chan error, 1)
	go func() {
		for {
			m, err := c.recv()
			if err != nil {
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
	if err := eng.Start(ctx); err != nil {
		return fail("engine failed to start: " + err.Error())
	}
	done := make(chan struct{})
	go func() { eng.Wait(); close(done) }()
	tick := time.NewTicker(opts.Progress)
	defer tick.Stop()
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
			s := eng.MetricsSnapshot()
			p := &Progress{Phase: s.Phase, Elapsed: s.ElapsedSeconds, Requests: s.TotalRequests, Failed: s.FailedRequests, RPS: s.RequestsPerSecond, InFlight: s.InFlight}
			if s.Interval != nil {
				p.RPS = s.Interval.RPS
			}
			if err := c.send(Message{Type: MsgProgress, RunID: m.RunID, Snapshot: p}); err != nil {
				eng.Stop()
				<-done
				return err
			}
		}
	}
	if err := c.send(Message{Type: MsgResult, RunID: m.RunID, Partial: eng.Partial()}); err != nil {
		slog.Warn("agent: could not send result", "err", err)
		return err
	}
	return nil
}

// ListenOptions configure a TCP agent.
type ListenOptions struct {
	Addr string
	// Public allows a non-loopback listen address. Off by default.
	Public bool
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

// ListenAndServe accepts controllers one at a time until ctx is cancelled.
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
	ln, err := net.Listen("tcp", opts.Addr)
	if err != nil {
		return err
	}
	defer ln.Close()
	go func() { <-ctx.Done(); ln.Close() }()
	if opts.Ready != nil {
		opts.Ready(ln.Addr())
	}
	for {
		nc, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		// One session at a time: a load generator should not run two tests.
		sctx, cancel := context.WithCancel(ctx)
		go func() { <-sctx.Done(); nc.Close() }()
		if err := Serve(sctx, nc, opts.AgentOptions); err != nil {
			slog.Warn("agent session ended", "err", err)
		}
		cancel()
	}
}

// agentNow is the agent's clock for clock probes (tests skew it).
var agentNow = nowNs
