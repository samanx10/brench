package loadtest

import (
	"fmt"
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
	if n := fr.Metrics.TotalRequests; n < 8 || n > 11 {
		t.Fatalf("1 worker with 100 ms think time for 1 s sent %d requests, want ~10", n)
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
	if fr.Steps[0].Requests != 200 || fr.Steps[1].Requests != 200 || srv.bad.Load() != 0 {
		t.Fatalf("200 iterations of 2 steps: %+v (bad %d)", fr.Steps, srv.bad.Load())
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
	a, b := fr.Steps[0].Requests, fr.Steps[1].Requests
	if ratio := float64(a) / float64(b); ratio < 2.5 || ratio > 3.5 {
		t.Fatalf("weights 3:1 gave %d:%d", a, b)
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
