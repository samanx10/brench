package cli

import (
	"strings"
	"testing"
)

func TestHelpFeatureTopics(t *testing.T) {
	for topic, want := range map[string]string{
		"stages": "--stages LIST", "slo": "--slo LIST", "checks": "--check KEY=VALUE", "check": "--check KEY=VALUE",
		"data": "--data FILE", "metrics": "--prometheus ADDR", "baseline": "--fail-on-regression",
	} {
		a, out, errb, _ := testApp(t)
		if code := a.Main([]string{"help", topic}); code != ExitOK || !strings.Contains(out.String(), want) || errb.Len() > 0 {
			t.Errorf("help %s: exit %d, stdout has %q: %v, stderr %q", topic, code, want, strings.Contains(out.String(), want), errb.String())
		}
	}
}

func TestHelpUnknownTopicSuggests(t *testing.T) {
	for typo, want := range map[string]string{"slos": "brench help slo", "baselin": "brench help baseline", "stgaes": "brench help stages", "rnu": "brench help run"} {
		a, _, errb, _ := testApp(t)
		if code := a.Main([]string{"help", typo}); code != ExitUsage || !strings.Contains(errb.String(), "did you mean '"+want+"'") {
			t.Errorf("help %s: exit %d, stderr %q", typo, code, errb.String())
		}
	}
	a, _, errb, _ := testApp(t)
	a.Main([]string{"help", "zzzz"})
	if s := errb.String(); strings.Contains(s, "did you mean") || !strings.Contains(s, "Topics: stages, slo, checks, data, metrics, baseline") {
		t.Errorf("help zzzz: %q", s)
	}
}

func TestCompletionOffersHelpTopics(t *testing.T) {
	for _, sh := range []string{"bash", "fish", "powershell"} {
		a, out, _, _ := testApp(t)
		a.Main([]string{"completion", sh})
		if !strings.Contains(out.String(), "baseline") || !strings.Contains(out.String(), "glossary") {
			t.Errorf("%s completion has no help topics", sh)
		}
	}
}

// Every help page fits 80 columns when it is not printed to a terminal (piped
// to less, a man page, docs): long flag descriptions wrap under their column
// and long examples continue on a second line with a backslash. Only a line
// that is one unbreakable word (the schema modeline URL) may be wider.
func TestHelpFitsEightyColumns(t *testing.T) {
	pages := [][]string{{}, {"help"}}
	for _, name := range helpTopicNames() {
		pages = append(pages, []string{"help", name})
	}
	for name := range featureTopics {
		pages = append(pages, []string{"help", name})
	}
	for _, cmd := range []string{"run", "vs", "gate", "find", "llm", "serve", "import", "ws", "grpc", "curl", "probe", "agent", "report", "init"} {
		pages = append(pages, []string{cmd, "--help"})
	}
	for _, args := range pages {
		a, out, errb, _ := testApp(t)
		if code := a.Main(args); code != ExitOK || out.Len() == 0 {
			t.Errorf("%v: exit %d, stderr %q", args, code, errb.String())
			continue
		}
		for _, l := range strings.Split(out.String(), "\n") {
			if n := len([]rune(l)); n > 80 && !oneLongWord(l) {
				t.Errorf("brench %s: a %d-column line:\n%s", strings.Join(args, " "), n, l)
			}
		}
	}
}

// oneLongWord: a line wider than 80 columns only because one word in it is
// (a URL), so no wrapping could make it fit.
func oneLongWord(l string) bool {
	for _, w := range strings.Fields(l) {
		if len([]rune(w)) > 60 {
			return true
		}
	}
	return false
}
