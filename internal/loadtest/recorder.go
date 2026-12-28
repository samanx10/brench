package loadtest

import (
	"maps"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// lateStartThreshold: a request that starts more than this after its slot
// counts as a late start in the omission report.
const lateStartThreshold = time.Millisecond

// requestRecord is one finished request as handed to the recorder. Senders
// reuse one record per goroutine, so recording does not allocate.
type requestRecord struct {
	intended time.Time // when the request was due (its slot); equals start in closed runs
	start    time.Time // when it was handed to the HTTP client
	end      time.Time // when the body was fully read, or the request failed
	status   int       // HTTP status, 0 when no response arrived
	errCat   string    // error category, "" on a response
	step     int       // scenario step index, -1 for single-URL runs
	phases   phaseTimes
	// backlogged: the slot was already overdue when a sender became free to
	// claim it, so it waited because every sender was busy. Lateness without
	// it is the load generator waking up late, not the target.
	backlogged bool
	// proto: a WebSocket or gRPC request; success is errCat == "", and
	// status is noStatus unless an HTTP status is known (upgrade).
	proto bool
	// checks are the request's check outcomes (true = passed), for the
	// plan's checks checkBase, checkBase+1, ...; nil without checks.
	checks   []bool
	checkWhy []uint8 // per check: why a failed one failed (checkWhy*)
	// resent: the direct HTTP/1.1 path sent the request again after its
	// connection failed with the request written and no response byte.
	resent    bool
	checkBase int
	// trace: the request's trace ids (TestConfig.Trace), nil without.
	trace *traceIDs
	// st: the response's Server-Timing entries, empty without the header.
	st []stEntry
}

func (r *requestRecord) ok() bool { return r.errCat == "" && (r.proto || isSuccess(r.status)) }

// recorder collects every measured request.
//
// Recording never takes a global lock: each worker goroutine is pinned to one
// shard and shards are only contended by the few workers that share them
// (shards = min(workers, 2*GOMAXPROCS)). Readers lock one shard at a time and
// merge; merging histograms is exact, so totals and percentiles are the same
// as if one histogram had seen every request.
type recorder struct {
	measureStart time.Time
	windows      int64 // 1 s windows in the measured window
	shards       []*shard
	stepNames    []string
}

// shard is the unit of recording. Fields are guarded by mu.
type shard struct {
	mu sync.Mutex

	latency Histogram // from intended start: what users waited
	service Histogram // from actual start: what the target took
	phases  phaseAcc

	ok, failed    int64
	status        [600]int64
	statusOther   map[int]int64 // codes outside 0..599, practically never
	errors        map[string]int64
	lateStarts    int64
	backlogged    int64
	resent        int64
	maxQueueDelay time.Duration
	steps         []stepAcc  // per scenario step, nil for single-URL runs
	checks        []checkAcc // per check of the plan (plan.checks), nil without
	exemplars     exemplarAcc
	serverTiming  *serverTimingAcc // nil until a response carries the header

	rng     *rand.Rand // reservoir keys; used under mu
	samples sampleReservoir

	// Per-second windows still open, keyed by window index. The collector
	// takes them out once no request can land in them any more.
	win        map[int64]*windowAcc
	lastSec    int64 // cache: most requests land in the same window as the previous one
	lastWin    *windowAcc
	openFrom   int64 // windows below this were already published
	lateWindow int64 // requests that arrived for an already published window

	_ [64]byte // keep neighbouring shards' hot fields off this cache line
}

// checkAcc counts one response check.
type checkAcc struct{ pass, fail, cut, tmpl int64 }

// initChecks gives every shard room for n checks. Call it before any
// request is recorded.
func (r *recorder) initChecks(n int) {
	if n == 0 {
		return
	}
	for _, sh := range r.shards {
		sh.checks = make([]checkAcc, n)
	}
}

// stepAcc accumulates one scenario step in a shard.
type stepAcc struct {
	latency    Histogram
	ok, failed int64
	skipped    int64            // weighted picks deferred: a value the step uses was not set yet
	renewals   int64            // expired MCP sessions: the user ran its set-up again
	misses     map[string]int64 // extract variables that found nothing, by name
	status     map[int]int64
	errors     map[string]int64
}

func (a *stepAcc) merge(o *stepAcc) {
	a.latency.Merge(&o.latency)
	a.ok += o.ok
	a.failed += o.failed
	a.skipped += o.skipped
	a.renewals += o.renewals
	for k, v := range o.misses {
		if a.misses == nil {
			a.misses = map[string]int64{}
		}
		a.misses[k] += v
	}
	for k, v := range o.status {
		a.status[k] += v
	}
	for k, v := range o.errors {
		a.errors[k] += v
	}
}

func newStepAccs(n int) []stepAcc {
	if n == 0 {
		return nil
	}
	s := make([]stepAcc, n)
	for i := range s {
		s[i].status = make(map[int]int64)
		s[i].errors = make(map[string]int64)
	}
	return s
}

// windowAcc accumulates one second of one shard.
type windowAcc struct {
	latency              Histogram
	requests, ok, failed int64
}

func newRecorder(nShards int, measureStart time.Time, windows int64, stepNames []string) *recorder {
	r := &recorder{measureStart: measureStart, windows: windows, stepNames: stepNames}
	r.shards = make([]*shard, max(1, nShards))
	for i := range r.shards {
		r.shards[i] = &shard{
			errors:  make(map[string]int64),
			rng:     rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())),
			samples: newSampleReservoir(maxSamples),
			win:     make(map[int64]*windowAcc),
			steps:   newStepAccs(len(stepNames)),
			lastSec: -1,
		}
	}
	return r
}

// shardFor returns the shard worker i records into.
func (r *recorder) shardFor(i int) *shard { return r.shards[i%len(r.shards)] }

// record adds one measured request. The caller has already decided that the
// request belongs to the measured window.
func (r *recorder) record(sh *shard, rec *requestRecord) {
	corrected := rec.end.Sub(rec.intended)
	service := rec.end.Sub(rec.start)
	queue := rec.start.Sub(rec.intended)
	offset := rec.intended.Sub(r.measureStart)
	ok := rec.ok()

	sh.mu.Lock()
	sh.latency.Record(corrected)
	sh.service.Record(service)
	sh.phases.record(&rec.phases)
	if rec.phases.conn != connNone {
		sh.phases.tail.record(corrected, queue, &rec.phases, ok)
	}
	if ok {
		sh.ok++
	} else {
		sh.failed++
	}
	if rec.status == noStatus {
		// no HTTP status (WebSocket message, gRPC call)
	} else if rec.status >= 0 && rec.status < len(sh.status) {
		sh.status[rec.status]++
	} else {
		if sh.statusOther == nil {
			sh.statusOther = make(map[int]int64)
		}
		sh.statusOther[rec.status]++
	}
	if rec.errCat != "" {
		countError(sh.errors, rec.errCat)
	}
	if queue > lateStartThreshold {
		sh.lateStarts++
	}
	if rec.backlogged {
		sh.backlogged++
	}
	if rec.resent {
		sh.resent++
	}
	if queue > sh.maxQueueDelay {
		sh.maxQueueDelay = queue
	}
	if rec.step >= 0 && rec.step < len(sh.steps) {
		st := &sh.steps[rec.step]
		st.latency.Record(corrected)
		if ok {
			st.ok++
		} else {
			st.failed++
		}
		st.status[rec.status]++
		if rec.errCat != "" {
			countError(st.errors, rec.errCat)
		}
	}
	for j, passed := range rec.checks {
		if k := rec.checkBase + j; k < len(sh.checks) {
			if passed {
				sh.checks[k].pass++
			} else {
				sh.checks[k].fail++
				if j < len(rec.checkWhy) {
					switch rec.checkWhy[j] {
					case checkWhyCut:
						sh.checks[k].cut++
					case checkWhyTemplate:
						sh.checks[k].tmpl++
					}
				}
			}
		}
	}
	if rec.trace != nil {
		sh.exemplars.record(rec, corrected, offset, ok)
	}
	if len(rec.st) > 0 {
		if sh.serverTiming == nil {
			sh.serverTiming = newServerTimingAcc()
		}
		sh.serverTiming.record(rec.st)
	}
	r.recordWindow(sh, offset, corrected, ok)
	if key := sh.rng.Uint64(); sh.samples.wants(key) {
		sh.samples.offer(sampleItem{
			key:     key,
			offset:  offset,
			latency: corrected,
			status:  int32(rec.status),
			step:    int32(rec.step),
			proto:   rec.proto,
			failed:  !ok,
			errCat:  rec.errCat,
		})
	}
	sh.mu.Unlock()
}

// skip counts a weighted pick of step that was deferred because a value it
// uses was not set yet (another step ran instead). Measured window only.
func (r *recorder) skip(sh *shard, step int) {
	sh.mu.Lock()
	if step >= 0 && step < len(sh.steps) {
		sh.steps[step].skipped++
	}
	sh.mu.Unlock()
}

// extractMiss counts a response of step in which extract variable name
// found nothing. Measured window only.
func (r *recorder) extractMiss(sh *shard, step int, name string) {
	sh.mu.Lock()
	if step >= 0 && step < len(sh.steps) {
		a := &sh.steps[step]
		if a.misses == nil {
			a.misses = map[string]int64{}
		}
		a.misses[name]++
	}
	sh.mu.Unlock()
}

// renewal counts an expired MCP session seen on step: the virtual user
// runs its set-up again. Measured window only.
func (r *recorder) renewal(sh *shard, step int) {
	sh.mu.Lock()
	if step >= 0 && step < len(sh.steps) {
		sh.steps[step].renewals++
	}
	sh.mu.Unlock()
}

// recordWindow adds a request to the window of its intended start.
// The caller holds sh.mu.
func (r *recorder) recordWindow(sh *shard, offset, latency time.Duration, ok bool) {
	if offset < 0 || r.windows == 0 {
		return
	}
	sec := min(int64(offset/time.Second), r.windows-1) // later scenario steps can run past the end
	if sec < sh.openFrom {
		// Only possible if a request was descheduled for over a second between
		// reading the clock and publishing its window; it still counts in
		// every cumulative number.
		sh.lateWindow++
		return
	}
	w := sh.lastWin
	if sec != sh.lastSec || w == nil {
		w = sh.win[sec]
		if w == nil {
			w = &windowAcc{}
			sh.win[sec] = w
		}
		sh.lastSec, sh.lastWin = sec, w
	}
	w.latency.Record(latency)
	w.requests++
	if ok {
		w.ok++
	} else {
		w.failed++
	}
}

// takeWindows removes every window below before from all shards and returns
// them merged by window index.
func (r *recorder) takeWindows(before int64) map[int64]*windowAcc {
	out := make(map[int64]*windowAcc)
	for _, sh := range r.shards {
		sh.mu.Lock()
		for sec, w := range sh.win {
			if sec >= before {
				continue
			}
			m := out[sec]
			if m == nil {
				m = &windowAcc{}
				out[sec] = m
			}
			m.latency.Merge(&w.latency)
			m.requests += w.requests
			m.ok += w.ok
			m.failed += w.failed
			delete(sh.win, sec)
		}
		if sh.lastSec < before {
			sh.lastWin = nil
		}
		sh.openFrom = max(sh.openFrom, before)
		sh.mu.Unlock()
	}
	return out
}

// counts is the cheap cumulative view used by live snapshots.
type counts struct {
	ok, failed int64
	status     map[int]int64
	errors     map[string]int64
	latency    Histogram
}

func (c *counts) total() int64 { return c.ok + c.failed }

// liveCounts merges counters and the latency histogram only.
func (r *recorder) liveCounts() *counts {
	c := &counts{status: make(map[int]int64), errors: make(map[string]int64)}
	for _, sh := range r.shards {
		sh.mu.Lock()
		c.mergeShard(sh)
		sh.mu.Unlock()
	}
	return c
}

func (c *counts) mergeShard(sh *shard) {
	c.ok += sh.ok
	c.failed += sh.failed
	for code, n := range sh.status {
		if n != 0 {
			c.status[code] += n
		}
	}
	for code, n := range sh.statusOther {
		c.status[code] += n
	}
	for k, n := range sh.errors {
		c.errors[k] += n
	}
	c.latency.Merge(&sh.latency)
}

// totals is the full merged view used for the final report.
type totals struct {
	counts
	service       Histogram
	phases        phaseAcc
	lateStarts    int64
	backlogged    int64
	resent        int64
	maxQueueDelay time.Duration
	lateWindow    int64
	steps         []stepAcc
	checks        []checkAcc
	samples       []models.Sample
	exemplars     exemplarAcc
	serverTiming  *serverTimingAcc
}

func (r *recorder) totals() *totals {
	t := &totals{counts: counts{status: make(map[int]int64), errors: make(map[string]int64)}, steps: newStepAccs(len(r.stepNames))}
	reservoirs := make([]*sampleReservoir, 0, len(r.shards))
	for _, sh := range r.shards {
		sh.mu.Lock()
		t.mergeShard(sh)
		t.service.Merge(&sh.service)
		t.phases.merge(&sh.phases)
		t.lateStarts += sh.lateStarts
		t.backlogged += sh.backlogged
		t.resent += sh.resent
		t.maxQueueDelay = max(t.maxQueueDelay, sh.maxQueueDelay)
		t.lateWindow += sh.lateWindow
		for i := range t.steps {
			t.steps[i].merge(&sh.steps[i])
		}
		if t.checks == nil && len(sh.checks) > 0 {
			t.checks = make([]checkAcc, len(sh.checks))
		}
		for i := range sh.checks {
			t.checks[i].pass += sh.checks[i].pass
			t.checks[i].fail += sh.checks[i].fail
			t.checks[i].cut += sh.checks[i].cut
			t.checks[i].tmpl += sh.checks[i].tmpl
		}
		t.exemplars.merge(&sh.exemplars)
		if sh.serverTiming != nil {
			if t.serverTiming == nil {
				t.serverTiming = newServerTimingAcc()
			}
			t.serverTiming.merge(sh.serverTiming)
		}
		cp := sampleReservoir{k: sh.samples.k, heap: append([]sampleItem(nil), sh.samples.heap...)}
		reservoirs = append(reservoirs, &cp)
		sh.mu.Unlock()
	}
	t.samples = mergeSamples(reservoirs, maxSamples, r.stepNames)
	return t
}

// stepStats reports per-step numbers in step order.
func (t *totals) stepStats(names []string) []models.StepStats {
	if len(t.steps) == 0 {
		return nil
	}
	out := make([]models.StepStats, len(t.steps))
	for i := range t.steps {
		a := &t.steps[i]
		out[i] = models.StepStats{
			Name:        names[i],
			Requests:    a.ok + a.failed,
			Failed:      a.failed,
			Latency:     a.latency.Stats(),
			StatusCodes: a.status,
			Skipped:     a.skipped,
		}
		out[i].SessionRenewals = a.renewals
		if len(a.misses) > 0 {
			out[i].ExtractMisses = maps.Clone(a.misses)
		}
		if len(a.errors) > 0 {
			out[i].Errors = a.errors
		}
	}
	return out
}

// checkStats fills names (the plan's checks) with the counts.
func (t *totals) checkStats(names []models.CheckStat) []models.CheckStat {
	if len(names) == 0 {
		return nil
	}
	out := append([]models.CheckStat(nil), names...)
	for i := range out {
		if i < len(t.checks) {
			out[i].Passes, out[i].Fails = t.checks[i].pass, t.checks[i].fail
			out[i].Cut, out[i].TemplateErrors = t.checks[i].cut, t.checks[i].tmpl
		}
	}
	return out
}

// maxErrorKinds bounds the distinct error kinds one shard (or step) keeps;
// later new kinds count as errOtherKinds. Kinds are short fixed texts, so
// this only trips when error texts vary per request.
const maxErrorKinds = 64

const errOtherKinds = "network error: other kinds (too many distinct errors)"

func countError(m map[string]int64, kind string) {
	if _, ok := m[kind]; !ok && len(m) >= maxErrorKinds {
		kind = errOtherKinds
	}
	m[kind]++
}
