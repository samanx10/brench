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
