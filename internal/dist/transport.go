package dist

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// DefaultRemoteCommand starts an agent on the far side of ssh.
const DefaultRemoteCommand = "brench agent --stdio"

// DialOptions say how to reach TCP agents.
type DialOptions struct {
	// Pins are the accepted agent certificate fingerprints (sha256:HEX). An
	// agent spec's own #sha256:... pin replaces them for that agent.
	Pins []string
	// Insecure dials plaintext TCP (agents started with --insecure). The token
	// then travels in clear text.
	Insecure bool
	// Timeout bounds the TCP connect plus the TLS handshake (default 10 s).
	Timeout time.Duration
}

// DialTCP connects to `brench agent --listen` at addr. Unless o.Insecure, it
// runs a TLS 1.3 handshake and fails unless the agent's certificate matches
// a pin, before any protocol message (and so the token) is sent. With no pin
// it still connects, to name the fingerprint the agent presented in the error.
func DialTCP(ctx context.Context, addr string, o DialOptions) (Endpoint, error) {
	if o.Timeout <= 0 {
		o.Timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()
	var d net.Dialer
	nc, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return Endpoint{}, err
	}
	if o.Insecure {
		// A plaintext agent speaks first (hello); a TLS agent waits for a
		// ClientHello. Peek so the mismatch is named instead of timing out.
		br := bufio.NewReader(nc)
		_ = nc.SetReadDeadline(time.Now().Add(min(o.Timeout, 5*time.Second)))
		if _, err := br.Peek(1); err != nil {
			nc.Close()
			return Endpoint{}, fmt.Errorf("the agent sent nothing in plaintext (%v): it probably uses TLS; drop --agent-insecure and pin the fingerprint it printed with --agent-fingerprint", err)
		}
		_ = nc.SetReadDeadline(time.Time{})
		return Endpoint{Name: addr, RW: peekedConn{Conn: nc, r: br}}, nil
	}
	tc := tls.Client(nc, clientTLS(o.Pins))
	if err := tc.HandshakeContext(ctx); err != nil {
		nc.Close()
		var pe *PinError
		if errors.As(err, &pe) {
			return Endpoint{}, pe
		}
		return Endpoint{}, fmt.Errorf("TLS handshake with the agent failed: %v (an agent started with --insecure needs --agent-insecure on the controller; prefer TLS)", err)
	}
	return Endpoint{Name: addr, RW: tc}, nil
}

// peekedConn is a connection whose first bytes were read into r.
type peekedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c peekedConn) Read(b []byte) (int, error) { return c.r.Read(b) }

// procRW talks to a child process over its stdin and stdout.
type procRW struct {
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  io.ReadCloser
	once sync.Once
}

func (p *procRW) Read(b []byte) (int, error)  { return p.out.Read(b) }
func (p *procRW) Write(b []byte) (int, error) { return p.in.Write(b) }

// Close ends the session: closing stdin lets the agent exit cleanly; if it
// has not exited after 5 s it is killed.
func (p *procRW) Close() error {
	p.once.Do(func() {
		p.in.Close()
		done := make(chan struct{})
		go func() { _ = p.cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = p.cmd.Process.Kill()
			<-done
		}
	})
	return nil
}

// SpawnCommand starts name args... and speaks the protocol over its stdio.
// stderr of the child is passed to stderr (may be nil).
func SpawnCommand(label string, stderr io.Writer, name string, args ...string) (Endpoint, error) {
	cmd := exec.Command(name, args...)
	in, err := cmd.StdinPipe()
	if err != nil {
		return Endpoint{}, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return Endpoint{}, err
	}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return Endpoint{}, err
	}
	return Endpoint{Name: label, RW: &procRW{cmd: cmd, in: in, out: out}}, nil
}

// AgentSpec is one parsed --agents entry.
type AgentSpec struct {
	SSH  bool
	User string
	Host string
	Port string
	Addr string // TCP host:port
	// Fingerprint pins this TCP agent's certificate (host:port#sha256:HEX).
	Fingerprint string
}

func (s AgentSpec) String() string {
	if s.SSH {
		u := s.Host
		if s.User != "" {
			u = s.User + "@" + u
		}
		return "ssh://" + u
	}
	return s.Addr
}

// ParseAgents parses a comma-separated --agents value: ssh://[user@]host[:port]
// entries start an agent over ssh, host:port entries dial a TCP agent.
func ParseAgents(v string) ([]AgentSpec, error) {
	var out []AgentSpec
	for _, raw := range strings.Split(v, ",") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if strings.HasPrefix(raw, "ssh://") {
			if strings.Contains(raw, "#") {
				return nil, fmt.Errorf("bad agent %q: a fingerprint pin is for TCP agents only (ssh checks the host key)", raw)
			}
			u, err := url.Parse(raw)
			if err != nil || u.Hostname() == "" {
				return nil, fmt.Errorf("bad agent %q: want ssh://[user@]host[:port]", raw)
			}
			s := AgentSpec{SSH: true, Host: u.Hostname(), Port: u.Port()}
			if u.User != nil {
				s.User = u.User.Username()
			}
			out = append(out, s)
			continue
		}
		addr, pin, hasPin := strings.Cut(raw, "#")
		if _, _, err := net.SplitHostPort(addr); err != nil {
			return nil, fmt.Errorf("bad agent %q: want host:port[#sha256:FINGERPRINT] or ssh://[user@]host", raw)
		}
		spec := AgentSpec{Addr: addr}
		if hasPin {
			fp, err := NormalizeFingerprint(pin)
			if err != nil {
				return nil, fmt.Errorf("agent %s: %w", addr, err)
			}
			spec.Fingerprint = fp
		}
		out = append(out, spec)
	}
	if len(out) == 0 {
		return nil, errors.New("--agents is empty")
	}
	return out, nil
}

// Connect opens an endpoint for spec. remoteCmd is the command run over ssh;
// o applies to TCP agents.
func Connect(ctx context.Context, spec AgentSpec, remoteCmd string, stderr io.Writer, o DialOptions) (Endpoint, error) {
	if !spec.SSH {
		if spec.Fingerprint != "" {
			o.Pins = []string{spec.Fingerprint}
		}
		return DialTCP(ctx, spec.Addr, o)
	}
	if remoteCmd == "" {
		remoteCmd = DefaultRemoteCommand
	}
	args := []string{"-o", "BatchMode=yes", "-T"}
	if spec.Port != "" {
		args = append(args, "-p", spec.Port)
	}
	target := spec.Host
	if spec.User != "" {
		target = spec.User + "@" + target
	}
	args = append(args, "--", target, remoteCmd)
	return SpawnCommand(spec.String(), stderr, "ssh", args...)
}

// brokenRW stands in for an agent that could not be reached, so it still
// counts as a failed agent and the result is labelled partial.
type brokenRW struct{ err error }

func (b brokenRW) Read([]byte) (int, error)  { return 0, b.err }
func (b brokenRW) Write([]byte) (int, error) { return 0, b.err }
func (b brokenRW) Close() error              { return nil }

// UnreachableEndpoint is an endpoint whose connection failed with err.
func UnreachableEndpoint(name string, err error) Endpoint {
	return Endpoint{Name: name, RW: brokenRW{err: err}}
}
