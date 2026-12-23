package server

import (
	"bytes"
	"fmt"
	"html/template"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// serveReportHTML renders the self-contained HTML report for one run.
// Owned by the UI workstream (see AGENTS.md). The page makes zero external requests:
// CSS is inline, charts are inline SVG, and a CSP header enforces it.
func (s *Server) serveReportHTML(w http.ResponseWriter, r *http.Request, fr models.FinalResult) {
	var buf bytes.Buffer
	if err := RenderReport(&buf, fr); err != nil {
		http.Error(w, "report render failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src data:")
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="brench-%s.html"`, rptSafeName(fr.Test.ID)))
	}
	_, _ = w.Write(buf.Bytes())
}

// RenderReport writes the HTML report for a schema-2 result. Schema-1 results
// (older history) render too, with the sections they lack marked as not recorded.
func RenderReport(w io.Writer, fr models.FinalResult) error {
	return reportTmpl.Execute(w, buildReportView(fr))
}

func rptSafeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "run"
	}
	return b.String()
}

// ---------- view model ----------

type rvMetric struct {
	Label, Value, Unit, Sub, Hint string
	Key                           bool
}
type rvPct struct {
	Label, Value, Service, Hint string
	Bar                         float64
	HL                          bool
}
type rvFact struct{ Label, Value, Hint string }
type rvOmission struct {
	Corrected              bool
	Bad                    bool
	ServiceP99, UsersP99   string
	SvcW, HiddenL, HiddenW float64
	HasHidden              bool
	Verdict                string
	Facts                  []rvFact
	Closed                 string
	Suggest                string
}
type rvPhase struct {
	Name, Color, P50, P99, Hint string
	Flex                        float64
}
type rvStep struct {
	Idx                                        int
	Name, Requests, Failed, P50, P95, P99, Max string
	Codes                                      string
	HasFailed                                  bool
}
type rvCode struct{ Code, Meaning, Count, Share, Color string }
type rvKV struct{ K, V string }
type rvErr struct{ Name, Hint, Count, Share string }

type reportView struct {
	Title, Target, Status, StatusClass, Mode string
	Legacy                                   bool
	When, Measured, Warmup, EnvLine, Error   string
	AssertShown, AssertPassed                bool
	AssertFailures                           []string
	Summary                                  []rvMetric
	Om                                       rvOmission
	Cumulative                               bool
	RateSVG, LatSVG, ScatterSVG, HistSVG     template.HTML
	ErrSVG                                   template.HTML
	HasSeries, HasSamples, HasHist           bool
	SamplesNote, PctHint, AvgLine, LatHeader string
	Pcts                                     []rvPct
	HasService                               bool
	Phases                                   []rvPhase
	PhaseNote                                string
	Steps                                    []rvStep
	StepNote                                 string
	Codes                                    []rvCode
	Errors                                   []rvErr
	Setup                                    []rvKV
	Generated                                string
}

var rptHints = map[string]string{
	"p50":  "Half of all requests were faster than this.",
	"p90":  "9 in 10 requests were faster than this.",
	"p95":  "95 in 100 requests were faster than this.",
	"p99":  "1 in 100 requests was slower than this.",
	"p999": "1 in 1,000 requests was slower than this.",
	"max":  "The single slowest request. Exact, not sampled.",
}

var rptStatusNames = map[int]string{200: "OK", 201: "Created", 202: "Accepted", 204: "No Content", 301: "Moved", 302: "Found", 304: "Not Modified", 400: "Bad Request", 401: "Unauthorized", 403: "Forbidden", 404: "Not Found", 408: "Request Timeout", 409: "Conflict", 429: "Too Many Requests", 500: "Internal Server Error", 502: "Bad Gateway", 503: "Service Unavailable", 504: "Gateway Timeout"}

func rptFmtMs(v float64) string {
	a := math.Abs(v)
	switch {
	case math.IsNaN(v) || math.IsInf(v, 0):
		return "—"
	case v == 0:
		return "0"
	case a >= 1000:
		return rptFmtThousands(math.Round(v))
	case a >= 100:
		return strconv.FormatFloat(v, 'f', 0, 64)
	case a >= 10:
		return strconv.FormatFloat(v, 'f', 1, 64)
	default:
		return strconv.FormatFloat(v, 'f', 2, 64)
	}
}
func rptFmtRate(v float64) string {
	if v == 0 {
		return "0"
	}
	if math.Abs(v) >= 1000 {
		return rptFmtThousands(math.Round(v))
	}
	if math.Abs(v) >= 100 {
		return strconv.FormatFloat(v, 'f', 0, 64)
	}
	return strconv.FormatFloat(v, 'f', 1, 64)
}
func rptFmtThousands(v float64) string {
	neg := v < 0
	s := strconv.FormatInt(int64(math.Abs(v)), 10)
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}
func rptFmtInt(v int64) string { return rptFmtThousands(float64(v)) }
func rptFmtPct(v float64) string {
	if v == 100 || v == 0 {
		return strconv.FormatFloat(v, 'f', 0, 64) + "%"
	}
	return strconv.FormatFloat(v, 'f', 2, 64) + "%"
}
func rptFmtSec(v float64) string {
	if v == math.Trunc(v) {
		return strconv.FormatFloat(v, 'f', 0, 64) + " s"
	}
	return strconv.FormatFloat(v, 'f', 1, 64) + " s"
}

func rptStatusColor(code int) string {
	switch {
	case code == 0:
		return "var(--net)"
	case code >= 500:
		return "var(--c5xx)"
	case code >= 400:
		return "var(--c4xx)"
	}
	return "var(--ok)"
}

func buildReportView(fr models.FinalResult) reportView {
	cfg := fr.Test.Config
	m := fr.Metrics
	legacy := fr.SchemaVersion < 2
	lat := fr.Latency
	if lat.P50 == 0 && lat.Avg == 0 && (m.AvgLatencyMs != 0 || m.P50LatencyMs != 0) {
		lat = models.LatencyStats{Count: m.TotalRequests, Min: m.MinLatencyMs, Avg: m.AvgLatencyMs, P50: m.P50LatencyMs, P90: m.P90LatencyMs, P95: m.P95LatencyMs, P99: m.P99LatencyMs, P999: m.P999LatencyMs, Max: m.MaxLatencyMs}
	}
	executor := cfg.Executor
	if fr.Omission != nil && fr.Omission.Executor != "" {
		executor = fr.Omission.Executor
	}
	if legacy {
		executor = models.ExecutorClosed // schema-1 engines only had the closed model
	}
	if executor == "" {
		if !legacy && cfg.RequestsPerSecond > 0 {
			executor = models.ExecutorConstantRate
		} else {
			executor = models.ExecutorClosed
		}
	}
	open := executor == models.ExecutorConstantRate
	corrected := fr.Omission != nil && fr.Omission.Corrected
	total := m.TotalRequests
	if total == 0 {
		total = lat.Count
	}
	failed := m.FailedRequests
	dropped := m.DroppedIterations
	if dropped == 0 && fr.Omission != nil {
		dropped = fr.Omission.DroppedIterations
	}
	dur := fr.DurationSec
	if dur == 0 {
		dur = m.ElapsedSeconds
	}
	target := cfg.Method + " " + cfg.URL
	if cfg.Scenario != nil && len(cfg.Scenario.Steps) > 0 {
		mode := cfg.Scenario.Mode
		if mode == "" {
			mode = models.ScenarioWeighted
		}
		target = fmt.Sprintf("%d-step %s scenario", len(cfg.Scenario.Steps), mode)
	}
	title := cfg.Name
	if title == "" && cfg.Scenario != nil {
		title = cfg.Scenario.Name
	}
	if title == "" {
		title = target
		target = ""
	}
	v := reportView{Title: title, Target: target, Status: fr.Test.Status, Legacy: legacy, Error: fr.Test.Error,
		Generated: time.Now().UTC().Format("2006-01-02 15:04 UTC")}
	switch fr.Test.Status {
	case models.StatusCompleted:
		v.StatusClass = "pill"
	case models.StatusCancelled:
		v.StatusClass = "pill warn"
	case models.StatusFailed:
		v.StatusClass = "pill fail"
	default:
		v.StatusClass = "pill"
	}
	v.Mode = "Concurrency (closed)"
	if open {
		v.Mode = "Fixed rate (open)"
	}
	when := fr.Test.CreatedAt
	if fr.Test.StartedAt != nil {
		when = *fr.Test.StartedAt
	}
	if !when.IsZero() {
		v.When = when.UTC().Format("2 Jan 2006, 15:04 UTC")
	}
	v.Measured = rptFmtSec(dur)
	if fr.WarmupSec > 0 {
		v.Warmup = rptFmtSec(fr.WarmupSec)
	}
	if e := fr.Environment; e != nil {
		v.EnvLine = fmt.Sprintf("brench %s · %s · %s/%s · %d CPUs", e.BrenchVersion, e.GoVersion, e.OS, e.Arch, e.CPUs)
	}
	if a := fr.Assertions; a != nil {
		v.AssertShown, v.AssertPassed, v.AssertFailures = true, a.Passed, a.Failures
	}

	// summary
	keyLabel := "p99 latency"
	keyHint := rptHints["p99"]
	if open && corrected {
		keyLabel = "p99 users felt"
		keyHint += " Counted from when each request was due."
	}
	tputSub := ""
	if fr.TargetRPS > 0 {
		tputSub = fmt.Sprintf("target %s · %.1f%%", rptFmtRate(fr.TargetRPS), fr.Throughput/fr.TargetRPS*100)
	} else if !open {
		tputSub = fmt.Sprintf("%d workers", cfg.Workers)
	}
	dropSub, dropHint := "n/a in this mode", "Only fixed-rate runs can drop requests."
	if open {
		dropSub = "of " + rptFmtInt(total+dropped) + " scheduled"
		dropHint = "Due while max in-flight was full. Counted, never hidden."
	}
	v.Summary = []rvMetric{
		{Label: keyLabel, Value: rptFmtMs(lat.P99), Unit: "ms", Sub: "p50 " + rptFmtMs(lat.P50) + " · max " + rptFmtMs(lat.Max) + " ms", Hint: keyHint, Key: true},
		{Label: "Throughput", Value: rptFmtRate(fr.Throughput), Unit: "req/s", Sub: tputSub, Hint: "Requests finished per second over the measured window."},
		{Label: "Success", Value: rptFmtPct(fr.SuccessRate), Sub: rptFmtInt(failed) + " failed", Hint: "Share of requests with a 2xx or 3xx response."},
		{Label: "Requests", Value: rptFmtInt(total), Sub: map[bool]string{true: "warmup excluded", false: ""}[fr.WarmupSec > 0], Hint: "Every request in the measured window."},
		{Label: "Dropped", Value: rptFmtInt(dropped), Sub: dropSub, Hint: dropHint},
	}

	// omission
	if o := fr.Omission; open && o != nil && o.Corrected {
		hidden := o.HiddenP99Ms
		if hidden == 0 {
			hidden = o.CorrectedP99Ms - o.ServiceP99Ms
		}
		scale := math.Max(math.Max(o.ServiceP99Ms, o.CorrectedP99Ms), 0.001) * 1.04
		v.Om = rvOmission{Corrected: true, Bad: hidden > math.Max(1, o.ServiceP99Ms*0.1),
			ServiceP99: rptFmtMs(o.ServiceP99Ms), UsersP99: rptFmtMs(o.CorrectedP99Ms),
			SvcW: math.Max(0.4, o.ServiceP99Ms/scale*100), Verdict: o.Verdict,
			Facts: []rvFact{
				{"Hidden at p99", rptFmtMs(math.Max(0, hidden)) + " ms", "Latency only users saw: queueing a closed-loop tool misses."},
				{"Longest queue wait", rptFmtMs(o.MaxQueueDelayMs) + " ms", "The longest any request waited past its slot."},
				{"Late starts", rptFmtPct(o.LateStartsPct), "Requests sent later than their slot."},
				{"Dropped", rptFmtInt(o.DroppedIterations), "Due while max in-flight was full."},
			}}
		if hidden > 0 {
			v.Om.HasHidden = true
			v.Om.HiddenL = v.Om.SvcW
			v.Om.HiddenW = math.Max(0.4, hidden/scale*100)
		}
	} else {
		v.Om.Closed = "This run used the concurrency (closed) model. Each client waits for its reply before sending again, so when the target slows down, brench slows down with it and never records the wait a real user would have had. These latencies are service time."
		if fr.Omission != nil {
			v.Om.Verdict = fr.Omission.Verdict
		}
		if fr.Throughput > 0 {
			v.Om.Suggest = fmt.Sprintf("To see what users would wait, re-run in fixed-rate mode at about %s req/s (80%% of what this run achieved).", rptFmtInt(int64(math.Max(1, math.Round(fr.Throughput*0.8)))))
		}
	}

	// series
	var ts []float64
	var rps, p50, p95, p99, mx, drop, failedS, inflight []float64
	if len(fr.Intervals) > 0 {
		for _, iv := range fr.Intervals {
			ts = append(ts, iv.T)
			rps = append(rps, iv.RPS)
			p50 = append(p50, iv.P50Ms)
			p95 = append(p95, iv.P95Ms)
			p99 = append(p99, iv.P99Ms)
			mx = append(mx, iv.MaxMs)
			drop = append(drop, float64(iv.Dropped))
			failedS = append(failedS, float64(iv.Failed))
			inflight = append(inflight, float64(iv.InFlight))
		}
	} else if len(fr.TimeSeries) > 0 {
		v.Cumulative = true
		for _, s := range fr.TimeSeries {
			ts = append(ts, s.ElapsedSeconds)
			rps = append(rps, s.RequestsPerSecond)
			p50 = append(p50, s.P50LatencyMs)
			p95 = append(p95, s.P95LatencyMs)
			p99 = append(p99, s.P99LatencyMs)
			mx = append(mx, s.MaxLatencyMs)
		}
	}
	xMax := dur
	if n := len(ts); n > 0 && ts[n-1] > xMax {
		xMax = ts[n-1]
	}
	if len(ts) > 0 {
		v.HasSeries = true
		ser := []rptSvgSeries{{Name: "achieved", Color: "var(--accent)", Vals: rps, Width: 1.8, Area: true}}
		if len(drop) > 0 {
			ser = append(ser, rptSvgSeries{Name: "dropped", Color: "var(--c4xx)", Vals: drop, Bar: true, Right: true})
		}
		v.RateSVG = rptTimeSVG(ts, ser, xMax, fr.TargetRPS, rptFmtRate, "Throughput per second", 200)
		v.LatSVG = rptTimeSVG(ts, []rptSvgSeries{
			{Name: "p50", Color: "var(--p50)", Vals: p50, Width: 1.5},
			{Name: "p95", Color: "var(--accent)", Vals: p95, Width: 1.5},
			{Name: "p99", Color: "var(--p99)", Vals: p99, Width: 2},
			{Name: "max", Color: "var(--pmax)", Vals: mx, Width: 1, Dash: true},
		}, xMax, 0, rptFmtMs, "Latency per second, ms", 200)
		if len(failedS) > 0 {
			v.ErrSVG = rptTimeSVG(ts, []rptSvgSeries{
				{Name: "failed", Color: "var(--c5xx)", Vals: failedS, Bar: true},
				{Name: "in flight", Color: "var(--pmax)", Vals: inflight, Width: 1.2, Right: true},
			}, xMax, 0, func(x float64) string { return rptFmtThousands(x) }, "Failed requests and in-flight per second", 130)
		}
	}
	if len(fr.Samples) > 0 {
		v.HasSamples = true
		v.ScatterSVG = rptScatterSVG(fr.Samples, xMax, lat.P99)
		v.SamplesNote = fmt.Sprintf("%s of %s requests, picked uniformly at random, so the single slowest request (%s ms) may not be among them. Latency axis is logarithmic.", rptFmtInt(int64(len(fr.Samples))), rptFmtInt(total), rptFmtMs(lat.Max))
	}
	if len(fr.Histogram) > 0 {
		v.HasHist = true
		v.HistSVG = rptHistSVG(fr.Histogram, lat)
	}

	// percentiles
	v.LatHeader = "Latency"
	v.PctHint = "Measured from when each request was actually sent (service time)."
	if corrected {
		v.LatHeader = "Users felt"
		v.PctHint = "Measured from when each request was due on the schedule, so waiting in line counts."
	}
	if legacy {
		v.PctHint += " Older runs computed these from a sample."
	} else {
		v.PctHint += " From every request, via an HDR histogram."
	}
	svc := fr.ServiceTime
	v.HasService = svc != nil
	top := math.Max(lat.Max, 0.001)
	type pk struct {
		label, key string
		val, svc   float64
	}
	var ps []pk
	get := func(l *models.LatencyStats, k string) float64 {
		if l == nil {
			return 0
		}
		return map[string]float64{"p50": l.P50, "p90": l.P90, "p95": l.P95, "p99": l.P99, "p999": l.P999, "max": l.Max}[k]
	}
	for _, x := range [][2]string{{"p50", "p50"}, {"p90", "p90"}, {"p95", "p95"}, {"p99", "p99"}, {"p99.9", "p999"}, {"max", "max"}} {
		ps = append(ps, pk{x[0], x[1], get(&lat, x[1]), get(svc, x[1])})
	}
	for _, p := range ps {
		row := rvPct{Label: p.label, Value: rptFmtMs(p.val), Service: rptFmtMs(p.svc), Hint: rptHints[p.key], HL: p.key == "p99"}
		if p.key == "p999" && p.val == 0 {
			row.Value = "not recorded"
		}
		if p.key == "p999" && total < 1000 {
			row.Hint = fmt.Sprintf("Only %s requests: p99.9 is close to the max and not reliable.", rptFmtInt(total))
		}
		if p.val > 0 {
			row.Bar = math.Max(0.5, math.Log1p(p.val)/math.Log1p(top)*100)
		}
		v.Pcts = append(v.Pcts, row)
	}
	v.AvgLine = fmt.Sprintf("avg %s ms · min %s ms", rptFmtMs(lat.Avg), rptFmtMs(lat.Min))
	if lat.StdDev > 0 {
		v.AvgLine = fmt.Sprintf("avg %s ms · std dev %s ms · min %s ms", rptFmtMs(lat.Avg), rptFmtMs(lat.StdDev), rptFmtMs(lat.Min))
	}

	// phases
	if p := fr.Phases; p != nil {
		n := float64(total)
		if n == 0 {
			n = 1
		}
		type ph struct {
			name, color, hint string
			s                 models.LatencyStats
			always            bool
		}
		list := []ph{
			{"DNS", "var(--pmax)", "Host name lookup, new connections only.", p.DNS, false},
			{"Connect", "var(--p50)", "TCP connect, new connections only.", p.Connect, false},
			{"TLS", "var(--net)", "TLS handshake, new connections only.", p.TLS, false},
			{"Waiting (TTFB)", "var(--accent)", "Request sent to first byte: mostly the server thinking.", p.TTFB, true},
			{"Download", "var(--p99)", "First byte to last byte.", p.Transfer, true},
		}
		sum := 0.0
		w := make([]float64, len(list))
		for i, x := range list {
			share := 1.0
			if !x.always {
				share = math.Min(1, float64(x.s.Count)/n)
			}
			w[i] = x.s.Avg * share
			sum += w[i]
		}
		if sum == 0 {
			sum = 1
		}
		for i, x := range list {
			v.Phases = append(v.Phases, rvPhase{Name: x.name, Color: x.color, P50: rptFmtMs(x.s.P50), P99: rptFmtMs(x.s.P99), Hint: x.hint, Flex: math.Max(0.002, w[i]/sum)})
		}
		v.PhaseNote = fmt.Sprintf("An average request, split by phase. %s new connections; %.1f%% of requests reused one.", rptFmtInt(p.NewConns), p.ConnReusePct)
	}

	// steps
	if len(fr.Steps) > 0 {
		mode := models.ScenarioWeighted
		if cfg.Scenario != nil && cfg.Scenario.Mode != "" {
			mode = cfg.Scenario.Mode
		}
		v.StepNote = "Weighted mode: each request picked one step by weight. Latency in ms."
		if mode == models.ScenarioSequence {
			v.StepNote = "Sequence mode: every iteration ran these steps in order. Latency in ms."
		}
		for i, st := range fr.Steps {
			v.Steps = append(v.Steps, rvStep{Idx: i + 1, Name: st.Name, Requests: rptFmtInt(st.Requests), Failed: rptFmtInt(st.Failed), HasFailed: st.Failed > 0,
				P50: rptFmtMs(st.Latency.P50), P95: rptFmtMs(st.Latency.P95), P99: rptFmtMs(st.Latency.P99), Max: rptFmtMs(st.Latency.Max), Codes: rptCodeSummary(st.StatusCodes)})
		}
	}

	// status codes and errors
	codes := fr.StatusCodes
	if len(codes) == 0 {
		codes = m.StatusCodes
	}
	keys := make([]int, 0, len(codes))
	var csum int64
	for k, n := range codes {
		keys = append(keys, k)
		csum += n
	}
	sort.Slice(keys, func(i, j int) bool { return codes[keys[i]] > codes[keys[j]] })
	if csum == 0 {
		csum = 1
	}
	for _, k := range keys {
		label, meaning := strconv.Itoa(k), rptStatusNames[k]
		if k == 0 {
			label, meaning = "no response", "Network error, see below"
		}
		v.Codes = append(v.Codes, rvCode{Code: label, Meaning: meaning, Count: rptFmtInt(codes[k]), Share: rptFmtPct(float64(codes[k]) / float64(csum) * 100), Color: rptStatusColor(k)})
	}
	errs := fr.Errors
	if len(errs) == 0 {
		errs = m.Errors
	}
	ekeys := make([]string, 0, len(errs))
	for k := range errs {
		ekeys = append(ekeys, k)
	}
	sort.Slice(ekeys, func(i, j int) bool { return errs[ekeys[i]] > errs[ekeys[j]] })
	errHints := map[string]string{"timeout": "No full response within the timeout.", "connection refused": "Nothing was listening on that port.", "connection reset": "The other side closed the connection mid-request.", "DNS failure": "The host name could not be resolved.", "TLS failure": "The HTTPS handshake failed."}
	for _, k := range ekeys {
		share := 0.0
		if total > 0 {
			share = float64(errs[k]) / float64(total) * 100
		}
		v.Errors = append(v.Errors, rvErr{Name: k, Hint: errHints[k], Count: rptFmtInt(errs[k]), Share: strconv.FormatFloat(share, 'f', 3, 64) + "%"})
	}

	// setup (header names only, never values or bodies)
	add := func(k, val string) { v.Setup = append(v.Setup, rvKV{k, val}) }
	add("Mode", v.Mode)
	if open {
		add("Rate", rptFmtInt(int64(cfg.RequestsPerSecond))+" req/s")
		mif := cfg.MaxInFlight
		if mif == 0 {
			mif = cfg.Workers
		}
		add("Max in-flight", rptFmtInt(int64(mif)))
	} else {
		add("Workers", rptFmtInt(int64(cfg.Workers)))
		if cfg.RequestsPerSecond > 0 {
			add("Throttle", rptFmtInt(int64(cfg.RequestsPerSecond))+" req/s")
		}
	}
	add("Measured", v.Measured)
	if v.Warmup != "" {
		add("Warmup", v.Warmup+" (excluded)")
	}
	if cfg.RampUpSeconds > 0 {
		add("Ramp-up", rptFmtSec(float64(cfg.RampUpSeconds)))
	}
	if cfg.TimeoutSeconds > 0 {
		add("Timeout", rptFmtSec(float64(cfg.TimeoutSeconds)))
	}
	hn := make([]string, 0, len(cfg.Headers))
	for k := range cfg.Headers {
		hn = append(hn, k)
	}
	sort.Strings(hn)
	if len(hn) > 0 {
		add("Headers sent", strings.Join(hn, ", "))
	}
	if e := fr.Environment; e != nil {
		add("brench", e.BrenchVersion)
		add("Go", e.GoVersion)
		add("OS / arch", e.OS+"/"+e.Arch)
		add("CPUs · GOMAXPROCS", fmt.Sprintf("%d · %d", e.CPUs, e.GOMAXPROCS))
	} else {
		add("Environment", "not recorded")
	}
	add("Run id", fr.Test.ID)
	if legacy {
		add("Schema", "1 (older brench)")
	}
	return v
}

func rptCodeSummary(m map[int]int64) string {
	keys := make([]int, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return m[keys[i]] > m[keys[j]] })
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		l := strconv.Itoa(k)
		if k == 0 {
			l = "no response"
		}
		parts = append(parts, l+" ×"+rptFmtInt(m[k]))
	}
	return strings.Join(parts, ", ")
}

// ---------- inline SVG charts ----------

type rptSvgSeries struct {
	Name, Color            string
	Vals                   []float64
	Width                  float64
	Dash, Bar, Area, Right bool
}

// rptAxisTicks rounds v up to a readable axis maximum made of ~n steps of
// 1, 2, 2.5 or 5 x 10^k, and returns the tick values from 0 to that maximum.
func rptAxisTicks(v float64, n int) (float64, []float64) {
	if v <= 0 || math.IsNaN(v) {
		v = 1
	}
	raw := v / float64(n)
	p := math.Pow(10, math.Floor(math.Log10(raw)))
	f := raw / p
	st := 10 * p
	switch {
	case f <= 1:
		st = p
	case f <= 2:
		st = 2 * p
	case f <= 2.5:
		st = 2.5 * p
	case f <= 5:
		st = 5 * p
	}
	max := math.Ceil(v/st-1e-9) * st
	var ticks []float64
	for x := 0.0; x <= max+st/2; x += st {
		ticks = append(ticks, x)
	}
	return max, ticks
}
func rptNiceStep(rng float64, n int) float64 {
	raw := rng / float64(n)
	p := math.Pow(10, math.Floor(math.Log10(raw)))
	f := raw / p
	switch {
	case f <= 1:
		return p
	case f <= 2:
		return 2 * p
	case f <= 5:
		return 5 * p
	}
	return 10 * p
}

const rptW, rptH = 720.0, 200.0

func rptF1(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) }

func rptTimeSVG(ts []float64, series []rptSvgSeries, xMax, target float64, yf func(float64) string, label string, height float64) template.HTML {
	rptH := height
	l, r, t, b := 48.0, 14.0, 10.0, 24.0
	hasRight := false
	for _, s := range series {
		if s.Right {
			hasRight = true
		}
	}
	if hasRight {
		r = 40
	}
	pw, ph := rptW-l-r, rptH-t-b
	if xMax < 1 {
		xMax = 1
	}
	lmax, rmax := 0.0, 0.0
	for _, s := range series {
		for _, v := range s.Vals {
			if s.Right {
				rmax = math.Max(rmax, v)
			} else {
				lmax = math.Max(lmax, v)
			}
		}
	}
	if target > 0 {
		lmax = math.Max(lmax, target*1.08)
	}
	lmax, lticks := rptAxisTicks(lmax*1.03, 4)
	rmax, rticks := rptAxisTicks(rmax*1.05, 2)
	X := func(x float64) float64 { return l + x/xMax*pw }
	Y := func(v float64) float64 { return t + ph - v/lmax*ph }
	YR := func(v float64) float64 { return t + ph - v/rmax*ph }
	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg viewBox="0 0 %.0f %.0f" role="img" aria-label="%s" class="chart">`, rptW, rptH, template.HTMLEscapeString(label))
	for _, v := range lticks {
		y := Y(v)
		fmt.Fprintf(&sb, `<line x1="%s" x2="%s" y1="%s" y2="%s" class="grid"/><text x="%s" y="%s" class="ax" text-anchor="end">%s</text>`, rptF1(l), rptF1(rptW-r), rptF1(y), rptF1(y), rptF1(l-6), rptF1(y+3.5), template.HTMLEscapeString(yf(v)))
	}
	if hasRight {
		for _, rv := range rticks {
			fmt.Fprintf(&sb, `<text x="%s" y="%s" class="ax">%s</text>`, rptF1(rptW-r+6), rptF1(YR(rv)+3.5), rptFmtThousands(rv))
		}
	}
	step := rptNiceStep(xMax, 8)
	for x := 0.0; x <= xMax+1e-9; x += step {
		fmt.Fprintf(&sb, `<text x="%s" y="%s" class="ax" text-anchor="middle">%ss</text>`, rptF1(X(x)), rptF1(rptH-6), strconv.FormatFloat(math.Round(x), 'f', 0, 64))
	}
	fmt.Fprintf(&sb, `<line x1="%s" x2="%s" y1="%s" y2="%s" class="base"/>`, rptF1(l), rptF1(rptW-r), rptF1(t+ph), rptF1(t+ph))
	if target > 0 {
		y := Y(target)
		fmt.Fprintf(&sb, `<line x1="%s" x2="%s" y1="%s" y2="%s" class="target"/><text x="%s" y="%s" class="ax" text-anchor="end">target %s</text>`, rptF1(l), rptF1(rptW-r), rptF1(y), rptF1(y), rptF1(rptW-r-4), rptF1(y-5), rptFmtRate(target))
	}
	bw := math.Max(1.5, pw/xMax*0.62)
	for _, s := range series {
		yfn := Y
		if s.Right {
			yfn = YR
		}
		if s.Bar {
			for i, v := range s.Vals {
				if v <= 0 {
					continue
				}
				y := yfn(v)
				fmt.Fprintf(&sb, `<rect x="%s" y="%s" width="%s" height="%s" style="fill:%s"/>`, rptF1(X(ts[i]-0.5)-bw/2), rptF1(y), rptF1(bw), rptF1(t+ph-y), s.Color)
			}
			continue
		}
		var d strings.Builder
		for i, v := range s.Vals {
			cmd := "L"
			if i == 0 {
				cmd = "M"
			}
			fmt.Fprintf(&d, "%s%s %s", cmd, rptF1(X(ts[i])), rptF1(yfn(v)))
		}
		if s.Area && len(s.Vals) > 1 {
			fmt.Fprintf(&sb, `<path d="%sL%s %sL%s %sZ" style="fill:%s;opacity:.08"/>`, d.String(), rptF1(X(ts[len(ts)-1])), rptF1(t+ph), rptF1(X(ts[0])), rptF1(t+ph), s.Color)
		}
		dash := ""
		if s.Dash {
			dash = ";stroke-dasharray:3 3"
		}
		fmt.Fprintf(&sb, `<path d="%s" style="fill:none;stroke:%s;stroke-width:%s;stroke-linejoin:round%s"/>`, d.String(), s.Color, rptF1(s.Width), dash)
	}
	sb.WriteString(`</svg>`)
	return template.HTML(sb.String()) // #nosec: only numbers and escaped text
}

func rptScatterSVG(samples []models.Sample, xMax, p99 float64) template.HTML {
	l, r, t, b := 54.0, 14.0, 10.0, 24.0
	h := 260.0
	pw, ph := rptW-l-r, h-t-b
	lo, hi := math.Inf(1), 0.0
	for _, s := range samples {
		if s.LatencyMs > 0 {
			lo = math.Min(lo, s.LatencyMs)
			hi = math.Max(hi, s.LatencyMs)
		}
		xMax = math.Max(xMax, s.T)
	}
	if math.IsInf(lo, 1) {
		lo, hi = 1, 1000
	}
	l0 := math.Floor(math.Log10(math.Max(lo, 0.01)))
	l1 := math.Ceil(math.Log10(math.Max(hi, lo*10)))
	if xMax < 1 {
		xMax = 1
	}
	X := func(x float64) float64 { return l + x/xMax*pw }
	Y := func(v float64) float64 { return t + ph - (math.Log10(math.Max(v, 0.01))-l0)/(l1-l0)*ph }
	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg viewBox="0 0 %.0f %.0f" role="img" aria-label="Scatter of %d sampled requests: time on x, latency on a log scale on y, coloured by status" class="chart">`, rptW, h, len(samples))
	for e := l0; e <= l1; e++ {
		v := math.Pow(10, e)
		y := Y(v)
		lbl := strconv.FormatFloat(v, 'f', -1, 64) + "ms"
		if v >= 1000 {
			lbl = strconv.FormatFloat(v/1000, 'f', -1, 64) + "s"
		}
		fmt.Fprintf(&sb, `<line x1="%s" x2="%s" y1="%s" y2="%s" class="grid"/><text x="%s" y="%s" class="ax" text-anchor="end">%s</text>`, rptF1(l), rptF1(rptW-r), rptF1(y), rptF1(y), rptF1(l-6), rptF1(y+3.5), lbl)
	}
	step := rptNiceStep(xMax, 8)
	for x := 0.0; x <= xMax+1e-9; x += step {
		fmt.Fprintf(&sb, `<text x="%s" y="%s" class="ax" text-anchor="middle">%ss</text>`, rptF1(X(x)), rptF1(h-6), strconv.FormatFloat(math.Round(x), 'f', 0, 64))
	}
	groups := []struct {
		color string
		match func(int) bool
		w     float64
		op    string
	}{
		{"var(--ok)", func(c int) bool { return c > 0 && c < 400 }, 2.6, ".55"},
		{"var(--c4xx)", func(c int) bool { return c >= 400 && c < 500 }, 3.6, ".9"},
		{"var(--c5xx)", func(c int) bool { return c >= 500 }, 3.6, ".9"},
		{"var(--net)", func(c int) bool { return c == 0 }, 4, ".95"},
	}
	for _, g := range groups {
		var d strings.Builder
		for _, s := range samples {
			if g.match(s.Status) {
				fmt.Fprintf(&d, "M%s %sh0", rptF1(X(s.T)), rptF1(Y(s.LatencyMs)))
			}
		}
		if d.Len() > 0 {
			fmt.Fprintf(&sb, `<path d="%s" style="fill:none;stroke:%s;stroke-width:%s;stroke-linecap:round;opacity:%s"/>`, d.String(), g.color, rptF1(g.w), g.op)
		}
	}
	if p99 > 0 {
		y := Y(p99)
		fmt.Fprintf(&sb, `<line x1="%s" x2="%s" y1="%s" y2="%s" style="stroke:var(--p99);stroke-dasharray:4 4"/><text x="%s" y="%s" class="ax" style="fill:var(--p99)">p99 %s ms</text>`, rptF1(l), rptF1(rptW-r), rptF1(y), rptF1(y), rptF1(l+4), rptF1(y-5), rptFmtMs(p99))
	}
	fmt.Fprintf(&sb, `<line x1="%s" x2="%s" y1="%s" y2="%s" class="base"/></svg>`, rptF1(l), rptF1(rptW-r), rptF1(t+ph), rptF1(t+ph))
	return template.HTML(sb.String())
}

func rptHistSVG(buckets []models.HistogramBucket, lat models.LatencyStats) template.HTML {
	l, r, t, b := 48.0, 14.0, 18.0, 24.0
	pw, ph := rptW-l-r, rptH-t-b
	i0 := -1
	i1 := len(buckets) - 1
	for i, bk := range buckets {
		if bk.Count > 0 && i0 < 0 {
			i0 = i
		}
	}
	for i1 > 0 && buckets[i1].Count == 0 {
		i1--
	}
	if i0 < 0 {
		return ""
	}
	lo := buckets[0].LeMs / 1.15
	if i0 > 0 {
		lo = buckets[i0-1].LeMs
	}
	hi := buckets[i1].LeMs
	if lo <= 0 {
		lo = 0.01
	}
	L0, L1 := math.Log10(lo), math.Log10(hi)
	if L1-L0 <= 0 {
		L1 = L0 + 1
	}
	X := func(v float64) float64 { return l + (math.Log10(v)-L0)/(L1-L0)*pw }
	var cmax int64
	for i := i0; i <= i1; i++ {
		if buckets[i].Count > cmax {
			cmax = buckets[i].Count
		}
	}
	ymax, yticks := rptAxisTicks(float64(cmax), 2)
	Y := func(v float64) float64 { return t + ph - v/ymax*ph }
	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg viewBox="0 0 %.0f %.0f" role="img" aria-label="Latency histogram, log scale: p50 %s ms, p99 %s ms" class="chart">`, rptW, rptH, rptFmtMs(lat.P50), rptFmtMs(lat.P99))
	for _, v := range yticks {
		fmt.Fprintf(&sb, `<line x1="%s" x2="%s" y1="%s" y2="%s" class="grid"/><text x="%s" y="%s" class="ax" text-anchor="end">%s</text>`, rptF1(l), rptF1(rptW-r), rptF1(Y(v)), rptF1(Y(v)), rptF1(l-6), rptF1(Y(v)+3.5), rptFmtThousands(v))
	}
	for e := math.Ceil(L0); e <= math.Floor(L1); e++ {
		v := math.Pow(10, e)
		lbl := strconv.FormatFloat(v, 'f', -1, 64) + "ms"
		if v >= 1000 {
			lbl = strconv.FormatFloat(v/1000, 'f', -1, 64) + "s"
		}
		fmt.Fprintf(&sb, `<text x="%s" y="%s" class="ax" text-anchor="middle">%s</text>`, rptF1(X(v)), rptF1(rptH-6), lbl)
	}
	for i := i0; i <= i1; i++ {
		left := lo
		if i > 0 {
			left = math.Max(lo, buckets[i-1].LeMs)
		}
		if buckets[i].Count == 0 {
			continue
		}
		x0, x1 := X(left)+0.5, X(buckets[i].LeMs)-0.5
		y := Y(float64(buckets[i].Count))
		if t+ph-y < 1 {
			y = t + ph - 1
		}
		fmt.Fprintf(&sb, `<rect x="%s" y="%s" width="%s" height="%s" style="fill:var(--ok)"/>`, rptF1(x0), rptF1(y), rptF1(math.Max(1, x1-x0)), rptF1(t+ph-y))
	}
	marks := []struct {
		v     float64
		label string
		color string
	}{{lat.P50, "p50", "var(--p50)"}, {lat.P99, "p99", "var(--p99)"}, {lat.P999, "p99.9", "var(--ink)"}}
	for k, mk := range marks {
		if mk.v <= lo || mk.v > hi {
			continue
		}
		x := X(mk.v)
		fmt.Fprintf(&sb, `<line x1="%s" x2="%s" y1="%s" y2="%s" style="stroke:%s;stroke-dasharray:3 3"/><text x="%s" y="%s" class="ax" style="fill:%s">%s</text>`, rptF1(x), rptF1(x), rptF1(t-4), rptF1(t+ph), mk.color, rptF1(x+4), rptF1(t+4+float64(k%2)*12), mk.color, mk.label)
	}
	fmt.Fprintf(&sb, `<line x1="%s" x2="%s" y1="%s" y2="%s" class="base"/></svg>`, rptF1(l), rptF1(rptW-r), rptF1(t+ph), rptF1(t+ph))
	return template.HTML(sb.String())
}

var reportTmpl = template.Must(template.New("report").Funcs(template.FuncMap{
	"pct": func(v float64) template.CSS { return template.CSS(strconv.FormatFloat(v, 'f', 2, 64) + "%") },
	"flex": func(v float64) template.CSS {
		return template.CSS("flex:" + strconv.FormatFloat(v, 'f', 4, 64))
	},
	"bg": func(c string) template.CSS { return template.CSS("background:" + c) },
}).Parse(reportHTML))

const reportHTML = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>{{.Title}} · brench report</title>
<style>
:root{--bg:#f7f5f0;--surface:#fdfcfa;--sunk:#efece6;--line:#dedad2;--strong:#c5c0b6;--grid:#e8e5de;--ink:#23262f;--muted:#575b66;--accent:#3651c9;--p50:#8a8fa0;--p99:#b5307a;--pmax:#a6a9b2;--ok:#6b8fc0;--c4xx:#d99a2b;--c5xx:#c43a2b;--net:#8b3bbf;--pass:#2e7d4f;--passbg:#e6f3ea;--fail:#b8322a;--failbg:#fbeceb;--warn:#8a5a12;--warnbg:#fbf2e1;
--mono:ui-monospace,"SF Mono","JetBrains Mono","Cascadia Mono",Menlo,Consolas,monospace;--sans:system-ui,-apple-system,"Segoe UI",Roboto,sans-serif}
@media (prefers-color-scheme:dark){:root{--bg:#16181d;--surface:#1d2026;--sunk:#191b20;--line:#30343c;--strong:#454a54;--grid:#272a31;--ink:#eceae5;--muted:#b4b8c2;--accent:#93a8f0;--p99:#e77fb7;--pmax:#5d616b;--ok:#86a6d6;--c4xx:#e7b35a;--c5xx:#ee7a6b;--net:#c391ec;--pass:#7fd3a0;--passbg:#1d3326;--fail:#f08a7f;--failbg:#3a2220;--warn:#f0c674;--warnbg:#372d1b}}
*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--ink);font:14px/1.5 var(--sans);-webkit-font-smoothing:antialiased}
main{max-width:1040px;margin:0 auto;padding:32px 24px 48px;display:grid;gap:20px}
h1{font-size:22px;margin:0;letter-spacing:-.01em;overflow-wrap:anywhere}h2{font-size:15px;margin:0 0 4px}p{margin:0}
.brand{font:700 14px/1 var(--mono);color:var(--accent);letter-spacing:-.02em}
.label{font-size:11px;font-weight:600;letter-spacing:.08em;text-transform:uppercase;color:var(--muted)}
.hint{font-size:12px;color:var(--muted)}.num,.mono{font-family:var(--mono);font-variant-numeric:tabular-nums}
.meta{display:flex;flex-wrap:wrap;gap:4px 16px;font-size:12px;color:var(--muted)}
.pills{display:flex;gap:8px;flex-wrap:wrap;align-items:center}
.pill{font:600 11px/1 var(--sans);letter-spacing:.06em;text-transform:uppercase;padding:4px 7px;border-radius:3px;border:1px solid var(--strong);color:var(--muted)}
.pill.warn{color:var(--warn);background:var(--warnbg);border-color:var(--warn)}.pill.fail{color:var(--fail);background:var(--failbg);border-color:var(--fail)}.pill.pass{color:var(--pass);background:var(--passbg);border-color:var(--pass)}
.panel{background:var(--surface);border:1px solid var(--line);border-radius:8px;padding:20px;break-inside:avoid}
.banner{border:1px solid var(--warn);background:var(--warnbg);border-radius:8px;padding:12px 16px;font-size:13px}
.verdict{border-radius:8px;padding:12px 16px;font-size:13px;border:1px solid}.verdict.pass{border-color:var(--pass);background:var(--passbg)}.verdict.fail{border-color:var(--fail);background:var(--failbg)}.verdict ul{margin:6px 0 0;padding-left:20px}
.readouts{display:grid;grid-template-columns:repeat(5,minmax(0,1fr));border:1px solid var(--line);border-radius:8px;background:var(--surface);overflow:hidden}
.ro{padding:16px;border-left:1px solid var(--line);display:grid;gap:4px;align-content:start}.ro:first-child{border-left:0}.ro.key{background:var(--sunk)}
.ro .v{font:500 26px/1.1 var(--mono);letter-spacing:-.03em;white-space:nowrap}.ro.key .v{font-size:36px}.ro .v small{font-size:13px;color:var(--muted);margin-left:3px;letter-spacing:0}.ro .sub{font:12px/1.3 var(--mono);color:var(--muted)}
.om{border:1px solid var(--strong);border-radius:8px;background:var(--surface);padding:20px;display:grid;gap:14px;break-inside:avoid}.om.bad{border-color:var(--c5xx)}
.quote{font-size:19px;line-height:1.35;font-weight:500;max-width:46ch}.quote .hot{color:var(--c5xx)}
.truth{display:grid;grid-template-columns:150px 1fr;gap:8px 12px;align-items:center}.truth b{display:block;font:600 14px/1.3 var(--mono);color:var(--ink)}
.track{position:relative;height:18px;border-bottom:1px solid var(--line)}.bar{position:absolute;left:0;top:2px;bottom:2px;border-radius:2px;background:var(--ok)}.bar.u{background:var(--ink)}
.hid{position:absolute;top:2px;bottom:2px;background:repeating-linear-gradient(135deg,var(--c5xx) 0 3px,transparent 3px 6px);border:1px solid var(--c5xx);border-left:0}
.facts{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:16px;border-top:1px solid var(--line);padding-top:14px}.facts .v{font:500 16px/1.2 var(--mono)}
.chart{display:block;width:100%;height:auto}.chart .grid{stroke:var(--grid)}.chart .base{stroke:var(--strong)}.chart .ax{font:10.5px var(--mono);fill:var(--muted)}.two .chart .ax{font-size:15px}.chart .target{stroke:var(--pmax);stroke-dasharray:5 4}
.legend{display:flex;gap:12px;flex-wrap:wrap;font-size:12px;color:var(--muted);margin:2px 0 8px}.legend i{display:inline-block;width:10px;height:10px;border-radius:2px;margin-right:5px;vertical-align:-1px}.legend i.ln{height:3px;width:12px;vertical-align:3px}
.two{display:grid;grid-template-columns:1fr 1fr;gap:20px}
table{width:100%;border-collapse:collapse;font-size:13px}th{text-align:left;font-size:11px;font-weight:600;letter-spacing:.06em;text-transform:uppercase;color:var(--muted);padding:8px 12px 8px 0;border-bottom:1px solid var(--strong)}
td{padding:8px 12px 8px 0;border-bottom:1px solid var(--line);vertical-align:top}tr:last-child td{border-bottom:0}.r{text-align:right}tr.hl td{background:var(--sunk)}
.mb{height:6px;background:var(--grid);border-radius:3px;overflow:hidden;margin-top:6px}.mb i{display:block;height:100%;background:var(--pmax)}
.dot{display:inline-block;width:8px;height:8px;border-radius:50%;margin-right:6px}
.phasebar{display:flex;height:24px;border-radius:5px;overflow:hidden;border:1px solid var(--line)}
.phases{display:grid;grid-template-columns:repeat(5,minmax(0,1fr));gap:12px;margin-top:14px}.phases .v{font:500 13px/1.3 var(--mono)}
dl{display:grid;grid-template-columns:repeat(auto-fill,minmax(160px,1fr));gap:12px 20px;margin:0}dt{font-size:11px;letter-spacing:.06em;text-transform:uppercase;color:var(--muted);font-weight:600}dd{margin:2px 0 0;font:13px var(--mono);overflow-wrap:anywhere}
footer{font-size:12px;color:var(--muted);display:flex;justify-content:space-between;gap:12px;flex-wrap:wrap}
.empty{color:var(--muted);font-size:13px;border:1px dashed var(--strong);border-radius:5px;padding:24px;text-align:center}
@media (max-width:760px){main{padding:16px 12px}.readouts{grid-template-columns:1fr 1fr}.ro{border-top:1px solid var(--line)}.ro.key{grid-column:1/-1}.two,.truth{grid-template-columns:1fr}.facts,.phases{grid-template-columns:1fr 1fr}.quote{font-size:16px}}
@media print{body{background:#fff}:root{color-scheme:light}main{padding:0;max-width:none}.panel,.om,.readouts{break-inside:avoid}}
</style></head>
<body><main>
<header style="display:grid;gap:8px">
  <div class="pills"><span class="brand">brench</span><span class="{{.StatusClass}}">{{.Status}}</span><span class="pill">{{.Mode}}</span>{{if .Legacy}}<span class="pill warn">schema 1</span>{{end}}{{if .AssertShown}}{{if .AssertPassed}}<span class="pill pass">gates passed</span>{{else}}<span class="pill fail">gates failed</span>{{end}}{{end}}</div>
  <h1>{{.Title}}</h1>
  {{if .Target}}<p class="mono hint">{{.Target}}</p>{{end}}
  <p class="meta">{{if .When}}<span>{{.When}}</span>{{end}}<span>measured {{.Measured}}{{if .Warmup}} after {{.Warmup}} warmup{{end}}</span>{{if .EnvLine}}<span>{{.EnvLine}}</span>{{end}}</p>
  {{if .Error}}<div class="banner">{{.Error}}</div>{{end}}
</header>
{{if .Legacy}}<div class="banner">Saved by an older brench (schema 1). Its percentiles came from a sample and its time series is cumulative. Histogram, scatter, phases and the omission check were not recorded.</div>{{end}}
{{if .AssertShown}}<div class="verdict {{if .AssertPassed}}pass{{else}}fail{{end}}"><strong>{{if .AssertPassed}}Every gate held.{{else}}Gates failed.{{end}}</strong>{{if .AssertFailures}}<ul>{{range .AssertFailures}}<li>{{.}}</li>{{end}}</ul>{{end}}</div>{{end}}

<section class="readouts" aria-label="Summary">{{range .Summary}}<div class="ro{{if .Key}} key{{end}}"><span class="label">{{.Label}}</span><span class="v">{{.Value}}{{if .Unit}}<small>{{.Unit}}</small>{{end}}</span>{{if .Sub}}<span class="sub">{{.Sub}}</span>{{end}}<span class="hint">{{.Hint}}</span></div>{{end}}</section>

{{with .Om}}{{if .Corrected}}<section class="om{{if .Bad}} bad{{end}}">
  <h2>Coordinated omission check</h2>
  <p class="quote">A closed-loop tool would report p99 = <span class="num">{{.ServiceP99}} ms</span>. Your users waited <span class="num{{if .Bad}} hot{{end}}">{{.UsersP99}} ms</span>.</p>
  <div class="truth"><span class="hint"><b>{{.ServiceP99}} ms</b>server's own time</span><div class="track"><div class="bar" style="width:{{pct .SvcW}}"></div></div>
  <span class="hint"><b>{{.UsersP99}} ms</b>what users waited</span><div class="track"><div class="bar u" style="width:{{pct .SvcW}}"></div>{{if .HasHidden}}<div class="hid" style="left:{{pct .HiddenL}};width:{{pct .HiddenW}}"></div>{{end}}</div></div>
  {{if .Verdict}}<p>{{.Verdict}}</p>{{end}}
  <div class="facts">{{range .Facts}}<div><span class="label">{{.Label}}</span><div class="v">{{.Value}}</div><p class="hint">{{.Hint}}</p></div>{{end}}</div>
</section>{{else}}<section class="om"><h2>Queueing is not visible in this run</h2><p>{{.Closed}}</p>{{if .Verdict}}<p>{{.Verdict}}</p>{{end}}{{if .Suggest}}<p class="hint">{{.Suggest}}</p>{{end}}</section>{{end}}{{end}}

<section class="panel"><h2>Second by second</h2><p class="hint">{{if .Cumulative}}Running values since the start (schema 1), not per-second windows: slowdowns look smaller than they were.{{else}}One point per second of the run, for that second only. Not a running average.{{end}}</p>
{{if .HasSeries}}<div style="margin-top:12px;display:grid;gap:16px"><div><span class="label">Throughput, req/s</span><div class="legend"><span><i class="ln" style="background:var(--accent)"></i>achieved</span><span><i class="ln" style="background:var(--pmax)"></i>target</span><span><i style="background:var(--c4xx)"></i>dropped (right axis)</span></div>{{.RateSVG}}</div>
<div><span class="label">Latency, ms</span><div class="legend"><span><i class="ln" style="background:var(--p50)"></i>p50</span><span><i class="ln" style="background:var(--accent)"></i>p95</span><span><i class="ln" style="background:var(--p99)"></i>p99</span><span><i class="ln" style="background:var(--pmax)"></i>max</span></div>{{.LatSVG}}</div></div>
{{if .ErrSVG}}<div style="margin-top:16px"><span class="label">Failed requests and in-flight</span><div class="legend"><span><i style="background:var(--c5xx)"></i>failed / s</span><span><i class="ln" style="background:var(--pmax)"></i>in flight (right axis)</span></div>{{.ErrSVG}}</div>{{end}}
{{else}}<p class="empty" style="margin-top:12px">No time series was saved for this run.</p>{{end}}</section>

<section class="panel"><h2>Every request, over time</h2><p class="hint">Each dot is one request: when it was due and how long it took.</p>
<div class="legend" style="margin-top:8px"><span><i style="background:var(--ok)"></i>2xx/3xx</span><span><i style="background:var(--c4xx)"></i>4xx</span><span><i style="background:var(--c5xx)"></i>5xx</span><span><i style="background:var(--net)"></i>no response</span></div>
{{if .HasSamples}}{{.ScatterSVG}}<p class="hint">{{.SamplesNote}}</p>{{else}}<p class="empty">Per-request samples were not recorded for this run.</p>{{end}}</section>

<div style="display:grid;gap:20px">
<section class="panel"><h2>Latency percentiles</h2><p class="hint">{{.PctHint}}</p>
<table style="margin-top:10px"><thead><tr><th>Pct</th><th class="r">{{.LatHeader}}</th>{{if .HasService}}<th class="r">Service</th>{{end}}<th>Meaning</th></tr></thead><tbody>
{{$svc := .HasService}}{{range .Pcts}}<tr{{if .HL}} class="hl"{{end}}><td class="mono"><b>{{.Label}}</b></td><td class="num r">{{.Value}}</td>{{if $svc}}<td class="num r hint">{{.Service}}</td>{{end}}<td><div class="mb"><i style="width:{{pct .Bar}}"></i></div><span class="hint">{{.Hint}}</span></td></tr>{{end}}
</tbody></table><p class="hint" style="margin-top:8px">{{.AvgLine}}</p></section>
<section class="panel"><h2>Distribution</h2><p class="hint">How many requests took each amount of time (log scale). A long right tail is where users suffer.</p>
{{if .HasHist}}<div style="margin-top:12px">{{.HistSVG}}</div>{{else}}<p class="empty" style="margin-top:12px">No histogram was recorded for this run.</p>{{end}}</section>
</div>

<section class="panel"><h2>Where the time went</h2>{{if .Phases}}<p class="hint">{{.PhaseNote}}</p>
<div class="phasebar" style="margin-top:12px">{{range .Phases}}<div style="{{flex .Flex}};{{bg .Color}}" title="{{.Name}}"></div>{{end}}</div>
<div class="phases">{{range .Phases}}<div><span class="label"><span class="dot" style="{{bg .Color}}"></span>{{.Name}}</span><div class="v">{{.P50}} p50 · {{.P99}} p99</div><p class="hint">{{.Hint}}</p></div>{{end}}</div>
{{else}}<p class="empty" style="margin-top:12px">Phase timings were not recorded for this run.</p>{{end}}</section>

{{if .Steps}}<section class="panel"><h2>Per step</h2><p class="hint">{{.StepNote}}</p>
<div style="overflow-x:auto"><table style="margin-top:10px"><thead><tr><th>Step</th><th class="r">Requests</th><th class="r">Failed</th><th class="r">p50</th><th class="r">p95</th><th class="r">p99</th><th class="r">Max</th><th>Statuses</th></tr></thead><tbody>
{{range .Steps}}<tr><td><span class="hint num">{{.Idx}}</span> <b>{{.Name}}</b></td><td class="num r">{{.Requests}}</td><td class="num r"{{if .HasFailed}} style="color:var(--fail)"{{end}}>{{.Failed}}</td><td class="num r">{{.P50}}</td><td class="num r">{{.P95}}</td><td class="num r"><b>{{.P99}}</b></td><td class="num r">{{.Max}}</td><td class="mono hint">{{.Codes}}</td></tr>{{end}}
</tbody></table></div></section>{{end}}

<div class="two">
<section class="panel"><h2>Status codes</h2><table style="margin-top:8px"><thead><tr><th>Code</th><th>Meaning</th><th class="r">Count</th><th class="r">Share</th></tr></thead><tbody>
{{range .Codes}}<tr><td class="num"><span class="dot" style="{{bg .Color}}"></span>{{.Code}}</td><td>{{.Meaning}}</td><td class="num r">{{.Count}}</td><td class="num r">{{.Share}}</td></tr>{{else}}<tr><td colspan="4" class="hint">No responses recorded.</td></tr>{{end}}
</tbody></table></section>
<section class="panel"><h2>Network errors</h2><table style="margin-top:8px"><thead><tr><th>Error</th><th class="r">Count</th><th class="r">Of all</th></tr></thead><tbody>
{{range .Errors}}<tr><td><span class="mono">{{.Name}}</span>{{if .Hint}}<br><span class="hint">{{.Hint}}</span>{{end}}</td><td class="num r">{{.Count}}</td><td class="num r">{{.Share}}</td></tr>{{else}}<tr><td colspan="3" class="hint">No network errors.</td></tr>{{end}}
</tbody></table></section>
</div>

<section class="panel"><h2>Setup</h2><p class="hint" style="margin-bottom:12px">Compare runs only when these match. Header values, bodies, host names and IPs are never written to reports.</p>
<dl>{{range .Setup}}<div><dt>{{.K}}</dt><dd>{{.V}}</dd></div>{{end}}</dl></section>

<footer><span>Generated by brench · {{.Generated}}</span><span>Self-contained: this file makes no network requests.</span></footer>
</main></body></html>`
