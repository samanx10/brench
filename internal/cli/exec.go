package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/samanx10/brench/internal/importer"
)

// --exec starts the server under test, waits until it is ready, runs the
// benchmark and stops the server (with its child processes) afterwards.
//
// The command is split into words and started directly, without a shell,
// unless it uses shell syntax (pipes, &&, ;, redirects, $VAR, %VAR%, globs,
// a leading NAME=value): then it runs through sh -c (cmd /C on Windows), as
// the user wrote it. On Windows a leading NAME=value is set by brench (cmd
// cannot), and the rest is started as above.

// execProc is a server --exec started.
type execProc struct {
	cmd     *exec.Cmd
	logPath string
	log     *os.File
	exited  chan struct{}
	waitErr error
	once    sync.Once
}

// shellChars are what makes a command need a shell.
const shellChars = "|&;<>()$`*?~\n"

// needsShell reports whether command uses shell syntax.
func needsShell(command string) bool {
	chars := shellChars
	if runtime.GOOS == "windows" {
		// cmd.exe has no ~ expansion, and ~ is common in 8.3 short paths
		// (C:\Users\RUNNER~1\...): it must not send a command to cmd.
		chars = strings.ReplaceAll(chars, "~", "")
		if strings.Count(command, "%") >= 2 {
			return true
		}
	}
	if strings.ContainsAny(command, chars) {
		return true
	}
	// FOO=bar ./server
	first, _, _ := strings.Cut(strings.TrimSpace(command), " ")
	if i := strings.Index(first, "="); i > 0 && !strings.ContainsAny(first[:i], `/\"'`) {
		return true
	}
	return false
}

// execArgv is the program and arguments --exec starts.
func execArgv(command string) ([]string, error) {
	command = strings.TrimSpace(command)
	if needsShell(command) {
		if runtime.GOOS == "windows" {
			return []string{"cmd", "/C", command}, nil
		}
		return []string{"sh", "-c", command}, nil
	}
	var words []string
	var err error
	if runtime.GOOS == "windows" {
		words, err = splitWindowsWords(command)
	} else {
		words, err = importer.SplitCommand(command)
	}
	if err != nil {
		return nil, fmt.Errorf("--exec %q: %v", command, err)
	}
	if len(words) == 0 {
		return nil, errors.New("--exec needs a command")
	}
	return words, nil
}

// splitWindowsWords splits on spaces outside double or single quotes;
// backslashes are path separators, not escapes.
func splitWindowsWords(s string) ([]string, error) {
	var out []string
	var cur strings.Builder
	var quote rune
	in := false
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote, in = r, true
		case r == ' ' || r == '\t':
			if in {
				out = append(out, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteRune(r)
			in = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unclosed %c quote", quote)
	}
	if in {
		out = append(out, cur.String())
	}
	return out, nil
}

// execLogPath is where a server's output goes when --exec-log is not given:
// one file per brench process, so two runs at once (make -j, a CI matrix on
// one machine) never truncate or mix each other's logs.
func execLogPath(label string) string {
	return filepath.Join(privateTempDir(filepath.Join(os.TempDir(), "brench-exec")), fmt.Sprintf("%s-%d.log", label, os.Getpid()))
}

// splitEnvPrefix takes the leading NAME=value words off command (the POSIX
// "FOO=bar ./server" form) and returns them as environment entries, quotes
// around a value removed. cmd.exe has no such form ('FOO' is not
// recognized), so on Windows brench sets them itself.
func splitEnvPrefix(command string) (env []string, rest string) {
	rest = strings.TrimSpace(command)
	for {
		end, quote := 0, rune(0)
		for i, r := range rest {
			if quote != 0 {
				if r == quote {
					quote = 0
				}
			} else if r == '"' || r == '\'' {
				quote = r
			} else if r == ' ' || r == '\t' {
				break
			}
			end = i + utf8.RuneLen(r)
		}
		word := rest[:end]
		name, val, ok := strings.Cut(word, "=")
		after := strings.TrimLeft(rest[end:], " \t")
		if !ok || !isEnvName(name) || after == "" {
			return env, rest
		}
		if len(val) >= 2 && (val[0] == '"' || val[0] == '\'') && val[len(val)-1] == val[0] {
			val = val[1 : len(val)-1]
		}
		env = append(env, name+"="+val)
		rest = after
	}
}

func isEnvName(s string) bool {
	if s == "" || (s[0] >= '0' && s[0] <= '9') {
		return false
	}
	for _, r := range s {
		if r != '_' && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// startExec starts command with its output in logPath.
func startExec(command, logPath string) (*execProc, error) {
	var env []string
	if runtime.GOOS == "windows" {
		env, command = splitEnvPrefix(command)
	}
	argv, err := execArgv(command)
	if err != nil {
		return nil, usageError{err}
	}
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return nil, fmt.Errorf("--exec log %s: %v", logPath, err)
	}
	// a server's output can hold its secrets (a DSN, a token it prints):
	// readable by this user only
	f, err := os.OpenFile(logPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, fmt.Errorf("--exec log %s: %v", logPath, err)
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	cmd.Stdout, cmd.Stderr = f, f
	setProcessGroup(cmd)
	if needsShell(command) {
		setShellCmdLine(cmd, strings.TrimSpace(command))
	}
	if err := cmd.Start(); err != nil {
		f.Close()
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			return nil, usagef("--exec: %s not found: check the command, or give its full path", argv[0])
		}
		return nil, fmt.Errorf("--exec: %v", err)
	}
	p := &execProc{cmd: cmd, logPath: logPath, log: f, exited: make(chan struct{})}
	go func() {
		p.waitErr = cmd.Wait()
		close(p.exited)
	}()
	return p, nil
}

// stopGrace is how long a server gets to exit after the polite signal.
var stopGrace = 3 * time.Second

// stop ends the server and every process it started: a polite signal
// (SIGTERM to the process group; CTRL_BREAK on Windows), then after
// stopGrace a kill of the whole tree. Safe to call more than once.
func (p *execProc) stop() {
	if p == nil {
		return
	}
	p.once.Do(func() {
		select {
		case <-p.exited:
		default:
			interruptTree(p.cmd)
			select {
			case <-p.exited:
			case <-time.After(stopGrace):
			}
			// children may outlive their parent: always end the tree
			killTree(p.cmd)
			select {
			case <-p.exited:
			case <-time.After(5 * time.Second):
			}
		}
		p.log.Close()
	})
}

// running reports whether the server has not exited.
func (p *execProc) running() bool {
	select {
	case <-p.exited:
		return false
	default:
		return true
	}
}

// tail returns the last n lines of the server's log.
func (p *execProc) tail(n int) []string {
	f, err := os.Open(p.logPath)
	if err != nil {
		return nil
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		lines = append(lines, sc.Text())
		if len(lines) > n {
			lines = lines[1:]
		}
	}
	return lines
}

// readyTarget is what --exec waits for: host:port (a TCP connect) or an
// http(s) URL (a 2xx or 3xx answer).
type readyTarget struct {
	addr string // host:port
	url  string
}

// parseReady reads --wait-for.
func parseReady(s string) (readyTarget, error) {
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return readyTarget{}, usagef("--wait-for %q: want host:port or an http(s) URL", s)
		}
		return readyTarget{url: s}, nil
	}
	if _, port, err := net.SplitHostPort(s); err != nil || port == "" {
		return readyTarget{}, usagef("--wait-for %q: want host:port (for example 127.0.0.1:8080) or an http(s) URL", s)
	}
	return readyTarget{addr: s}, nil
}

// readyFromTarget is the default readiness check: a TCP connect to the
// benchmark target's host and port.
func readyFromTarget(target string) (readyTarget, bool) {
	if !strings.Contains(target, "://") {
		if _, _, err := net.SplitHostPort(target); err == nil {
			return readyTarget{addr: target}, true // grpc host:port
		}
		return readyTarget{}, false
	}
	u, err := url.Parse(target)
	if err != nil || u.Hostname() == "" || strings.Contains(u.Host, "{{") {
		return readyTarget{}, false
	}
	port := u.Port()
	if port == "" {
		switch u.Scheme {
		case "https", "wss":
			port = "443"
		default:
			port = "80"
		}
	}
	return readyTarget{addr: net.JoinHostPort(u.Hostname(), port)}, true
}

func (r readyTarget) String() string {
	if r.url != "" {
		return r.url
	}
	return r.addr
}

// readyPoll is how often waitReady tries.
var readyPoll = 100 * time.Millisecond

// waitReady waits until r answers, the server exits, or timeout passes.
func waitReady(r readyTarget, p *execProc, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	client := &http.Client{Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for {
		if r.url != "" {
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, r.url, nil)
			if resp, err := client.Do(req); err == nil {
				resp.Body.Close()
				if resp.StatusCode >= 200 && resp.StatusCode < 400 {
					return nil
				}
			}
		} else {
			d := net.Dialer{Timeout: time.Second}
			if c, err := d.DialContext(ctx, "tcp", r.addr); err == nil {
				self := selfConnected(c)
				c.Close()
				if !self {
					return nil
				}
			}
		}
		select {
		case <-p.exited:
			code := ""
			if p.cmd.ProcessState != nil {
				code = fmt.Sprintf(" (exit code %d)", p.cmd.ProcessState.ExitCode())
			}
			return fmt.Errorf("the server exited before it was ready%s", code)
		case <-ctx.Done():
			return fmt.Errorf("%s was not ready after %s (raise --exec-timeout, or point --wait-for at what the server opens)", r, timeout)
		case <-time.After(readyPoll):
		}
	}
}

// isLoopbackTarget reports whether a URL or host:port names a loopback
// address literally (localhost, 127.x.x.x, ::1), not through DNS.
func isLoopbackTarget(target string) bool {
	host := target
	if strings.Contains(target, "://") {
		u, err := url.Parse(target)
		if err != nil {
			return false
		}
		host = u.Hostname()
	} else if h, _, err := net.SplitHostPort(target); err == nil {
		host = h
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// waitTCP waits until r accepts a connection, up to timeout.
func waitTCP(r readyTarget, timeout time.Duration) error {
	end := time.Now().Add(timeout)
	for {
		if c, err := net.DialTimeout("tcp", r.addr, time.Second); err == nil {
			self := selfConnected(c)
			c.Close()
			if !self {
				return nil
			}
		}
		if time.Now().After(end) {
			return fmt.Errorf("%s was not ready after %s", r, timeout)
		}
		time.Sleep(readyPoll)
	}
}

// selfConnected reports a TCP connection to itself. Dialing a loopback port
// nothing listens on can pick that same port as the source port, and TCP
// simultaneous open then "connects" with no server at all; Windows hands out
// ephemeral ports in order, so a port just freed for --exec is a likely pick.
// Readiness must not count that as the server being up.
func selfConnected(c net.Conn) bool {
	return c.LocalAddr().String() == c.RemoteAddr().String()
}
