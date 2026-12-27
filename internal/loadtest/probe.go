package loadtest

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"sort"
	"time"
)

// ProbeStep is one request a probe sent (brench run --once, brench probe)
// and what came back. Nothing of it is recorded in a report.
type ProbeStep struct {
	Name          string
	Method, URL   string
	RequestHeader http.Header
	RequestBody   []byte // as sent (templates rendered)
	// Status is 0 when no response came (Err says why).
	Status         int
	Proto          string
	ResponseHeader http.Header
	ResponseBody   []byte // read up to MaxResponseBodyBytes
	ResponseSize   int64  // bytes read; more when the body was cut
	Cut            bool   // the body was longer than MaxResponseBodyBytes
	Err            string // the error category and message, "" on a response
	Timings        ProbeTimings
	// Extracted are the step's extract rules that matched, as text
	// (lists as [a b c]); Missing those that did not.
	Extracted map[string]string
	Missing   []string
	Checks    []ProbeCheck
}

// ProbeTimings are one request's phases. A phase that did not happen (a
// reused connection, plain HTTP, an IP address) is -1.
type ProbeTimings struct {
	DNS, Connect, TLS, TTFB, Total time.Duration
	Reused                         bool
	TLSVersion                     string
}

// ProbeCheck is one response check's outcome.
type ProbeCheck struct {
	Name   string
	Passed bool
}

// Probe sends one request, or one pass through the scenario's steps in
// order (each step once, weighted or not), with the run's config, client,
// safety rules and test data, and returns what each one sent and got. Set
// the TLS, transport options and data sets first, as for Start. It is for
// HTTP; WebSocket and gRPC configs are refused.
func (e *Engine) Probe(ctx context.Context) ([]ProbeStep, error) {
	cfg := normalizeConfig(e.config, e.limits)
	if err := ValidateConfig(cfg, e.limits); err != nil {
		return nil, err
	}
	if protocolName(cfg) != "" {
		return nil, fmt.Errorf("--once sends HTTP requests: a %s config is not supported (run it with -d 1s instead)", cfg.Protocol)
	}
	p, err := newPlanData(cfg, e.dataSets)
	if err != nil {
		return nil, err
	}
	if err := e.applyConfigClient(cfg); err != nil {
		return nil, err
	}
	if err := e.transportOpts.checkPrivate(e.limits.AllowPrivate); err != nil {
		return nil, err
	}
	client := newHTTPClient(cfg, e.limits, 1, e.tlsConfig, -1)
	client.Transport = e.transportOpts.apply(client.Transport.(*http.Transport), e.limits.AllowPrivate)
	defer client.CloseIdleConnections()
	e.plan, e.client = p, client

	s := &sender{e: e, rng: e.senderRand(0), prev: map[string]any{}, vars: map[string]any{}, client: client, ctx: ctx}
	if p.cookies {
		s.resetJar()
		s.ctx = context.WithValue(ctx, jarKey{}, s)
	}
	if p.data != nil {
		row, ok := p.data.next(s)
		if !ok {
			return nil, fmt.Errorf("the run's test data has no rows")
		}
		s.topRow = row
	}
	out := make([]ProbeStep, 0, len(p.steps))
	for i := range p.steps {
		if ctx.Err() != nil {
			break
		}
		out = append(out, s.probeStep(i))
	}
	return out, ctx.Err()
}

func (s *sender) probeStep(i int) ProbeStep {
	st := &s.e.plan.steps[i]
	r := ProbeStep{Name: st.name, Method: st.method, Timings: ProbeTimings{DNS: -1, Connect: -1, TLS: -1, TTFB: -1}}
	s.stepRow = -1
	if st.data != nil {
		row, ok := st.data.next(s)
		if !ok {
			r.Err = "the step's test data has no rows"
			return r
		}
		s.stepRow = row
	}
	req, err := s.newRequest(i, st)
	if err != nil {
		r.Err = "invalid request: " + err.Error()
		s.probeChecks(i, st, &r, nil, 0)
		return r
	}
	r.URL, r.RequestHeader = req.URL.String(), req.Header.Clone()
	if r.RequestHeader == nil {
		r.RequestHeader = http.Header{}
	}
	if req.Host != "" && req.Host != req.URL.Host {
		r.RequestHeader.Set("Host", req.Host)
	}
	if req.GetBody != nil {
		if b, err := req.GetBody(); err == nil {
			r.RequestBody, _ = io.ReadAll(b)
		}
	}

	var dnsStart, connStart, tlsStart, start time.Time
	t := &r.Timings
	trace := &httptrace.ClientTrace{
		DNSStart:          func(httptrace.DNSStartInfo) { dnsStart = time.Now() },
		DNSDone:           func(httptrace.DNSDoneInfo) { t.DNS = time.Since(dnsStart) },
		ConnectStart:      func(_, _ string) { connStart = time.Now() },
		ConnectDone:       func(_, _ string, _ error) { t.Connect = time.Since(connStart) },
		TLSHandshakeStart: func() { tlsStart = time.Now() },
		TLSHandshakeDone: func(cs tls.ConnectionState, _ error) {
			t.TLS = time.Since(tlsStart)
			t.TLSVersion = tls.VersionName(cs.Version)
		},
		GotConn:              func(info httptrace.GotConnInfo) { t.Reused = info.Reused },
		GotFirstResponseByte: func() { t.TTFB = time.Since(start) },
	}
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
	start = time.Now()
	resp, err := s.client.Do(req)
	if err != nil {
		t.Total = time.Since(start)
		r.Err = categorizeError(err) + ": " + err.Error()
		s.probeChecks(i, st, &r, nil, t.Total)
		return r
	}
	r.Status, r.Proto, r.ResponseHeader = resp.StatusCode, resp.Proto, resp.Header
	if s.jar != nil {
		if rc := resp.Cookies(); len(rc) > 0 {
			s.storeCookies(resp.Request.URL, rc)
		}
	}
	limit := s.e.limits.MaxResponseBodyBytes
	var buf bytes.Buffer
	n, rerr := buf.ReadFrom(io.LimitReader(resp.Body, limit+1))
	_ = resp.Body.Close()
	t.Total = time.Since(start)
	if n > limit {
		r.Cut = true
		buf.Truncate(int(limit))
	}
	r.ResponseBody, r.ResponseSize = buf.Bytes(), n
	if rerr != nil {
		r.Err = categorizeError(rerr) + ": reading the body: " + rerr.Error()
	}
	s.body = r.ResponseBody
	s.js.reset(s.body)
	if rerr == nil && (len(st.extract) > 0 || st.extractor != "") {
		s.extract(st, resp.Header)
	}
	r.Extracted = map[string]string{}
	for _, x := range st.extract {
		if v, ok := s.vars[x.name]; ok {
			r.Extracted[x.name] = fmt.Sprint(v)
		} else {
			r.Missing = append(r.Missing, x.name)
		}
	}
	sort.Strings(r.Missing)
	s.probeChecks(i, st, &r, &checkResp{status: resp.StatusCode, header: resp.Header}, t.Total)
	return r
}

// probeChecks evaluates step i's checks (all fail when resp is nil).
func (s *sender) probeChecks(i int, st *preparedStep, r *ProbeStep, resp *checkResp, latency time.Duration) {
	if len(st.checks) == 0 {
		return
	}
	in := checkInput{failed: resp == nil, latency: latency, body: s.body, json: &s.js}
	if resp != nil {
		in.status, in.header = resp.status, resp.header
	} else {
		in.body = nil
		s.js.reset(nil)
	}
	if st.checksTemplated {
		s.fillTemplateData(i, st)
		in.render = s.renderCopy
	}
	for j := range st.checks {
		r.Checks = append(r.Checks, ProbeCheck{Name: st.checks[j].name, Passed: st.checks[j].eval(&in)})
	}
}
