package cli

import (
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// The plain distributed progress line names the checks once any ran.
func TestChecksProgress(t *testing.T) {
	for _, c := range []struct {
		in   []models.CheckStat
		want string
	}{
		{nil, ""},
		{[]models.CheckStat{{Name: "a"}}, ""},
		{[]models.CheckStat{{Name: "a", Passes: 40}, {Name: "b", Passes: 2}}, "  checks all 42 passed"},
		{[]models.CheckStat{{Name: "a", Passes: 197, Fails: 3}}, "  checks 98.50% passed (3 failed)"},
		{[]models.CheckStat{{Name: "a", Passes: 999999, Fails: 1}}, "  checks >99.99% passed (1 failed)"},
	} {
		if got := checksProgress(c.in); got != c.want {
			t.Errorf("checksProgress(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

// vs completions offer its outputs and leave out every run flag vs refuses
// (the man pages and completion scripts come from the same list via mangen).
func TestVsCompletionsMatchRefusedFlags(t *testing.T) {
	var vs []string
	for _, c := range completionCommands() {
		if c.name == "vs" {
			vs = c.flags
		}
	}
	has := map[string]bool{}
	for _, f := range vs {
		has[f] = true
	}
	for _, f := range vsRefusedFlags {
		if has["--"+f] {
			t.Errorf("vs completion offers refused --%s", f)
		}
	}
	for _, f := range []string{"-o", "--output", "--html", "--csv", "--json", "--md", "--rounds", "--label-a"} {
		if !has[f] {
			t.Errorf("vs completion lacks %s", f)
		}
	}
	// and vs really refuses each of them
	for _, f := range []string{"--metrics-label", "--slo", "--stages"} {
		a, _, errb, _ := testApp(t)
		args := []string{"vs", "http://a.example/", "http://b.example/", f, "x=y"}
		if code := a.Main(args); code != ExitUsage {
			t.Errorf("vs %s: exit %d %s", f, code, errb)
		}
	}
}

// gate completions leave out every run flag gate refuses but keep gate's
// own flags, including --baseline and --save-baseline (run has flags of the
// same names, which gate never passes to a run); gate really refuses the
// dropped ones.
func TestGateCompletionsMatchRefusedFlags(t *testing.T) {
	var gate []string
	for _, c := range completionCommands() {
		if c.name == "gate" {
			gate = c.flags
		}
	}
	has := map[string]bool{}
	for _, f := range gate {
		has[f] = true
	}
	own := map[string]bool{}
	for _, f := range gateFlagNames() {
		own[f] = true
	}
	for _, f := range gateRefusedFlags {
		if has["--"+f] && !own[f] {
			t.Errorf("gate completion offers refused --%s", f)
		}
	}
	for _, f := range []string{"--baseline", "--save-baseline", "--baseline-target", "--runs", "--json", "--md", "--max-regression", "--rate", "--data"} {
		if !has[f] {
			t.Errorf("gate completion lacks %s", f)
		}
	}
	for _, args := range [][]string{{"--share-dir", "out"}, {"--junit", "j.xml"}, {"--live"}, {"--metrics-interval", "1s"}, {"--share", "http://s.example/"}, {"--slo", "p99<1s"}} {
		a, _, errb, _ := testApp(t)
		argv := append([]string{"gate", "--save-baseline", t.TempDir() + "/b.json", "http://a.example/"}, args...)
		if code := a.Main(argv); code != ExitUsage || !strings.Contains(errb.String(), args[0]+" is a brench run flag gate does not use") {
			t.Errorf("gate %v: exit %d %s", args, code, errb)
		}
	}
}
