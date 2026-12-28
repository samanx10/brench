package insights

import "fmt"

func init() { rules = append(rules, ruleResent) }

// ruleResent: requests sent a second time after a kept-alive connection
// failed under them (FinalResult.Resent). Not an error in the counts, but
// the server saw them twice, and a server that resets connections looks
// healthier than it is.
func ruleResent(c *ctx) []Finding {
	n := c.r.Resent
	if n == 0 || c.total == 0 {
		return nil
	}
	pct := 100 * float64(n) / float64(c.total)
	f := Finding{ID: "resent", Severity: Info, score: pct,
		Title: fmt.Sprintf("%s %s sent twice (%s): a kept-alive connection failed under them", fmtInt(n), plural(n, "request was", "requests were"), fmtPct(pct)),
		Detail: "Each was written on a reused connection that the server closed or reset before answering; like net/http, brench sent it " +
			"again on a new connection (only GET, HEAD, OPTIONS, TRACE or a request with an Idempotency-Key), and the second answer is the one " +
			"counted. The first try is not in the error counts, and the server saw it.",
		Next: "If the target should not drop connections, check its keep-alive timeout, connection limits and resets; a server-side count will be higher by this many."}
	if pct >= ErrorPctWarning {
		f.Severity = Warning
	}
	return one(f)
}
