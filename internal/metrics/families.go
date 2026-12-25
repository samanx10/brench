package metrics

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/samanx10/brench/internal/loadtest"
)

// Kind is a metric family's type.
type Kind int

const (
	Counter Kind = iota
	Gauge
	HistogramKind
)

// Label is one name="value" pair.
type Label struct{ Name, Value string }

// Point is one series of a family: a value, or a histogram.
type Point struct {
	Labels []Label
	Value  float64
	Hist   *HistPoint
}

// HistPoint is a cumulative histogram: Counts[i] values are at most
// Bounds[i] seconds; Count is the +Inf bucket.
type HistPoint struct {
	Bounds []float64
	Counts []int64
	Count  int64
	Sum    float64 // seconds
}

// Family is one metric: name, help text, type and its series.
type Family struct {
	Name   string
	Help   string
	Unit   string // OTLP unit: "s", "1", "{request}"
	Kind   Kind
	Points []Point
}

// DefaultBuckets are the histogram bounds in seconds: 0.5 ms to 30 s.
var DefaultBuckets = []float64{0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30}

// Options shape what a Collector publishes.
type Options struct {
	// Run is the run label (the config's name); "" leaves it out.
	Run string
	// Protocol is http, ws or grpc.
	Protocol string
	// Labels are extra constant labels (--metrics-label), sorted by name.
	Labels []Label
	// Buckets are the histogram bounds in seconds (DefaultBuckets if nil).
	Buckets []float64
	// Version is the brench version for brench_run_info.
	Version string
}

// Collector turns snapshots from a source into metric families. Counters
// are kept monotonic across snapshots (a distributed run whose failed agent
// drops out of the final merge, for example, never makes a counter go
// down, which Prometheus would read as a reset). Safe for concurrent use.
type Collector struct {
	src  func() Snapshot
	opts Options
	base []Label

	mu   sync.Mutex
	last map[string]float64
	// frozen, once set, is returned instead of calling src: the final
	// snapshot of a finished run.
	frozen *Snapshot
}

// NewCollector returns a Collector reading src.
func NewCollector(src func() Snapshot, opts Options) *Collector {
	if len(opts.Buckets) == 0 {
		opts.Buckets = DefaultBuckets
	}
	c := &Collector{src: src, opts: opts, last: map[string]float64{}}
	if opts.Run != "" {
		c.base = append(c.base, Label{"run", opts.Run})
	}
	if opts.Protocol != "" {
		c.base = append(c.base, Label{"protocol", opts.Protocol})
	}
	c.base = append(c.base, opts.Labels...)
	return c
}

// Freeze makes every later Collect publish s (the run's final snapshot).
func (c *Collector) Freeze(s Snapshot) {
	c.mu.Lock()
	c.frozen = &s
	c.mu.Unlock()
}

// Snapshot returns the current snapshot (the frozen one once frozen).
func (c *Collector) Snapshot() Snapshot {
	c.mu.Lock()
	f := c.frozen
	c.mu.Unlock()
	if f != nil {
		return *f
	}
	return c.src()
}

// Collect builds the families for the current snapshot.
func (c *Collector) Collect() ([]Family, time.Time) {
	s := c.Snapshot()
	fams := c.build(s)
	c.mu.Lock()
	c.guard(fams)
	c.mu.Unlock()
	return fams, s.Time
}

// guard keeps counters and histogram buckets from going down. The caller
// holds c.mu.
func (c *Collector) guard(fams []Family) {
	for fi := range fams {
		f := &fams[fi]
		if f.Kind == Gauge {
			continue
		}
		for pi := range f.Points {
			p := &f.Points[pi]
			key := seriesKey(f.Name, p.Labels)
			if p.Hist == nil {
				if prev, ok := c.last[key]; ok && p.Value < prev {
					p.Value = prev
				}
				c.last[key] = p.Value
				continue
			}
			h := p.Hist
			var run int64
			for i := range h.Counts {
				k := key + "\x00" + strconv.Itoa(i)
				if prev, ok := c.last[k]; ok && float64(h.Counts[i]) < prev {
					h.Counts[i] = int64(prev)
				}
				run = max(run, h.Counts[i])
				h.Counts[i] = run // keep buckets cumulative after the clamp
				c.last[k] = float64(h.Counts[i])
			}
			kc, ks := key+"\x00count", key+"\x00sum"
			if prev, ok := c.last[kc]; ok && float64(h.Count) < prev {
				h.Count, h.Sum = int64(prev), c.last[ks]
			}
			h.Count = max(h.Count, run)
			c.last[kc], c.last[ks] = float64(h.Count), h.Sum
		}
	}
}

func seriesKey(name string, ls []Label) string {
	var b strings.Builder
	b.WriteString(name)
	for _, l := range ls {
		b.WriteByte(0)
		b.WriteString(l.Name)
		b.WriteByte('=')
		b.WriteString(l.Value)
	}
	return b.String()
}

// with returns the base labels plus extra.
func (c *Collector) with(extra ...Label) []Label {
	out := make([]Label, 0, len(c.base)+len(extra))
	out = append(out, c.base...)
	return append(out, extra...)
}

// phases is every value brench_run_phase can take.
var phases = []string{"connecting", "starting", "warmup", "measure", "done"}

func (c *Collector) build(s Snapshot) []Family {
	var fams []Family
	add := func(name, help, unit string, kind Kind, pts ...Point) {
		if len(pts) == 0 {
			return
		}
		fams = append(fams, Family{Name: name, Help: help, Unit: unit, Kind: kind, Points: pts})
	}
	val := func(v float64, extra ...Label) Point { return Point{Labels: c.with(extra...), Value: v} }

	info := []Label{{"executor", s.Executor}}
	if c.opts.Version != "" {
		info = append(info, Label{"version", c.opts.Version})
	}
	add("brench_run_info", "Constant 1, labelled with how the run generates load.", "1", Gauge, val(1, info...))
	var ph []Point
	for _, p := range phases {
		v := 0.0
		if p == s.Phase {
			v = 1
		}
		ph = append(ph, val(v, Label{"phase", p}))
	}
	add("brench_run_phase", "1 for the phase the run is in now (warmup is never measured).", "1", Gauge, ph...)
	add("brench_run_elapsed_seconds", "Measured time so far, warmup excluded.", "s", Gauge, val(s.Elapsed))
	if s.Done && !s.Time.IsZero() {
		add("brench_run_end_timestamp_seconds", "When the run ended, in Unix seconds.", "s", Gauge, val(float64(s.Time.UnixMilli())/1e3))
	}

	add("brench_requests_total", "Measured requests (HTTP requests, WebSocket messages or gRPC calls) by outcome.", "{request}", Counter,
		val(float64(s.OK), Label{"outcome", "ok"}), val(float64(s.Failed), Label{"outcome", "failed"}))
	if len(s.StatusCodes) > 0 {
		cls := map[string]int64{}
		for code, n := range s.StatusCodes {
			cls[statusClass(code)] += n
		}
		var pts []Point
		for _, k := range sortedKeys(cls) {
			pts = append(pts, val(float64(cls[k]), Label{"status_class", k}))
		}
		add("brench_responses_total", "Measured responses by HTTP status class.", "{response}", Counter, pts...)
	}
	if len(s.Errors) > 0 {
		var pts []Point
		for _, k := range sortedKeys(s.Errors) {
			pts = append(pts, val(float64(s.Errors[k]), Label{"kind", k}))
		}
		add("brench_errors_total", "Failed requests by error kind.", "{request}", Counter, pts...)
	}
	add("brench_in_flight", "Requests on the wire right now.", "{request}", Gauge, val(float64(s.InFlight)))
	if s.HasWorkers {
		add("brench_workers", "Active workers (senders) right now.", "1", Gauge, val(float64(s.ActiveWorkers)))
	}
	if s.ConstantRate {
		add("brench_target_rate", "Arrival rate the schedule asks for right now, per second (constant-rate runs).", "{request}/s", Gauge, val(s.TargetRPS))
		if s.HasScheduled {
			add("brench_scheduled_total", "Requests due in the measured window so far (constant-rate runs); compare its rate with brench_requests_total.", "{request}", Counter, val(float64(s.Scheduled)))
		}
		add("brench_backlog", "Requests that are due but not yet sent: every sender was busy (coordinated-omission signal).", "{request}", Gauge, val(float64(s.Backlog)))
		add("brench_dropped_total", "Due requests that were never sent before the run ended; known when the run finishes.", "{request}", Counter, val(float64(s.Dropped)))
	}
	if w := s.Window; w != nil {
		add("brench_window_rate", "Requests per second in the newest published 1 s window (by intended send time).", "{request}/s", Gauge, val(w.RPS))
		add("brench_window_latency_seconds", "Corrected latency quantiles of the newest published 1 s window.", "s", Gauge,
			val(w.P50Ms/1e3, Label{"quantile", "0.5"}), val(w.P95Ms/1e3, Label{"quantile", "0.95"}), val(w.P99Ms/1e3, Label{"quantile", "0.99"}))
	}

	if s.Latency != nil {
		add("brench_latency_seconds", "Corrected latency: from the intended send time to the end of the response (what users waited).", "s", HistogramKind,
			Point{Labels: c.with(), Hist: c.hist(s.Latency)})
	}
	if s.Service != nil {
		add("brench_service_time_seconds", "Service time: from the actual send to the end of the response (what the target took).", "s", HistogramKind,
			Point{Labels: c.with(), Hist: c.hist(s.Service)})
	}
	add("brench_latency_quantile_seconds", "Corrected latency quantiles over every measured request so far (exact, from the HDR histogram).", "s", Gauge,
		c.quantilePoints(quantileValues(s.Latency, s.LatencyStats))...)
	add("brench_service_time_quantile_seconds", "Service-time quantiles over every measured request so far.", "s", Gauge,
		c.quantilePoints(quantileValues(s.Service, s.ServiceStats))...)

	if st := s.Stream; st != nil {
		add("brench_streams_total", "Measured gRPC streams.", "{stream}", Counter, val(float64(st.Streams)))
		add("brench_stream_messages_total", "Messages received on measured gRPC streams.", "{message}", Counter, val(float64(st.Messages)))
		add("brench_stream_first_message_quantile_seconds", "Time to the first message of a server stream.", "s", Gauge, c.quantilePoints(quantileValues(nil, st.FirstMessage))...)
		add("brench_stream_gap_quantile_seconds", "Gap between messages of a server stream.", "s", Gauge, c.quantilePoints(quantileValues(nil, st.Gap))...)
		add("brench_stream_after_close_quantile_seconds", "Client stream: half-close to the reply.", "s", Gauge, c.quantilePoints(quantileValues(nil, st.AfterClose))...)
	}

	if len(s.Steps) > 0 {
		var req, skip, q []Point
		for _, st := range s.Steps {
			sl := Label{"step", st.Name}
			req = append(req, val(float64(st.OK), sl, Label{"outcome", "ok"}), val(float64(st.Failed), sl, Label{"outcome", "failed"}))
			skip = append(skip, val(float64(st.Skipped), sl))
			for i, v := range quantileValues(st.Latency, st.Stats) {
				q = append(q, val(v, sl, Label{"quantile", qLabel(quantiles[i])}))
			}
		}
		add("brench_step_requests_total", "Measured requests of each scenario step by outcome.", "{request}", Counter, req...)
		add("brench_step_skipped_total", "Weighted picks of a step deferred because a value it uses was not set yet.", "{request}", Counter, skip...)
		add("brench_step_latency_quantile_seconds", "Corrected latency quantiles of each scenario step.", "s", Gauge, q...)
	}

	if len(s.Checks) > 0 {
		var pts []Point
		for _, ck := range s.Checks {
			ls := []Label{}
			if ck.Step != "" {
				ls = append(ls, Label{"step", ck.Step})
			}
			ls = append(ls, Label{"check", ck.Name})
			pts = append(pts, val(float64(ck.Passes), append(ls, Label{"outcome", "pass"})...),
				val(float64(ck.Fails), append(ls[:len(ls):len(ls)], Label{"outcome", "fail"})...))
		}
		add("brench_checks_total", "Response checks evaluated in the measured window, by step, check and outcome (a failed check is not a failed request).", "{check}", Counter, pts...)
	}
	if len(s.Data) > 0 {
		var rows, used, out []Point
		for _, d := range s.Data {
			ls := []Label{{"source", d.Source}}
			if d.Step != "" {
				ls = append(ls, Label{"step", d.Step})
			}
			rows = append(rows, val(float64(d.Rows), ls...))
			used = append(used, val(float64(d.Used), ls...))
			x := 0.0
			if d.Exhausted {
				x = 1
			}
			out = append(out, val(x, ls...))
		}
		add("brench_data_rows", "Rows in each test-data source.", "{row}", Gauge, rows...)
		add("brench_data_rows_used_total", "Rows taken from each test-data source so far (sequential and unique; warmup included).", "{row}", Counter, used...)
		add("brench_data_exhausted", "1 once a unique or stop-at-end test-data source ran out (the run then ends).", "1", Gauge, out...)
	}

	if len(s.Agents) > 0 {
		var up, req, inf []Point
		for _, a := range s.Agents {
			al := Label{"agent", a.Label}
			u := 0.0
			if a.Up {
				u = 1
			}
			up = append(up, val(u, al))
			req = append(req, val(float64(a.Requests), al))
			inf = append(inf, val(float64(a.InFlight), al))
		}
		add("brench_agent_up", "1 while a distributed agent is connected and has not failed.", "1", Gauge, up...)
		add("brench_agent_requests_total", "Measured requests of each distributed agent.", "{request}", Counter, req...)
		add("brench_agent_in_flight", "Requests on the wire at each distributed agent.", "{request}", Gauge, inf...)
	}
	return fams
}

func (c *Collector) quantilePoints(vs []float64) []Point {
	var out []Point
	for i, v := range vs {
		out = append(out, Point{Labels: c.with(Label{"quantile", qLabel(quantiles[i])}), Value: v})
	}
	return out
}

func qLabel(q float64) string { return strconv.FormatFloat(q, 'g', -1, 64) }

func (c *Collector) hist(h *loadtest.Histogram) *HistPoint {
	ns := make([]int64, len(c.opts.Buckets))
	for i, b := range c.opts.Buckets {
		ns[i] = int64(b * 1e9)
	}
	return &HistPoint{Bounds: c.opts.Buckets, Counts: h.CumulativeCounts(ns), Count: h.Count(), Sum: h.Sum().Seconds()}
}

var labelName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// reservedLabels are set by brench itself.
var reservedLabels = map[string]bool{"run": true, "protocol": true, "outcome": true, "status_class": true, "kind": true,
	"quantile": true, "le": true, "step": true, "agent": true, "phase": true, "executor": true, "version": true,
	"job": true, "instance": true}

// ParseLabels parses --metrics-label key=value flags.
func ParseLabels(kvs []string) ([]Label, error) {
	seen := map[string]bool{}
	var out []Label
	for _, kv := range kvs {
		k, v, ok := strings.Cut(kv, "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			return nil, fmt.Errorf("--metrics-label wants key=value, got %q", kv)
		}
		if !labelName.MatchString(k) || strings.HasPrefix(k, "__") {
			return nil, fmt.Errorf("--metrics-label %q: a label name is letters, digits and _ and does not start with a digit or __", k)
		}
		if reservedLabels[k] {
			return nil, fmt.Errorf("--metrics-label %q: brench sets that label itself; pick another name", k)
		}
		if seen[k] {
			return nil, fmt.Errorf("--metrics-label %q given twice", k)
		}
		seen[k] = true
		out = append(out, Label{k, v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// ParseBuckets parses --metrics-buckets: comma-separated durations
// ("1ms,5ms,25ms,100ms,1s") or plain seconds, strictly increasing.
func ParseBuckets(s string) ([]float64, error) {
	var out []float64
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		var sec float64
		if f, err := strconv.ParseFloat(part, 64); err == nil {
			sec = f
		} else if d, err := time.ParseDuration(part); err == nil {
			sec = d.Seconds()
		} else {
			return nil, fmt.Errorf("--metrics-buckets: %q is not a duration (want for example 1ms,10ms,100ms,1s)", part)
		}
		if sec <= 0 {
			return nil, fmt.Errorf("--metrics-buckets: %q must be above zero", part)
		}
		if len(out) > 0 && sec <= out[len(out)-1] {
			return nil, fmt.Errorf("--metrics-buckets must increase: %q is not above the bound before it", part)
		}
		out = append(out, sec)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("--metrics-buckets needs at least one bound, for example 1ms,10ms,100ms,1s")
	}
	if len(out) > 60 {
		return nil, fmt.Errorf("--metrics-buckets: %d bounds is too many (at most 60)", len(out))
	}
	return out, nil
}
