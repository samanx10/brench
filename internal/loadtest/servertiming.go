package loadtest

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// Server-Timing harvest (W3C Server Timing). A target that sends
//
//	Server-Timing: db;dur=53.2, cache;desc=miss, app;dur=12
//
// tells brench how it spent its own time. Every metric name gets an HDR
// histogram of its dur values and counts of its desc values, so the report
// can say "db is 61% of the server's time". It costs nothing when the
// header is absent (one map lookup per response) and is bounded when it is
// present: at most stMaxBytes of the header and stMaxEntries entries per
// response, stMaxNames names per run.

const (
	stMaxBytes   = 2048 // header bytes read per response
	stMaxEntries = 16   // entries read per response
	stMaxNames   = 16   // metric names kept per run
	stMaxDescs   = 8    // desc values counted per metric
	stMaxName    = 64   // longest metric name kept
	stMaxDesc    = 32   // longest desc value kept as itself
	stTotalName  = "total"
	stOtherDesc  = "other"
)

// stEntry is one parsed entry; name and desc point into the header value.
type stEntry struct {
	name   string
	desc   string
	dur    float64 // ms
	hasDur bool
}

// parseServerTiming appends the entries of the header values to out (up to
// stMaxEntries), without allocating beyond out's capacity.
func parseServerTiming(values []string, out []stEntry) []stEntry {
	budget := stMaxBytes
	for _, v := range values {
		if budget <= 0 || len(out) >= stMaxEntries {
			break
		}
		budget -= len(v)
		if budget < 0 {
			// Cut at the last whole entry: a cut one could read as a
			// wrong value (dur=1 out of dur=12).
			v = v[:len(v)+budget]
			if i := strings.LastIndexByte(v, ','); i >= 0 {
				v = v[:i]
			} else {
				v = ""
			}
		}
		for v != "" && len(out) < stMaxEntries {
			var metric string
			metric, v = cutMetric(v)
			if e, ok := parseSTMetric(metric); ok {
				out = append(out, e)
			}
		}
	}
	return out
}

// cutMetric splits off the first metric at a comma outside quotes.
func cutMetric(v string) (metric, rest string) {
	quoted := false
	for i := 0; i < len(v); i++ {
		switch v[i] {
		case '"':
			quoted = !quoted
		case '\\':
			if quoted {
				i++
			}
		case ',':
			if !quoted {
				return v[:i], v[i+1:]
			}
		}
	}
	return v, ""
}

func parseSTMetric(m string) (stEntry, bool) {
	var e stEntry
	name, params, _ := strings.Cut(m, ";")
	name = strings.TrimSpace(name)
	if name == "" || len(name) > stMaxName || !isToken(name) {
		return e, false
	}
	e.name = name
	for params != "" {
		var p string
		p, params = cutParam(params)
		k, val, ok := strings.Cut(p, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		val = strings.TrimSpace(val)
		if len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"' {
			val = val[1 : len(val)-1]
		}
		switch {
		case strings.EqualFold(k, "dur") && !e.hasDur:
			d, err := strconv.ParseFloat(val, 64)
			if err == nil && d >= 0 && !math.IsInf(d, 0) && !math.IsNaN(d) {
				e.dur, e.hasDur = d, true
			}
		case strings.EqualFold(k, "desc") && e.desc == "":
			e.desc = val
		}
	}
	return e, true
}

// cutParam splits off the first parameter at a semicolon outside quotes.
func cutParam(v string) (param, rest string) {
	quoted := false
	for i := 0; i < len(v); i++ {
		switch v[i] {
		case '"':
			quoted = !quoted
		case '\\':
			if quoted {
				i++
			}
		case ';':
			if !quoted {
				return v[:i], v[i+1:]
			}
		}
	}
	return v, ""
}

// isToken reports whether s is an HTTP token (RFC 9110).
func isToken(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0:
		default:
			return false
		}
	}
	return true
}

// safeDesc is how a desc value is counted: as itself when short and free
// of what could name a host, an address or a path; else "other".
func safeDesc(d string) string {
	if d == "" {
		return ""
	}
	if len(d) > stMaxDesc || !isToken(d) || strings.ContainsAny(d, ".:/@") {
		return stOtherDesc
	}
	return d
}

// stMetricAcc is one metric name in a serverTimingAcc.
type stMetricAcc struct {
	name  string
	count int64
	dur   Histogram
	desc  map[string]int64
}

// serverTimingAcc aggregates Server-Timing entries (one per shard).
type serverTimingAcc struct {
	responses int64
	sum       Histogram // per response: the sum of its dur values (total excluded)
	total     Histogram // per response: its total metric, when it sent one
	idx       map[string]int
	metrics   []*stMetricAcc
	dropped   int64
}

func newServerTimingAcc() *serverTimingAcc {
	return &serverTimingAcc{idx: make(map[string]int)}
}

func msDuration(ms float64) time.Duration {
	return time.Duration(math.Min(ms, 1e9) * 1e6)
}

func (a *serverTimingAcc) metric(name string) *stMetricAcc {
	if i, ok := a.idx[name]; ok {
		return a.metrics[i]
	}
	if len(a.metrics) >= stMaxNames {
		return nil
	}
	name = strings.Clone(name) // do not keep the whole header alive
	a.idx[name] = len(a.metrics)
	m := &stMetricAcc{name: name}
	a.metrics = append(a.metrics, m)
	return m
}

func (a *serverTimingAcc) record(entries []stEntry) {
	a.responses++
	var sum float64
	sawDur := false
	for i := range entries {
		e := &entries[i]
		m := a.metric(e.name)
		if m == nil {
			a.dropped++
			continue
		}
		m.count++
		if e.hasDur {
			m.dur.Record(msDuration(e.dur))
			if e.name == stTotalName {
				a.total.Record(msDuration(e.dur))
			} else {
				sum += e.dur
				sawDur = true
			}
		}
		if d := safeDesc(e.desc); d != "" {
			if m.desc == nil {
				m.desc = make(map[string]int64)
			}
			if _, ok := m.desc[d]; !ok && len(m.desc) >= stMaxDescs {
				d = stOtherDesc
			}
			if _, ok := m.desc[d]; !ok {
				d = strings.Clone(d)
			}
			m.desc[d]++
		}
	}
	if sawDur {
		a.sum.Record(msDuration(sum))
	}
}

func (a *serverTimingAcc) merge(o *serverTimingAcc) {
	a.responses += o.responses
	a.sum.Merge(&o.sum)
	a.total.Merge(&o.total)
	a.dropped += o.dropped
	for _, om := range o.metrics {
		m := a.metric(om.name)
		if m == nil {
			a.dropped += om.count
			continue
		}
		m.count += om.count
		m.dur.Merge(&om.dur)
		for k, v := range om.desc {
			if m.desc == nil {
				m.desc = make(map[string]int64)
			}
			if _, ok := m.desc[k]; !ok && len(m.desc) >= stMaxDescs {
				k = stOtherDesc
			}
			m.desc[k] += v
		}
	}
}

// report builds the result's ServerTiming; nil when nothing was seen.
func (a *serverTimingAcc) report() *models.ServerTimingReport {
	if a == nil || a.responses == 0 {
		return nil
	}
	r := &models.ServerTimingReport{Responses: a.responses, Dropped: a.dropped}
	tot := &a.sum
	r.TotalFrom = "sum"
	if a.total.count > 0 {
		tot, r.TotalFrom = &a.total, stTotalName
	}
	r.Total = tot.Stats()
	totSum, totP99 := tot.sumNs, tot.Stats().P99
	for _, m := range a.metrics {
		sm := models.ServerTimingMetric{Name: m.name, Count: m.count, Dur: m.dur.Stats()}
		if totSum > 0 {
			sm.SharePct = roundTo(m.dur.sumNs/totSum*100, 1)
		}
		if m.name != stTotalName && totP99 > 0 && m.dur.count > 0 {
			sm.P99SharePct = roundTo(sm.Dur.P99/totP99*100, 1)
		}
		if len(m.desc) > 0 {
			sm.Desc = m.desc
		}
		r.Metrics = append(r.Metrics, sm)
	}
	sort.SliceStable(r.Metrics, func(i, j int) bool {
		if r.Metrics[i].Name == stTotalName {
			return false
		}
		if r.Metrics[j].Name == stTotalName {
			return true
		}
		return r.Metrics[i].SharePct > r.Metrics[j].SharePct
	})
	return r
}

// PartialServerTiming is a serverTimingAcc in a form that merges exactly
// (distributed runs).
type PartialServerTiming struct {
	Responses int64                     `json:"responses"`
	Sum       EncodedHistogram          `json:"sum"`
	Total     EncodedHistogram          `json:"total"`
	Metrics   []PartialServerTimingName `json:"metrics,omitempty"`
	Dropped   int64                     `json:"dropped,omitempty"`
}

// PartialServerTimingName is one metric name of a PartialServerTiming.
type PartialServerTimingName struct {
	Name  string           `json:"name"`
	Count int64            `json:"count"`
	Dur   EncodedHistogram `json:"dur"`
	Desc  map[string]int64 `json:"desc,omitempty"`
}

func (a *serverTimingAcc) partial() *PartialServerTiming {
	if a == nil || a.responses == 0 {
		return nil
	}
	p := &PartialServerTiming{Responses: a.responses, Sum: a.sum.Encode(), Total: a.total.Encode(), Dropped: a.dropped}
	for _, m := range a.metrics {
		p.Metrics = append(p.Metrics, PartialServerTimingName{Name: m.name, Count: m.count, Dur: m.dur.Encode(), Desc: m.desc})
	}
	return p
}

// decodeServerTiming rebuilds an accumulator from a partial, checking it.
func decodeServerTiming(p *PartialServerTiming) (*serverTimingAcc, error) {
	a := newServerTimingAcc()
	a.responses, a.dropped = p.Responses, p.Dropped
	for _, h := range []struct {
		dst *Histogram
		src EncodedHistogram
	}{{&a.sum, p.Sum}, {&a.total, p.Total}} {
		d, err := DecodeHistogram(h.src)
		if err != nil {
			return nil, fmt.Errorf("server timing: %w", err)
		}
		h.dst.Merge(d)
	}
	for _, n := range p.Metrics {
		if n.Name == "" || len(n.Name) > stMaxName || !isToken(n.Name) {
			return nil, fmt.Errorf("server timing: bad metric name %q", n.Name)
		}
		d, err := DecodeHistogram(n.Dur)
		if err != nil {
			return nil, fmt.Errorf("server timing %s: %w", n.Name, err)
		}
		m := a.metric(n.Name)
		if m == nil {
			a.dropped += n.Count
			continue
		}
		m.count += n.Count
		m.dur.Merge(d)
		for k, v := range n.Desc {
			if m.desc == nil {
				m.desc = make(map[string]int64)
			}
			k = safeDesc(k)
			if k == "" || v < 0 {
				continue
			}
			if _, ok := m.desc[k]; !ok && len(m.desc) >= stMaxDescs {
				k = stOtherDesc
			}
			m.desc[k] += v
		}
	}
	return a, nil
}
