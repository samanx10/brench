package dist

import (
	"context"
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

// DialTCP connects to `brench agent --listen` at addr.
func DialTCP(ctx context.Context, addr string) (Endpoint, error) {
	d := net.Dialer{Timeout: 10 * time.Second}
	nc, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return Endpoint{}, err
	}
	return Endpoint{Name: addr, RW: nc}, nil
}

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
		if _, _, err := net.SplitHostPort(raw); err != nil {
			return nil, fmt.Errorf("bad agent %q: want host:port or ssh://[user@]host", raw)
		}
		out = append(out, AgentSpec{Addr: raw})
	}
	if len(out) == 0 {
		return nil, errors.New("--agents is empty")
	}
	return out, nil
}

// Connect opens an endpoint for spec. remoteCmd is the command run over ssh.
func Connect(ctx context.Context, spec AgentSpec, remoteCmd string, stderr io.Writer) (Endpoint, error) {
	if !spec.SSH {
		return DialTCP(ctx, spec.Addr)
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
