package cli

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/samanx10/brench/internal/baseline"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
	share "github.com/samanx10/brench/internal/render"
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
	} else if r.SLO != nil && !r.SLO.Pass {
		miss := sloMisses(r.SLO)
		tc.Failure = &junitFailure{Message: "SLO missed: " + strings.Join(miss, "; "), Text: strings.Join(miss, "\n")}
		suite.Failures = 1
	} else if r.Baseline != nil && r.Baseline.Regressed {
		regs := baseline.Regressions(*r.Baseline)
		tc.Failure = &junitFailure{Message: "regression vs baseline: " + strings.Join(regs, "; "), Text: strings.Join(regs, "\n")}
		suite.Failures = 1
	}
	suite.TestCases = []junitCase{tc}
	// One test case per response check, failed when any evaluation failed.
	for _, c := range r.Checks {
		cc := junitCase{ClassName: "brench.checks", Name: checkLabel(c), Time: "0",
			SystemOut: fmt.Sprintf("%d passed, %d failed", c.Passes, c.Fails)}
		if c.Fails > 0 {
			msg := fmt.Sprintf("%d of %d failed (%s passed)", c.Fails, c.Passes+c.Fails, fmtCheckPct(checkPct(c), c.Fails))
			text := msg
			if n := share.CheckNote(c); n != "" {
				text += "\n" + n // why: a cut body or a failed template
			}
			cc.Failure = &junitFailure{Message: msg, Text: text}
			suite.Failures++
		}
		suite.Tests++
		suite.TestCases = append(suite.TestCases, cc)
	}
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

// protocolNote says what one record (a message, handshake, call or round
// trip: protowords) is in a WebSocket or gRPC run.
func protocolNote(r models.FinalResult) string {
	c := r.Test.Config
	switch c.Protocol {
	case models.ProtocolWebSocket:
		mode := models.WSModeEcho
		if c.WebSocket != nil && c.WebSocket.Mode != "" {
			mode = c.WebSocket.Mode
		}
		switch mode {
		case models.WSModeConnect:
			return "Each handshake is one new WebSocket connection (TCP, TLS, upgrade), then close."
		case models.WSModeSubscribe:
			return "Each message is one message the server pushed (msg/s: messages per second); its latency is the gap since the previous message on that connection."
		}
		return "Each message is one round trip on an open WebSocket connection: sent, then echoed back."
	case models.ProtocolGRPC:
		kind := models.GRPCUnary
		if r.Stream != nil {
			kind = r.Stream.Kind
		}
		switch kind {
		case models.GRPCServerStream:
			return "Each call is one server-streaming gRPC call, from the request to the end of the stream; the stream rows show the first message, the gaps between messages and messages per second. Errors are counted by gRPC status code."
		case models.GRPCClientStream:
			return "Each call is one client-streaming gRPC call: the messages are sent, the stream is half-closed and the reply is read. Errors are counted by gRPC status code."
		case models.GRPCBidi:
			return "Each round trip is one message sent and its reply on an open bidirectional gRPC stream. Errors are counted by gRPC status code."
		}
		return "Each call is one unary gRPC call; errors are counted by gRPC status code."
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

// sensitiveHeader reports whether a header value must not be written to
// reports or history: the same rule brench serve uses (Authorization,
// cookies, and names with token, key, secret, signature, csrf, ...).
func sensitiveHeader(name string) bool { return loadtest.SensitiveHeader(name) }

const redacted = "[redacted]"

// redactResult returns a copy of r that is safe to write to a file or a PR
// comment: secret-looking header values and request bodies are replaced.
func redactResult(r models.FinalResult) models.FinalResult {
	c := r.Test.Config
	c.Headers = redactHeaders(c.Headers)
	c.URL = loadtest.RedactURL(c.URL) // user:pass@ and ?token=
	c.Body = redactBody(c.Body)
	c = redactProtocol(c)
	if c.Scenario != nil {
		sc := *c.Scenario
		sc.Steps = make([]models.Step, len(c.Scenario.Steps))
		for i, st := range c.Scenario.Steps {
			st.Headers = redactHeaders(st.Headers)
			st.URL = loadtest.RedactURL(st.URL)
			st.Body = redactBody(st.Body)
			sc.Steps[i] = st
		}
		c.Scenario = &sc
	}
	r.Test.Config = loadtest.RedactClientOptions(c)
	return r
}

// redactBody replaces a body with its size. It is idempotent: a body that is
// already a redaction marker (compare.Redact ran first) keeps its size.
func redactBody(b string) string {
	if b == "" || isRedactedBody(b) {
		return b
	}
	return fmt.Sprintf("[redacted: %d bytes]", len(b))
}

func isRedactedBody(b string) bool {
	n, ok := strings.CutPrefix(b, "[redacted: ")
	if !ok {
		return false
	}
	n, ok = strings.CutSuffix(n, " bytes]")
	if !ok || n == "" {
		return false
	}
	for _, r := range n {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// redactProtocol hides WebSocket messages and gRPC request data (size only)
// and keeps only a protoset's file name: loadtest.RedactProtocol.
func redactProtocol(c models.TestConfig) models.TestConfig { return loadtest.RedactProtocol(c) }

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
