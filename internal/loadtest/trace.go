package loadtest

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// Trace context (TestConfig.Trace): every HTTP request and gRPC call
// carries a W3C traceparent header,
//
//	traceparent: 00-<32 hex trace id>-<16 hex parent id>-01
//
// with a fresh random trace id and span id per request and the sampled flag
// set, so a tracing backend that honours its caller's decision keeps the
// trace. The parent id is brench's own client span (never exported): the
// server's spans hang under it. The recorder keeps the slowest and some
// failed requests' ids (exemplars), so a report can link "the 900 ms
// request" to its trace.
//
// Cost per request: three draws from the runtime's per-thread random
// source and 24 bytes of hex into a buffer the sender owns. On the direct
// HTTP/1.1 path the prepared request bytes carry the header and the new id
// is written over the old one in place; other paths set the header value,
// which costs one small string.

// traceparentLen is the length of a version-00 traceparent value.
const traceparentLen = 55

// traceHeader is the canonical header name.
const traceHeader = "Traceparent"

// traceIDs are one request's trace and span ids.
type traceIDs struct {
	trace [16]byte
	span  [8]byte
}

// fresh draws new random ids. All-zero ids are invalid in W3C trace
// context, so a zero draw is replaced (practically never happens).
func (t *traceIDs) fresh() {
	a, b, c := rand.Uint64(), rand.Uint64(), rand.Uint64()
	if a|b == 0 {
		a = 1
	}
	if c == 0 {
		c = 1
	}
	putUint64(t.trace[:8], a)
	putUint64(t.trace[8:], b)
	putUint64(t.span[:], c)
}

func putUint64(b []byte, v uint64) {
	_ = b[7]
	b[0], b[1], b[2], b[3] = byte(v>>56), byte(v>>48), byte(v>>40), byte(v>>32)
	b[4], b[5], b[6], b[7] = byte(v>>24), byte(v>>16), byte(v>>8), byte(v)
}

// write formats the traceparent value into dst (traceparentLen bytes).
func (t *traceIDs) write(dst []byte) {
	_ = dst[traceparentLen-1]
	dst[0], dst[1], dst[2] = '0', '0', '-'
	hex.Encode(dst[3:35], t.trace[:])
	dst[35] = '-'
	hex.Encode(dst[36:52], t.span[:])
	dst[52], dst[53], dst[54] = '-', '0', '1'
}

// tracePlaceholder is what a prepared request carries before its first
// real id is written in.
var tracePlaceholder = "00-" + strings.Repeat("0", 32) + "-" + strings.Repeat("0", 16) + "-01"

// traceOffset is where the traceparent value starts in wire, a request as
// Request.Write formats it; -1 when it is not there.
func traceOffset(wire []byte) int {
	i := bytes.Index(wire, []byte("\r\n"+traceHeader+": "))
	if i < 0 {
		return -1
	}
	i += len("\r\n" + traceHeader + ": ")
	if i+traceparentLen > len(wire) {
		return -1
	}
	return i
}

// traceparentKey carries a gRPC call's traceparent to the session.
type traceparentKey struct{}

func withTraceparent(ctx context.Context, tp string) context.Context {
	return context.WithValue(ctx, traceparentKey{}, tp)
}

func traceparentFrom(ctx context.Context) (string, bool) {
	tp, ok := ctx.Value(traceparentKey{}).(string)
	return tp, ok
}

// protoTraceable reports whether a protocol run carries traceparent: gRPC
// calls do (as metadata), except bidi streams, whose round trips share one
// stream opened earlier; WebSocket messages have no headers.
func protoTraceable(pc protoClient) bool {
	g, ok := pc.(*grpcClient)
	return ok && g.kind != models.GRPCBidi
}

// maxTraceURL bounds TestConfig.TraceURL.
const maxTraceURL = 1024

// TraceIDPlaceholder is what TestConfig.TraceURL replaces with a trace id.
const TraceIDPlaceholder = "{trace_id}"

// validateTraceURL checks a --trace-url template ("" is fine: ids only).
func validateTraceURL(raw string) error {
	if raw == "" {
		return nil
	}
	if len(raw) > maxTraceURL {
		return fmt.Errorf("traceUrl is %d characters, over %d (--trace-url, traceUrl in a config file)", len(raw), maxTraceURL)
	}
	if !strings.Contains(raw, TraceIDPlaceholder) {
		return fmt.Errorf("traceUrl %q has no {trace_id}: write where the id goes, for example https://tempo.example/trace/{trace_id} (--trace-url, traceUrl in a config file)", raw)
	}
	u, err := url.Parse(strings.ReplaceAll(raw, TraceIDPlaceholder, "0"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("traceUrl %q is not an http(s) URL: for example https://tempo.example/trace/{trace_id} (--trace-url, traceUrl in a config file)", raw)
	}
	return nil
}

// ValidateTraceURL is validateTraceURL for the CLI.
func ValidateTraceURL(raw string) error { return validateTraceURL(raw) }

// TraceLink is the link of a trace id under a TraceURL template; "" when
// the template is empty.
func TraceLink(tmpl, traceID string) string {
	if tmpl == "" {
		return ""
	}
	return strings.ReplaceAll(tmpl, TraceIDPlaceholder, url.PathEscape(traceID))
}

// maxExemplars is how many slowest, and how many failed, requests a run keeps.
const maxExemplars = 10

// exemplarItem is one traced request in a recorder shard.
type exemplarItem struct {
	ids     traceIDs
	latency time.Duration
	offset  time.Duration
	status  int32
	step    int32
	errCat  string
}

// exemplarHeap keeps the maxExemplars slowest items it was offered: a
// min-heap on latency, so the cheapest check (is this one slower than the
// fastest kept?) is one comparison.
type exemplarHeap []exemplarItem

func (h *exemplarHeap) offer(it exemplarItem) {
	x := *h
	if len(x) < maxExemplars {
		x = append(x, it)
		for i := len(x) - 1; i > 0; {
			p := (i - 1) / 2
			if x[p].latency <= x[i].latency {
				break
			}
			x[p], x[i] = x[i], x[p]
			i = p
		}
		*h = x
		return
	}
	if it.latency <= x[0].latency {
		return
	}
	x[0] = it
	for i := 0; ; {
		l, r, m := 2*i+1, 2*i+2, i
		if l < len(x) && x[l].latency < x[m].latency {
			m = l
		}
		if r < len(x) && x[r].latency < x[m].latency {
			m = r
		}
		if m == i {
			break
		}
		x[i], x[m] = x[m], x[i]
		i = m
	}
}

// exemplarAcc is a shard's exemplars.
type exemplarAcc struct {
	slowest, failed exemplarHeap
}

func (a *exemplarAcc) record(rec *requestRecord, latency, offset time.Duration, ok bool) {
	if a.slowest == nil {
		a.slowest = make(exemplarHeap, 0, maxExemplars)
		a.failed = make(exemplarHeap, 0, maxExemplars)
	}
	if len(a.slowest) == maxExemplars && latency <= a.slowest[0].latency && (ok || (len(a.failed) == maxExemplars && latency <= a.failed[0].latency)) {
		return
	}
	it := exemplarItem{ids: *rec.trace, latency: latency, offset: offset, status: int32(rec.status), step: int32(rec.step), errCat: rec.errCat}
	a.slowest.offer(it)
	if !ok {
		a.failed.offer(it)
	}
}

func (a *exemplarAcc) merge(o *exemplarAcc) {
	for _, it := range o.slowest {
		a.slowest.offer(it)
	}
	for _, it := range o.failed {
		a.failed.offer(it)
	}
}

// exemplars reports the kept items, slowest first; a failed request that
// is also among the slowest is listed once, as slowest.
func (a *exemplarAcc) exemplars(stepNames []string) []models.Exemplar {
	if len(a.slowest) == 0 {
		return nil
	}
	conv := func(it exemplarItem, kind string) models.Exemplar {
		ex := models.Exemplar{
			TraceID:   hex.EncodeToString(it.ids.trace[:]),
			SpanID:    hex.EncodeToString(it.ids.span[:]),
			Kind:      kind,
			T:         roundTo(it.offset.Seconds(), 3),
			LatencyMs: roundTo(float64(it.latency)/1e6, 3),
			Status:    int(it.status),
			Error:     it.errCat,
		}
		if it.step >= 0 && int(it.step) < len(stepNames) {
			ex.Step = stepNames[it.step]
		}
		return ex
	}
	slow := append([]exemplarItem(nil), a.slowest...)
	sort.Slice(slow, func(i, j int) bool { return slow[i].latency > slow[j].latency })
	seen := make(map[[16]byte]bool, len(slow))
	out := make([]models.Exemplar, 0, len(slow)+len(a.failed))
	for _, it := range slow {
		seen[it.ids.trace] = true
		out = append(out, conv(it, models.ExemplarSlowest))
	}
	failed := append([]exemplarItem(nil), a.failed...)
	sort.Slice(failed, func(i, j int) bool { return failed[i].latency > failed[j].latency })
	for _, it := range failed {
		if !seen[it.ids.trace] {
			out = append(out, conv(it, models.ExemplarFailed))
		}
	}
	return out
}

// MergeExemplars merges the exemplars of several engines (a distributed
// run): the maxExemplars slowest overall and up to maxExemplars failed ones
// not already listed, slowest first.
func MergeExemplars(lists ...[]models.Exemplar) []models.Exemplar {
	var slow, failed []models.Exemplar
	for _, l := range lists {
		for _, ex := range l {
			if ex.Kind == models.ExemplarFailed {
				failed = append(failed, ex)
			} else {
				slow = append(slow, ex)
				if ex.Status == 0 || ex.Error != "" || (ex.Status >= 400) {
					failed = append(failed, ex)
				}
			}
		}
	}
	if len(slow)+len(failed) == 0 {
		return nil
	}
	byLatency := func(l []models.Exemplar) {
		sort.SliceStable(l, func(i, j int) bool { return l[i].LatencyMs > l[j].LatencyMs })
	}
	byLatency(slow)
	byLatency(failed)
	seen := map[string]bool{}
	out := make([]models.Exemplar, 0, 2*maxExemplars)
	for _, ex := range slow {
		if len(out) == maxExemplars {
			break
		}
		if seen[ex.TraceID] {
			continue
		}
		seen[ex.TraceID] = true
		out = append(out, ex)
	}
	n := 0
	for _, ex := range failed {
		if n == maxExemplars {
			break
		}
		if seen[ex.TraceID] {
			continue
		}
		seen[ex.TraceID] = true
		ex.Kind = models.ExemplarFailed
		out = append(out, ex)
		n++
	}
	return out
}
