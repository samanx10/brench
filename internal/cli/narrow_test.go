package cli

import (
	"io"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/tui"
)

// At 40 columns plain lines (warnings, the dist header) are broken by hand
// so the terminal never wraps them; unknown width leaves them alone.
func TestPrintWrappedFitsNarrowTerminals(t *testing.T) {
	a, _, errb, _ := testApp(t)
	a.isTTY = func(io.Writer) bool { return true }
	a.getenv = func(k string) string {
		if k == "COLUMNS" {
			return "40"
		}
		return ""
	}
	msg := "warning: --agent-insecure: TCP agents are reached in plaintext; the token and the run config travel in clear text."
	a.printWrapped(a.stderr, msg)
	lines := strings.Split(strings.TrimRight(errb.String(), "\n"), "\n")
	if len(lines) < 3 {
		t.Fatalf("not wrapped: %q", errb.String())
	}
	for _, l := range lines {
		if tui.VisibleWidth(l) >= 40 {
			t.Fatalf("line %q is %d wide at 40 columns", l, tui.VisibleWidth(l))
		}
	}
	if got := strings.Join(strings.Fields(errb.String()), " "); got != msg {
		t.Fatalf("text changed: %q", got)
	}

	b, _, errb2, _ := testApp(t)
	b.printWrapped(b.stderr, msg)
	if errb2.String() != msg+"\n" {
		t.Fatalf("not a terminal: %q", errb2.String())
	}
}
