package loadtest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// expiringMCP is a minimal MCP-like server whose sessions end after
// `after` tool calls: later calls with that session get 404.
type expiringMCP struct {
	after int
	mu    sync.Mutex
	next  int
	calls map[string]int
	inits int
	gone  int // 404s sent
}

func (m *expiringMCP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch r.URL.Path {
	case "/init":
		if r.Header.Get("Mcp-Session-Id") != "" {
			w.WriteHeader(http.StatusBadRequest) // initialize must not carry a session
			return
		}
		m.inits++
		m.next++
		id := fmt.Sprintf("s%d", m.next)
		m.calls[id] = 0
		w.Header().Set("Mcp-Session-Id", id)
		fmt.Fprint(w, `{"jsonrpc":"2.0","id":0,"result":{}}`)
	case "/call":
		id := r.Header.Get("Mcp-Session-Id")
		n, ok := m.calls[id]
		if !ok || n >= m.after {
			delete(m.calls, id)
			m.gone++
			http.Error(w, "unknown session", http.StatusNotFound)
			return
		}
		m.calls[id] = n + 1
		fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":{"content":[]}}`)
	default:
		http.NotFound(w, r)
	}
}

func TestMCPSessionRenewedOn404(t *testing.T) {
	for _, mode := range []string{models.ScenarioWeighted, models.ScenarioSequence} {
		t.Run(mode, func(t *testing.T) {
			m := &expiringMCP{after: 5, calls: map[string]int{}}
			srv := httptest.NewServer(m)
			defer srv.Close()
			session := map[string]string{"Mcp-Session-Id": "{{.Vars.session}}"}
			cfg := models.TestConfig{DurationSeconds: 20, Workers: 2, TimeoutSeconds: 5,
				Scenario: &models.Scenario{Mode: mode, Steps: []models.Step{
					{Name: "initialize", Method: "POST", URL: srv.URL + "/init", Once: true, Extract: map[string]string{"session": "header:Mcp-Session-Id"}},
					{Name: "tools/call a", Method: "POST", URL: srv.URL + "/call", Headers: session},
					{Name: "tools/call b", Method: "POST", URL: srv.URL + "/call", Headers: session},
				}}}
			fr := runData(t, cfg, 120, nil)
			var renewals, notFound, inits int64
			for _, st := range fr.Steps {
				renewals += st.SessionRenewals
				notFound += st.StatusCodes[404]
				if st.Name == "initialize" {
					inits = st.Requests
					if st.SessionRenewals != 0 {
						t.Errorf("initialize counted renewals: %+v", st)
					}
				}
			}
			m.mu.Lock()
			gone := m.gone
			m.mu.Unlock()
			if renewals == 0 || notFound == 0 {
				t.Fatalf("no renewal: renewals %d, 404s %d, steps %+v", renewals, notFound, fr.Steps)
			}
			// Every 404 is the first call after an expiry: one renewal each,
			// and every renewal is one more initialize (two users start).
			if renewals != notFound || int64(gone) != notFound {
				t.Errorf("renewals %d, 404s recorded %d, sent %d: want one renewal per 404", renewals, notFound, gone)
			}
			if inits < renewals || inits > renewals+2 {
				t.Errorf("initialize ran %d times for %d renewals (2 users)", inits, renewals)
			}
			// Without renewal every call after the 5th of a session is a 404:
			// here at most one per expiry.
			ok := fr.Metrics.TotalRequests - fr.Metrics.FailedRequests
			if ok < 3*notFound {
				t.Errorf("%d ok, %d 404s: the user kept the expired session", ok, notFound)
			}
		})
	}
}

// TestMCPSessionNotRenewedWithoutOnceSteps: with no set-up to run again a
// 404 is just a 404.
func TestMCPSessionNotRenewedWithoutOnceSteps(t *testing.T) {
	m := &expiringMCP{after: 0, calls: map[string]int{}}
	srv := httptest.NewServer(m)
	defer srv.Close()
	cfg := models.TestConfig{DurationSeconds: 20, Workers: 1, TimeoutSeconds: 5,
		Scenario: &models.Scenario{Mode: models.ScenarioWeighted, Steps: []models.Step{
			{Name: "call", Method: "POST", URL: srv.URL + "/call", Headers: map[string]string{"Mcp-Session-Id": "fixed"}},
		}}}
	fr := runData(t, cfg, 5, nil)
	if fr.Steps[0].SessionRenewals != 0 || fr.Steps[0].StatusCodes[404] != 5 {
		t.Fatalf("%+v", fr.Steps[0])
	}
}
