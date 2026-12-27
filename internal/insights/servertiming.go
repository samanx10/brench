package insights

import (
	"fmt"
	"strings"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

func init() { rules = append(rules, ruleServerTiming, ruleExemplars) }

// ServerTimingShareMin: a Server-Timing metric with at least this share of
// the server's summed time is named as where the server spends its time.
const ServerTimingShareMin = 40.0

// ruleServerTiming reads the target's own Server-Timing breakdown: which
// metric holds most of the server's time, and how much of the latency
// brench measured the server accounts for.
func ruleServerTiming(c *ctx) []Finding {
	st := c.r.ServerTiming
	if st == nil || st.Responses == 0 || st.Total.Count == 0 {
		return nil
	}
	var top *models.ServerTimingMetric
	for i := range st.Metrics {
		m := &st.Metrics[i]
		if m.Name == "total" || m.Dur.Count == 0 {
			continue
		}
		if top == nil || m.SharePct > top.SharePct {
			top = m
		}
	}
	client := c.r.Latency
	if c.open && c.r.ServiceTime != nil {
		client = *c.r.ServiceTime // the server's time compares with service time, not queueing
	}
	seen := fmt.Sprintf("From the Server-Timing header on %s of %s responses.", fmtCount(st.Responses), fmtCount(c.total))
	gap := ""
	if client.P50 > 0 && st.Total.P50 > 0 && st.Total.P50 <= client.P50 {
		gap = fmt.Sprintf(" The server reports %s of its own time at p50 against %s brench measured: the other %s is the network, "+
			"anything in front of the app (proxy, load balancer, queue) and the client.",
			fmtMs(st.Total.P50), fmtMs(client.P50), fmtMs(client.P50-st.Total.P50))
	}
	f := Finding{ID: "server-timing", Severity: Info, score: 1}
	switch {
	case top != nil && top.SharePct >= ServerTimingShareMin:
		f.score = top.SharePct
		f.Title = fmt.Sprintf("The server says %s is %s of its time (p99 %s)", top.Name, fmtPct(top.SharePct), fmtMs(top.Dur.P99))
		f.Detail = seen
		if top.P99SharePct > 0 {
			f.Detail += fmt.Sprintf(" At p99 %s takes %s against the server's total %s (%s; two percentiles, not one request's split).",
				top.Name, fmtMs(top.Dur.P99), fmtMs(st.Total.P99), fmtPct(top.P99SharePct))
		}
		f.Detail += gap
		f.Next = "Start with " + top.Name + ": it is where the server spends most of its time."
	case top != nil:
		f.Title = fmt.Sprintf("The server's time is spread: %s is the largest part at %s", top.Name, fmtPct(top.SharePct))
		f.Detail = seen + gap
	default:
		return nil
	}
	if !c.cfg.Trace {
		f.Next = strings.TrimSpace(f.Next + " --trace keeps the trace ids of the slowest requests to look one up.")
	}
	return one(f)
}

// ServerTimingFinding is the server-timing finding of r, for the report
// section that shows the table (ok is false when there is none).
func ServerTimingFinding(r models.FinalResult) (Finding, bool) {
	fs := ruleServerTiming(newCtx(r, Extra{}))
	if len(fs) == 0 {
		return Finding{}, false
	}
	return fs[0], true
}

// ruleExemplars points at the slowest traced request.
func ruleExemplars(c *ctx) []Finding {
	var slow, failed int
	var first *models.Exemplar
	for i := range c.r.Exemplars {
		ex := &c.r.Exemplars[i]
		if ex.Kind == models.ExemplarFailed {
			failed++
			continue
		}
		slow++
		if first == nil {
			first = ex
		}
	}
	if first == nil {
		return nil
	}
	f := Finding{ID: "traces", Severity: Info, score: 0.5,
		Title: fmt.Sprintf("Slowest request took %s: trace %s", fmtMs(first.LatencyMs), first.TraceID),
		Detail: fmt.Sprintf("Every request carried a traceparent header; brench kept the trace ids of the %d slowest", slow) +
			map[bool]string{true: fmt.Sprintf(" and %d failed requests.", failed), false: " requests."}[failed > 0] +
			" Your tracing backend has them if the target samples what its caller asks for.",
	}
	if link := loadtest.TraceLink(c.cfg.TraceURL, first.TraceID); link != "" {
		f.Next = "Open " + link
	} else {
		f.Next = "Add --trace-url 'https://<your tracing UI>/trace/{trace_id}' to get links."
	}
	return one(f)
}

func fmtCount(n int64) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
