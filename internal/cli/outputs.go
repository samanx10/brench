package cli

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/samanx10/brench/internal/models"
)

// writeOutput writes data to path, or to stdout when path is "-". Missing
// parent directories are created, like --share-dir does, so a finished run
// is not lost to a typo-free but new output path.
func (a *App) writeOutput(path string, render func(io.Writer) error) error {
	if path == "-" {
		return render(a.stdout)
	}
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := render(f); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// WriteJSON writes the full report (schema v2) as indented JSON.
func WriteJSON(w io.Writer, r models.FinalResult) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}

// JUnit structures (the subset CI systems read).
type junitSuite struct {
	XMLName   xml.Name    `xml:"testsuite"`
	Name      string      `xml:"name,attr"`
	Tests     int         `xml:"tests,attr"`
	Failures  int         `xml:"failures,attr"`
	Errors    int         `xml:"errors,attr"`
	Time      string      `xml:"time,attr"`
	TestCases []junitCase `xml:"testcase"`
}

type junitCase struct {
	ClassName string        `xml:"classname,attr"`
	Name      string        `xml:"name,attr"`
	Time      string        `xml:"time,attr"`
	Failure   *junitFailure `xml:"failure,omitempty"`
	Error     *junitFailure `xml:"error,omitempty"`
	SystemOut string        `xml:"system-out,omitempty"`
}

type junitFailure struct {
	Message string `xml:"message,attr"`
	Text    string `xml:",chardata"`
}

// WriteJUnit writes one test case for the run. Failed assertions become a
// <failure>; a run that could not complete becomes an <error>.
func WriteJUnit(w io.Writer, r models.FinalResult) error {
	tc := junitCase{
		ClassName: "brench",
		Name:      runLabel(r),
		Time:      fmt.Sprintf("%.3f", r.DurationSec),
		SystemOut: quietLine(r),
	}
	suite := junitSuite{Name: "brench", Tests: 1, Time: tc.Time}
	if r.Test.Status == models.StatusFailed {
		msg := "run failed"
		if r.Test.Error != "" {
			msg += ": " + r.Test.Error
		}
		tc.Error = &junitFailure{Message: msg, Text: msg}
		suite.Errors = 1
	} else if r.Assertions != nil && !r.Assertions.Passed {
		tc.Failure = &junitFailure{
			Message: "assertions failed: " + strings.Join(r.Assertions.Failures, "; "),
			Text:    strings.Join(r.Assertions.Failures, "\n"),
		}
		suite.Failures = 1
	}
	suite.TestCases = []junitCase{tc}
	if _, err := io.WriteString(w, xml.Header); err != nil {
		return err
	}
	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	if err := enc.Encode(suite); err != nil {
		return err
	}
	_, err := io.WriteString(w, "\n")
	return err
}

// runLabel names a run: its name, else "METHOD URL", else the scenario.
func runLabel(r models.FinalResult) string {
	c := r.Test.Config
	if c.Name != "" {
		return c.Name
	}
	if c.Scenario != nil && len(c.Scenario.Steps) > 0 {
		name := c.Scenario.Name
		if name == "" {
			name = "scenario"
		}
		return fmt.Sprintf("%s (%d steps)", name, len(c.Scenario.Steps))
	}
	return methodURL(c)
}

// protocolNote says what one "request" is in a WebSocket or gRPC run.
func protocolNote(c models.TestConfig) string {
	switch c.Protocol {
	case models.ProtocolWebSocket:
		mode := models.WSModeEcho
		if c.WebSocket != nil && c.WebSocket.Mode != "" {
			mode = c.WebSocket.Mode
		}
		switch mode {
		case models.WSModeConnect:
			return "Each request is one WebSocket handshake (TCP, TLS, upgrade), then close."
		case models.WSModeSubscribe:
			return "Each request is one received message; req/s is messages per second and latency is the gap since the previous message on that connection."
		}
		return "Each request is one message round trip on an open WebSocket connection."
	case models.ProtocolGRPC:
		return "Each request is one unary gRPC call; errors are counted by gRPC status code."
	}
	return ""
}

// methodURL is "METHOD URL" for HTTP, "WebSocket <mode> URL" or
// "gRPC package.Service/Method HOST:PORT" for the other protocols.
func methodURL(c models.TestConfig) string {
	switch c.Protocol {
	case models.ProtocolWebSocket:
		mode := models.WSModeEcho
		if c.WebSocket != nil && c.WebSocket.Mode != "" {
			mode = c.WebSocket.Mode
		}
		return "WebSocket " + mode + " " + c.URL
	case models.ProtocolGRPC:
		m := ""
		if c.GRPC != nil {
			m = c.GRPC.Method
		}
		return "gRPC " + m + " " + c.URL
	}
	m := c.Method
	if m == "" {
		m = "GET"
	}
	return m + " " + c.URL
}

// sensitiveHeader reports whether a header value must not be written to reports.
func sensitiveHeader(name string) bool {
	n := strings.ToLower(name)
	switch n {
	case "authorization", "proxy-authorization", "cookie", "set-cookie":
		return true
	}
	for _, s := range []string{"token", "secret", "key", "password", "auth", "session"} {
		if strings.Contains(n, s) {
			return true
		}
	}
	return false
}

const redacted = "[redacted]"

// redactResult returns a copy of r that is safe to write to a file or a PR
// comment: secret-looking header values and request bodies are replaced.
func redactResult(r models.FinalResult) models.FinalResult {
	c := r.Test.Config
	c.Headers = redactHeaders(c.Headers)
	if c.Body != "" {
		c.Body = fmt.Sprintf("[redacted: %d bytes]", len(c.Body))
	}
	c = redactProtocol(c)
	if c.Scenario != nil {
		sc := *c.Scenario
		sc.Steps = make([]models.Step, len(c.Scenario.Steps))
		for i, st := range c.Scenario.Steps {
			st.Headers = redactHeaders(st.Headers)
			if st.Body != "" {
				st.Body = fmt.Sprintf("[redacted: %d bytes]", len(st.Body))
			}
			sc.Steps[i] = st
		}
		c.Scenario = &sc
	}
	r.Test.Config = c
	return r
}

// redactProtocol hides WebSocket messages and gRPC request data the way
// bodies are hidden (size only), and keeps only the file name of a protoset
// (a full path can name the user). gRPC metadata is in Headers.
func redactProtocol(c models.TestConfig) models.TestConfig {
	if c.WebSocket != nil {
		ws := *c.WebSocket
		if ws.Message != "" {
			ws.Message = fmt.Sprintf("[redacted: %d bytes]", len(ws.Message))
		}
		if ws.Expect != "" {
			ws.Expect = fmt.Sprintf("[redacted: %d bytes]", len(ws.Expect))
		}
		c.WebSocket = &ws
	}
	if c.GRPC != nil {
		g := *c.GRPC
		if g.Data != "" {
			g.Data = fmt.Sprintf("[redacted: %d bytes]", len(g.Data))
		}
		if g.Protoset != "" {
			g.Protoset = g.Protoset[strings.LastIndexAny(g.Protoset, `/\`)+1:] // either separator, on any OS
		}
		c.GRPC = &g
	}
	return c
}

func redactHeaders(h map[string]string) map[string]string {
	if h == nil {
		return nil
	}
	out := make(map[string]string, len(h))
	for k, v := range h {
		if sensitiveHeader(k) {
			v = redacted
		}
		out[k] = v
	}
	return out
}
