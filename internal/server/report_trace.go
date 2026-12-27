package server

import (
	"fmt"
	"html/template"
	"sort"
	"strconv"
	"strings"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// HTML report panels for Server-Timing and trace exemplars (Sprint 16).

type rvServerTiming struct {
	Note    string
	Total   rvSTRow
	Metrics []rvSTRow
}

type rvSTRow struct {
	Name, P50, P99, Count, Share, Desc string
	Flex                               float64 // share of server time, 0-100 (bar width)
	NoDur                              bool
}

type rvTrace struct {
	Hint   string
	Rows   []rvExemplar
	Failed []rvExemplar
}

type rvExemplar struct {
	TraceID, Link, Latency, Status, Step, At string
	Failed                                   bool
}

func rptServerTiming(fr models.FinalResult) *rvServerTiming {
	st := fr.ServerTiming
	if st == nil || st.Responses == 0 {
		return nil
	}
	from := "the sum of its metrics"
	if st.TotalFrom == "total" {
		from = "its own total metric"
	}
	v := &rvServerTiming{
		Note: fmt.Sprintf("What the target said about its own time in Server-Timing headers, on %s of %s responses. The server row is %s. Shares are of the summed server time; p99 compares two percentiles, not one request's split.",
			rptFmtInt(st.Responses), rptFmtInt(fr.Metrics.TotalRequests), from),
		Total: rvSTRow{Name: "server", P50: rptFmtMs(st.Total.P50), P99: rptFmtMs(st.Total.P99), Count: rptFmtInt(st.Total.Count)},
	}
	for _, m := range st.Metrics {
		if m.Name == "total" {
			continue
		}
		row := rvSTRow{Name: m.Name, Count: rptFmtInt(m.Count), Desc: rptDescText(m.Desc), NoDur: m.Dur.Count == 0}
		if !row.NoDur {
			row.P50, row.P99 = rptFmtMs(m.Dur.P50), rptFmtMs(m.Dur.P99)
			row.Share = strconv.FormatFloat(m.SharePct, 'f', 1, 64) + "%"
			row.Flex = min(max(m.SharePct, 0), 100)
		}
		v.Metrics = append(v.Metrics, row)
	}
	if st.Dropped > 0 {
		v.Note += fmt.Sprintf(" %s entries of names past the first 16 are not shown.", rptFmtInt(st.Dropped))
	}
	return v
}

func rptDescText(d map[string]int64) string {
	if len(d) == 0 {
		return ""
	}
	keys := make([]string, 0, len(d))
	var total int64
	for k, n := range d {
		keys = append(keys, k)
		total += n
	}
	sort.Slice(keys, func(i, j int) bool { return d[keys[i]] > d[keys[j]] || d[keys[i]] == d[keys[j]] && keys[i] < keys[j] })
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s %.0f%%", k, float64(d[k])/float64(total)*100))
	}
	return strings.Join(parts, " · ")
}

func rptTrace(fr models.FinalResult) *rvTrace {
	if len(fr.Exemplars) == 0 {
		return nil
	}
	tmpl := fr.Test.Config.TraceURL
	v := &rvTrace{Hint: "Every request carried a W3C traceparent header. These are the trace ids of the slowest requests (latency from the scheduled send) and of failed ones."}
	if tmpl == "" {
		v.Hint += " Run with --trace-url 'https://<tracing UI>/trace/{trace_id}' to make them links."
	} else {
		v.Hint += " Each id opens its trace."
	}
	for _, ex := range fr.Exemplars {
		row := rvExemplar{TraceID: ex.TraceID, Link: loadtest.TraceLink(tmpl, ex.TraceID), Latency: rptFmtMs(ex.LatencyMs),
			Status: rptExemplarStatus(ex), Step: ex.Step, At: fmt.Sprintf("%.1f s", ex.T), Failed: ex.Kind == models.ExemplarFailed || ex.Status == 0 || ex.Status >= 400}
		if ex.Kind == models.ExemplarFailed {
			v.Failed = append(v.Failed, row)
		} else {
			v.Rows = append(v.Rows, row)
		}
	}
	return v
}

func rptExemplarStatus(ex models.Exemplar) string {
	switch {
	case ex.Error != "":
		return ex.Error
	case ex.Status > 0:
		return fmt.Sprint(ex.Status)
	case ex.Status == 0:
		return "no response"
	}
	return "ok"
}

// rptArrival names a non-uniform arrival process for the Setup panel.
func rptArrival(cfg models.TestConfig) string {
	a, err := loadtest.ParseArrival(cfg.Arrival)
	switch {
	case err != nil || a == "":
		return ""
	case a == models.ArrivalPoisson:
		if cfg.ArrivalSeed != 0 {
			return fmt.Sprintf("poisson (random gaps; seed %d)", cfg.ArrivalSeed)
		}
		return "poisson (random gaps)"
	}
	return "bursts of " + strings.TrimPrefix(a, models.ArrivalBurst+":")
}

func init() { template.Must(reportTmpl.New("trace").Parse(rptTraceTemplate)) }

const rptTraceTemplate = `{{with .ServerTiming}}<section class="panel" aria-label="Server-Timing"><h2>The server says</h2><p class="hint">{{.Note}}</p>
<div class="tscroll" style="overflow-x:auto"><table class="cards" style="margin-top:10px"><thead><tr><th>Metric</th><th class="r">p50 ms</th><th class="r">p99 ms</th><th>Share of server time</th><th class="r">Seen</th></tr></thead><tbody>
<tr><td class="c-head"><b>{{.Total.Name}}</b></td><td class="num r" data-label="p50"><b>{{.Total.P50}}</b></td><td class="num r" data-label="p99"><b>{{.Total.P99}}</b></td><td data-label="Share" class="hint">all of it</td><td class="num r" data-label="Seen">{{.Total.Count}}</td></tr>
{{range .Metrics}}<tr><td class="c-head mono">{{.Name}}{{if .Desc}}<br><span class="hint">{{.Desc}}</span>{{end}}</td>{{if .NoDur}}<td class="num r hint" data-label="p50">-</td><td class="num r hint" data-label="p99">-</td><td data-label="Share" class="hint">no dur</td>{{else}}<td class="num r" data-label="p50">{{.P50}}</td><td class="num r" data-label="p99">{{.P99}}</td><td data-label="Share"><span class="stbar"><span style="width:{{pct .Flex}}"></span></span> <span class="num">{{.Share}}</span></td>{{end}}<td class="num r" data-label="Seen">{{.Count}}</td></tr>{{end}}
</tbody></table></div></section>{{end}}
{{with .Trace}}<section class="panel" aria-label="Traces"><h2>Traces</h2><p class="hint">{{.Hint}}</p>
<div class="tscroll" style="overflow-x:auto"><table class="cards" style="margin-top:10px"><thead><tr><th>Trace id</th><th class="r">Latency ms</th><th>Status</th><th>Step</th><th class="r">At</th></tr></thead><tbody>
{{range .Rows}}<tr><td class="c-head mono">{{if .Link}}<a class="tid" href="{{.Link}}" rel="noopener noreferrer">{{.TraceID}}</a>{{else}}{{.TraceID}}{{end}}</td><td class="num r" data-label="Latency"><b>{{.Latency}}</b></td><td data-label="Status"{{if .Failed}} style="color:var(--fail)"{{end}}>{{.Status}}</td><td data-label="Step">{{.Step}}</td><td class="num r" data-label="At">{{.At}}</td></tr>{{end}}
{{if .Failed}}<tr><td colspan="5" class="hint">Failed requests</td></tr>{{range .Failed}}<tr><td class="c-head mono">{{if .Link}}<a class="tid" href="{{.Link}}" rel="noopener noreferrer">{{.TraceID}}</a>{{else}}{{.TraceID}}{{end}}</td><td class="num r" data-label="Latency">{{.Latency}}</td><td data-label="Status" style="color:var(--fail)">{{.Status}}</td><td data-label="Step">{{.Step}}</td><td class="num r" data-label="At">{{.At}}</td></tr>{{end}}{{end}}
</tbody></table></div></section>{{end}}`
