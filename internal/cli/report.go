package cli

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/samanx10/brench/internal/insights"
	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/protowords"
	share "github.com/samanx10/brench/internal/render"
	"github.com/samanx10/brench/internal/slo"
)

// ReportOptions controls the terminal report.
type ReportOptions struct {
	Color       bool
	Interrupted bool // the user pressed Ctrl-C; numbers cover a partial run
	// Width is the terminal's usable width. The report is laid out for 80
	// columns; any line wider than Width (every long line below 80, a long
	// footer or error text at any width) is re-wrapped on words (reflow)
	// instead of being cut at the edge by the terminal. 0: unknown, nothing
	// changes.
	Width int
	// History holds earlier runs (brench run --history) so the findings can
	// include the trend finding. nil: none.
	History []models.FinalResult
	// StoppedEarly names why brench stopped the run itself (every request
	// failed to connect at the start); "" when it did not.
	StoppedEarly string
}

const (
	reportIndent = "  "
	textWidth    = 74 // wrapped prose stays inside 80 columns with the indent
	barWidth     = 28
)

// RenderReport prints the final, human-readable report for one run. It reads
// only schema-v2 fields that are present: sections whose data is missing
// (schema-1 results, or fields an engine did not fill) are left out.
func RenderReport(w io.Writer, r models.FinalResult, o ReportOptions) {
	if o.Width > 0 {
		// Prose is wrapped at the terminal's width as it is written (so
		// reflow never has to guess where a sentence goes on); reflow then
		// fits the fixed-width tables and right-hand hints.
		var b strings.Builder
		renderReport(&b, r, o, min(textWidth, max(o.Width-len(reportIndent)-2, 36)))
		io.WriteString(w, reflow(b.String(), o.Width))
		return
	}
	renderReport(w, r, o, textWidth)
}

func renderReport(w io.Writer, r models.FinalResult, o ReportOptions, tw int) {
	s := style{on: o.Color}
	p := &printer{w: w, s: s, tw: tw, width: o.Width}

	p.header(r, o)
	p.summary(r, o)
	p.verdict(r)
	if r.Metrics.TotalRequests > 0 {
		p.latency(r)
		_, many := recordWords(wordsOf(r))
		p.histogram(r.Histogram, many)
		p.intervals(r.Intervals, wordsOf(r))
		p.segments(r)
		p.phases(r.Phases)
		p.serverTiming(r)
		p.stream(r.Stream)
		p.steps(r.Steps)
		p.notes(share.ExtractNotes(r.Steps, scenarioMode(r)))
		p.checks(r.Checks)
		p.notes(share.CheckNotes(r.Checks))
	}
	p.data(r.Data)
	p.responses(r)
	p.traces(r)
	p.omission(r)
	p.assertions(r.Assertions)
	p.slo(r.SLO)
	p.aborted(r.Aborted)
	p.baseline(r.Baseline)
	p.meaning(r, o.History)
	p.footer(r)
}

type printer struct {
	w  io.Writer
	s  style
	tw int // prose width (textWidth, less on a narrow terminal)
	// width is the terminal's width when known (0: laid out for 80
	// columns), for the rows that must fit as written.
	width int
}

func (p *printer) line(format string, args ...any) {
	fmt.Fprintf(p.w, reportIndent+format+"\n", args...)
}

func (p *printer) blank() { fmt.Fprintln(p.w) }

// section prints a heading with an optional dim explanation on the right.
func (p *printer) section(title, hint string) {
	p.blank()
	if hint == "" {
		p.line("%s", p.s.head(title))
		return
	}
	gap := p.tw - width(title) - width(hint)
	if gap < 2 {
		gap = 2
	}
	p.line("%s%s%s", p.s.head(title), strings.Repeat(" ", gap), p.s.dim(hint))
}

func (p *printer) prose(text string, color func(string) string) {
	for _, l := range wrapText(text, p.tw-2) {
		if color != nil {
			l = color(l)
		}
		p.line("  %s", l)
	}
}

func (p *printer) header(r models.FinalResult, o ReportOptions) {
	cfg := r.Test.Config
	p.blank()
	target := runLabel(r)
	if cfg.Name != "" && cfg.URL != "" {
		target = cfg.Name + "  " + p.s.dim(methodURL(cfg))
	}
	p.line("%s  %s", p.s.bold("brench"), target)
	pad := strings.Repeat(" ", len("brench")+2)
	for _, l := range joinWrapped(loadParts(r), " · ", p.tw-len(pad)) {
		p.line("%s%s", pad, p.s.dim(l))
	}
	if n := protocolNote(r); n != "" {
		for _, l := range joinWrapped(strings.Fields(n), " ", p.tw-len(pad)) {
			p.line("%s%s", pad, p.s.dim(l))
		}
	}
}

// joinWrapped joins parts with sep, starting a new line before a part that
// would make the line longer than n.
func joinWrapped(parts []string, sep string, n int) []string {
	var lines []string
	cur := ""
	for _, part := range parts {
		switch {
		case cur == "":
			cur = part
		case width(cur)+width(sep)+width(part) > n:
			lines = append(lines, cur)
			cur = part
		default:
			cur += sep + part
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

func loadParts(r models.FinalResult) []string {
	cfg := r.Test.Config
	rate := wordsOf(r).Rate
	if u := insights.RateUnit(r); u != "req/s" {
		rate = u // a sequence scenario's rate (and cap) counts iterations
	}
	var parts []string
	switch effectiveExecutor(cfg) {
	case models.ExecutorConstantRate:
		target := r.TargetRPS
		if target == 0 {
			target = float64(cfg.RequestsPerSecond)
		}
		if len(r.Segments) > 0 {
			// live controls: the rate moved; the target is the schedule's average
			parts = append(parts, fmt.Sprintf("rate changed live from %s, %s %s on average (open model)", fmtInt(int64(cfg.RequestsPerSecond)), fmtInt(int64(target)), rate))
		} else if len(cfg.Stages) > 0 {
			// the stages set the rate; the target is the schedule's average
			parts = append(parts, fmt.Sprintf("stages %s (open model), %s %s on average", stagesText(cfg.Stages), fmtInt(int64(target)), rate))
		} else if cfg.RampUpSeconds > 0 && cfg.RequestsPerSecond > 0 && int64(target) != int64(cfg.RequestsPerSecond) {
			// "fixed rate 66 req/s" read as the rate asked for; it was 100 after a ramp
			parts = append(parts, fmt.Sprintf("fixed rate %s %s after a %ds ramp, %s %s on average (open model)", fmtInt(int64(cfg.RequestsPerSecond)), rate, cfg.RampUpSeconds, fmtInt(int64(target)), rate))
		} else {
			parts = append(parts, fmt.Sprintf("fixed rate %s %s (open model)", fmtInt(int64(target)), rate))
		}
		if a := arrivalText(cfg); a != "" {
			parts = append(parts, a)
		}
		if cfg.MaxInFlight > 0 {
			parts = append(parts, fmt.Sprintf("max %s in flight", fmtInt(int64(cfg.MaxInFlight))))
		} else if cfg.Workers > 0 {
			parts = append(parts, fmt.Sprintf("max %s in flight", fmtInt(int64(cfg.Workers))))
		}
	default:
		if len(cfg.Stages) > 0 {
			parts = append(parts, fmt.Sprintf("up to %s in stages %s (closed loop)", countOf(cfg.Workers, "connection"), stagesText(cfg.Stages)))
			break
		}
		if len(r.Segments) > 0 {
			parts = append(parts, fmt.Sprintf("%s, changed live (closed loop)", countOf(cfg.Workers, "connection")))
		} else {
			parts = append(parts, fmt.Sprintf("%s (closed loop)", countOf(cfg.Workers, "connection")))
		}
		if cfg.RequestsPerSecond > 0 {
			parts = append(parts, fmt.Sprintf("throttled to %s %s", fmtInt(int64(cfg.RequestsPerSecond)), rate))
		}
	}
	if r.DurationSec > 0 {
		parts = append(parts, measuredText(r.DurationSec)+" measured")
	}
	warm := r.WarmupSec
	if warm == 0 {
		warm = float64(cfg.WarmupSeconds)
	}
	if warm > 0 {
		parts = append(parts, fmtSeconds(warm)+" warmup not counted")
	}
	return parts
}

func round2(v float64) float64 {
	f, _ := strconv.ParseFloat(fmt.Sprintf("%.2f", v), 64)
	return f
}

func (p *printer) summary(r models.FinalResult, o ReportOptions) {
	m := r.Metrics
	p.blank()
	label := func(l string) string { return padRight(l, 9) + " " } // "Round trips" is wider than the column

	status := r.Test.Status
	switch {
	case status == models.StatusFailed:
		msg := "failed"
		if r.Test.Error != "" {
			msg += ": " + r.Test.Error
		}
		status = p.s.red(msg)
	case r.Aborted != nil:
		status = p.s.red("stopped early by --abort-on-fail") + ": numbers cover the part that ran"
	case o.StoppedEarly != "":
		status = p.s.yellow("stopped early") + ": " + o.StoppedEarly
	case o.Interrupted:
		// yellow for the word only: long yellow text is faint on light terminals
		status = p.s.yellow("cancelled (Ctrl-C)") + ": numbers cover the part that ran"
	case status == models.StatusCancelled && stopControl(r) != "":
		status = p.s.yellow("stopped early ("+stopControl(r)+")") + ": numbers cover the part that ran"
	case status == models.StatusCancelled:
		status = p.s.yellow("cancelled")
	case status == "":
		status = "unknown"
	case resultFailed(r):
		status += "  " + p.s.dim("·") + "  " + p.s.red("result failed (exit code 1)")
	}
	p.line("%s%s", label("Result"), status)

	w := wordsOf(r)
	p.line("%s%s in %s  %s  %s %s", label(w.Title()), p.s.bold(fmtInt(m.TotalRequests)),
		measuredText(r.DurationSec), p.s.dim("·"), p.s.bold(fmtRate(r.Throughput)), w.Rate)

	if m.TotalRequests > 0 {
		failed := m.FailedRequests
		rate := fmtPct(r.SuccessRate)
		if failed > 0 {
			rate = p.s.red(rate)
		}
		extra := "no failures"
		if failed > 0 {
			extra = p.s.red(fmtInt(failed) + " failed")
		}
		if n := checksFailing(r); n > 0 {
			extra += "  " + p.s.dim("·") + "  " + p.s.red(fmt.Sprintf("%d of %d checks failing", n, len(r.Checks)))
		}
		p.line("%s%s  %s  %s", label("Success"), rate, p.s.dim("·"), extra)
	}

	dropped := m.DroppedIterations
	if r.Omission != nil && r.Omission.DroppedIterations > dropped {
		dropped = r.Omission.DroppedIterations
	}
	if dropped > 0 {
		p.line("%s%s  %s", label("Dropped"), p.s.yellow(fmtInt(dropped)),
			p.s.dim("scheduled "+slotNoun(r, w)+" not sent: max in flight was full"))
	}
}

// slotNoun names what one --rate slot sends, plural: the protocol's records
// ("requests", "messages"), or "iterations" in a sequence scenario, where
// every slot runs all the steps.
func slotNoun(r models.FinalResult, w protowords.Words) string {
	if n := insights.SlotNoun(r); n != "requests" {
		return n
	}
	return w.Many
}

// slotText rewrites the engine's "scheduled requests" in a sequence
// scenario, where each dropped slot was a whole iteration.
func slotText(r models.FinalResult, s string) string {
	if n := insights.SlotNoun(r); n != "requests" {
		s = strings.ReplaceAll(s, "scheduled requests", "scheduled "+n)
	}
	return s
}

// recordWords name one measured record in the latency rows: the protocol's
// words, except that WebSocket subscribe records are gaps between messages.
func recordWords(u protowords.Words) (one, many string) {
	if u.Gap {
		return "gap", "gaps"
	}
	return u.One, u.Many
}

func wordsOf(r models.FinalResult) protowords.Words {
	return protowords.Of(r.Test.Config, r.Environment, r.Stream)
}

// percentileHint explains a percentile, and warns when there are too few
// records (requests, messages, calls) for it to mean more than "the max".
func percentileHint(need int64, count int64, plain, many string) string {
	if count > 0 && count < need {
		return fmt.Sprintf("needs %s+ %s to differ from max", fmtInt(need), many)
	}
	return plain
}

func (p *printer) latency(r models.FinalResult) {
	lat := r.Latency
	count := lat.Count
	if count == 0 {
		count = r.Metrics.TotalRequests
	}
	w := wordsOf(r)
	one, many := recordWords(w)
	faster := "were faster"
	if w.Gap {
		faster = "were shorter"
	}
	hint := "service time: " + one + " sent to reply"
	if w.IsHTTP() {
		hint = "service time: request sent to response"
	}
	switch {
	case w.Gap:
		hint = "gap since the previous message"
	case r.Omission != nil && r.Omission.Corrected:
		hint = "from each " + one + "'s scheduled send time"
	case effectiveExecutor(r.Test.Config) == models.ExecutorConstantRate:
		hint = "per " + one // the engine did not say whether it corrected for queueing
	}
	p.section("Latency", hint)

	row := func(name, value, h string, emphasise bool) {
		v := padLeft(value, 10)
		if emphasise {
			v = p.s.bold(v)
		}
		p.line("  %s%s   %s", padRight(name, 8), v, p.s.dim(h))
	}
	row("p50", fmtMs(lat.P50), "half of "+many+" "+faster+" than this", false)
	row("p90", fmtMs(lat.P90), "9 in 10 "+faster, false)
	row("p95", fmtMs(lat.P95), "19 in 20 "+faster, false)
	row("p99", fmtMs(lat.P99), percentileHint(100, count, "99 in 100 "+faster+": the slow end people notice", many), true)
	if lat.P999 > 0 {
		row("p99.9", fmtMs(lat.P999), percentileHint(1000, count, "999 in 1,000 "+faster, many), false)
	} else {
		row("p99.9", "-", "not measured in this report", false)
	}
	slowest := "the single slowest " + one
	if w.Gap {
		slowest = "the longest gap"
	}
	row("max", fmtMs(lat.Max), slowest, false)
	mean := "averages hide the slow tail: trust the percentiles"
	if lat.StdDev > 0 {
		mean = "± " + fmtMs(lat.StdDev) + " · averages hide the slow tail"
	}
	row("mean", fmtMs(lat.Avg), mean, false)
	if st := r.ServiceTime; st != nil && st.P99 > 0 {
		row("service", fmtMs(st.P99), "p99 from actual send; the gap above is queueing", false)
	}
}

// histRow is one printed bar: requests with latency in (lo, hi].
type histRow struct {
	lo, hi float64
	count  int64
}

// compactHistogram trims empty edges and merges neighbouring buckets so at
// most maxRows bars remain. Buckets are log-spaced, so merged groups are too.
func compactHistogram(b []models.HistogramBucket, maxRows int) []histRow {
	first, last := -1, -1
	for i, x := range b {
		if x.Count > 0 {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 {
		return nil
	}
	lowerBound := func(i int) float64 {
		if i == 0 {
			return 0
		}
		return b[i-1].LeMs
	}
	n := last - first + 1
	groups := n
	if groups > maxRows {
		groups = maxRows
	}
	rows := make([]histRow, 0, groups)
	for g := 0; g < groups; g++ {
		lo := first + g*n/groups
		hi := first + (g+1)*n/groups - 1
		row := histRow{lo: lowerBound(lo), hi: b[hi].LeMs}
		for i := lo; i <= hi; i++ {
			row.count += b[i].Count
		}
		rows = append(rows, row)
	}
	return rows
}

func (p *printer) histogram(b []models.HistogramBucket, many string) {
	rows := compactHistogram(b, 10)
	if len(rows) == 0 {
		return
	}
	var total, peak int64
	for _, r := range rows {
		total += r.count
		if r.count > peak {
			peak = r.count
		}
	}
	p.section("Distribution", many+" that took up to each time")
	bw := barWidth
	if p.width > 0 {
		// a row is 26 columns around the bar plus the count: the bar
		// shrinks to fit a narrow terminal instead of wrapping each row
		bw = min(barWidth, max(6, p.width-26-len(fmtInt(peak))))
	}
	for _, r := range rows {
		n := int(float64(r.count) / float64(peak) * float64(bw))
		if n == 0 && r.count > 0 {
			n = 1
		}
		bar := strings.Repeat("█", n) + strings.Repeat(" ", bw-n)
		pct := float64(r.count) / float64(total) * 100
		p.line("  %s  %s %s  %s", padLeft("≤ "+fmtMs(r.hi), 11), p.s.cyan(bar), padLeft(fmt.Sprintf("%.1f%%", pct), 6),
			p.s.dim(fmtInt(r.count)))
	}
}

func (p *printer) intervals(iv []models.IntervalStat, w protowords.Words) {
	if len(iv) < 2 {
		return
	}
	const cols = 60
	rps := make([]float64, len(iv))
	p99 := make([]float64, len(iv))
	fails := make([]float64, len(iv))
	anyFail := false
	for i, x := range iv {
		rps[i] = x.RPS
		p99[i] = x.P99Ms
		fails[i] = float64(x.Failed)
		if x.Failed > 0 {
			anyFail = true
		}
	}
	hint := "one column per second"
	if len(iv) > cols {
		hint = fmt.Sprintf("%d seconds in %d columns", len(iv), cols)
	}
	p.section("Per second", hint)
	rpsS := shrink(rps, cols, meanOf)
	p99S := shrink(p99, cols, maxOf)
	p.line("  %s%s  %s", padRight(w.RateLabel(7), 8), p.s.cyan(sparkline(rpsS)),
		p.s.dim("min "+fmtRate(minOf(rps))+" · max "+fmtRate(maxOf(rps))))
	p.line("  %s%s  %s", padRight("p99", 8), p.s.cyan(sparkline(p99S)),
		p.s.dim("min "+fmtMs(minOf(p99))+" · max "+fmtMs(maxOf(p99))))
	if anyFail {
		p.line("  %s%s  %s", padRight("errors", 8), p.s.red(sparkline(shrink(fails, cols, maxOf))),
			p.s.dim("max "+fmtInt(int64(maxOf(fails)))+" in one second"))
	}
}

func (p *printer) phases(ph *models.PhaseStats) {
	if ph == nil || (ph.TTFB.Count == 0 && ph.TTFB.P50 == 0 && ph.NewConns == 0) {
		return
	}
	p.section("Where the time went", "p50 / p99, for requests that paid for the phase")
	row := func(name string, l models.LatencyStats, hint string) {
		if l.Count == 0 && l.P50 == 0 && l.P99 == 0 {
			return
		}
		cnt := ""
		if l.Count > 0 {
			cnt = "×" + fmtInt(l.Count)
		}
		p.line("  %s%s / %s  %s  %s", padRight(name, 10), padLeft(fmtMs(l.P50), 9), padRight(fmtMs(l.P99), 9),
			padLeft(cnt, 9), p.s.dim(hint))
	}
	row("DNS", ph.DNS, "host name lookup")
	row("Connect", ph.Connect, "TCP connection setup")
	row("TLS", ph.TLS, "HTTPS handshake")
	row("TTFB", ph.TTFB, "server work + network")
	row("Transfer", ph.Transfer, "reading the response body")
	p.line("  %s", p.s.dim(fmt.Sprintf("%s; %.1f%% of requests reused one", countOf(ph.NewConns, "new connection"), ph.ConnReusePct)))
	if line := insights.TailLine(ph.Tail); line != "" {
		// where the slowest 1% spent their extra time (insights tail-cause)
		for i, l := range wrapKeep(line, p.tw-14) {
			if i == 0 {
				p.line("  %s%s", padRight("Slowest 1%", 12), l)
			} else {
				p.line("  %s%s", padRight("", 12), l)
			}
		}
	}
}

// stream prints the gRPC streaming rows.
func (p *printer) stream(st *models.StreamStats) {
	if st == nil {
		return
	}
	p.section("Streams", "p50 / p99")
	p.line("  %s", p.s.dim(fmt.Sprintf("%s streams, %s messages, %s messages/s (%s)", fmtInt(st.Streams), fmtInt(st.Messages), fmtRate(st.MessagesPerSecond), streamMessagesWord(st.Kind))))
	row := func(name string, l *models.LatencyStats, hint string) {
		if l == nil {
			return
		}
		p.line("  %s%s / %s  %s  %s", padRight(name, 14), padLeft(fmtMs(l.P50), 9), padRight(fmtMs(l.P99), 9),
			padLeft("×"+fmtInt(l.Count), 9), p.s.dim(hint))
	}
	row("First message", st.FirstMessage, "intended start to the first message")
	row("Gap", st.Gap, "between messages of one stream")
	row("After close", st.AfterClose, "half-close to the server's reply")
}

// streamMessagesWord says what a stream's messages are.
func streamMessagesWord(kind string) string {
	switch kind {
	case models.GRPCServerStream:
		return "received"
	case models.GRPCClientStream:
		return "sent"
	}
	return "round trips"
}

func (p *printer) steps(steps []models.StepStats) {
	if len(steps) == 0 {
		return
	}
	p.section("Steps", "per scenario step")
	nameW := 4
	for _, st := range steps {
		if w := width(st.Name); w > nameW {
			nameW = w
		}
	}
	if nameW > 28 {
		nameW = 28
	}
	var skipped int64
	for _, st := range steps {
		skipped += st.Skipped
	}
	skipHead := ""
	if skipped > 0 {
		skipHead = " " + p.s.dim(padLeft("skipped", 8))
	}
	p.line("  %s %s %s %s %s%s", p.s.dim(padRight("step", nameW)), p.s.dim(padLeft("requests", 10)), p.s.dim(padLeft("failed", 8)),
		p.s.dim(padLeft("p50", 10)), p.s.dim(padLeft("p99", 10)), skipHead)
	for _, st := range steps {
		name := st.Name
		if width(name) > nameW {
			name = string([]rune(name)[:nameW-1]) + "…"
		}
		failed := padLeft(fmtInt(st.Failed), 8)
		if st.Failed > 0 {
			failed = p.s.red(failed)
		}
		skip := ""
		if skipped > 0 {
			skip = " " + padLeft(fmtInt(st.Skipped), 8)
		}
		p.line("  %s %s %s %s %s%s", padRight(name, nameW), padLeft(fmtInt(st.Requests), 10), failed,
			padLeft(fmtMs(st.Latency.P50), 10), padLeft(fmtMs(st.Latency.P99), 10), skip)
	}
	if skipped > 0 {
		p.line("  %s", p.s.dim(fmt.Sprintf("skipped: %s picks of a step before a value it uses was set for that user; a ready step ran instead (not failures)", fmtInt(skipped))))
	}
	if line := sessionRenewalsLine(steps); line != "" {
		p.line("  %s", p.s.dim(line))
	}
}

// sessionRenewalsLine says how often an MCP session expired mid-run, or "".
func sessionRenewalsLine(steps []models.StepStats) string {
	var n int64
	for _, st := range steps {
		n += st.SessionRenewals
	}
	if n == 0 {
		return ""
	}
	times := "times"
	if n == 1 {
		times = "time"
	}
	return fmt.Sprintf("MCP session renewed %s %s: a step got 404 for its Mcp-Session-Id (session expired), so that user ran its once steps again; the 404s count as failed", fmtInt(n), times)
}

func (p *printer) responses(r models.FinalResult) {
	codes := r.StatusCodes
	if len(codes) == 0 {
		codes = r.Metrics.StatusCodes
	}
	errs := r.Errors
	if len(errs) == 0 {
		errs = r.Metrics.Errors
	}
	if len(codes) == 0 && len(errs) == 0 {
		return
	}
	p.section("Responses", "status codes and errors")
	keys := make([]int, 0, len(codes))
	var total int64
	for k, v := range codes {
		keys = append(keys, k)
		total += v
	}
	// Real status codes in order, "no response" (code 0) last.
	sort.Slice(keys, func(i, j int) bool {
		if (keys[i] == 0) != (keys[j] == 0) {
			return keys[j] == 0
		}
		return keys[i] < keys[j]
	})
	for _, k := range keys {
		label := strconv.Itoa(k)
		hint := statusHint(k)
		if k == 0 {
			label = "none"
		}
		v := padLeft(fmtInt(codes[k]), 12)
		if k == 0 || k >= 400 {
			v = p.s.red(v)
		}
		pct := ""
		if total > 0 {
			pct = fmt.Sprintf("%.2f%%", float64(codes[k])/float64(total)*100)
		}
		p.line("  %s%s  %s  %s", padRight(label, 8), v, padLeft(pct, 7), p.s.dim(hint))
	}
	if len(errs) > 0 {
		type kv struct {
			k string
			v int64
		}
		list := make([]kv, 0, len(errs))
		for k, v := range errs {
			list = append(list, kv{k, v})
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].v != list[j].v {
				return list[i].v > list[j].v
			}
			return list[i].k < list[j].k
		})
		for _, e := range list {
			p.line("  %s%s  %s", padRight("error", 8), p.s.red(padLeft(fmtInt(e.v), 12)), e.k)
		}
	}
	if n := share.ResentNote(r); n != "" {
		p.notes([]string{n})
	}
}

// notes prints the count notes under a table (share.CheckNotes, ...),
// each wrapped under a "!" in yellow.
func (p *printer) notes(ns []string) {
	for _, n := range ns {
		for i, l := range wrapText(n, p.tw-6) {
			mark := "!"
			if i > 0 {
				mark = " "
			}
			p.line("    %s %s", p.s.yellow(mark), p.s.yellow(l))
		}
	}
}

// scenarioMode is the run's scenario mode, weighted when unset.
func scenarioMode(r models.FinalResult) string {
	if sc := r.Test.Config.Scenario; sc != nil && sc.Mode != "" {
		return sc.Mode
	}
	return models.ScenarioWeighted
}

func statusHint(code int) string {
	switch {
	case code == 0:
		return "no HTTP response (network error, see below)"
	case code < 300:
		return "success"
	case code < 400:
		return "redirect (counted as success)"
	case code == 429:
		return "rate limited by the server"
	case code < 500:
		return "client error"
	default:
		return "server error"
	}
}

func (p *printer) omission(r models.FinalResult) {
	om := r.Omission
	w := wordsOf(r)
	exec := effectiveExecutor(r.Test.Config)
	if om != nil && om.Executor != "" {
		exec = om.Executor
	}
	if r.Metrics.TotalRequests == 0 {
		return
	}
	switch {
	case om != nil && om.Corrected:
		p.section("Coordinated omission", "queueing the server caused")
		p.prose(w.Say(fmt.Sprintf("Service time p99 (send to response) = %s. Measured from when each request was due, people waited p99 = %s.",
			fmtMs(om.ServiceP99Ms), fmtMs(om.CorrectedP99Ms))), nil)
		if om.HiddenP99Ms > 0 {
			p.prose(w.Say(fmt.Sprintf("%s of that p99 was waiting in line behind slow requests.", fmtMs(om.HiddenP99Ms))), p.s.yellow)
		}
		var facts []string
		if om.LateStartsPct > 0 {
			facts = append(facts, fmt.Sprintf("%.1f%% of %s started late", om.LateStartsPct, w.Many))
		}
		if om.MaxQueueDelayMs > 0 {
			facts = append(facts, "longest wait to start "+fmtMs(om.MaxQueueDelayMs))
		}
		if om.DroppedIterations > 0 {
			facts = append(facts, fmtInt(om.DroppedIterations)+" dropped")
		}
		if len(facts) > 0 {
			p.prose(strings.Join(facts, " · "), p.s.dim)
		}
		if om.Verdict != "" {
			p.prose(w.Say(slotText(r, om.Verdict)), p.s.bold)
		}
	case exec == models.ExecutorClosed:
		p.section("Coordinated omission", "why these numbers can look too good")
		// one paragraph: the engine's verdict carries the p99 it is about;
		// without one (older results) the general explanation stands in
		switch {
		case om != nil && strings.HasPrefix(om.Verdict, "Closed-loop run: p99 ") && r.Latency.P99 > 0:
			// the engine names its own service-time quantile; say the p99
			// the Latency section printed, so one report has one p99
			p.prose(w.Say(fmt.Sprintf("Closed-loop run: p99 %s is service time only. When the target slowed down, the workers "+
				"sent less, so any queueing users would feel is hidden. Set a rate to measure from the intended send time.", fmtMs(r.Latency.P99))), nil)
		case om != nil && om.Verdict != "":
			p.prose(w.Say(om.Verdict), nil)
		default:
			p.prose(w.Say("This was a closed-loop run: each connection waited for its response before sending the next request. When the server slows down, brench slows down with it, so queueing never shows up in the latency above."), nil)
		}
		next := fmt.Sprintf("To see what users would wait, rerun at a fixed rate with --rate (%s per second)", w.Many)
		switch {
		case w.Gap:
		case r.Metrics.FailedRequests*10 >= r.Metrics.TotalRequests && r.Metrics.TotalRequests > 0:
			next = "Fix the failures first; then rerun at a fixed rate with --rate to see what users would wait"
		case r.Throughput > 0 && !tooFewForRate(r):
			// a concrete rate a beginner can paste, below what this run
			// reached; not when most of it failed (fix that first). --rate
			// counts iterations in a sequence scenario, so start from those.
			rt, unit := insights.RateThroughput(r), w.Rate
			if insights.RateUnit(r) != "req/s" {
				unit = insights.RateUnit(r)
			}
			next = fmt.Sprintf("To see what users would wait, rerun at a fixed rate: --rate %d (about 70%% of the %s %s reached)",
				insights.NiceRate(max(rt*0.7, 1)), fmtInt(int64(rt+0.5)), unit)
		}
		p.prose(next, p.s.bold)
	}
}

func (p *printer) assertions(a *models.AssertionResult) {
	if a == nil {
		return
	}
	p.blank()
	if a.Passed {
		p.line("%s  %s", p.s.head("Assertions"), p.s.green("✓ all passed"))
		return
	}
	p.line("%s  %s", p.s.head("Assertions"), p.s.red(fmt.Sprintf("✗ %d failed", len(a.Failures))))
	for _, f := range a.Failures {
		p.line("  %s %s", p.s.red("✗"), f)
	}
}

func (p *printer) slo(r *models.SLOResult) {
	if r == nil {
		return
	}
	p.blank()
	failed := 0
	for _, c := range r.Checks {
		if !c.Pass {
			failed++
		}
	}
	if r.Pass {
		p.line("%s  %s", p.s.head("SLO"), p.s.green(fmt.Sprintf("✓ all %d checks met", len(r.Checks))))
	} else {
		p.line("%s  %s", p.s.head("SLO"), p.s.red(fmt.Sprintf("✗ %d of %d checks missed", failed, len(r.Checks))))
	}
	for _, c := range r.Checks {
		mark := p.s.green("✓")
		if !c.Pass {
			mark = p.s.red("✗")
		}
		p.line("  %s %s", mark, slo.Describe(c))
	}
}

// aborted says why --abort-on-fail stopped the run.
func (p *printer) aborted(a *models.AbortInfo) {
	if a == nil {
		return
	}
	for i, l := range wrapText(a.Reason, p.tw-4) {
		if i == 0 {
			p.line("  %s %s", p.s.red("■"), l)
			continue
		}
		p.line("    %s", l)
	}
}

func (p *printer) footer(r models.FinalResult) {
	p.blank()
	var parts []string
	if e := r.Environment; e != nil {
		if e.BrenchVersion != "" {
			parts = append(parts, "brench "+e.BrenchVersion)
		}
		if e.GoVersion != "" {
			parts = append(parts, e.GoVersion)
		}
		if e.OS != "" {
			parts = append(parts, e.OS+"/"+e.Arch)
		}
		if e.CPUs > 0 {
			parts = append(parts, fmt.Sprintf("%d CPUs, GOMAXPROCS %d", e.CPUs, e.GOMAXPROCS))
		}
		if e.ClientCPUPct > 0 {
			parts = append(parts, "brench CPU "+cpuText(e.ClientCPUPct))
		}
		if e.Seed != nil {
			parts = append(parts, fmt.Sprintf("seed %d (--seed %d repeats the random picks)", *e.Seed, *e.Seed))
		}
	}
	if r.Test.ID != "" {
		parts = append(parts, "run "+r.Test.ID)
	}
	if len(parts) > 0 {
		p.line("%s", p.s.dim(strings.Join(parts, " · ")))
		p.blank()
	}
}

// quietLine is the one-line summary for --quiet, JUnit system-out and logs.
func quietLine(r models.FinalResult) string {
	status := quietStatus(r)
	if status == "" {
		status = "unknown"
	}
	if r.Aborted != nil {
		status = "aborted at " + fmtSeconds(r.Aborted.AtSeconds) + " by --abort-on-fail"
	}
	w := wordsOf(r)
	parts := []string{
		fmt.Sprintf("%s %s", runLabel(r), status),
		fmt.Sprintf("%s %s in %s", fmtInt(r.Metrics.TotalRequests), manyOrOne(r.Metrics.TotalRequests, w.One, w.Many), measuredText(r.DurationSec)),
		fmt.Sprintf("%s %s", fmtRate(r.Throughput), w.Rate),
		fmt.Sprintf("p50 %s", fmtMs(r.Latency.P50)),
		fmt.Sprintf("p99 %s", fmtMs(r.Latency.P99)),
	}
	if r.Latency.P999 > 0 {
		parts = append(parts, "p99.9 "+fmtMs(r.Latency.P999))
	}
	parts = append(parts, fmt.Sprintf("%s ok", fmtPct(r.SuccessRate)))
	if len(r.Checks) > 0 {
		parts = append(parts, fmt.Sprintf("checks %d/%d passed", len(r.Checks)-checksFailing(r), len(r.Checks)))
	}
	if r.Assertions != nil {
		if r.Assertions.Passed {
			parts = append(parts, "assertions passed")
		} else {
			parts = append(parts, fmt.Sprintf("assertions FAILED (%s)", strings.Join(r.Assertions.Failures, "; ")))
		}
	}
	if r.SLO != nil {
		if r.SLO.Pass {
			parts = append(parts, "SLO met")
		} else {
			parts = append(parts, fmt.Sprintf("SLO MISSED (%s)", strings.Join(sloMisses(r.SLO), "; ")))
		}
	}
	if v := failVerdict(r); v != "" {
		parts = append(parts, wordsOf(r).Say(v)) // "every message failed" for ws
	}
	return "brench: " + strings.Join(parts, ", ")
}

// sloMisses describes the checks that failed.
func sloMisses(r *models.SLOResult) []string {
	var out []string
	for _, c := range r.Checks {
		if !c.Pass {
			out = append(out, slo.Describe(c))
		}
	}
	return out
}

// cpuText writes a client CPU share: whole percents, "<1%" below one.
func cpuText(pct float64) string {
	if pct < 1 {
		return "<1%"
	}
	return fmt.Sprintf("%.0f%%", pct)
}

// stopControl names who stopped the run through the live controls ("q",
// "API"), or "" when nobody did.
func stopControl(r models.FinalResult) string {
	if n := len(r.Controls); n > 0 && r.Controls[n-1].Action == "stop" {
		if r.Controls[n-1].Source == "keys" {
			return "q"
		}
		return "API"
	}
	return ""
}

// segments prints the run split at its live load changes (brench run keys,
// the serve API): the whole-run numbers above mix loads.
func (p *printer) segments(r models.FinalResult) {
	if len(r.Segments) == 0 {
		return
	}
	p.section("Load changes", "each load on its own")
	n := changeCount(r.Controls)
	p.prose(fmt.Sprintf("The load was changed %d %s while the run was measured, so the numbers above mix loads. Below, each load on its own; the second a change happened in belongs to neither side.", n, plural(n, "time", "times")), nil)
	p.blank()
	p.line("  %s %s %s %s %s %s %s", padRight("seconds", 9), padRight("load", 13), padLeft("req/s", 9), padLeft("errors", 7), padLeft("p50", 9), padLeft("p95", 9), padLeft("p99", 9))
	for _, g := range r.Segments {
		span := fmt.Sprintf("%d-%d", g.FromSec, g.ToSec)
		if g.Windows == 0 {
			p.line("  %s %s %s", padRight(span, 9), padRight(g.Label, 13), p.s.dim("changed again within a second: not measured"))
			continue
		}
		p50, p95, p99 := "-", "-", "-"
		if g.Latency != nil {
			p50, p95, p99 = fmtMs(g.Latency.P50), fmtMs(g.Latency.P95), fmtMs(g.Latency.P99)
		}
		errs := fmtPct(g.ErrorRate)
		if g.Requests == 0 {
			errs = "-" // a paused load sent nothing: 0% would read as healthy
		}
		if g.Failed > 0 {
			errs = p.s.red(errs)
		}
		p.line("  %s %s %s %s %s %s %s", padRight(span, 9), padRight(g.Label, 13), padLeft(fmtRate(g.Throughput), 9), padLeft(errs, 7), padLeft(p50, 9), padLeft(p95, 9), padLeft(p99, 9))
		if g.Dropped > 0 {
			p.line("  %s %s", padRight("", 9), p.s.yellow(fmt.Sprintf("%s arrivals dropped: the senders could not keep up with this rate", fmtInt(g.Dropped))))
		}
	}
}

// changeCount is how many load changes (not stops) controls holds.
func changeCount(cs []models.ControlEvent) int {
	n := 0
	for _, c := range cs {
		if c.Action != "stop" {
			n++
		}
	}
	return n
}
