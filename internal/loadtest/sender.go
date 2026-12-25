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

	prev map[string]any // legacy extractor values, kept across iterations
	vars map[string]any // extract values of the current iteration (sequence mode)
	data map[string]any // template data, rebuilt per templated request
	buf  bytes.Buffer   // template output
	body []byte         // response body buffer when a step extracts from it
	jar  http.CookieJar // scenario cookies: true; nil otherwise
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
		rng:   rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())),
		prev:  make(map[string]any),
		vars:  make(map[string]any),
	}
	if e.plan.cookies {
		s.resetJar()
	}
	return s
}

// resetJar gives the sender an empty cookie jar: every virtual user has its
// own, and sequence mode starts each iteration with a fresh one, so cookies
// never leak between users or iterations.
func (s *sender) resetJar() {
	j, _ := cookiejar.New(nil) // never fails without options
	s.jar = j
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
	if !p.sequence {
		s.exec(p.pick(s.rng), intended, measured)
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
		s.exec(i, intended, measured)
		if s.ctx.Err() != nil {
			return
		}
		if tt := p.steps[i].thinkTime; tt > 0 && !sleepUntil(s.ctx, clock.Now().Add(tt)) {
			return
		}
	}
}

// exec sends one request of step i and records it.
func (s *sender) exec(i int, intended time.Time, measured bool) {
	st := &s.e.plan.steps[i]
	req, err := s.newRequest(st)
	if err != nil {
		if measured {
			now := clock.Now()
			s.rec.phases = phaseTimes{d: [numPhases]time.Duration{-1, -1, -1, -1, -1}}
			s.finish(i, intended, now, now, 0, "invalid request")
		}
		return
	}

	s.tr.reset()
	s.state.busy.Store(true)
	start := clock.Now()
	if intended.IsZero() {
		intended = start
	}
	resp, err := s.e.client.Do(req)
	status, errCat := 0, ""
	if err != nil {
		if s.ctx.Err() != nil && !s.e.drainCut.Load() { // run stopped: an aborted request is not a target error
			s.state.busy.Store(false)
			return
		}
		errCat = s.abortedOr(err)
	} else {
		status = resp.StatusCode
		if s.jar != nil {
			if rc := resp.Cookies(); len(rc) > 0 {
				s.jar.SetCookies(resp.Request.URL, rc)
			}
		}
		if rerr := s.readBody(resp, st.needsBody()); rerr != nil {
			if s.ctx.Err() != nil && !s.e.drainCut.Load() {
				s.state.busy.Store(false)
				return
			}
			errCat = s.abortedOr(rerr)
		}
	}
	end := clock.Now()
	s.state.busy.Store(false)

	if errCat == "" && (len(st.extract) > 0 || st.extractor != "") {
		s.extract(st, resp.Header)
	}
	if measured {
		s.tr.result(end, &s.rec.phases)
		s.finish(i, intended, start, end, status, errCat)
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
	var v any
	decoded, ok := false, false
	for i := range st.extract {
		x := &st.extract[i]
		switch x.kind {
		case extractJSON:
			if !decoded {
				v, ok = decodeJSON(s.body)
				decoded = true
			}
			if !ok {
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
	if !decoded {
		v, ok = decodeJSON(s.body)
	}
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

// newRequest builds the request for a step. Static parts (parsed headers,
// body bytes) are shared; only templated parts are rendered per request.
func (s *sender) newRequest(st *preparedStep) (*http.Request, error) {
	if st.templated() {
		s.fillTemplateData()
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

func (s *sender) fillTemplateData() {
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
}

// render executes t; on error the raw text is sent, as older versions did.
func (s *sender) render(t *template.Template, raw string) string {
	s.buf.Reset()
	if err := t.Execute(&s.buf, s.data); err != nil {
		return raw
	}
	return s.buf.String()
}
