package render

import (
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestCountNotes(t *testing.T) {
	cs := []models.CheckStat{
		{Step: "login", Name: "json id exists", Fails: 20, Cut: 20},
		{Name: "tmpl", Fails: 5, TemplateErrors: 3, Cut: 1},
		{Name: "fine", Passes: 9},
	}
	got := CheckNotes(cs)
	want := []string{
		"login: json id exists: of 20 failures, 20 read a body cut at MAX_RESPONSE_BODY_BYTES",
		"tmpl: of 5 failures, 1 read a body cut at MAX_RESPONSE_BODY_BYTES; 3 failed because the check's template failed",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("CheckNotes:\n%s", strings.Join(got, "\n"))
	}
	steps := []models.StepStats{{Name: "login", Requests: 20, ExtractMisses: map[string]int64{"token": 2, "nope": 20}}, {Name: "use", Requests: 20}}
	got = ExtractNotes(steps, models.ScenarioSequence)
	if len(got) != 2 || got[0] != `login: extract nope found nothing in 20 of 20 responses; requests using it sent "<no value>"` || !strings.Contains(got[1], "extract token found nothing in 2 of 20") {
		t.Errorf("ExtractNotes: %q", got)
	}
	if w := ExtractNotes(steps, models.ScenarioWeighted); !strings.HasSuffix(w[0], `"<no value>" or an earlier response's value`) {
		t.Errorf("weighted: %q", w[0])
	}
	if n := ResentNote(models.FinalResult{Resent: 1}); n != "1 request was sent twice: a kept-alive connection failed under it, so brench sent it again on a new one; only the second answer is counted" {
		t.Errorf("ResentNote: %q", n)
	}
	if ResentNote(models.FinalResult{}) != "" {
		t.Error("no resent, no note")
	}
	if md := MarkdownNotes([]string{`x sent "<no value>"`}); md != "- ⚠️ x sent \"&lt;no value&gt;\"\n" {
		t.Errorf("markdown: %q", md)
	}
}
