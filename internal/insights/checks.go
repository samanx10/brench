package insights

import (
	"fmt"
	"sort"
	"strings"
)

func init() { rules = append(rules, ruleCheckCut, ruleCheckTemplate) }

// ruleCheckCut: checks failed on bodies cut at MAX_RESPONSE_BODY_BYTES. A
// json check on a cut body cannot parse it, so it fails on every request
// with nothing else saying why.
func ruleCheckCut(c *ctx) []Finding {
	var n int64
	var names []string
	for _, ch := range c.r.Checks {
		if ch.Cut > 0 {
			n += ch.Cut
			names = append(names, checkLabel(ch.Step, ch.Name))
		}
	}
	if n == 0 {
		return nil
	}
	return one(Finding{ID: "check-cut", Severity: Warning, score: float64(n),
		Title: fmt.Sprintf("%s check %s failed on a cut body: the response was longer than MAX_RESPONSE_BODY_BYTES",
			fmtInt(n), plural(n, "result", "results")),
		Detail: fmt.Sprintf("Checks and extract read a response body up to MAX_RESPONSE_BODY_BYTES (1 MiB by default); the rest is not read, "+
			"so a json check cannot parse it and a contains may miss text past the limit. Affected: %s.", strings.Join(names, "; ")),
		Next: "Raise MAX_RESPONSE_BODY_BYTES above the body size (for example MAX_RESPONSE_BODY_BYTES=8388608 for 8 MiB), or check a smaller endpoint."})
}

// ruleCheckTemplate: a check's template failed while it ran, which fails
// the check.
func ruleCheckTemplate(c *ctx) []Finding {
	var n int64
	var names []string
	for _, ch := range c.r.Checks {
		if ch.TemplateErrors > 0 {
			n += ch.TemplateErrors
			names = append(names, checkLabel(ch.Step, ch.Name))
		}
	}
	if n == 0 {
		return nil
	}
	return one(Finding{ID: "check-template", Severity: Warning, score: float64(n),
		Title: fmt.Sprintf("%s check %s failed because the check's template failed", fmtInt(n), plural(n, "result", "results")),
		Detail: fmt.Sprintf("The template in a check (contains, notContains or equals) could not be filled for those requests, "+
			"for example {{index .Vars.ids 5}} on a list with fewer items, so the check failed rather than compare its raw text. Affected: %s.",
			strings.Join(names, "; ")),
		Next: "Fix the template so it works for every response (index within the list, or a value every response has)."})
}

func checkLabel(step, name string) string {
	if step != "" {
		return step + ": " + name
	}
	return name
}

func init() { rules = append(rules, ruleExtractMisses) }

// ruleExtractMisses: an extract rule found nothing in some responses, so
// the requests that use the value sent "<no value>" (or an older value).
func ruleExtractMisses(c *ctx) []Finding {
	var n int64
	var said []string
	for _, st := range c.r.Steps {
		names := make([]string, 0, len(st.ExtractMisses))
		for k := range st.ExtractMisses {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			m := st.ExtractMisses[k]
			n += m
			said = append(said, fmt.Sprintf("%s (step %s) in %s of %s", k, st.Name, fmtInt(m), fmtInt(st.Requests)))
		}
	}
	if n == 0 {
		return nil
	}
	// One variable's misses are responses; several variables can miss in
	// the same response, so their sum is not a count of responses.
	where := fmt.Sprintf("in %s %s", fmtInt(n), plural(n, "response", "responses"))
	if len(said) > 1 {
		where = fmt.Sprintf("%s times (%d variables)", fmtInt(n), len(said))
	}
	return one(Finding{ID: "extract-missed", Severity: Warning, score: float64(n),
		Title: fmt.Sprintf("An extract found nothing %s: requests using it got \"<no value>\"", where),
		Detail: "The value was not in those responses: " + strings.Join(said, "; ") + ". A request that uses it ({{.Vars.NAME}}) then sends " +
			"\"<no value>\" (in a sequence scenario) or an earlier response's value (weighted), so it tests something other than what you meant.",
		Next: "Check the path against a real response (brench run --once shows what each step extracted), or add a check (json: PATH) on that step so a response without it fails visibly."})
}
