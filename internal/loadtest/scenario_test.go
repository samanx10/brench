package loadtest

import (
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// scenarioServer issues ids and tokens on /login and checks on /item that the
// caller sent back the id and token it was given.
type scenarioServer struct {
	*httptest.Server
	next             atomic.Int64
	mu               sync.Mutex
	issued           map[string]string // id -> token
	good, bad, items atomic.Int64
}

func newScenarioServer(t *testing.T) *scenarioServer {
	s := &scenarioServer{issued: map[string]string{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			n := s.next.Add(1)
			id, tok := strconv.FormatInt(n, 10), fmt.Sprintf("t-%d", n)
			s.mu.Lock()
			s.issued[id] = tok
			s.mu.Unlock()
			fmt.Fprintf(w, `{"data": {"id": %s, "token": %q}}`, id, tok)
		case "/item":
			s.items.Add(1)
			s.mu.Lock()
			want, ok := s.issued[r.URL.Query().Get("id")]
			s.mu.Unlock()
			if !ok || r.Header.Get("Authorization") != "Bearer "+want {
				s.bad.Add(1)
				w.WriteHeader(401)
				return
			}
			s.good.Add(1)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func TestSequenceScenarioExtractsAndOrdersSteps(t *testing.T) {
	srv := newScenarioServer(t)
	cfg := models.TestConfig{
		URL: srv.URL, DurationSeconds: 1, Workers: 4, TimeoutSeconds: 5,
		Scenario: &models.Scenario{Mode: models.ScenarioSequence, Steps: []models.Step{
			{Name: "login", Method: "POST", URL: srv.URL + "/login", Body: `{"user":"u{{.RandInt}}"}`,
				Extract: map[string]string{"id": "data.id", "token": "data.token"}},
			{URL: srv.URL + "/item?id={{.Vars.id}}", Headers: map[string]string{"Authorization": "Bearer {{.Vars.token}}"}},
		}},
	}
	fr := runEngine(t, cfg)
	if srv.bad.Load() != 0 || srv.good.Load() == 0 {
		t.Fatalf("server saw %d good and %d bad item requests: extracted values did not flow", srv.good.Load(), srv.bad.Load())
	}
	if len(fr.Steps) != 2 || fr.Steps[0].Name != "login" || fr.Steps[1].Name != "GET /item" {
		t.Fatalf("steps %+v", fr.Steps)
	}
	if fr.Steps[0].Requests != fr.Steps[1].Requests || fr.Steps[0].Requests == 0 {
		t.Fatalf("every iteration runs both steps: %d vs %d", fr.Steps[0].Requests, fr.Steps[1].Requests)
	}
	if fr.Steps[0].Requests+fr.Steps[1].Requests != fr.Metrics.TotalRequests {
		t.Fatalf("step requests do not add up to %d", fr.Metrics.TotalRequests)
	}
	if fr.Steps[1].Failed != 0 || fr.Steps[1].StatusCodes[200] != fr.Steps[1].Requests {
		t.Fatalf("item step %+v", fr.Steps[1])
	}
	if fr.Steps[1].Latency.Count != fr.Steps[1].Requests {
		t.Fatalf("step latency count %d", fr.Steps[1].Latency.Count)
	}
	seen := map[string]bool{}
	for _, s := range fr.Samples {
		seen[s.Step] = true
	}
	if !seen["login"] || !seen["GET /item"] {
		t.Fatalf("samples carry step names: %v", seen)
	}
}

func TestSequenceThinkTime(t *testing.T) {
	srv := newScenarioServer(t)
	cfg := models.TestConfig{
		URL: srv.URL, DurationSeconds: 1, Workers: 1, TimeoutSeconds: 5,
		Scenario: &models.Scenario{Mode: models.ScenarioSequence, Steps: []models.Step{
			{URL: srv.URL + "/login", Extract: map[string]string{"id": "data.id"}, ThinkTimeMs: 100},
		}},
	}
	fr := runEngine(t, cfg)
	// Think time caps the count (at most ~10 in 1 s); a starved or -race run
	// can only send fewer, so the lower bound just checks the loop ran.
	if n := fr.Metrics.TotalRequests; n < 2 || n > 11 {
		t.Fatalf("1 worker with 100 ms think time for 1 s sent %d requests, want 2..11 (~10)", n)
	}
	// Think time is not latency. If it were counted, every request would
	// take at least 100 ms, so the median settles it; the tail is left out
	// because one slow request on a busy machine says nothing about think time.
	if fr.Latency.P50 >= 100 {
		t.Fatalf("p50 %.1f ms includes think time", fr.Latency.P50)
	}
}

func TestSequenceAtConstantRate(t *testing.T) {
	srv := newScenarioServer(t)
	cfg := models.TestConfig{
		URL: srv.URL, DurationSeconds: 2, RequestsPerSecond: 100, Workers: 10, TimeoutSeconds: 5,
		Scenario: &models.Scenario{Mode: models.ScenarioSequence, Steps: []models.Step{
			{URL: srv.URL + "/login", Extract: map[string]string{"id": "data.id", "token": "data.token"}},
			{URL: srv.URL + "/item?id={{.Vars.id}}", Headers: map[string]string{"Authorization": "Bearer {{.Vars.token}}"}},
		}},
	}
	fr := runEngine(t, cfg)
	// 2 s at 100/s schedules 200 iterations. On a busy machine (a shared CI
	// runner under -race) a few may find all 10 workers busy and be counted
	// as dropped, never silently skipped; an iteration started near the end
	// can be cut off between its steps. The engine invariants are exact.
	login, item := fr.Steps[0].Requests, fr.Steps[1].Requests
	dropped := fr.Metrics.DroppedIterations
	if login+dropped != 200 || login < 100 {
		t.Fatalf("200 scheduled iterations: %d started + %d dropped (steps %+v)", login, dropped, fr.Steps)
	}
	if item > login || login-item > int64(cfg.Workers) {
		t.Fatalf("every started iteration runs step 2 unless cut off at the end: login %d, item %d", login, item)
	}
	if srv.bad.Load() != 0 {
		t.Fatalf("%d requests carried a wrong id or token", srv.bad.Load())
	}
}

func TestWeightedScenarioAndLegacyExtractor(t *testing.T) {
	srv := newScenarioServer(t)
	cfg := models.TestConfig{
		URL: srv.URL, DurationSeconds: 1, Workers: 2, TimeoutSeconds: 5,
		Scenario: &models.Scenario{Steps: []models.Step{
			{URL: srv.URL + "/login", Weight: 3, Extractor: "data.id"},
			{URL: srv.URL + "/item?id={{.Prev.value}}", Weight: 1},
		}},
	}
	fr := runEngine(t, cfg)
	if fr.Test.Config.Scenario.Mode != models.ScenarioWeighted {
		t.Fatalf("mode %q", fr.Test.Config.Scenario.Mode)
	}
	// Each pick is an independent draw with P(login) = 3/4, so a/(a+b) is
	// binomial: allow 4.5 standard deviations (a false failure about once in
	// 150,000 runs) instead of a fixed ratio band, which failed on CI at
	// 209:88 (2.4:1, under 2 sd) once a slow runner sent only 297 requests.
	a, b := fr.Steps[0].Requests, fr.Steps[1].Requests
	n := float64(a + b)
	if n < 50 {
		t.Fatalf("only %d weighted picks in 1 s", a+b)
	}
	if share, sd := float64(a)/n, math.Sqrt(0.75*0.25/n); math.Abs(share-0.75) > 4.5*sd {
		t.Fatalf("weights 3:1 gave %d:%d (login share %.3f, want 0.75 ± %.3f)", a, b, share, 4.5*sd)
	}
	// {{.Prev.value}} is the last extracted id: once a worker has logged in, its
	// item requests reach the server with a valid id (no token is sent, so it
	// answers 401). Item requests a worker picks before its first login render
	// "<no value>" and get 400. Weighted picks are random, so a worker can pick
	// the item step several times before its first login (p = 1/4 each time);
	// only "every item request is a 401 or one of those few 400s" is guaranteed.
	sc := fr.Steps[1].StatusCodes
	if sc[401]+sc[400] != b || sc[400] > 20 || srv.items.Load() != sc[401] {
		t.Fatalf("item step %+v, server saw %d", fr.Steps[1], srv.items.Load())
	}
}

func TestTemplatesAreCompiledOnce(t *testing.T) {
	st, err := prepareStep("post", "http://x/{{.Vars.id}}", map[string]string{"X-Run": "a"}, map[string]string{"Authorization": "Bearer {{.Vars.t}}", "Host": "api.example"}, `{"n":{{.RandInt}}}`, "")
	if err != nil {
		t.Fatal(err)
	}
	if st.urlTmpl == nil || st.bodyTmpl == nil || st.headerTmpls["Authorization"] == nil {
		t.Fatalf("templates not compiled: %+v", st)
	}
	if st.method != "POST" || st.host != "api.example" || st.header.Get("Content-Type") != "application/json" || st.header.Get("X-Run") != "a" {
		t.Fatalf("static parts: %+v", st)
	}
	// Literal braces that are not a template are sent as they are.
	st, _ = prepareStep("POST", "http://x/", nil, nil, `{"a": "{{not a template"}`, "")
	if st.bodyTmpl != nil {
		t.Fatal("unparsable template must be treated as literal text")
	}
	if displayPath("http://x/{{.Vars.id}}/items?q=1") != "/{{.Vars.id}}/items" {
		t.Fatalf("display path %q", displayPath("http://x/{{.Vars.id}}/items?q=1"))
	}
	_ = time.Second
}

// A later step whose request cannot be built (a raw value with a newline
// in its URL) fails as "invalid request" with its own zero latency. It has
// no slot of its own, and recording it against a zero due time made its
// latency 292 years: p99 9.2e12 ms, and the request missing from every
// per-second window.
func TestInvalidLaterStepLatency(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"v":"a\nb"}`))
	}))
	defer srv.Close()
	cfg := models.TestConfig{DurationSeconds: 1, Workers: 1, TimeoutSeconds: 5, RequestsPerSecond: 5, Scenario: &models.Scenario{Mode: models.ScenarioSequence, Steps: []models.Step{
		{Name: "get", Method: "GET", URL: srv.URL + "/j", Extract: map[string]string{"v": "v"}},
		{Name: "bad", Method: "GET", URL: srv.URL + "/x?q={{raw .Vars.v}}"},
	}}}
	fr := runEngine(t, cfg)
	if fr.Errors["invalid request"] == 0 {
		t.Fatalf("no invalid requests: %v", fr.Errors)
	}
	if fr.Latency.Max > 1000 || fr.Steps[1].Latency.Max > 1000 {
		t.Fatalf("max latency %v ms (bad step %v ms): an unsent request took no time", fr.Latency.Max, fr.Steps[1].Latency.Max)
	}
	var inWindows int64
	for _, iv := range fr.Intervals {
		inWindows += iv.Requests
	}
	if inWindows != fr.Metrics.TotalRequests {
		t.Fatalf("windows hold %d of %d requests", inWindows, fr.Metrics.TotalRequests)
	}
}
