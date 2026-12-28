package insights

import (
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestCheckCutAndTemplateFindings(t *testing.T) {
	r := openRun()
	r.Checks = []models.CheckStat{{Step: "export", Name: "json id exists", Passes: 0, Fails: 300, Cut: 300},
		{Name: "status is 200", Passes: 300}}
	mustFind(t, Analyze(r), "check-cut", Warning, "300 check results failed on a cut body", "export: json id exists", "MAX_RESPONSE_BODY_BYTES")
	mustNot(t, Analyze(r), "check-template")
	r.Checks = []models.CheckStat{{Name: "out of range", Fails: 1, TemplateErrors: 1}}
	mustFind(t, Analyze(r), "check-template", Warning, "1 check result failed because the check's template failed", "out of range")
	mustNot(t, Analyze(r), "check-cut")
	mustNot(t, Analyze(openRun()), "check-cut", "check-template")
}

func TestResentFinding(t *testing.T) {
	r := openRun()
	r.Resent = 450
	mustFind(t, Analyze(r), "resent", Warning, "450 requests were sent twice (1.5%)", "Idempotency-Key")
	r.Resent = 3
	mustFind(t, Analyze(r), "resent", Info, "3 requests were sent twice")
	mustNot(t, Analyze(openRun()), "resent")
}

func TestExtractMissedFinding(t *testing.T) {
	r := openRun()
	r.Steps = []models.StepStats{{Name: "get", Requests: 20, ExtractMisses: map[string]int64{"nope": 20, "id": 3}}, {Name: "use", Requests: 20}}
	// 20 responses: two variables missing 23 times is not "23 responses"
	mustFind(t, Analyze(r), "extract-missed", Warning, `An extract found nothing 23 times (2 variables): requests using it got "<no value>"`,
		"id (step get) in 3 of 20; nope (step get) in 20 of 20", "--once")
	r.Steps[0].ExtractMisses = map[string]int64{"nope": 20}
	mustFind(t, Analyze(r), "extract-missed", Warning, `An extract found nothing in 20 responses: requests using it got "<no value>"`)
	mustNot(t, Analyze(openRun()), "extract-missed")
}
