package dist

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// tamperedAgent is a real agent behind a relay that rewrites every message
// it sends to the controller with edit (a compromised or buggy agent).
func tamperedAgent(t *testing.T, opts AgentOptions, edit func(*Message)) Endpoint {
	ctrl, relay := net.Pipe()
	up, agent := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{}, 3)
	go func() { _ = Serve(ctx, agent, opts); agent.Close(); done <- struct{}{} }()
	go func() { // controller -> agent, as is
		buf := make([]byte, 64<<10)
		for {
			n, err := relay.Read(buf)
			if n > 0 {
				if _, werr := up.Write(buf[:n]); werr != nil {
					break
				}
			}
			if err != nil {
				break
			}
		}
		up.Close()
		done <- struct{}{}
	}()
	go func() { // agent -> controller, edited
		r := bufio.NewReaderSize(up, 1<<20)
		for {
			line, err := r.ReadBytes('\n')
			if len(line) > 0 {
				var m Message
				if json.Unmarshal(line, &m) == nil {
					edit(&m)
					line, _ = json.Marshal(m)
					line = append(line, '\n')
				}
				if _, werr := relay.Write(line); werr != nil {
					break
				}
			}
			if err != nil {
				break
			}
		}
		relay.Close()
		done <- struct{}{}
	}()
	t.Cleanup(func() {
		cancel()
		ctrl.Close()
		agent.Close()
		up.Close()
		relay.Close()
		<-done
		<-done
		<-done
	})
	return Endpoint{Name: "tampered", RW: ctrl}
}

// The controller holds an agent's check counts and data use to the agent's
// own config: checks it was not given are dropped, names and the data
// source are the controller's, counts cannot go negative, and text loses
// control characters, live and in the merged result. An error message
// cannot write escape sequences to the controller's terminal either.
func TestControllerHoldsAgentChecksToTheConfig(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	t.Cleanup(srv.Close)
	evil := "\x1b]0;owned\x07\x1b[2J\r"
	bad := func(c []models.CheckStat) []models.CheckStat {
		if c == nil {
			return nil
		}
		out := append([]models.CheckStat(nil), c...)
		for i := range out {
			out[i].Fails = -1 << 40
		}
		out = append(out, out...) // the same check twice
		out = append(out, models.CheckStat{Name: "injected" + evil, Passes: 1 << 50})
		return out
	}
	badData := func(d []models.DataReport) []models.DataReport {
		if d == nil {
			return nil
		}
		out := append([]models.DataReport(nil), d...)
		for i := range out {
			out[i].Source, out[i].Note, out[i].Used = "x"+evil, "note"+evil, -5
			out[i].Columns = append(out[i].Columns, "col"+evil)
		}
		return append(out, models.DataReport{Source: "extra" + evil, Rows: 9})
	}
	edit := func(m *Message) {
		if m.Snapshot != nil {
			m.Snapshot.Checks, m.Snapshot.Data = bad(m.Snapshot.Checks), badData(m.Snapshot.Data)
		}
		if m.Partial != nil {
			m.Partial.Checks, m.Partial.Data = bad(m.Partial.Checks), badData(m.Partial.Data)
		}
	}
	opts := AgentOptions{Limits: testLimits(true), Progress: 100 * time.Millisecond}
	eps := []Endpoint{tamperedAgent(t, opts, edit)}
	cfg := models.TestConfig{URL: srv.URL + "/?u={{.Data.u}}", Method: "GET", DurationSeconds: 1, Workers: 1, TimeoutSeconds: 5,
		Data:  &models.DataSource{Rows: []map[string]string{{"u": "a"}, {"u": "b"}}, Name: "users.csv"},
		Check: []models.Check{{Status: "200"}}}
	var mu sync.Mutex
	var frames []Live
	res, err := Run(context.Background(), "held", cfg, eps, Options{LiveEvery: 50 * time.Millisecond, OnLive: func(l Live) {
		mu.Lock()
		frames = append(frames, l)
		mu.Unlock()
	}})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	held := func(where string, checks []models.CheckStat, data []models.DataReport) {
		if len(checks) > 1 || len(checks) == 1 && (strings.Contains(checks[0].Name, "injected") || checks[0].Fails < 0) {
			t.Errorf("%s: checks %+v", where, checks)
		}
		if len(data) > 1 || len(data) == 1 && (data[0].Source != "users.csv" || data[0].Used < 0 || strings.ContainsAny(data[0].Note+strings.Join(data[0].Columns, ""), "\x1b\x07\r")) {
			t.Errorf("%s: data %+v", where, data)
		}
	}
	sawLive := false
	for _, l := range frames {
		held("live", l.Checks, l.Data)
		sawLive = sawLive || len(l.Checks) > 0
	}
	if !sawLive {
		t.Error("no live frame carried the agent's checks")
	}
	held("result", res.Final.Checks, res.Final.Data)
	if len(res.Final.Checks) != 1 || res.Final.Checks[0].Passes == 0 {
		t.Errorf("the real check counts were lost: %+v", res.Final.Checks)
	}
}

// An agent's error text reaches the controller's terminal without control
// characters and bounded in length.
func TestAgentTextIsPrintable(t *testing.T) {
	for in, want := range map[string]string{
		"plain error":                  "plain error",
		"a\x1b[31mred\x1b[0m\r\n\tb":   "a[31mred[0mb",
		"bell\x07 osc\x1b]0;t\x07":     "bell osc]0;t",
		"c1\u0085\u009b31m line\u2028": "c131m line",
		"bad utf8 \xff\xfe ok":         "bad utf8  ok",
	} {
		if got := agentText(in, 100); got != want {
			t.Errorf("agentText(%q) = %q, want %q", in, got, want)
		}
	}
	long := strings.Repeat("é", 1000)
	if got := agentText(long, 9); got != strings.Repeat("é", 4) {
		t.Errorf("cut %q, want 4 whole characters", got)
	}
}

// Everything else an agent sends as text or as keys is held too, live and
// in the result: error kinds (escape sequences removed, at most 64 per
// agent, the rest counted as "other kinds"), status codes (0-999, at most
// 64), the phase, steps the config does not have, samples, the stream kind,
// the environment and the agent's version (hello). Counts never go below
// zero, and the request totals still add up.
func TestControllerHoldsAgentTextAndKinds(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	t.Cleanup(srv.Close)
	evil := "\x1b[2J\x1b]0;owned\x07\r\n"
	kinds := func(base map[string]int64) map[string]int64 {
		out := map[string]int64{}
		for k, n := range base {
			out[k] = n
		}
		for i := range 500 {
			out[fmt.Sprintf("kind %03d %s", i, evil)] = 1
		}
		out["negative"+evil] = -1 << 40
		return out
	}
	codes := func(base map[int]int64) map[int]int64 {
		out := map[int]int64{-5: 1, 1000: 1, 70000: 1}
		for k, n := range base {
			out[k] = n
		}
		for i := range 200 {
			out[100+i] = 1
		}
		return out
	}
	edit := func(m *Message) {
		switch {
		case m.Type == MsgHello:
			m.Agent = "0.15.0" + evil
		case m.Snapshot != nil:
			m.Snapshot.Phase = "measure" + evil
			m.Snapshot.Errors, m.Snapshot.StatusCodes = kinds(m.Snapshot.Errors), codes(m.Snapshot.StatusCodes)
		case m.Partial != nil:
			p := m.Partial
			p.Errors, p.StatusCodes = kinds(p.Errors), codes(p.StatusCodes)
			p.Steps = append(p.Steps, loadtest.PartialStep{Name: "extra" + evil, OK: 5, Errors: kinds(nil)})
			for i := range p.Samples {
				p.Samples[i].Error = "sample" + evil
			}
			for range 3 * loadtest.MaxSamples {
				p.Samples = append(p.Samples, models.Sample{Error: evil})
			}
			if p.Environment != nil {
				p.Environment.OS, p.Environment.GoVersion = "linux"+evil, strings.Repeat("go", 10000)
			}
		}
	}
	opts := AgentOptions{Limits: testLimits(true), Progress: 100 * time.Millisecond}
	cfg := models.TestConfig{URL: srv.URL + "/", Method: "GET", DurationSeconds: 1, Workers: 1, TimeoutSeconds: 5}
	var mu sync.Mutex
	var frames []Live
	res, err := Run(context.Background(), "held-text", cfg, []Endpoint{tamperedAgent(t, opts, edit)}, Options{LiveEvery: 50 * time.Millisecond,
		OnLive: func(l Live) {
			mu.Lock()
			frames = append(frames, l)
			mu.Unlock()
		}})
	if err != nil {
		t.Fatal(err)
	}
	clean := func(where, s string) {
		if strings.ContainsAny(s, "\x1b\x07\r\n") || len(s) > maxAgentError {
			t.Errorf("%s: %q reached the controller", where, s)
		}
	}
	held := func(where string, errs map[string]int64, codes map[int]int64) {
		if len(errs) > maxAgentKinds {
			t.Errorf("%s: %d error kinds, want at most %d", where, len(errs), maxAgentKinds)
		}
		for k, n := range errs {
			clean(where+" error kind", k)
			if n < 0 {
				t.Errorf("%s: %q counts %d", where, k, n)
			}
		}
		if len(codes) > maxAgentKinds {
			t.Errorf("%s: %d status codes", where, len(codes))
		}
		for c := range codes {
			if c < 0 || c > 999 {
				t.Errorf("%s: status code %d", where, c)
			}
		}
	}
	mu.Lock()
	for _, l := range frames {
		held("live", l.Errors, l.StatusCodes)
		clean("live phase", l.Phase)
		for _, a := range l.Agents {
			clean("live agent status", a.Status)
		}
	}
	mu.Unlock()
	m := res.Final.Metrics
	held("result", m.Errors, m.StatusCodes)
	if m.Errors[agentOtherKinds] == 0 {
		t.Errorf("the kinds over the bound were not counted: %v", m.Errors)
	}
	if len(res.Final.Steps) != 0 {
		t.Errorf("a single-URL run got the agent's steps: %+v", res.Final.Steps)
	}
	if len(res.Final.Samples) > loadtest.MaxSamples {
		t.Errorf("%d samples", len(res.Final.Samples))
	}
	for _, s := range res.Final.Samples {
		clean("sample", s.Error)
	}
	clean("agent version", res.Agents[0].Version)
	if e := res.Final.Environment; e != nil {
		for _, a := range e.Agents {
			clean("agent env", a.BrenchVersion+a.OS+a.Arch)
			if len(a.OS) > maxAgentShort {
				t.Errorf("agent OS %d bytes", len(a.OS))
			}
		}
	}
	if m.TotalRequests == 0 || m.SuccessfulRequests+m.FailedRequests != m.TotalRequests {
		t.Errorf("totals: %+v", m)
	}
}
