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

	"github.com/samanx10/brench/internal/baseline"
	"github.com/samanx10/brench/internal/insights"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/protowords"
	"github.com/samanx10/brench/internal/render"
)

// serveReportHTML renders the self-contained HTML report for one run.
// Owned by the UI workstream (see AGENTS.md). The page makes zero external requests:
// CSS is inline, charts are inline SVG, and a CSP header enforces it.
func (s *Server) serveReportHTML(w http.ResponseWriter, r *http.Request, fr models.FinalResult) {
	var buf bytes.Buffer
	if err := RenderReportWith(&buf, fr, s.historyRuns()); err != nil {
		http.Error(w, "report render failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src data:")
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", attachment("brench-"+runFileName(fr)+".html"))
	}
	_, _ = w.Write(buf.Bytes())
}

// RenderReport writes the HTML report for a schema-2 result. Schema-1 results
// (older history) render too, with the sections they lack marked as not recorded.
func RenderReport(w io.Writer, fr models.FinalResult) error {
	return RenderReportWith(w, fr, nil)
}

// RenderReportWith is RenderReport with earlier runs, so the findings can
// include the trend finding (insights.Extra.History).
func RenderReportWith(w io.Writer, fr models.FinalResult, history []models.FinalResult) error {
	return reportTmpl.Execute(w, buildReportView(fr, history))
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
	HL, LowN                    bool
}
type rvFact struct {
	Label, Value, Hint string
	Line               string // one-line meaning under the value
	Warn               bool
}
type rvOmission struct {
	Corrected              bool
	Bad                    bool
	Same                   bool // nothing hidden worth a headline
	SameSvc                string
	ServiceP99, UsersP99   string
	SvcW, HiddenL, HiddenW float64
	Delta                  string
	HasHidden              bool
	Verdict                string
	Facts                  []rvFact
	Closed                 string
	Suggest                string
	One, Reply             string // "request"/"response", or the protocol's words
}

// rvTail compares the slowest 1% with typical requests, part by part
// (phases.tail, the tail-cause finding).
type rvTail struct {
	Line string
	Rows []rvTailRow
	Keys []rvTailSeg // legend
}

type rvTailRow struct {
	Name, Total string
	Segs        []rvTailSeg
	Rest        float64 // flex of the empty remainder (typical row is shorter)
}

type rvTailSeg struct {
	Name, Color string
	Flex        float64
}

type rvPhase struct {
	Name, Color, P50, P99, Hint string
	Flex                        float64
	Skipped                     bool
}

// rvCheck is one response check row.
// rvBaseline is FinalResult.baseline (brench run --baseline) as a table.
type rvBaseline struct {
	Source, Ref, Head, Note string
	Regressed               bool
	Rows                    []rvBaselineRow
	Notes                   []string
}

type rvBaselineRow struct {
	baseline.Row
	Pill string // pill class: fail (regression), warn (worse), pass (better), "" otherwise
}

type rvCheck struct {
	Name, Passed, Failed, Pct string
	HasFailed                 bool
}

type rvStep struct {
	Idx                                        int
	Name, Requests, Failed, P50, P95, P99, Max string
	Codes                                      string
	HasFailed                                  bool
	Skipped                                    string // weighted picks that waited for a value; shown only when the run has any
}
type rvCode struct{ Code, Meaning, Count, Share, Color string }

// rvSegment is one load of a run whose load was changed while it ran.
type rvSegment struct {
	Span, Label, Requests, RPS, Errors, P50, P95, P99 string
	HasFailed, Empty                                  bool
}
type rvKV struct{ K, V string }
type rvErr struct{ Name, Hint, Count, Share string }

type reportView struct {
	Title, Target, Status, StatusClass, Mode   string
	Legacy                                     bool
	When, Measured, Warmup, EnvLine, Error     string
	AssertShown, AssertPassed                  bool
	AssertFailures                             []string
	SLO                                        *rvSLO
	Summary                                    []rvMetric
	Om                                         rvOmission
	Cumulative                                 bool
	RateSVG, LatSVG, ScatterSVG, HistSVG       template.HTML
	NinesSVG, HeatSVG                          template.HTML // latency by percentile; heatmap from the samples
	HeatNote                                   string
	ErrSVG, InfSVG                             template.HTML
	HasWorkers                                 bool // worker stages: the in-flight chart also draws scheduled workers
	HasSeries, HasSamples, HasHist, HasDropped bool
	SamplesNote, PctHint, AvgLine, LatHeader   string
	Pcts                                       []rvPct
	HasService                                 bool
	Phases                                     []rvPhase
	PhaseNote                                  string
	Tail                                       *rvTail
	Steps                                      []rvStep
	StepSkipped                                bool
	Segments                                   []rvSegment
	SegmentNote                                string
	Baseline                                   *rvBaseline
	Checks                                     []rvCheck
	DataNotes                                  []string
	StepNote                                   string
	CheckNotes, ExtractNotes                   []string // render.CheckNotes, render.ExtractNotes
	ResentNote                                 string
	Codes                                      []rvCode
	Errors                                     []rvErr
	Setup                                      []rvKV
	Agents                                     []rvAgent
	Generated                                  string
	Banners                                    []rvBanner
	Open                                       bool
	PrecisionNote                              string
	// protocol words (rptProtoView): HTTP defaults, or WebSocket / gRPC
	Proto                                          bool
	SampleOutcomes                                 bool // WebSocket/gRPC samples carry ok: failures are coloured
	ProtoLabel, RateUnit, LatLabel, InfLabel, One  string
	ScatterHint, HistHint, OmHead                  string
	Outcomes                                       []rvErr
	OutcomeHead, OutcomeHint, CodesHead, CodesHint string
	// gRPC streaming (FinalResult.stream): totals and per-message timings
	Stream *rvStream
	// Insight: verdict card and Findings panel (internal/insights)
	Insight *rvInsight
	// Server-Timing and trace exemplars (report_trace.go)
	ServerTiming *rvServerTiming
	Trace        *rvTrace
}

// rvAgent is one load agent of a distributed run (environment.agents).
type rvAgent struct {
	Label, Status, Error, Share, Requests, Offset, RTT, CPU string
	Failed, CPUHot                                          bool
}

// rptAgents lists a distributed run's agents for the Setup panel.
func rptAgents(e *models.Environment) []rvAgent {
	if e == nil {
		return nil
	}
	out := make([]rvAgent, 0, len(e.Agents))
	for _, a := range e.Agents {
		r := rvAgent{Label: a.Label, Status: llmOr(a.Status), Error: a.Error, Requests: rptFmtInt(a.Requests),
			Offset: strconv.FormatFloat(a.ClockOffsetMs, 'f', 1, 64) + rptNN + "ms", RTT: strconv.FormatFloat(a.RTTMs, 'f', 1, 64) + rptNN + "ms",
			Failed: a.Status == models.StatusFailed || a.Error != "", CPU: "—"}
		switch {
		case a.Schedule != "":
			r.Share = a.Schedule
		case a.Rate > 0:
			r.Share = rptFmtInt(int64(a.Rate)) + rptNN + "req/s"
		case a.Workers > 0:
			r.Share = rptFmtInt(int64(a.Workers)) + " workers"
		default:
			r.Share = "—"
		}
		if a.ClientCPUPct > 0 {
			r.CPU, r.CPUHot = rptCPU(a.ClientCPUPct), a.ClientCPUPct > insights.ClientCPUWarnPct
		}
		out = append(out, r)
	}
	return out
}

// rvStream is the "Streams" panel of a gRPC streaming run.
type rvStream struct {
	Head, Hint string
	Totals     []rvKV
	Rows       []rvStreamRow
}

type rvStreamRow struct {
	Name, Hint, Count, P50, P90, P99, Max string
}

type rvBanner struct {
	Fail       bool
	Head, Body string
}

// rptHints mirror web/js/hints.js word for word, so both reports read the same.
var rptHints = map[string]string{
	"p50":  "Half of all requests were faster than this. The typical experience.",
	"p90":  "9 in 10 requests were faster than this.",
	"p95":  "95 in 100 requests were faster than this.",
	"p99":  "1 in 100 requests was slower than this. At scale, that is a lot of people.",
	"p999": "1 in 1,000 requests was slower than this. Needs at least 1,000 requests to mean much.",
	"max":  "The single slowest request. Exact, not sampled.",
}

// rptLateLine says whether leaving late moved p99, the same wording as lateLine in
// report.js. Amber only when more than 5% left late and the hidden p99 is real: more
// than 10% of the service p99 and more than 0.5 ms.
func rptLateLine(pct, maxWait, hidden, svc float64, jitter bool) (string, bool) {
	wait := rptFmtMs(maxWait) + rptNN + "ms"
	switch {
	case pct <= 0:
		return "Every request left on its slot.", false
	case jitter:
		return "Some requests left late (longest wait " + wait + "): timer jitter, not queueing at the target.", false
	case hidden > svc*0.1 && hidden > 0.5:
		return "Requests left late (longest wait " + wait + "), enough to add " + rptFmtMs(hidden) + rptNN + "ms at p99.", pct > 5
	}
	return "Some requests left late (longest wait " + wait + "), not enough to move p99.", false
}

// rptFmtMsExact is rptFmtMs: tables and tiles share one rule.
func rptFmtMsExact(v float64) string { return rptFmtMs(v) }

// rptNN is the narrow no-break space (U+202F) that joins a number to its unit.
const rptNN = "\u202f"

// rptSubMs matches fmtMs in util.js below 1 ms: 3 significant figures (0.412,
// 0.0371) without padding zeros past 1 µs (0.003, not 0.00300), and
// "< 0.001" rather than a 0 that was never measured.
func rptSubMs(v float64) string {
	if math.Abs(v) < 0.001 {
		if v < 0 {
			return "> -0.001"
		}
		return "< 0.001"
	}
	s := strconv.FormatFloat(v, 'f', 2-int(math.Floor(math.Log10(math.Abs(v)))), 64)
	// Past the third decimal (1 µs, the engine's unit) a trailing zero is
	// padding, not a measured digit: 0.003 rather than 0.00300.
	for len(s)-strings.IndexByte(s, '.')-1 > 3 && strings.HasSuffix(s, "0") {
		s = s[:len(s)-1]
	}
	return s
}

// rptZeroHint matches ZERO_LAT_HINT in util.js. A latency recorded as exactly 0 is
// not a measurement (1 µs rounding, or a clock that steps every ~0.5 ms on Windows),
// so reports print n/a instead of a 0 that looks real.
const rptZeroHint = "Recorded as 0: the request finished inside one tick of the clock on the machine that ran brench (about 0.5 ms on Windows), so the true value is above 0 but unknown."

// rptLat and rptLatExact format a latency statistic: "n/a" for a recorded 0.
func rptLat(v float64) string {
	if v == 0 {
		return "n/a"
	}
	return rptFmtMs(v)
}
func rptLatExact(v float64) string {
	if v == 0 {
		return "n/a"
	}
	return rptFmtMsExact(v)
}

// rptLatU is rptLat with its unit: "0.548 ms" or "n/a".
func rptLatU(v float64) string {
	if v == 0 {
		return "n/a"
	}
	return rptFmtMs(v) + rptNN + "ms"
}
func rptLatExactU(v float64) string {
	if v == 0 {
		return "n/a"
	}
	return rptFmtMsExact(v) + rptNN + "ms"
}

// rptFmtSecExact matches fmtSecExact: the engine's precision, trailing zeros dropped.
func rptFmtSecExact(v float64) string {
	return strconv.FormatFloat(math.Round(v*1000)/1000, 'f', -1, 64) + rptNN + "s"
}

var rptStatusNames = map[int]string{200: "OK", 201: "Created", 202: "Accepted", 204: "No Content", 301: "Moved", 302: "Found", 304: "Not Modified", 400: "Bad Request", 401: "Unauthorized", 403: "Forbidden", 404: "Not Found", 408: "Request Timeout", 409: "Conflict", 429: "Too Many Requests", 500: "Internal Server Error", 502: "Bad Gateway", 503: "Service Unavailable", 504: "Gateway Timeout"}

// rptFmtMs matches fmtMs in util.js, the one precision rule for every latency:
// 4 significant figures from 1 ms (486.4, 14.86, 5.851; whole numbers with
// separators from 1,000), 3 below 1 ms (0.711). Never rounded further.
func rptFmtMs(v float64) string {
	a := math.Abs(v)
	switch {
	case math.IsNaN(v) || math.IsInf(v, 0):
		return "—"
	case v == 0:
		return "0"
	case a >= 1000:
		return rptFmtThousands(math.Round(v))
	case a >= 1:
		return strconv.FormatFloat(v, 'f', 3-int(math.Floor(math.Log10(a))), 64)
	}
	return rptSubMs(v)
}

// rptFmtAxis labels axis ticks: round numbers, no trailing zeros.
func rptFmtAxis(v float64) string {
	if math.Abs(v) >= 1000 {
		return rptFmtThousands(math.Round(v))
	}
	return strconv.FormatFloat(v, 'g', 4, 64)
}

// rptWhen is the timestamp both reports print: local time on the machine that
// runs brench with a numeric offset, then UTC: "23 Dec 2026, 20:25 GMT+5:30
// (14:55 UTC)". The UTC part repeats the date only when the day differs.
func rptWhen(t time.Time) string {
	l, u := t.Local(), t.UTC()
	_, off := l.Zone()
	if off == 0 {
		return u.Format("2 Jan 2006, 15:04") + " UTC"
	}
	s := l.Format("2 Jan 2006, 15:04") + " " + rptGMT(off) + " ("
	if l.Format("20060102") != u.Format("20060102") {
		s += u.Format("2 Jan 2006, ")
	}
	return s + u.Format("15:04") + " UTC)"
}

// rptGMT formats seconds east of UTC as GMT+5:30, GMT-4 or GMT.
func rptGMT(off int) string {
	if off == 0 {
		return "GMT"
	}
	sign := "+"
	if off < 0 {
		sign, off = "-", -off
	}
	h, m := off/3600, off%3600/60
	if m != 0 {
		return fmt.Sprintf("GMT%s%d:%02d", sign, h, m)
	}
	return fmt.Sprintf("GMT%s%d", sign, h)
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
		return strconv.FormatFloat(v, 'f', 0, 64) + rptNN + "s"
	}
	return strconv.FormatFloat(v, 'f', 1, 64) + rptNN + "s"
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

func buildReportView(fr models.FinalResult, history []models.FinalResult) reportView {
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
	switch cfg.Protocol {
	case models.ProtocolWebSocket:
		target = "WebSocket " + cfg.URL
	case models.ProtocolGRPC:
		target = "gRPC " + cfg.URL
		if cfg.GRPC != nil && cfg.GRPC.Method != "" {
			target += " " + cfg.GRPC.Method
		}
	}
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
		Generated: rptWhen(time.Now())}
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
	// same chip text as the web report (modeName in report.js)
	v.Mode = "Concurrency"
	if open {
		v.Mode = "Fixed rate"
	}
	when := fr.Test.CreatedAt
	if fr.Test.StartedAt != nil {
		when = *fr.Test.StartedAt
	}
	if !when.IsZero() {
		v.When = rptWhen(when)
	}
	v.Measured = rptFmtSecExact(dur)
	if fr.WarmupSec > 0 {
		v.Warmup = rptFmtSecExact(fr.WarmupSec)
	}
	v.Open = open
	planned := float64(cfg.DurationSeconds)
	count := rptCount(fr)
	if count != "" {
		planned = 0 // a -n run's duration is its safety cap, or what the schedule needed
	}
	if fr.Test.Status == models.StatusCancelled {
		body := "The measured window ran " + v.Measured
		if count != "" {
			body += ", before the planned " + count + " were done"
		} else if planned > 0 {
			body += " of the planned " + rptFmtSec(planned)
		}
		if a := fr.Aborted; a != nil {
			v.Banners = append(v.Banners, rvBanner{Fail: true, Head: "Stopped early by --abort-on-fail.", Body: a.Reason})
		} else {
			v.Banners = append(v.Banners, rvBanner{Head: "Stopped early.", Body: body + ". Every number below covers only that part."})
		}
	}
	if total > 0 && failed == total {
		v.Banners = append(v.Banners, rvBanner{Fail: true, Head: "Every request failed.", Body: "The latencies below describe error responses, not your service working."})
	} else if total > 0 && float64(failed)/float64(total) > 0.01 {
		v.Banners = append(v.Banners, rvBanner{Head: rptFmtPct(float64(failed)/float64(total)*100) + " of requests failed.", Body: "Fast errors pull percentiles down, so check status codes before trusting the latency."})
	}
	if e := fr.Environment; e != nil {
		v.EnvLine = fmt.Sprintf("brench %s · %s · %s/%s · %d CPUs", e.BrenchVersion, e.GoVersion, e.OS, e.Arch, e.CPUs) // same as envLine() in report.js
	}
	if a := fr.Assertions; a != nil {
		v.AssertShown, v.AssertPassed, v.AssertFailures = true, a.Passed, a.Failures
	}
	v.SLO = rptSLO(fr.SLO)

	// summary
	keyLabel := "p99 latency"
	keyHint := "Slowest 1 in 100 requests."
	if open && corrected {
		keyLabel = "p99 users felt"
		keyHint = "Slowest 1 in 100, from due time."
	}
	tputSub := ""
	if fr.TargetRPS > 0 {
		tputSub = fmt.Sprintf("target %s · %.1f%%", rptFmtRate(fr.TargetRPS), fr.Throughput/fr.TargetRPS*100)
	} else if !open {
		tputSub = fmt.Sprintf("%d workers", cfg.Workers)
	}
	dropSub, dropHint, dropVal := "", "Only fixed-rate runs drop requests.", "n/a"
	if open {
		dropSub = "of " + rptFmtInt(total+dropped) + " scheduled"
		dropHint, dropVal = "Not sent: in-flight cap was full.", rptFmtInt(dropped)
	}
	v.Summary = []rvMetric{
		{Label: keyLabel, Value: rptLat(lat.P99), Unit: map[bool]string{true: "", false: "ms"}[lat.P99 == 0], Sub: "p50 " + rptLatU(lat.P50) + " · max " + rptLatU(lat.Max), Hint: keyHint, Key: true},
		{Label: "Throughput", Value: rptFmtRate(fr.Throughput), Unit: "req/s", Sub: tputSub, Hint: "Finished per second, on average."},
		{Label: "Success", Value: successValue(total, fr.SuccessRate), Sub: rptFmtInt(failed) + " failed", Hint: "Got a 2xx or 3xx."},
		{Label: "Requests", Value: rptFmtInt(total), Sub: map[bool]string{true: "warmup excluded", false: ""}[fr.WarmupSec > 0], Hint: "Measured window only, no warmup."},
		{Label: "Dropped", Value: dropVal, Sub: dropSub, Hint: dropHint},
	}

	// omission
	if o := fr.Omission; open && o != nil && o.Corrected {
		hidden := o.HiddenP99Ms
		if hidden == 0 {
			hidden = o.CorrectedP99Ms - o.ServiceP99Ms
		}
		scale := math.Max(math.Max(o.ServiceP99Ms, o.CorrectedP99Ms), 0.001) * 1.04
		// same stopgap as report.js until the contract has backloggedPct
		jitter := strings.Contains(strings.ToLower(o.Verdict), "no request had to wait")
		gapLabel, gapHint := "Hidden at p99", "p99 from the due time minus service-time p99: waiting before the request could be sent."
		if jitter {
			gapLabel, gapHint = "Gap at p99", "No request waited for a free sender, so this gap is the load generator starting late (timer jitter), not the target."
		}
		v.Om = rvOmission{Corrected: true, Bad: !jitter && hidden > math.Max(1, o.ServiceP99Ms*0.1),
			ServiceP99: rptLat(o.ServiceP99Ms), UsersP99: rptLat(o.CorrectedP99Ms),
			SvcW: math.Max(0.4, o.ServiceP99Ms/scale*100), Verdict: o.Verdict,
			Facts: []rvFact{
				{Label: gapLabel, Value: rptFmtMs(math.Max(0, hidden)) + rptNN + "ms", Hint: gapHint},
				{Label: "Longest queue wait", Value: rptFmtMs(o.MaxQueueDelayMs) + rptNN + "ms", Hint: "The longest any request waited past its slot before it could be sent."},
				{Label: "Late starts", Value: rptFmtPct(o.LateStartsPct), Hint: "Requests that left more than 1 ms after their slot: senders were busy, or the load generator woke late."},
				{Label: "Dropped", Value: rptFmtInt(o.DroppedIterations), Hint: "Requests the schedule wanted to send while max in-flight was full. Counted, never hidden."},
			}}
		v.Om.Facts[2].Line, v.Om.Facts[2].Warn = rptLateLine(o.LateStartsPct, o.MaxQueueDelayMs, hidden, o.ServiceP99Ms, jitter)
		// No headline when the two p99s are within 10% or the gap is a fraction of a ms.
		// "No hidden queueing" only when the engine says so too: nothing waited,
		// nothing was dropped and the target did not stall.
		if !v.Om.Bad && (math.Abs(o.CorrectedP99Ms-o.ServiceP99Ms) <= o.ServiceP99Ms*0.1 || hidden < 0.5) &&
			strings.HasPrefix(o.Verdict, "No hidden queueing") {
			v.Om.Same = true
			if v.Om.ServiceP99 != v.Om.UsersP99 {
				v.Om.SameSvc = v.Om.ServiceP99
			}
		}
		if hidden > 0 {
			v.Om.HasHidden = true
			v.Om.HiddenL = v.Om.SvcW
			v.Om.HiddenW = math.Max(0.4, hidden/scale*100)
			v.Om.Delta = "+" + rptFmtMs(hidden) + rptNN + "ms"
		}
	} else {
		v.Om.Closed = "This run used the concurrency (closed) model. Each client waits for its reply before sending again, so when the target slows down, brench slows down with it and never records the wait a real user would have had. These latencies are service time."
		if fr.Omission != nil {
			v.Om.Verdict = fr.Omission.Verdict
		}
		if fr.Throughput > 0 {
			v.Om.Suggest = fmt.Sprintf("To see what users would wait, re-run in fixed-rate mode at about %s %s (80%% of what this run achieved).", rptFmtInt(int64(math.Max(1, math.Round(insights.RateThroughput(fr)*0.8)))), insights.RateUnit(fr))
		}
	}

	// series
	var ts []float64
	var rps, p50, p95, p99, mx, drop, failedS, inflight, workers []float64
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
			workers = append(workers, iv.Workers)
			if iv.Workers > 0 {
				v.HasWorkers = true
			}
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
		rateUnit := protowords.Of(cfg, fr.Environment, fr.Stream).Rate
		ser := []rptSvgSeries{{Name: "achieved", Color: "var(--accent)", Vals: rps, Width: 1.8, Area: true, Unit: rateUnit}}
		for _, d := range drop {
			if d > 0 {
				v.HasDropped = true
				break
			}
		}
		if v.HasDropped {
			ser = append(ser, rptSvgSeries{Name: "dropped", Color: "var(--c4xx)", Vals: drop, Bar: true, Right: true, Ghost: true})
		}
		v.RateSVG = rptTimeSVG(ts, ser, xMax, fr.TargetRPS, rptFmtRate, "Throughput per second", 220)
		v.LatSVG = rptTimeSVG(ts, []rptSvgSeries{
			{Name: "p50", Color: "var(--p50)", Vals: p50, Width: 1.5, Unit: "ms"},
			{Name: "p95", Color: "var(--accent)", Vals: p95, Width: 1.5, Unit: "ms"},
			{Name: "p99", Color: "var(--p99)", Vals: p99, Width: 2, Unit: "ms"},
			{Name: "max", Color: "var(--pmax)", Vals: mx, Width: 1, Dash: true, Unit: "ms"},
		}, xMax, 0, rptFmtAxis, "Latency per second, ms", 220)
		if len(failedS) > 0 {
			intf := func(x float64) string { return rptFmtThousands(x) }
			for _, f := range failedS {
				if f > 0 {
					v.ErrSVG = rptTimeSVG(ts, []rptSvgSeries{{Name: "failed", Color: "var(--c5xx)", Vals: failedS, Bar: true, Int: true}}, xMax, 0, intf, "Failed requests per second", 140)
					break
				}
			}
			infSer := []rptSvgSeries{{Name: "in flight", Color: "var(--inflight)", Vals: inflight, Width: 1.5, Int: true}}
			infTitle := "Requests in flight at the end of each second"
			if v.HasWorkers {
				// Worker stages: scheduled workers (the stage plan) beside
				// what was measured in flight.
				infSer = append(infSer, rptSvgSeries{Name: "workers", Color: "var(--pmax)", Vals: workers, Width: 1.2, Dash: true, Int: true, Unit: "workers"})
				infTitle = "Requests in flight and scheduled workers per second"
			}
			v.InfSVG = rptTimeSVG(ts, infSer, xMax, 0, intf, infTitle, 140)
		}
	}
	if len(fr.Samples) > 0 {
		v.HasSamples = true
		v.ScatterSVG = rptScatterSVG(fr.Samples, xMax, lat.P99)
		if int64(len(fr.Samples)) >= total {
			v.SamplesNote = fmt.Sprintf("All %s requests shown. Latency axis is logarithmic.", rptFmtInt(total))
		} else {
			v.SamplesNote = fmt.Sprintf("%s of %s requests, picked uniformly at random, so the single slowest request (%s ms) may not be among them. Latency axis is logarithmic.", rptFmtInt(int64(len(fr.Samples))), rptFmtInt(total), rptFmtMs(lat.Max))
		}
	}
	if len(fr.Histogram) > 0 {
		v.HasHist = true
		v.HistSVG = rptHistSVG(fr.Histogram, lat)
		v.NinesSVG = rptNinesSVG(fr.Histogram, lat)
	}
	if heat, n, exact := rptHeatSVG(fr.Intervals, fr.Samples, xMax); heat != "" {
		v.HeatSVG = heat
		v.HeatNote = fmt.Sprintf("Each column is a second, each row a latency band; darker means more requests. Bands that come and go show stalls or a second mode the percentiles blur. Drawn from the %s sampled requests, so it shows shape, not totals.", rptFmtInt(int64(n)))
		if exact {
			v.HeatNote = fmt.Sprintf("Each column is a second, each row a latency band; darker means more requests. Bands that come and go show stalls or a second mode the percentiles blur. Every one of the %s requests, counted by second from the engine's histograms.", rptFmtInt(int64(n)))
		}
	}

	// percentiles
	v.LatHeader = "Latency, ms"
	v.PctHint = "Measured from when each request was actually sent (service time)."
	if corrected {
		v.LatHeader = "Users felt, ms"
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
		row := rvPct{Label: p.label, Value: rptLatExact(p.val), Service: rptLatExact(p.svc), Hint: rptHints[p.key], HL: p.key == "p99"}
		if p.key == "p999" && p.val == 0 {
			row.Value = "not recorded"
		}
		if p.key == "p999" && total < 1000 {
			row.Hint = fmt.Sprintf("Only %s requests: below 1,000, p99.9 is the max or close to it and not reliable.", rptFmtInt(total))
			row.LowN = p.val > 0
		}
		if p.val > 0 {
			row.Bar = math.Max(0.5, math.Log1p(p.val)/math.Log1p(top)*100)
		}
		v.Pcts = append(v.Pcts, row)
	}
	minS := rptLatExactU(lat.Min)
	cnt := lat.Count
	if cnt == 0 {
		cnt = total
	}
	v.AvgLine = "avg " + rptLatExactU(lat.Avg)
	if lat.StdDev > 0 {
		v.AvgLine += " · std dev " + rptFmtMsExact(lat.StdDev) + rptNN + "ms"
	}
	v.AvgLine += " · min " + minS + " · " + rptFmtInt(cnt) + " requests. The mean. A few slow requests hide inside it, so read the percentiles."
	v.PrecisionNote = "HDR histogram over every request: 1 µs unit, under 0.1% error. Values show 4 significant digits."
	if legacy {
		v.PrecisionNote = "Precision unknown: older runs sampled latencies."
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
			{"DNS", "var(--pmax)", "Looking up the host name. Only for new connections.", p.DNS, false},
			{"Connect", "var(--p50)", "Opening the TCP connection. Only for new connections.", p.Connect, false},
			{"TLS", "var(--net)", "The TLS handshake. Only for new HTTPS connections.", p.TLS, false},
			{"Waiting (TTFB)", "var(--accent)", "From the request being sent to the first byte back: mostly the server thinking.", p.TTFB, true},
			{"Download", "var(--p99)", "From the first byte to the last: downloading the body.", p.Transfer, true},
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
		skip := map[string]string{
			"DNS":     "No lookup happened: the target is an IP address, or every connection was reused.",
			"Connect": "No new connection was opened during the measured window.",
			"TLS":     "No TLS handshake: the target is plain http, or every connection was reused.",
		}
		for i, x := range list {
			ph := rvPhase{Name: x.name, Color: x.color, P50: rptLat(x.s.P50), P99: rptLat(x.s.P99), Hint: x.hint, Flex: w[i] / sum}
			if !x.always {
				if x.s.Count == 0 {
					ph.Skipped, ph.Hint = true, skip[x.name]
				} else {
					ph.Hint += " " + rptFmtInt(x.s.Count) + map[bool]string{true: " request.", false: " requests."}[x.s.Count == 1]
				}
			}
			v.Phases = append(v.Phases, ph)
		}
		if p.NewConns > 0 {
			v.PhaseNote = fmt.Sprintf("An average request, split by phase. DNS, connect and TLS only count for the %s new connection%s; %.1f%% of requests reused one.", rptFmtInt(p.NewConns), map[bool]string{true: "", false: "s"}[p.NewConns == 1], p.ConnReusePct)
		} else {
			v.PhaseNote = "An average request, split by phase. Every request reused a connection opened before the measured window (during warmup), so no request paid for DNS, connect or TLS."
		}
		v.Tail = reportTail(p.Tail)
	}

	// steps
	if len(fr.Steps) > 0 {
		mode := models.ScenarioWeighted
		if cfg.Scenario != nil && cfg.Scenario.Mode != "" {
			mode = cfg.Scenario.Mode
		}
		v.StepNote = "Weighted mode: each request picked one step by weight. "
		if mode == models.ScenarioSequence {
			v.StepNote = "Sequence mode: every iteration ran these steps in order. "
		}
		for i, st := range fr.Steps {
			v.Steps = append(v.Steps, rvStep{Idx: i + 1, Name: st.Name, Requests: rptFmtInt(st.Requests), Failed: rptFmtInt(st.Failed), HasFailed: st.Failed > 0,
				P50: rptLat(st.Latency.P50), P95: rptLat(st.Latency.P95), P99: rptLat(st.Latency.P99), Max: rptLat(st.Latency.Max), Codes: rptCodeSummary(st.StatusCodes), Skipped: rptFmtInt(st.Skipped)})
			v.StepSkipped = v.StepSkipped || st.Skipped > 0
		}
		if v.StepSkipped {
			v.StepNote += "Skipped counts picks of a step before a value it uses was set for that user; a ready step ran instead (not failures). "
		}
		var renewals int64
		for _, st := range fr.Steps {
			renewals += st.SessionRenewals
		}
		if renewals > 0 {
			times := "times"
			if renewals == 1 {
				times = "time"
			}
			v.StepNote += fmt.Sprintf("MCP session renewed %s %s: a step got 404 for its Mcp-Session-Id (session expired), so that user ran its once steps again; the 404s count as failed. ", rptFmtInt(renewals), times)
		}
	}

	if len(fr.Segments) > 0 {
		changes := 0
		for _, c := range fr.Controls {
			if c.Action != "stop" {
				changes++
			}
		}
		times := "times"
		if changes == 1 {
			times = "time"
		}
		v.SegmentNote = fmt.Sprintf("The load was changed %d %s while the run was measured, so the totals above mix loads. Here each load on its own; the second a change happened in belongs to neither row.", changes, times)
		for _, g := range fr.Segments {
			row := rvSegment{Span: fmt.Sprintf("%d–%d s", g.FromSec, g.ToSec), Label: g.Label, Empty: g.Windows == 0}
			if !row.Empty {
				row.Requests, row.RPS, row.Errors = rptFmtInt(g.Requests), rptFmtRate(g.Throughput), rptFmtPct(g.ErrorRate)
				row.HasFailed = g.Failed > 0
				if g.Requests == 0 {
					row.Errors = "n/a" // a paused load sent nothing: 0% would read as healthy
				}
				row.P50, row.P95, row.P99 = "n/a", "n/a", "n/a"
				if g.Latency != nil {
					row.P50, row.P95, row.P99 = rptLat(g.Latency.P50), rptLat(g.Latency.P95), rptLat(g.Latency.P99)
				}
			}
			v.Segments = append(v.Segments, row)
		}
	}

	if b := fr.Baseline; b != nil && len(b.Metrics) > 0 {
		rb := &rvBaseline{Source: b.Source, Ref: b.Ref, Regressed: b.Regressed, Notes: b.Notes}
		runs := "1 saved run"
		if b.Runs != 1 {
			runs = fmt.Sprintf("%d saved runs", b.Runs)
		}
		rb.Head = fmt.Sprintf("Against %s (%s)", b.Source, runs)
		if b.Ref != "" {
			rb.Head += ", ref " + b.Ref
		}
		if b.Method == "windows" {
			rb.Note = fmt.Sprintf("Changes use the whole-run numbers; significance is a Mann-Whitney test over per-second windows with Holm correction (alpha %g). Confidence %s: the two runs were measured at different times.", b.Alpha, b.Confidence)
		} else {
			rb.Note = fmt.Sprintf("Too few per-second windows to test significance: changes only (confidence %s).", b.Confidence)
		}
		if b.FailOn != "" {
			rb.Note += " Fails on: " + b.FailOn + "."
		}
		for _, r := range baseline.Rows(*b) {
			pill := ""
			switch r.Status {
			case baseline.StatusRegression:
				pill = "fail"
			case baseline.StatusWorse:
				pill = "warn"
			case baseline.StatusBetter:
				pill = "pass"
			}
			rb.Rows = append(rb.Rows, rvBaselineRow{Row: r, Pill: pill})
		}
		v.Baseline = rb
	}

	// response checks and test data (never values)
	for _, c := range fr.Checks {
		name := c.Name
		if c.Step != "" {
			name = c.Step + ": " + c.Name
		}
		pct := "n/a"
		if n := c.Passes + c.Fails; n > 0 {
			f := float64(c.Passes) / float64(n) * 100
			pct = fmt.Sprintf("%.2f%%", f)
			if c.Fails > 0 && f > 99.99 {
				pct = ">99.99%"
			}
		}
		v.Checks = append(v.Checks, rvCheck{Name: name, Passed: rptFmtInt(c.Passes), Failed: rptFmtInt(c.Fails), Pct: pct, HasFailed: c.Fails > 0})
	}
	for _, d := range fr.Data {
		line := fmt.Sprintf("Test data %s: %s rows, %s.", d.Source, rptFmtInt(int64(d.Rows)), d.Mode)
		if d.Step != "" {
			line = fmt.Sprintf("Test data %s (step %s): %s rows, %s.", d.Source, d.Step, rptFmtInt(int64(d.Rows)), d.Mode)
		}
		if d.Note != "" {
			line += " " + d.Note
		}
		v.DataNotes = append(v.DataNotes, line)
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
	if open {
		add("Executor", "constant-rate (open model)")
	} else {
		add("Executor", "closed (fixed workers)")
	}
	if open {
		add("Rate", rptFmtInt(int64(cfg.RequestsPerSecond))+" "+insights.RateUnit(fr))
		mif := cfg.MaxInFlight
		if mif == 0 {
			mif = cfg.Workers
		}
		add("Max in-flight", rptFmtInt(int64(mif)))
	} else {
		add("Workers", rptFmtInt(int64(cfg.Workers)))
		if cfg.RequestsPerSecond > 0 {
			add("Throttle", rptFmtInt(int64(cfg.RequestsPerSecond))+" "+insights.RateUnit(fr))
		}
	}
	if count != "" {
		add("Stop after", count+" (-n)")
	}
	if planned > 0 && math.Abs(dur-planned) > 0.05 {
		add("Measured", v.Measured+" of "+rptFmtSec(planned)+" planned")
	} else {
		add("Measured", v.Measured)
	}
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
	} else {
		add("Headers sent", "none")
	}
	if lat.Count > 0 {
		add("Requests in latency", rptFmtInt(lat.Count))
	}
	if len(fr.Samples) > 0 {
		add("Scatter samples", rptFmtInt(int64(len(fr.Samples)))+" of "+rptFmtInt(total))
	} else {
		add("Scatter samples", "none")
	}
	if legacy {
		add("Histogram", "sampled (schema 1)")
	} else {
		add("Histogram", fmt.Sprintf("HDR, 1 µs unit, < 0.1%% error · %d bars", len(fr.Histogram)))
	}
	if e := fr.Environment; e != nil {
		add("brench", e.BrenchVersion)
		add("Go", e.GoVersion)
		add("OS / arch", e.OS+"/"+e.Arch)
		add("CPUs · GOMAXPROCS", fmt.Sprintf("%d · %d", e.CPUs, e.GOMAXPROCS))
		if e.ClientCPUPct > 0 {
			pct := fmt.Sprintf("%.0f%%", e.ClientCPUPct)
			if e.ClientCPUPct < 1 {
				pct = "<1%"
			}
			add("brench CPU", pct+" of the CPUs it may use")
		}
		v.Agents = rptAgents(e)
	} else {
		add("Environment", "not recorded")
	}
	add("Run id", fr.Test.ID)
	if legacy {
		add("Schema", "1 (older brench)")
	}
	v.RateUnit, v.LatLabel, v.InfLabel, v.One = "req/s", "Latency, ms", "requests waiting for a response", "request"
	v.ScatterHint = "Each dot is one request: when it was due (x) and how long it took (y). Up to 5,000 picked at random."
	v.HistHint = "How many requests took each amount of time. A long tail to the right is where users suffer. Latency axis is logarithmic."
	v.OmHead = "Queueing is not visible in this run"
	v.Om.One, v.Om.Reply = "request", "response"
	if w := rptWordsOf(cfg, fr.Environment); w.proto != "http" {
		rptProtoView(&v, fr, w, total, failed)
	}
	v.CheckNotes = render.CheckNotes(fr.Checks)
	mode := models.ScenarioWeighted
	if cfg.Scenario != nil && cfg.Scenario.Mode != "" {
		mode = cfg.Scenario.Mode
	}
	v.ExtractNotes = render.ExtractNotes(fr.Steps, mode)
	v.ResentNote = render.ResentNote(fr)
	v.Insight = rptInsight(fr, history)
	v.ServerTiming = rptServerTiming(fr)
	v.Trace = rptTrace(fr)
	if a := rptArrival(cfg); a != "" {
		v.Setup = append(v.Setup, rvKV{"Arrivals", a})
	}
	if cfg.Trace {
		v.Setup = append(v.Setup, rvKV{"Trace context", "traceparent on every request"})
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
	Int                    bool   // whole-number values: integer axis ticks
	Ghost                  bool   // thin, translucent bar drawn behind the lines
	Unit                   string // tooltip unit: "ms", a rate unit, or "" for counts
}

// rptAxisInt is the axis for counts: whole-number steps of at least 1, and a
// 0–1 axis with two ticks when there is nothing to count.
func rptAxisInt(v float64, n int) (float64, []float64) {
	if !(v > 1) {
		return 1, []float64{0, 1}
	}
	st := math.Max(1, math.Round(rptNiceStep(v, n)))
	max := math.Ceil(v/st-1e-9) * st
	var ticks []float64
	for x := 0.0; x <= max+1e-9; x += st {
		ticks = append(ticks, x)
	}
	return max, ticks
}

// rptSecondTicks returns whole-second x positions, never two with the same label.
func rptSecondTicks(xMax float64) []float64 { return rptSecondTicksN(xMax, 8) }

// rptSecondTicksN is rptSecondTicks with about n ticks.
func rptSecondTicksN(xMax float64, n int) []float64 {
	step := math.Max(1, math.Round(rptNiceStep(xMax, n)))
	var out []float64
	last := -1.0
	for x := 0.0; x <= xMax+1e-9; x += step {
		r := math.Round(x)
		if r == last {
			continue
		}
		last = r
		out = append(out, r)
	}
	return out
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

// Every chart is drawn twice: a wide variant (720 units) for screens and print, and a
// narrow one (320 units, larger axis text) shown under 600px, so the labels stay at
// least 11px on a phone instead of shrinking with a 720-wide viewBox.
const rptW, rptH, rptNarrowW = 720.0, 200.0, 320.0

// rptSize is one chart variant: viewBox width, axis font size, class and x tick count.
type rptSize struct {
	W, Font float64
	Class   string
	XTicks  int
}

var (
	rptWide   = rptSize{W: rptW, Font: 10.5, Class: "chart chart-w", XTicks: 8}
	rptNarrow = rptSize{W: rptNarrowW, Font: 12, Class: "chart chart-n", XTicks: 5}
)

// rptBoth renders the wide and the narrow variant one after the other; CSS shows one.
func rptBoth(f func(z rptSize) template.HTML) template.HTML {
	return f(rptWide) + f(rptNarrow)
}

func rptF1(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) }

func rptTimeSVG(ts []float64, series []rptSvgSeries, xMax, target float64, yf func(float64) string, label string, height float64) template.HTML {
	return rptBoth(func(z rptSize) template.HTML {
		h := height
		if z.W < rptW {
			h = math.Max(180, height)
		}
		return rptTimeSVGAt(z, h, ts, series, xMax, target, yf, label)
	})
}

func rptTimeSVGAt(z rptSize, rptH float64, ts []float64, series []rptSvgSeries, xMax, target float64, yf func(float64) string, label string) template.HTML {
	rptW := z.W
	l, r, t, b := 48.0, 14.0, 10.0, 24.0
	hasRight, intLeft := false, true
	for _, s := range series {
		if s.Right {
			for _, v := range s.Vals {
				if v > 0 {
					hasRight = true
					break
				}
			}
		} else if !s.Int {
			intLeft = false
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
	var lticks, rticks []float64
	if intLeft {
		lmax, lticks = rptAxisInt(lmax, 4)
	} else {
		lmax, lticks = rptAxisTicks(lmax*1.03, 4)
	}
	rmax, rticks = rptAxisInt(rmax, 2)
	X := func(x float64) float64 { return l + x/xMax*pw }
	Y := func(v float64) float64 { return t + ph - v/lmax*ph }
	YR := func(v float64) float64 { return t + ph - v/rmax*ph }
	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg viewBox="0 0 %.0f %.0f" role="img" aria-label="%s" class="%s">`, rptW, rptH, template.HTMLEscapeString(label), z.Class)
	for _, v := range lticks {
		y := Y(v)
		fmt.Fprintf(&sb, `<line x1="%s" x2="%s" y1="%s" y2="%s" class="grid"/><text x="%s" y="%s" class="ax" text-anchor="end">%s</text>`, rptF1(l), rptF1(rptW-r), rptF1(y), rptF1(y), rptF1(l-6), rptF1(y+3.5), template.HTMLEscapeString(yf(v)))
	}
	if hasRight {
		for _, rv := range rticks {
			fmt.Fprintf(&sb, `<text x="%s" y="%s" class="ax">%s</text>`, rptF1(rptW-r+6), rptF1(YR(rv)+3.5), rptFmtThousands(rv))
		}
	}
	for _, x := range rptSecondTicksN(xMax, z.XTicks) {
		fmt.Fprintf(&sb, `<text x="%s" y="%s" class="ax" text-anchor="middle">%ss</text>`, rptF1(X(x)), rptF1(rptH-6), strconv.FormatFloat(x, 'f', 0, 64))
	}
	fmt.Fprintf(&sb, `<line x1="%s" x2="%s" y1="%s" y2="%s" class="base"/>`, rptF1(l), rptF1(rptW-r), rptF1(t+ph), rptF1(t+ph))
	if target > 0 {
		y := Y(target)
		// label at the left end, above the line, clear of the bars on the right
		fmt.Fprintf(&sb, `<line x1="%s" x2="%s" y1="%s" y2="%s" class="target"/><text x="%s" y="%s" class="ax">target %s</text>`, rptF1(l), rptF1(rptW-r), rptF1(y), rptF1(y), rptF1(l+4), rptF1(math.Max(t+10, y-5)), rptFmtRate(target))
	}
	slot := pw / xMax
	// bars first, so every line draws on top of them
	for _, s := range series {
		if !s.Bar || s.Right && !hasRight {
			continue
		}
		yfn := Y
		if s.Right {
			yfn = YR
		}
		bw, op := math.Max(1.5, slot*0.62), ""
		if s.Ghost {
			bw, op = math.Max(1.5, math.Min(4, slot*0.3)), ";opacity:.4"
		}
		for i, v := range s.Vals {
			if v <= 0 {
				continue
			}
			y := yfn(v)
			fmt.Fprintf(&sb, `<rect x="%s" y="%s" width="%s" height="%s" style="fill:%s%s"/>`, rptF1(X(ts[i]-0.5)-bw/2), rptF1(y), rptF1(bw), rptF1(t+ph-y), s.Color, op)
		}
	}
	for _, s := range series {
		yfn := Y
		if s.Right {
			yfn = YR
		}
		if s.Bar {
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
	// hover columns: one per second, with the values of that second as a
	// native tooltip (no script: the report makes no requests and runs no JS)
	for i, x := range ts {
		var tip []string
		for _, s := range series {
			if i < len(s.Vals) && (!s.Right || hasRight) {
				tip = append(tip, s.Name+" "+rptTip(s, s.Vals[i]))
			}
		}
		if len(tip) == 0 {
			continue
		}
		fmt.Fprintf(&sb, `<rect class="hov" x="%s" y="%s" width="%s" height="%s"><title>%s</title></rect>`, rptF1(X(math.Max(x-1, 0))), rptF1(t), rptF1(math.Max(slot, 1)), rptF1(ph),
			template.HTMLEscapeString(fmt.Sprintf("second %s: %s", strconv.FormatFloat(x, 'f', -1, 64), strings.Join(tip, " · "))))
	}
	sb.WriteString(`</svg>`)
	return template.HTML(sb.String()) // #nosec: only numbers and escaped text
}

func rptScatterSVG(samples []models.Sample, xMax, p99 float64) template.HTML {
	return rptBoth(func(z rptSize) template.HTML { return rptScatterSVGAt(z, samples, xMax, p99) })
}

func rptScatterSVGAt(z rptSize, samples []models.Sample, xMax, p99 float64) template.HTML {
	rptW := z.W
	l, r, t, b := 54.0, 14.0, 10.0, 24.0
	h := 260.0
	if z.W < 720 {
		h = 240
	}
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
	fmt.Fprintf(&sb, `<svg viewBox="0 0 %.0f %.0f" role="img" aria-label="Scatter of %d sampled requests: time on x, latency on a log scale on y, coloured by status" class="%s">`, rptW, h, len(samples), z.Class)
	for e := l0; e <= l1; e++ {
		v := math.Pow(10, e)
		y := Y(v)
		lbl := strconv.FormatFloat(v, 'f', -1, 64) + "ms"
		if v >= 1000 {
			lbl = strconv.FormatFloat(v/1000, 'f', -1, 64) + "s"
		}
		fmt.Fprintf(&sb, `<line x1="%s" x2="%s" y1="%s" y2="%s" class="grid"/><text x="%s" y="%s" class="ax" text-anchor="end">%s</text>`, rptF1(l), rptF1(rptW-r), rptF1(y), rptF1(y), rptF1(l-6), rptF1(y+3.5), lbl)
	}
	for _, x := range rptSecondTicksN(xMax, z.XTicks) {
		fmt.Fprintf(&sb, `<text x="%s" y="%s" class="ax" text-anchor="middle">%ss</text>`, rptF1(X(x)), rptF1(h-6), strconv.FormatFloat(x, 'f', 0, 64))
	}
	groups := []struct {
		color string
		match func(models.Sample) bool
		w     float64
		op    string
	}{
		// WebSocket and gRPC samples carry ok (no HTTP status): a failure
		// is drawn like a 5xx. Older samples without it keep status rules
		// (their -1 status reads as a success, as before outcomes existed).
		{"var(--ok)", func(s models.Sample) bool {
			if s.OK != nil {
				return *s.OK
			}
			return s.Status != 0 && s.Status < 400
		}, 2.6, ".55"},
		{"var(--c4xx)", func(s models.Sample) bool { return s.OK == nil && s.Status >= 400 && s.Status < 500 }, 3.6, ".9"},
		{"var(--c5xx)", func(s models.Sample) bool { return s.OK != nil && !*s.OK || s.OK == nil && s.Status >= 500 }, 3.6, ".9"},
		{"var(--net)", func(s models.Sample) bool { return s.OK == nil && s.Status == 0 }, 4, ".95"},
	}
	for _, g := range groups {
		var d strings.Builder
		for _, s := range samples {
			if g.match(s) {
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
	return rptBoth(func(z rptSize) template.HTML { return rptHistSVGAt(z, buckets, lat) })
}

func rptHistSVGAt(z rptSize, buckets []models.HistogramBucket, lat models.LatencyStats) template.HTML {
	rptW := z.W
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
	ymax, yticks := rptAxisInt(float64(cmax), 2)
	Y := func(v float64) float64 { return t + ph - v/ymax*ph }
	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg viewBox="0 0 %.0f %.0f" role="img" aria-label="Latency histogram, log scale: p50 %s ms, p99 %s ms" class="%s">`, rptW, rptH, rptFmtMs(lat.P50), rptFmtMs(lat.P99), z.Class)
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
	// Labels stay inside the plot: they flip to the left of their line near the right
	// edge and drop a row when they would overlap one already placed. Width is estimated
	// from the monospace axis font (about 0.6em per character).
	type placed struct{ x0, x1, mx float64 }
	var labels strings.Builder // drawn after every line, so no line runs through a label
	var rows [][]placed
	for _, mk := range marks { // already in ascending order: p50, p99, p99.9
		if mk.v <= lo || mk.v > hi {
			continue
		}
		x := X(mk.v)
		w := float64(len(mk.label)) * z.Font * 0.6
		x0 := x + 4
		if x0+w > rptW-r {
			x0 = x - 4 - w
		}
		x0 = math.Max(l+2, math.Min(x0, rptW-r-w))
		row := 0
		for ; row < len(rows); row++ {
			clash := false
			for _, p := range rows[row] {
				// boxes touch, or the two markers sit within a label width of each other
				if (x0 < p.x1+6 && x0+w > p.x0-6) || math.Abs(x-p.mx) < math.Max(w, p.x1-p.x0)+8 {
					clash = true
					break
				}
			}
			if !clash {
				break
			}
		}
		if row == len(rows) {
			rows = append(rows, nil)
		}
		rows[row] = append(rows[row], placed{x0, x0 + w, x})
		fmt.Fprintf(&sb, `<line x1="%s" x2="%s" y1="%s" y2="%s" style="stroke:%s;stroke-dasharray:3 3"/>`, rptF1(x), rptF1(x), rptF1(t-4), rptF1(t+ph), mk.color)
		fmt.Fprintf(&labels, `<text x="%s" y="%s" class="ax mk" style="fill:%s">%s</text>`, rptF1(x0), rptF1(t+4+float64(row)*(z.Font+2.5)), mk.color, mk.label)
	}
	sb.WriteString(labels.String())
	fmt.Fprintf(&sb, `<line x1="%s" x2="%s" y1="%s" y2="%s" class="base"/></svg>`, rptF1(l), rptF1(rptW-r), rptF1(t+ph), rptF1(t+ph))
	return template.HTML(sb.String())
}

var reportTmpl = template.Must(template.New("report").Funcs(template.FuncMap{
	"cpuwarn": func() string { return strconv.FormatFloat(insights.ClientCPUWarnPct, 'f', -1, 64) },
	"pct":     func(v float64) template.CSS { return template.CSS(strconv.FormatFloat(v, 'f', 2, 64) + "%") },
	"flex": func(v float64) template.CSS {
		return template.CSS("flex:" + strconv.FormatFloat(v, 'f', 4, 64))
	},
	"bg": func(c string) template.CSS { return template.CSS("background:" + c) },
	// na prints a latency cell: a hinted n/a for a recorded 0, else the text as is
	"na": func(s string) template.HTML { return rptNA(s, "") },
	// ms is na with the unit joined by a narrow no-break space
	"ms": func(s string) template.HTML { return rptNA(s, "ms") },
}).Parse(reportHTML))

func rptNA(s, unit string) template.HTML {
	if s == "n/a" {
		return template.HTML(`<span class="na" title="` + template.HTMLEscapeString(rptZeroHint) + `">n/a</span>`)
	}
	if unit != "" {
		s += rptNN + unit
	}
	return template.HTML(template.HTMLEscapeString(s))
}

const reportHTML = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>{{.Title}} · brench report</title>
<style>
:root{--bg:#f7f5f0;--surface:#fdfcfa;--sunk:#efece6;--line:#dedad2;--strong:#c5c0b6;--grid:#e8e5de;--ink:#23262f;--muted:#575b66;--accent:#3651c9;--p50:#6b7080;--p99:#b5307a;--pmax:#a6a9b2;--ok:#6b8fc0;--okdeep:#3f5f8c;--inflight:#1f8a8a;--c4xx:#d99a2b;--c5xx:#c43a2b;--net:#8b3bbf;--pass:#28703f;--passbg:#e6f3ea;--fail:#b8322a;--failbg:#fbeceb;--warn:#8a5a12;--warnbg:#fbf2e1;
--mono:ui-monospace,"SF Mono","JetBrains Mono","Cascadia Mono",Menlo,Consolas,monospace;--sans:system-ui,-apple-system,"Segoe UI",Roboto,sans-serif}
@media (prefers-color-scheme:dark){:root{--bg:#16181d;--surface:#1d2026;--sunk:#191b20;--line:#30343c;--strong:#454a54;--grid:#272a31;--ink:#eceae5;--muted:#b4b8c2;--accent:#93a8f0;--p50:#9aa0b0;--p99:#e77fb7;--pmax:#5d616b;--ok:#86a6d6;--okdeep:#56759f;--inflight:#5cc4c4;--c4xx:#e7b35a;--c5xx:#ee7a6b;--net:#c391ec;--pass:#7fd3a0;--passbg:#1d3326;--fail:#f08a7f;--failbg:#3a2220;--warn:#f0c674;--warnbg:#372d1b}}
*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--ink);font:14px/1.5 var(--sans);-webkit-font-smoothing:antialiased}
main{max-width:1040px;margin:0 auto;padding:32px 24px 48px;display:grid;gap:20px}
h1{font-size:22px;margin:0;letter-spacing:-.01em;overflow-wrap:anywhere}h2{font-size:15px;margin:0 0 4px}p{margin:0}
.brand{font:700 14px/1 var(--mono);color:var(--accent);letter-spacing:-.02em}
.label{font-size:11px;font-weight:600;letter-spacing:.08em;text-transform:uppercase;color:var(--muted)}
.hint{font-size:12px;color:var(--muted)}.num,.mono{font-family:var(--mono);font-variant-numeric:tabular-nums}
.meta{display:flex;flex-wrap:wrap;gap:4px 16px;font-size:12px;color:var(--muted)}
.pills{display:flex;gap:8px;flex-wrap:wrap;align-items:center}
a.tid{color:var(--accent);text-underline-offset:2px}.stbar{display:inline-block;width:88px;height:6px;border-radius:3px;background:var(--sunk);vertical-align:1px;overflow:hidden}.stbar span{display:block;height:100%;background:var(--accent)}
.pill{font:600 11px/1 var(--sans);letter-spacing:.06em;text-transform:uppercase;padding:4px 7px;border-radius:3px;border:1px solid var(--strong);color:var(--muted)}
.pill.warn{color:var(--warn);background:var(--warnbg);border-color:var(--warn)}.pill.fail{color:var(--fail);background:var(--failbg);border-color:var(--fail)}.pill.pass{color:var(--pass);background:var(--passbg);border-color:var(--pass)}
.panel{background:var(--surface);border:1px solid var(--line);border-radius:8px;padding:20px;break-inside:avoid}
.cnote{margin:10px 0 0;padding-left:10px;border-left:3px solid var(--warn);font-size:13px}
.banner{border:1px solid var(--warn);background:var(--warnbg);border-radius:8px;padding:12px 16px;font-size:13px}.banner.fail{border-color:var(--fail);background:var(--failbg)}
.flag{display:inline-block;margin-left:6px;padding:1px 4px;border-radius:3px;border:1px solid var(--warn);background:var(--warnbg);color:var(--warn);font:600 10px/1.2 var(--sans);letter-spacing:.04em;text-transform:uppercase;vertical-align:1px}
.verdict{border-radius:8px;padding:12px 16px;font-size:13px;border:1px solid}.verdict.pass{border-color:var(--pass);background:var(--passbg)}.verdict.fail{border-color:var(--fail);background:var(--failbg)}.verdict ul{margin:6px 0 0;padding-left:20px}.verdict ul.slo-list{list-style:none;padding-left:0}.verdict ul.slo-list li{margin-top:4px}
.readouts{display:grid;grid-template-columns:repeat(5,minmax(0,1fr));border:1px solid var(--line);border-radius:8px;background:var(--surface);overflow:hidden}
.ro{padding:16px;border-left:1px solid var(--line);display:grid;gap:4px;align-content:start}.ro:first-child{border-left:0}.ro.key{background:var(--sunk)}
.ro .v{font:500 26px/1.1 var(--mono);letter-spacing:-.03em;white-space:nowrap}.ro.key .v{font-size:36px}.ro .v small{font-size:13px;color:var(--muted);letter-spacing:0}.na{color:var(--muted);text-decoration:underline dotted;text-underline-offset:2px;cursor:help}.ro .sub{font:12px/1.3 var(--mono);color:var(--muted)}
.om{border:1px solid var(--strong);border-radius:8px;background:var(--surface);padding:20px;display:grid;gap:14px;break-inside:avoid}.om.bad{border-color:var(--c5xx)}
.quote{font-size:19px;line-height:1.35;font-weight:500;max-width:46ch}.quote .hot{color:var(--c5xx)}
.truth{display:grid;grid-template-columns:150px minmax(0,1fr);gap:8px 12px;align-items:center}.truth .track{margin-right:88px}.truth b{display:block;font:600 14px/1.3 var(--mono);color:var(--ink)}
.track{position:relative;height:18px;border-bottom:1px solid var(--line)}.bar{position:absolute;left:0;top:2px;bottom:2px;border-radius:2px;background:var(--ok)}.bar.u{background:var(--okdeep)}.track.stack{display:flex;align-items:stretch}.track.stack .bar,.track.stack .hid{position:static;flex:none;margin:2px 0}.track.stack .hid{min-width:6px}.delta{align-self:center;margin-left:8px;font:600 12px/1 var(--mono);color:var(--c5xx);white-space:nowrap}.zero{height:140px;display:grid;place-items:center;color:var(--muted);font-size:13px;border:1px dashed var(--strong);border-radius:5px}
.hid{position:absolute;top:2px;bottom:2px;background:repeating-linear-gradient(135deg,var(--c5xx) 0 3px,transparent 3px 6px);border:1px solid var(--c5xx);border-left:0}
.facts{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:16px;border-top:1px solid var(--line);padding-top:14px}.facts .v{font:500 16px/1.2 var(--mono)}
.chart{display:block;width:100%;height:auto}.chart .grid{stroke:var(--grid)}.chart .base{stroke:var(--strong)}.chart .ax{font:10.5px var(--mono);fill:var(--muted)}.chart-n{display:none}.chart.chart-n .ax{font-size:12px}.two .chart .ax,.g2 .chart .ax{font-size:15px}@media (max-width:1023px){.g2 .chart-w .ax{font-size:10.5px}}@media (min-width:1024px){.two.pd .chart-w{display:none}.two.pd .chart-n{display:block}.two.pd .chart-n .ax{font-size:10px}}.chart .target{stroke:var(--pmax);stroke-dasharray:5 4}.chart .mk{paint-order:stroke;stroke:var(--surface);stroke-width:4px;stroke-linejoin:round}
.legend{display:flex;gap:12px;flex-wrap:wrap;font-size:12px;color:var(--muted);margin:2px 0 8px}.legend{justify-content:flex-start}.chead{display:flex;justify-content:space-between;align-items:baseline;gap:8px 12px;flex-wrap:wrap;margin-bottom:8px}.chead .legend{margin:0}.legend i{display:inline-block;width:8px;height:8px;border-radius:2px;margin-right:5px;vertical-align:0}.legend i.ln{height:3px;width:12px;vertical-align:3px}.legend i.dot{border-radius:50%}.legend i.dash{height:0;border-top:2px dashed currentColor;border-radius:0}
.two{display:grid;grid-template-columns:1fr 1fr;gap:20px}.two.pd{grid-template-columns:minmax(0,1.15fr) minmax(0,1fr)}.g2{display:grid;grid-template-columns:1fr 1fr;gap:20px}@media (max-width:1023px){.g2,.two.pd{grid-template-columns:1fr}}
table{width:100%;border-collapse:collapse;font-size:13px}th{text-align:left;font-size:11px;font-weight:600;letter-spacing:.06em;text-transform:uppercase;color:var(--muted);padding:8px 12px 8px 0;border-bottom:1px solid var(--strong)}
td{padding:8px 12px 8px 0;border-bottom:1px solid var(--line);vertical-align:top}tr:last-child td{border-bottom:0}.r{text-align:right}tr.hl td{background:var(--sunk)}
.mb{height:6px;background:var(--grid);border-radius:3px;overflow:hidden;margin-top:6px}.mb i{display:block;height:100%;background:var(--pmax)}tr.hl .mb i{background:var(--p99)}
.dot{display:inline-block;width:8px;height:8px;border-radius:50%;margin-right:6px}
.phasebar{display:flex;height:24px;border-radius:5px;overflow:hidden;border:1px solid var(--line)}.phasebar div{min-width:3px}
.tailrow{display:grid;grid-template-columns:5.5rem minmax(0,1fr) 5rem;gap:8px;align-items:center;margin-top:6px}.tailrow .phasebar{height:16px}.tailrow .num{text-align:right;font:500 13px/1.3 var(--mono)}
.fline{font-size:12px;line-height:1.45;margin:2px 0 0}.fline.warn{color:var(--warn);font-weight:600}
.phases{display:grid;grid-template-columns:repeat(5,minmax(0,1fr));gap:12px;margin-top:14px}.phases .v{font:500 13px/1.3 var(--mono)}
dl{display:grid;grid-template-columns:repeat(auto-fill,minmax(160px,1fr));gap:12px 20px;margin:0}dt{font-size:11px;letter-spacing:.06em;text-transform:uppercase;color:var(--muted);font-weight:600}dd{margin:2px 0 0;font:13px var(--mono);overflow-wrap:anywhere}
footer{font-size:12px;color:var(--muted);display:flex;justify-content:space-between;gap:12px;flex-wrap:wrap}
.empty{color:var(--muted);font-size:13px;border:1px dashed var(--strong);border-radius:5px;padding:24px;text-align:center}
@media (max-width:760px){main{padding:16px 12px}.hint,.meta,.legend{font-size:13px}.readouts{grid-template-columns:1fr 1fr}.ro{border-top:1px solid var(--line)}.ro.key{grid-column:1/-1}.two,.truth{grid-template-columns:1fr}.facts,.phases{grid-template-columns:1fr 1fr}.quote{font-size:16px}}
@media (max-width:600px){.chart-w{display:none}.chart-n{display:block}table.cards thead{position:absolute;width:1px;height:1px;overflow:hidden;clip:rect(0 0 0 0)}table.pct thead{display:block}table.pct thead tr{padding-top:0;border-bottom:1px solid var(--strong)}table.pct th{border:0;padding:0;white-space:nowrap}table.pct th.mean{display:none}
table.cards,table.cards tbody,table.pct,table.pct tbody{display:block}
table.pct tr{display:grid;grid-template-columns:52px minmax(0,1fr);align-items:baseline;column-gap:12px;padding:8px;border-bottom:1px solid var(--line)}table.pct tr:last-child{border-bottom:0}table.pct tr.hl{background:var(--sunk)}
table.pct td,table.pct tr.hl td{border:0;padding:0;background:none}table.pct.svc tr{grid-template-columns:52px minmax(0,1fr) minmax(0,1fr)}table.pct td.r,table.pct td.svc,table.pct th.r{text-align:right;white-space:nowrap}table.pct td.mean{grid-column:1/-1}
table.cards td[data-label]::before{content:attr(data-label) " ";font:600 11px/1.4 var(--sans);letter-spacing:.06em;text-transform:uppercase;color:var(--muted);margin-right:4px}
table.cards tr{display:grid;gap:2px;padding:8px 0;border-bottom:1px solid var(--line)}table.cards tr:last-child{border-bottom:0}
table.cards td{display:flex;justify-content:space-between;align-items:baseline;gap:12px;border:0;padding:0;text-align:right;overflow-wrap:anywhere}table.cards td[colspan],table.cards td.c-head{display:block;text-align:left}table.cards td.c-head{font-weight:600}
table.cards td.c-wide{display:grid;gap:2px;text-align:left}.tscroll{overflow-x:visible}}
.headline{border:1px solid var(--line);border-left:4px solid var(--pass);border-radius:8px;background:var(--surface);padding:16px 20px;display:grid;gap:6px;break-inside:avoid}.headline.t-medium{border-left-color:var(--warn)}.headline.t-low{border-left-color:var(--fail)}
.hl-top{display:flex;justify-content:space-between;align-items:center;gap:8px;flex-wrap:wrap}.hl-v{font-size:18px;font-weight:600;line-height:1.35;max-width:60ch;overflow-wrap:anywhere}.hl-k{font-size:13px;color:var(--muted)}.hl-n{font-size:13px}
.findings{list-style:none;margin:10px 0 0;padding:0;display:grid}.findings li{display:grid;grid-template-columns:76px minmax(0,1fr);gap:4px 12px;padding:10px 0;border-top:1px solid var(--line);break-inside:avoid}.findings li:first-child{border-top:0}.findings p{margin-top:2px;font-size:13px}.findings b{overflow-wrap:anywhere}
.sev{font:600 10px/1.6 var(--sans);letter-spacing:.06em;text-transform:uppercase;padding:1px 6px;border-radius:3px;border:1px solid var(--strong);color:var(--muted);align-self:start;justify-self:start}.f-critical .sev{color:var(--fail);background:var(--failbg);border-color:var(--fail)}.f-warning .sev{color:var(--warn);background:var(--warnbg);border-color:var(--warn)}
code{font:12px var(--mono);background:var(--sunk);padding:1px 4px;border-radius:3px;overflow-wrap:anywhere}code.f{white-space:nowrap}
.chart .hov{fill:var(--ink);opacity:0}.chart .hov:hover{opacity:.06}
@media (max-width:600px){.findings li{grid-template-columns:1fr}.hl-v{font-size:16px}}
@media print{body{background:#fff}:root{color-scheme:light}main{padding:0;max-width:none}.panel,.om,.readouts{break-inside:avoid}.chart .hov{display:none}.headline{border-left-width:4px}}
</style></head>
<body><main>
<header style="display:grid;gap:8px">
  <div class="pills"><span class="brand">brench</span><span class="{{.StatusClass}}">{{.Status}}</span>{{if .ProtoLabel}}<span class="pill">{{.ProtoLabel}}</span>{{end}}<span class="pill">{{.Mode}}</span>{{if .Legacy}}<span class="pill warn">schema 1</span>{{end}}{{if .AssertShown}}{{if .AssertPassed}}<span class="pill pass">gates passed</span>{{else}}<span class="pill fail">gates failed</span>{{end}}{{end}}{{with .SLO}}{{if .Pass}}<span class="pill pass">SLO met</span>{{else}}<span class="pill fail">SLO missed</span>{{end}}{{end}}</div>
  <h1>{{.Title}}</h1>
  {{if .Target}}<p class="mono hint">{{.Target}}</p>{{end}}
  <p class="meta">{{if .When}}<span>{{.When}}</span>{{end}}<span>measured {{.Measured}}{{if .Warmup}} after {{.Warmup}} warmup{{end}}</span>{{if .EnvLine}}<span>{{.EnvLine}}</span>{{end}}</p>
  {{if .Error}}<div class="banner">{{.Error}}</div>{{end}}
</header>
{{range .Banners}}<div class="banner{{if .Fail}} fail{{end}}"><strong>{{.Head}}</strong> {{.Body}}</div>{{end}}
{{if .Legacy}}<div class="banner">Saved by an older brench (schema 1). Its percentiles came from a sample and its time series is cumulative. Histogram, scatter, phases and the omission check were not recorded.</div>{{end}}
{{if .AssertShown}}<div class="verdict {{if .AssertPassed}}pass{{else}}fail{{end}}"><strong>{{if .AssertPassed}}Every gate held.{{else}}Gates failed.{{end}}</strong>{{if .AssertFailures}}<ul>{{range .AssertFailures}}<li>{{.}}</li>{{end}}</ul>{{end}}</div>{{end}}
{{with .SLO}}<div class="verdict {{if .Pass}}pass{{else}}fail{{end}}" aria-label="Service-level objective"><strong>{{if .Pass}}SLO met{{else}}SLO missed{{end}}</strong> <code>{{.Spec}}</code><ul class="slo-list">{{range .Checks}}<li><span class="pill {{if .Pass}}pass{{else}}fail{{end}}">{{if .Pass}}ok{{else}}miss{{end}}</span> {{.Line}}</li>{{end}}</ul></div>{{end}}

{{with .Insight}}<section class="headline {{.TrustClass}}" aria-label="Verdict"><div class="hl-top"><span class="label">What this means</span><span class="pill {{.TrustPill}}"{{if .TrustWhy}} title="{{.TrustWhy}}"{{end}}>trust: {{.Trust}}</span></div>
<p class="hl-v">{{.Verdict}}</p>{{if .Key}}<p class="hl-k num">{{.Key}}</p>{{end}}{{if .TrustWhy}}<p class="hint">Trust is {{.Trust}}: {{.TrustWhy}}.</p>{{end}}{{if .Next}}<p class="hl-n"><strong>Next:</strong> {{.Next}}</p>{{end}}</section>{{end}}

<section class="readouts" aria-label="Summary">{{range .Summary}}<div class="ro{{if .Key}} key{{end}}"><span class="label">{{.Label}}</span><span class="v">{{.Value}}{{if .Unit}}<small>&#8239;{{.Unit}}</small>{{end}}</span>{{if .Sub}}<span class="sub">{{.Sub}}</span>{{end}}<span class="hint">{{.Hint}}</span></div>{{end}}</section>
{{with .Baseline}}<section class="panel" aria-label="Baseline comparison"><div class="chead"><h2>Compared with the baseline</h2>{{if .Regressed}}<span class="pill fail">regression</span>{{else}}<span class="pill pass">no regression</span>{{end}}</div><p class="hint">{{.Head}}. {{.Note}}</p>
<div class="tscroll" style="overflow-x:auto"><table class="cards" style="margin-top:10px"><thead><tr><th>Metric</th><th class="r">Baseline</th><th class="r">This run</th><th class="r">Change</th><th>Test</th><th class="r">Limit</th><th>Status</th></tr></thead><tbody>
{{range .Rows}}<tr><td class="c-head"><b>{{.Metric}}</b></td><td class="num r" data-label="Baseline">{{.Baseline}}</td><td class="num r" data-label="This run">{{.Current}}</td><td class="num r" data-label="Change"><b>{{.Change}}</b></td><td class="hint" data-label="Test">{{.Test}}</td><td class="num r" data-label="Limit">{{if .Limit}}{{.Limit}}{{else}}-{{end}}</td><td data-label="Status"><span class="pill {{.Pill}}">{{.Status}}</span></td></tr>{{end}}
</tbody></table></div>{{range .Notes}}<p class="hint">{{.}}</p>{{end}}</section>{{end}}

{{with .Om}}{{if .Corrected}}<section class="om{{if .Bad}} bad{{end}}">
  <h2>Coordinated omission check</h2>
  {{if .Same}}<p class="quote">No hidden queueing: p99 <span class="num">{{ms .UsersP99}}</span> either way{{if .SameSvc}} (service time <span class="num">{{ms .SameSvc}}</span>){{end}}.</p>{{else}}<p class="quote">Service time p99 (send to {{.Reply}}) = <span class="num">{{ms .ServiceP99}}</span>. Measured from when each {{.One}} was due, your users waited <span class="num{{if .Bad}} hot{{end}}">{{ms .UsersP99}}</span>.</p>{{end}}
  <div class="truth"><span class="hint"><b>{{ms .ServiceP99}}</b>send to {{.Reply}}</span><div class="track"><div class="bar" style="width:{{pct .SvcW}}"></div></div>
  <span class="hint"><b>{{ms .UsersP99}}</b>what users waited</span><div class="track stack"><div class="bar u" style="width:{{pct .SvcW}}"></div>{{if .HasHidden}}<div class="hid" style="width:{{pct .HiddenW}}"></div><span class="delta">{{.Delta}}</span>{{end}}</div></div>
  {{if and .Verdict (not .Same)}}<p>{{.Verdict}}</p>{{end}}
  <div class="facts">{{range .Facts}}<div><span class="label">{{.Label}}</span><div class="v">{{.Value}}</div>{{if .Line}}<p class="fline{{if .Warn}} warn{{end}}">{{.Line}}</p>{{end}}<p class="hint">{{.Hint}}</p></div>{{end}}</div>
</section>{{else}}<section class="om"><h2>{{$.OmHead}}</h2><p>{{.Closed}}</p>{{if .Verdict}}<p>{{.Verdict}}</p>{{end}}{{if .Suggest}}<p class="hint">{{.Suggest}}</p>{{end}}</section>{{end}}{{end}}

{{with .Insight}}{{if .Findings}}<section class="panel"><h2>Findings</h2><p class="hint">What these numbers show, most important first. Every rule and threshold is explained in the brench guide, "Reading results".</p>
<ul class="findings">{{range .Findings}}<li class="f-{{.Sev}}"><span class="sev">{{.SevLabel}}</span><div><b>{{.Title}}</b>{{if .Detail}}<p>{{.Detail}}</p>{{end}}{{if .Next}}<p class="hint"><strong>Next:</strong> {{.Next}}</p>{{end}}</div></li>{{end}}</ul></section>{{end}}{{end}}

<section class="panel"><h2>Second by second</h2><p class="hint">{{if .Cumulative}}Running values since the start (schema 1), not per-second windows: slowdowns look smaller than they were.{{else}}One point per second of the run, for that second only. Not a running average.{{end}}</p>
{{if .HasSeries}}<div class="g2" style="margin-top:12px"><div><div class="chead"><span class="label">Throughput, {{.RateUnit}}</span><span class="legend"><span><i class="ln" style="background:var(--accent)"></i>achieved</span>{{if .Open}}<span><i class="ln dash" style="color:var(--pmax)"></i>target</span>{{end}}{{if .HasDropped}}<span><i style="background:var(--c4xx)"></i>dropped (right axis)</span>{{end}}</span></div>{{.RateSVG}}</div>
<div><div class="chead"><span class="label">{{.LatLabel}}</span><span class="legend"><span><i class="ln" style="background:var(--p50)"></i>p50</span><span><i class="ln" style="background:var(--accent)"></i>p95</span><span><i class="ln" style="background:var(--p99)"></i>p99</span><span><i class="ln dash" style="color:var(--pmax)"></i>max</span></span></div>{{.LatSVG}}</div></div>
{{if .InfSVG}}<div class="g2" style="margin-top:20px"><div><div class="chead"><span class="label">Failed per second</span>{{if .ErrSVG}}<span class="legend"><span><i style="background:var(--c5xx)"></i>failed</span></span>{{end}}</div>{{if .ErrSVG}}{{.ErrSVG}}{{else}}<p class="zero">0 failed in every second.</p>{{end}}</div>
<div><div class="chead"><span class="label">In flight</span><span class="legend"><span><i class="ln" style="background:var(--inflight)"></i>{{.InfLabel}}</span>{{if .HasWorkers}}<span><i class="ln dash" style="color:var(--pmax)"></i>workers scheduled</span>{{end}}</span></div>{{.InfSVG}}</div></div>{{end}}
{{else}}<p class="empty" style="margin-top:12px">No time series was saved for this run.</p>{{end}}</section>

<section class="panel"><div class="chead"><div><h2>Every {{.One}}, over time</h2><p class="hint">{{.ScatterHint}}</p></div>
{{if .Proto}}<span class="legend"><span><i class="dot" style="background:var(--ok)"></i>{{if .SampleOutcomes}}succeeded{{else}}{{.One}}{{end}}</span>{{if .SampleOutcomes}}<span><i class="dot" style="background:var(--c5xx)"></i>failed</span>{{end}}<span><i class="ln dash" style="color:var(--p99)"></i>p99</span></span>{{else}}<span class="legend"><span><i class="dot" style="background:var(--ok)"></i>2xx/3xx</span><span><i class="dot" style="background:var(--c4xx)"></i>4xx</span><span><i class="dot" style="background:var(--c5xx)"></i>5xx</span><span><i class="dot" style="background:var(--net)"></i>no response</span><span><i class="ln dash" style="color:var(--p99)"></i>p99</span></span>{{end}}</div>
{{if .HasSamples}}{{.ScatterSVG}}<p class="hint">{{.SamplesNote}}</p>{{else}}<p class="empty">Per-{{.One}} samples were not recorded for this run.</p>{{end}}</section>

<div class="two pd">
<section class="panel"><h2>Latency percentiles</h2><p class="hint">{{.PctHint}}</p>
<table class="pct{{if .HasService}} svc{{end}}" style="margin-top:10px"><thead><tr><th>Pct</th><th class="r">{{.LatHeader}}</th>{{if .HasService}}<th class="r">Service, ms</th>{{end}}<th class="mean">Meaning</th></tr></thead><tbody>
{{$svc := .HasService}}{{range .Pcts}}<tr{{if .HL}} class="hl"{{end}}><td class="mono"><b>{{.Label}}</b></td><td class="num r">{{na .Value}}{{if .LowN}}<span class="flag">low n</span>{{end}}</td>{{if $svc}}<td class="num r hint svc">{{na .Service}}</td>{{end}}<td class="mean"><div class="mb"><i style="width:{{pct .Bar}}"></i></div><span class="hint">{{.Hint}}</span></td></tr>{{end}}
</tbody></table><p class="hint" style="margin-top:8px">{{.AvgLine}}</p><p class="hint" style="margin-top:4px">{{.PrecisionNote}}</p></section>
<section class="panel"><h2>Distribution</h2><p class="hint">{{.HistHint}}</p>
{{if .HasHist}}<div style="margin-top:12px">{{.HistSVG}}</div>{{else}}<p class="empty" style="margin-top:12px">No histogram was recorded for this run.</p>{{end}}</section>
</div>

<section class="panel"><h2>Latency by percentile</h2><p class="hint">Read it left to right: how slow the typical {{.One}} was, then the slowest 1 in 10, 1 in 100, 1 in 1,000. A line that bends up sharply on the right is a tail problem the average hides.</p>
{{if .NinesSVG}}<div style="margin-top:12px">{{.NinesSVG}}</div>{{else}}<p class="empty" style="margin-top:12px">No histogram was recorded for this run.</p>{{end}}</section>

<section class="panel"><h2>Latency heatmap</h2>{{if .HeatSVG}}<p class="hint">{{.HeatNote}}</p><div style="margin-top:12px">{{.HeatSVG}}</div>{{else}}<p class="empty" style="margin-top:12px">Too few sampled {{.One}}s for a heatmap.</p>{{end}}</section>

{{if not .Proto}}<section class="panel"><h2>Where the time went</h2>{{if .Phases}}<p class="hint">{{.PhaseNote}}</p>
<span class="label" style="display:block;margin-top:12px">share of an average request</span>
<div class="phasebar" style="margin-top:4px" role="img" aria-label="Share of an average request, by phase">{{range .Phases}}{{if gt .Flex 0.0}}<div style="{{flex .Flex}};{{bg .Color}}" title="{{.Name}}"></div>{{end}}{{end}}</div>
{{with .Tail}}<span class="label" style="display:block;margin-top:16px">where the p99 went: the slowest 1% against typical requests (mean ms)</span>
{{range .Rows}}<div class="tailrow"><span class="hint">{{.Name}}</span><div class="phasebar" role="img" aria-label="{{.Name}}: {{.Total}}">{{range .Segs}}{{if gt .Flex 0.0}}<div style="{{flex .Flex}};{{bg .Color}}" title="{{.Name}}"></div>{{end}}{{end}}{{if gt .Rest 0.0}}<div style="{{flex .Rest}};background:transparent;border:0"></div>{{end}}</div><span class="num">{{.Total}}</span></div>{{end}}
<p class="hint" style="margin-top:6px">{{range .Keys}}<span class="dot" style="{{bg .Color}}"></span>{{.Name}} &nbsp;{{end}}</p><p class="hint" style="margin-top:4px">{{.Line}}</p>{{end}}
<div class="phases">{{range .Phases}}<div><span class="label"><span class="dot" style="{{bg .Color}}"></span>{{.Name}}</span>{{if .Skipped}}<div class="v hint">not needed</div>{{else}}<div class="v">{{ms .P50}} <small class="hint">p50</small> · {{ms .P99}} <small class="hint">p99</small></div>{{end}}<p class="hint">{{.Hint}}</p></div>{{end}}</div>
{{else}}<p class="empty" style="margin-top:12px">Phase timings were not recorded for this run.</p>{{end}}</section>{{end}}
{{template "trace" .}}

{{if .Steps}}<section class="panel"><h2>Per step</h2><p class="hint">{{.StepNote}}</p>
<div class="tscroll" style="overflow-x:auto"><table class="cards" style="margin-top:10px"><thead><tr><th>Step</th><th class="r">Requests</th><th class="r">Failed</th><th class="r">p50 ms</th><th class="r">p95 ms</th><th class="r">p99 ms</th><th class="r">Max ms</th>{{if $.StepSkipped}}<th class="r">Skipped</th>{{end}}<th>Statuses</th></tr></thead><tbody>
{{range .Steps}}<tr><td class="c-head"><span class="hint num">{{.Idx}}</span> <b>{{.Name}}</b></td><td class="num r" data-label="Requests">{{.Requests}}</td><td class="num r" data-label="Failed"{{if .HasFailed}} style="color:var(--fail)"{{end}}>{{.Failed}}</td><td class="num r" data-label="p50">{{na .P50}}</td><td class="num r" data-label="p95">{{na .P95}}</td><td class="num r" data-label="p99"><b>{{na .P99}}</b></td><td class="num r" data-label="Max">{{na .Max}}</td>{{if $.StepSkipped}}<td class="num r" data-label="Skipped">{{.Skipped}}</td>{{end}}<td class="mono hint c-wide" data-label="Statuses">{{.Codes}}</td></tr>{{end}}
</tbody></table></div>{{range $.ExtractNotes}}<p class="cnote">{{.}}</p>{{end}}</section>{{end}}

{{if .Segments}}<section class="panel"><h2>Load changes</h2><p class="hint">{{.SegmentNote}}</p>
<div class="tscroll" style="overflow-x:auto"><table class="cards" style="margin-top:10px"><thead><tr><th>Seconds</th><th>Load</th><th class="r">Requests</th><th class="r">req/s</th><th class="r">Errors</th><th class="r">p50 ms</th><th class="r">p95 ms</th><th class="r">p99 ms</th></tr></thead><tbody>
{{range .Segments}}<tr><td class="c-head"><b>{{.Span}}</b></td><td data-label="Load">{{.Label}}</td>{{if .Empty}}<td class="hint" colspan="6" data-label="">changed again within a second: not measured</td>{{else}}<td class="num r" data-label="Requests">{{.Requests}}</td><td class="num r" data-label="req/s">{{.RPS}}</td><td class="num r" data-label="Errors"{{if .HasFailed}} style="color:var(--fail)"{{end}}>{{.Errors}}</td><td class="num r" data-label="p50">{{na .P50}}</td><td class="num r" data-label="p95">{{na .P95}}</td><td class="num r" data-label="p99"><b>{{na .P99}}</b></td>{{end}}</tr>{{end}}
</tbody></table></div></section>{{end}}

{{if .Checks}}<section class="panel"><h2>Checks</h2><p class="hint">Response checks counted over the measured window. A failed check is not a failed request; gate on them with --slo checks&gt;99%.</p>
<div class="tscroll" style="overflow-x:auto"><table class="cards" style="margin-top:10px"><thead><tr><th>Check</th><th class="r">Passed</th><th class="r">Failed</th><th class="r">Pass</th></tr></thead><tbody>
{{range .Checks}}<tr><td class="c-head"><b>{{.Name}}</b></td><td class="num r" data-label="Passed">{{.Passed}}</td><td class="num r" data-label="Failed"{{if .HasFailed}} style="color:var(--fail)"{{end}}>{{.Failed}}</td><td class="num r" data-label="Pass">{{.Pct}}</td></tr>{{end}}
</tbody></table></div>{{range $.CheckNotes}}<p class="cnote">{{.}}</p>{{end}}</section>{{end}}
{{if .DataNotes}}<section class="panel"><h2>Test data</h2>{{range .DataNotes}}<p class="hint">{{.}}</p>{{end}}</section>{{end}}

{{with .Stream}}<section class="panel"><h2>{{.Head}}</h2><p class="hint">{{.Hint}}</p><dl style="margin-top:8px">{{range .Totals}}<div><dt>{{.K}}</dt><dd class="num">{{.V}}</dd></div>{{end}}</dl>{{if .Rows}}<table class="cards" style="margin-top:8px"><thead><tr><th>Timing</th><th class="r">Count</th><th class="r">p50</th><th class="r">p90</th><th class="r">p99</th><th class="r">max</th></tr></thead><tbody>
{{range .Rows}}<tr><td class="c-head">{{.Name}}<br><span class="hint">{{.Hint}}</span></td><td class="num r" data-label="Count">{{.Count}}</td><td class="num r" data-label="p50">{{.P50}}</td><td class="num r" data-label="p90">{{.P90}}</td><td class="num r" data-label="p99">{{.P99}}</td><td class="num r" data-label="max">{{.Max}}</td></tr>{{end}}
</tbody></table>{{end}}</section>{{end}}
{{if .Proto}}<div{{if .Codes}} class="two"{{end}}>
<section class="panel"><h2>{{.OutcomeHead}}</h2><p class="hint">{{.OutcomeHint}}</p><table class="cards" style="margin-top:8px"><thead><tr><th>{{if eq .OutcomeHead "gRPC status"}}Status{{else}}Outcome{{end}}</th><th class="r">Count</th><th class="r">Share</th></tr></thead><tbody>
{{range .Outcomes}}<tr><td class="c-head"><span class="mono">{{.Name}}</span>{{if .Hint}}<br><span class="hint">{{.Hint}}</span>{{end}}</td><td class="num r" data-label="Count">{{.Count}}</td><td class="num r" data-label="Share">{{.Share}}</td></tr>{{end}}
</tbody></table></section>
{{if .Codes}}<section class="panel"><h2>{{.CodesHead}}</h2><p class="hint">{{.CodesHint}}</p><table class="cards" style="margin-top:8px"><thead><tr><th>Code</th><th>Meaning</th><th class="r">Count</th><th class="r">Share</th></tr></thead><tbody>
{{range .Codes}}<tr><td class="num c-head"><span class="dot" style="{{bg .Color}}"></span>{{.Code}}</td><td data-label="Meaning">{{.Meaning}}</td><td class="num r" data-label="Count">{{.Count}}</td><td class="num r" data-label="Share">{{.Share}}</td></tr>{{end}}
</tbody></table></section>{{end}}
</div>{{else}}<div class="two">
<section class="panel"><h2>Status codes</h2><table class="cards" style="margin-top:8px"><thead><tr><th>Code</th><th>Meaning</th><th class="r">Count</th><th class="r">Share</th></tr></thead><tbody>
{{range .Codes}}<tr><td class="num c-head"><span class="dot" style="{{bg .Color}}"></span>{{.Code}}</td><td data-label="Meaning">{{.Meaning}}</td><td class="num r" data-label="Count">{{.Count}}</td><td class="num r" data-label="Share">{{.Share}}</td></tr>{{else}}<tr><td colspan="4" class="hint">No responses recorded.</td></tr>{{end}}
</tbody></table></section>
<section class="panel"><h2>Network errors</h2><table class="cards" style="margin-top:8px"><thead><tr><th>Error</th><th class="r">Count</th><th class="r">Of all</th></tr></thead><tbody>
{{range .Errors}}<tr><td class="c-head"><span class="mono">{{.Name}}</span>{{if .Hint}}<br><span class="hint">{{.Hint}}</span>{{end}}</td><td class="num r" data-label="Count">{{.Count}}</td><td class="num r" data-label="Of all">{{.Share}}</td></tr>{{else}}<tr><td colspan="3" class="hint">No network errors.</td></tr>{{end}}
</tbody></table>{{if .ResentNote}}<p class="cnote">{{.ResentNote}}</p>{{end}}</section>
</div>{{end}}

<section class="panel"><h2>Setup</h2><p class="hint" style="margin-bottom:12px">Compare runs only when these match. brench never records host names, user names or IPs; header values and bodies are never written to reports.</p>
<dl>{{range .Setup}}<div><dt>{{.K}}</dt><dd>{{.V}}</dd></div>{{end}}</dl>
{{if .Agents}}<h2 style="margin-top:18px">Agents</h2><p class="hint">Each agent ran its share of the load; brench CPU is how busy that agent's own brench was (above {{cpuwarn}}% it may have been the bottleneck). Agents are named by number, never by host.</p>
<div class="tscroll" style="overflow-x:auto"><table class="cards" style="margin-top:8px"><thead><tr><th>Agent</th><th>Status</th><th>Share</th><th class="r">Requests</th><th class="r">Clock offset</th><th class="r">RTT</th><th class="r">brench CPU</th></tr></thead><tbody>
{{range .Agents}}<tr><td class="c-head">{{.Label}}</td><td data-label="Status"{{if .Failed}} style="color:var(--fail)"{{end}}>{{.Status}}{{if .Error}}<br><span class="hint">{{.Error}}</span>{{end}}</td><td class="mono" data-label="Share">{{.Share}}</td><td class="num r" data-label="Requests">{{.Requests}}</td><td class="num r" data-label="Clock offset">{{.Offset}}</td><td class="num r" data-label="RTT">{{.RTT}}</td><td class="num r" data-label="brench CPU"{{if .CPUHot}} style="color:var(--warn);font-weight:600"{{end}}>{{.CPU}}</td></tr>{{end}}
</tbody></table></div>{{end}}</section>

<footer><span>Generated by brench · {{.Generated}}</span><span>Self-contained: this file makes no network requests.</span></footer>
</main></body></html>`

// reportTail builds the slowest-1%-against-typical bars; nil when the run
// has no tail reading worth showing (insights.TailBreakdown).
func reportTail(tc *models.TailCause) *rvTail {
	_, parts, ok := insights.TailBreakdown(tc)
	if !ok {
		return nil
	}
	colors := map[string]string{"ttfb": "var(--accent)", "queue": "var(--warn)", "connect": "var(--p50)", "transfer": "var(--p99)", "other": "var(--muted)"}
	scale := tc.Tail.LatencyMs
	t := &rvTail{Line: "Slowest 1%: " + insights.TailLine(tc) + "."}
	row := func(name string, total float64, val func(insights.TailDelta) float64) rvTailRow {
		r := rvTailRow{Name: name, Total: rptLatU(total)}
		used := 0.0
		for _, p := range parts {
			f := val(p) / scale
			used += f
			r.Segs = append(r.Segs, rvTailSeg{Name: p.Short, Color: colors[p.Key], Flex: f})
		}
		r.Rest = math.Max(0, 1-used)
		return r
	}
	t.Rows = []rvTailRow{
		row("Typical", tc.Typical.LatencyMs, func(p insights.TailDelta) float64 { return p.Typical }),
		row("Slowest 1%", tc.Tail.LatencyMs, func(p insights.TailDelta) float64 { return p.Tail }),
	}
	for _, p := range parts {
		if p.Tail > 0 || p.Typical > 0 {
			t.Keys = append(t.Keys, rvTailSeg{Name: p.Short, Color: colors[p.Key]})
		}
	}
	return t
}

// successValue is the success rate, or "n/a" for a run that made no request
// (0 of 0 did not "0% succeed").
func successValue(total int64, rate float64) string {
	if total == 0 {
		return "n/a"
	}
	return rptFmtPct(rate)
}

// rptCount is a -n run's count with its noun ("500 requests", or
// iterations in a sequence scenario), or "" for a run of a set length.
func rptCount(fr models.FinalResult) string {
	n := fr.Test.Config.Requests
	if n <= 0 {
		return ""
	}
	noun := insights.SlotNoun(fr)
	if n == 1 {
		noun = strings.TrimSuffix(noun, "s")
	}
	return rptFmtInt(n) + " " + noun
}
