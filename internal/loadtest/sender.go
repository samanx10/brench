package loadtest

import (
	"bytes"
	"context"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
	"text/template"
	"time"

	"github.com/samanx10/brench/internal/clock"
)

// idleSec marks a sender that is not working on any iteration.
const idleSec = math.MaxInt64

// senderState is what a sender publishes for the engine's collector. Each one
// sits on its own cache line: senders write it twice per request and nobody
// else writes it.
type senderState struct {
	// sec is the measured-window second of the iteration this sender is busy
	// with (negative during warmup), or idleSec. Windows at or after the
	// smallest published sec may still receive requests.
	sec atomic.Int64
	// busy is true while a request is in flight (the in-flight gauge).
	busy atomic.Bool
	_    [48]byte
}

// sender is one goroutine's request loop state. Everything here is owned by
// that goroutine; nothing is shared except the engine and its shard.
type sender struct {
	e     *Engine
	sh    *shard
	state *senderState
	ctx   context.Context // the run context with this sender's tracer attached
	tr    *tracer
	rng   *rand.Rand
	rec   requestRecord
	// backlogged: the current constant-rate slot was overdue when claimed.
	backlogged bool
	// ps is this sender's WebSocket or gRPC session (nil for HTTP).
	ps protoSession
	// client sends this sender's HTTP requests: through h1 (direct
	// HTTP/1.1, see h1Transport) or, with h1 nil, the shared net/http client.
	client *http.Client
	h1     *h1Transport

	prev map[string]any // legacy extractor values, kept across iterations
	vars map[string]any // extract values of the current iteration (sequence mode)
	data map[string]any // template data, rebuilt per templated request
	// tmpls holds this sender's copy of each template, its random functions
	// bound to rng (see randFuncs); made on first use.
	tmpls map[*template.Template]*template.Template
	buf   bytes.Buffer   // template output
	uw    urlWriter      // writes into buf, escaping URL values (urlescape.go)
	body  []byte         // response body buffer when a step extracts from it
	jar   http.CookieJar // scenario cookies: true; nil otherwise
	// jarNames holds the names of the cookies the jar holds (any host or
	// path), for steps that need a cookie (Step.NeedsCookies).
	jarNames map[string]bool
	// static[i] is a ready request for step i when nothing in it changes
	// per request (no template, no cookie jar); built on first use.
	static []*http.Request
	wire   [][]byte // wire[i]: static[i] as Request.Write formats it, for h1

	idx int // worker index (per-worker data)
	// Test data: topRow is this iteration's row of plan.data, stepRow the
	// current step's row of its own data (-1: none). rows[i] is step i's
	// {{.Data}} map, made on first use and refilled in place per request.
	topRow, stepRow int
	rows            []map[string]string
	js              jsonCache // the response body decoded once (extract, checks)
	checkRes        []bool    // the current request's check outcomes
}

func (e *Engine) newSender(i int) *sender {
	st := &senderState{}
	st.sec.Store(idleSec)
	e.senders = append(e.senders, st)
	tr := newTracer()
	var ps protoSession
	if e.proto != nil {
		ps = e.proto.session(i)
	}
	s := &sender{
		ps:    ps,
		e:     e,
		sh:    e.rec.shardFor(i),
		state: st,
		ctx:   httptrace.WithClientTrace(e.ctx, tr.trace),
		tr:    tr,
		rng:   e.senderRand(i),
		prev:  make(map[string]any),
		vars:  make(map[string]any),
		idx:   i,
	}
	s.client = e.client
	if e.h1 != nil {
		s.h1 = &h1Transport{pool: e.h1}
		// No Client.Timeout: h1 enforces the same whole-request deadline
		// (s.h1.deadline) without a context and timer per request.
		s.client = &http.Client{Transport: s.h1, CheckRedirect: e.client.CheckRedirect}
	}
	if e.plan.cookies {
		s.resetJar()
		s.ctx = context.WithValue(s.ctx, jarKey{}, s) // redirects reach the jar
	}
	return s
}

// resetJar gives the sender an empty cookie jar: every virtual user has its
// own, and sequence mode starts each iteration with a fresh one, so cookies
// never leak between users or iterations.
func (s *sender) resetJar() {
	j, _ := cookiejar.New(nil) // never fails without options
	s.jar = j
	clear(s.jarNames)
}

// storeCookies puts the cookies a response set into the jar and keeps
// jarNames current: a cookie the server deletes (Max-Age <= 0, an expiry in
// the past or an empty value) no longer counts as held.
func (s *sender) storeCookies(u *url.URL, rc []*http.Cookie) {
	s.jar.SetCookies(u, rc)
	if s.jarNames == nil {
		s.jarNames = make(map[string]bool)
	}
	now := time.Now()
	for _, c := range rc {
		if c.MaxAge < 0 || c.Value == "" || (!c.Expires.IsZero() && c.Expires.Before(now)) {
			delete(s.jarNames, c.Name)
		} else {
			s.jarNames[c.Name] = true
		}
	}
}

// iteration runs one iteration. intended is when it was due; measured says
// whether it is recorded (false during warmup, but warmup iterations still
// run every step so extracted values flow the same way).
//
// Weighted mode sends one step picked by weight. Sequence mode sends every
// step in order (login -> create -> fetch): values extracted by a step are
// visible to the later steps of the same iteration as {{.Vars.name}}, and
// each step may be followed by a think time. Only the first step has a slot;
// later steps are due when the previous one (and its think time) finished,
// so their latency is their own.
func (s *sender) iteration(intended time.Time, measured bool) {
	if s.ps != nil {
		s.execProto(intended, measured)
		return
	}
	p := s.e.plan
	if p.data != nil {
		row, ok := p.data.next(s)
		if !ok {
			s.e.dataExhausted(p.data)
			return
		}
		s.topRow = row
	}
	if !p.sequence {
		i := p.pick(s.rng)
		if p.deferring {
			// A step that uses a value another step extracts waits until
			// that step has run on this virtual user: one that is ready
			// runs instead, so the slot is not lost and nothing fails for
			// want of the value.
			if j := p.pickReady(s.rng, i, s.vars, s.jarNames); j != i {
				if measured {
					s.e.rec.skip(s.sh, i)
				}
				i = j
			}
		}
		s.exec(i, intended, measured)
		return
	}
	clear(s.vars)
	if s.jar != nil {
		s.resetJar()
	}
	for i := range p.steps {
		if i > 0 {
			intended = time.Time{}
		}
		if !s.exec(i, intended, measured) || s.ctx.Err() != nil {
			return
		}
		if tt := p.steps[i].thinkTime; tt > 0 && !sleepUntil(s.ctx, clock.Now().Add(tt)) {
			return
		}
	}
}

// exec sends one request of step i and records it. It returns false when
// the step's own data ran out (the run is ending: stop the iteration).
func (s *sender) exec(i int, intended time.Time, measured bool) bool {
	st := &s.e.plan.steps[i]
	s.stepRow = -1
	if st.data != nil {
		row, ok := st.data.next(s)
		if !ok {
			s.e.dataExhausted(st.data)
			return false
		}
		s.stepRow = row
	}
	req, err := s.newRequest(i, st)
	if err != nil {
		if measured {
			now := clock.Now()
			s.rec.phases = phaseTimes{d: [numPhases]time.Duration{-1, -1, -1, -1, -1}}
			s.checkAll(i, st, nil, 0)
			s.finish(i, intended, now, now, 0, "invalid request")
		}
		return true
	}

	s.tr.reset()
	s.state.busy.Store(true)
	start := clock.Now()
	if intended.IsZero() {
		intended = start
	}
	if s.h1 != nil && s.e.client.Timeout > 0 {
		s.h1.deadline = time.Now().Add(s.e.client.Timeout)
	}
	resp, err := s.client.Do(req)
	status, errCat := 0, ""
	if err != nil {
		if s.ctx.Err() != nil && !s.e.drainCut.Load() { // run stopped: an aborted request is not a target error
			s.state.busy.Store(false)
			return true
		}
		errCat = s.abortedOr(err)
	} else {
		status = resp.StatusCode
		if s.jar != nil {
			if rc := resp.Cookies(); len(rc) > 0 {
				s.storeCookies(resp.Request.URL, rc)
			}
		}
		if rerr := s.readBody(resp, st.needsBody()); rerr != nil {
			if s.ctx.Err() != nil && !s.e.drainCut.Load() {
				s.state.busy.Store(false)
				return true
			}
			errCat = s.abortedOr(rerr)
		}
	}
	end := clock.Now()
	s.state.busy.Store(false)

	if st.bodyNeed {
		s.js.reset(s.body)
	}
	if errCat == "" && (len(st.extract) > 0 || st.extractor != "") {
		s.extract(st, resp.Header)
	}
	if measured {
		if len(st.checks) > 0 {
			var r *checkResp
			if errCat == "" {
				r = &checkResp{status: status, header: resp.Header}
			}
			s.checkAll(i, st, r, end.Sub(intended))
		}
		s.tr.result(end, &s.rec.phases)
		s.finish(i, intended, start, end, status, errCat)
	}
	return true
}

// checkResp is the part of a response checks read besides the body.
type checkResp struct {
	status int
	header http.Header
}

// checkAll evaluates step st's checks into s.checkRes (all fail when r is
// nil: no response) for finish to record.
func (s *sender) checkAll(i int, st *preparedStep, r *checkResp, latency time.Duration) {
	n := len(st.checks)
	if n == 0 {
		return
	}
	if cap(s.checkRes) < n {
		s.checkRes = make([]bool, n)
	}
	s.checkRes = s.checkRes[:n]
	in := checkInput{failed: r == nil, latency: latency, body: s.body, json: &s.js}
	if r != nil {
		in.status, in.header = r.status, r.header
	}
	if st.checksTemplated {
		// Values extracted by this very response count ({{.Vars.x}}).
		s.fillTemplateData(i, st)
		in.render = s.renderCopy
	}
	for j := range st.checks {
		s.checkRes[j] = st.checks[j].eval(&in)
	}
}

// errCutOff is the error category of a request still in flight when the
// drain grace after the measured window ran out. It was sent (late: its slot
// was backlogged) and did not finish, so it is a failure, not a vanished slot.
const errCutOff = "cut off at end of run"

func (s *sender) abortedOr(err error) string {
	if s.ctx.Err() != nil && s.e.drainCut.Load() {
		return errCutOff
	}
	return categorizeError(err)
}

func (s *sender) finish(step int, intended, start, end time.Time, status int, errCat string) {
	r := &s.rec
	r.intended, r.start, r.end, r.status, r.errCat = intended, start, end, status, errCat
	r.step = -1
	r.proto = s.ps != nil
	// Only the slotted (first) request of an iteration can have queued.
	r.backlogged = s.backlogged && !intended.Equal(start) && intended.Before(start)
	if s.e.plan.scenario {
		r.step = step
	}
	r.checks, r.checkBase = nil, 0
	if st := &s.e.plan.steps[step]; len(st.checks) > 0 && !r.proto {
		r.checks, r.checkBase = s.checkRes[:len(st.checks)], st.checkBase
	}
	s.e.rec.record(s.sh, r)
}

// readBody drains the body (bounded) so the connection is reused, keeping it
// in s.body when a step needs to extract values from it.
func (s *sender) readBody(resp *http.Response, keep bool) error {
	defer resp.Body.Close()
	limit := s.e.limits.MaxResponseBodyBytes
	if !keep {
		_, err := io.CopyN(io.Discard, resp.Body, limit)
		if err == io.EOF {
			err = nil
		}
		return err
	}
	var buf bytes.Buffer
	buf.Grow(4096)
	_, err := buf.ReadFrom(io.LimitReader(resp.Body, limit))
	s.body = buf.Bytes()
	return err
}

// extract applies the step's extract map and legacy extractor to the last
// body. A path that is missing leaves the variable unset; a template using it
// then renders "<no value>", which makes the dependent request visibly wrong
// instead of silently reusing a stale value.
func (s *sender) extract(st *preparedStep, h http.Header) {
	for i := range st.extract {
		x := &st.extract[i]
		switch x.kind {
		case extractJSON:
			v, ok := s.js.get()
			if !ok {
				continue
			}
			if x.multi {
				if vals := lookupAll(v, x.path, nil); len(vals) > 0 {
					s.vars[x.name] = vals
				}
				continue
			}
			if val, found := lookupPath(v, x.path); found {
				s.vars[x.name] = jsonString(val)
			}
		case extractHeader:
			if val := h.Get(x.header); val != "" {
				s.vars[x.name] = val
			}
		case extractCookie:
			if val, found := responseCookie(h, x.header); found {
				s.vars[x.name] = val
			}
		case extractRegex:
			if m := x.re.FindSubmatch(s.body); m != nil {
				s.vars[x.name] = string(m[len(m)-1])
			}
		}
	}
	if st.extractor == "" {
		return
	}
	v, ok := s.js.get()
	if !ok {
		return
	}
	if val, ok := lookupJSON(v, st.extractor); ok {
		str := jsonString(val)
		s.prev["value"] = val
		s.prev[strings.TrimPrefix(st.extractor, ".")] = str
		s.prev["prev"] = str
	}
}

// newRequest builds the request for step i. Static parts (parsed headers,
// body bytes) are shared; only templated parts are rendered per request.
func (s *sender) newRequest(i int, st *preparedStep) (*http.Request, error) {
	if s.h1 != nil {
		s.h1.wire, s.h1.wireURL = nil, nil
	}
	if !st.templated() && s.jar == nil {
		return s.staticRequest(i, st)
	}
	if st.templated() {
		s.fillTemplateData(i, st)
	}
	rawURL := st.url
	if st.urlTmpl != nil {
		rawURL = s.render(st.urlTmpl, st.url)
	}
	var body io.Reader
	switch {
	case st.bodyTmpl != nil:
		body = strings.NewReader(s.render(st.bodyTmpl, string(st.body)))
	case len(st.body) > 0:
		body = bytes.NewReader(st.body)
	}
	req, err := http.NewRequestWithContext(s.ctx, st.method, rawURL, body)
	if err != nil {
		return nil, err
	}
	switch {
	case s.jar != nil:
		h := st.header.Clone()
		for k, t := range st.headerTmpls {
			h.Set(k, s.render(t, ""))
		}
		req.Header = h
		for _, c := range s.jar.Cookies(req.URL) {
			req.AddCookie(c)
		}
	case len(st.headerTmpls) == 0:
		req.Header = st.header // read-only: net/http never mutates request headers
	default:
		h := st.header.Clone()
		for k, t := range st.headerTmpls {
			h.Set(k, s.render(t, ""))
		}
		req.Header = h
	}
	if st.host != "" {
		req.Host = st.host
	}
	return req, nil
}

// staticRequest copies the step's prepared request instead of building one:
// parsing the URL and filling a Request per request is measurable at tens
// of thousands of requests per second. The copy shares URL and Header, which
// net/http only reads; the body gets a fresh reader each time.
func (s *sender) staticRequest(i int, st *preparedStep) (*http.Request, error) {
	if s.static == nil {
		s.static = make([]*http.Request, len(s.e.plan.steps))
	}
	tmpl := s.static[i]
	if tmpl == nil {
		var body io.Reader
		if len(st.body) > 0 {
			body = bytes.NewReader(st.body)
		}
		req, err := http.NewRequestWithContext(s.ctx, st.method, st.url, body)
		if err != nil {
			return nil, err
		}
		req.Header = st.header
		if st.host != "" {
			req.Host = st.host
		}
		tmpl = req
		s.static[i] = tmpl
		if s.h1 != nil && s.h1.pool.eligible(req) {
			s.wire = append(s.wire, make([][]byte, len(s.static)-len(s.wire))...)
			s.wire[i] = formatRequest(req)
		}
	}
	if s.h1 != nil && s.wire != nil && s.wire[i] != nil {
		s.h1.wire, s.h1.wireURL = s.wire[i], tmpl.URL
	}
	req := new(http.Request)
	*req = *tmpl
	if tmpl.GetBody != nil {
		req.Body, _ = tmpl.GetBody() // a reader over st.body: never fails
	}
	return req, nil
}

// formatRequest returns the bytes Request.Write sends for req (nil if it
// fails), formatted once so h1 can send a prepared request without
// formatting it again.
func formatRequest(req *http.Request) []byte {
	r := req.WithContext(context.Background()) // no trace hooks fire
	if req.GetBody != nil {
		r.Body, _ = req.GetBody()
	}
	var b bytes.Buffer
	if err := r.Write(&b); err != nil {
		return nil
	}
	return b.Bytes()
}

func (s *sender) fillTemplateData(i int, st *preparedStep) {
	if s.data == nil {
		s.data = make(map[string]any, 8)
	}
	clear(s.data)
	// Flat keys first so the reserved names below always win.
	for k, v := range s.prev {
		s.data[k] = v
	}
	s.data["RandInt"] = s.rng.IntN(1_000_000)
	s.data["Prev"] = s.prev
	s.data["Vars"] = s.vars
	if row := s.dataRow(i, st); row != nil {
		s.data["Data"] = row
	}
}

// dataRow fills step i's {{.Data}} map with the iteration's row of the
// run's data and the step's own row (its columns win). The map is made once
// per step with every column, then refilled in place: no allocation.
func (s *sender) dataRow(i int, st *preparedStep) map[string]string {
	top := s.e.plan.data
	if top == nil && st.data == nil {
		return nil
	}
	if s.rows == nil {
		s.rows = make([]map[string]string, len(s.e.plan.steps))
	}
	m := s.rows[i]
	if m == nil {
		n := 0
		for _, d := range []*dataSource{top, st.data} {
			if d != nil {
				n += len(d.set.cols)
			}
		}
		m = make(map[string]string, n)
		s.rows[i] = m
	}
	for _, d := range []*dataSource{top, st.data} {
		row := s.topRow
		if d == st.data {
			row = s.stepRow
		}
		if d == nil || row < 0 || row >= len(d.set.rows) {
			continue
		}
		vals := d.set.rows[row]
		for j, c := range d.set.cols {
			m[c] = vals[j]
		}
	}
	return m
}

// renderCopy is render for a check value: a copy, since s.buf is reused.
func (s *sender) renderCopy(t *template.Template, raw string) string {
	return strings.Clone(s.render(t, raw))
}

// render executes t; on error the raw text is sent, as older versions did.
func (s *sender) render(t *template.Template, raw string) string {
	t = s.own(t)
	s.buf.Reset()
	s.uw = urlWriter{buf: &s.buf}
	if err := t.Execute(&s.uw, s.data); err != nil {
		return raw
	}
	return s.buf.String()
}

// own returns the sender's copy of t, whose random functions draw from the
// sender's own source: worker i repeats its draws under --seed, and workers
// never share (or contend on) a source.
func (s *sender) own(t *template.Template) *template.Template {
	if c, ok := s.tmpls[t]; ok {
		return c
	}
	c, err := t.Clone()
	if err != nil {
		c = t
	} else {
		c.Funcs(randFuncs(s.rng))
	}
	if s.tmpls == nil {
		s.tmpls = make(map[*template.Template]*template.Template, 4)
	}
	s.tmpls[t] = c
	return c
}
