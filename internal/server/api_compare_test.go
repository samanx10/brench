package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/samanx10/brench/internal/compare"
	"github.com/samanx10/brench/internal/config"
	"github.com/samanx10/brench/internal/models"
)

func TestCompareAPI(t *testing.T) {
	if testing.Short() {
		t.Skip("real 6 s comparison")
	}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer target.Close()

	cfg := config.Default()
	cfg.Limits.AllowPrivate = true
	cfg.StorePath = filepath.Join(t.TempDir(), "runs.json")
	s := NewWithConfig(cfg, nil)
	api := httptest.NewServer(s.Handler())
	defer api.Close()

	body, _ := json.Marshal(models.VsConfig{
		Base:    models.TestConfig{Workers: 2, Headers: map[string]string{"Authorization": "Bearer secret"}},
		TargetA: target.URL + "/a", TargetB: target.URL + "/b",
		Rounds: 3, RoundSeconds: 1,
	})
	resp, err := http.Post(api.URL+"/api/compare", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var created struct{ ID string }
	_ = json.NewDecoder(resp.Body).Decode(&created)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || created.ID == "" {
		t.Fatalf("create: %d %+v", resp.StatusCode, created)
	}

	// One active run at a time, shared with tests.
	tb, _ := json.Marshal(models.TestConfig{URL: target.URL, DurationSeconds: 1})
	resp, _ = http.Post(api.URL+"/api/tests", "application/json", bytes.NewReader(tb))
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("test during comparison: %d, want 409", resp.StatusCode)
	}
	resp, _ = http.Post(api.URL+"/api/compare", "application/json", bytes.NewReader(body))
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("second comparison: %d, want 409", resp.StatusCode)
	}

	// Progress over the WebSocket, then the result frame.
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(api.URL, "http")+"/ws/compare/"+created.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	var sawProgress bool
	var final compareMessage
	_ = ws.SetReadDeadline(time.Now().Add(30 * time.Second))
	for {
		var m compareMessage
		if err := ws.ReadJSON(&m); err != nil {
			t.Fatalf("ws read: %v", err)
		}
		if m.Type == "progress" && m.Progress != nil && m.Progress.Steps == 6 {
			sawProgress = true
		}
		if m.Type == "result" {
			final = m
			break
		}
	}
	if !sawProgress || final.Comparison == nil || final.Comparison.Status != models.StatusCompleted {
		t.Fatalf("progress %v final %+v", sawProgress, final.Comparison)
	}

	// Persisted (wait for the finish goroutine) and listed, without secrets.
	var got models.Comparison
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, _ = http.Get(api.URL + "/api/compare/" + created.ID)
		raw := new(bytes.Buffer)
		_, _ = raw.ReadFrom(resp.Body)
		resp.Body.Close()
		if strings.Contains(raw.String(), "secret") {
			t.Fatal("auth header served")
		}
		_ = json.Unmarshal(raw.Bytes(), &got)
		if _, saved := s.compares().store.Get(created.ID); saved || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got.ID != created.ID || len(got.A.Rounds) != 3 || len(got.Metrics) != 6 {
		t.Fatalf("get: %+v", got)
	}
	resp, _ = http.Get(api.URL + "/api/compare")
	var list struct {
		Comparisons []models.Comparison
		Total       int
	}
	_ = json.NewDecoder(resp.Body).Decode(&list)
	resp.Body.Close()
	if list.Total != 1 || len(list.Comparisons) != 1 || list.Comparisons[0].A.Result.Histogram != nil {
		t.Fatalf("list: %+v", list)
	}
	// A new server on the same store path sees it (persisted to compares.json).
	s2 := NewWithConfig(cfg, nil)
	if _, ok := s2.compares().store.Get(created.ID); !ok {
		t.Fatal("comparison not persisted")
	}
	// Test history is untouched.
	if n := s2.Store().Count(); n != 0 {
		t.Fatalf("test history has %d entries", n)
	}
}

func TestCompareAPIValidation(t *testing.T) {
	s := New(models.DefaultLimits(), nil)
	api := httptest.NewServer(s.Handler())
	defer api.Close()
	for _, body := range []string{`{`, `{"targetA":"http://127.0.0.1:1/","targetB":"http://127.0.0.1:2/"}`, `{"targetA":"https://example.com/"}`} {
		resp, err := http.Post(api.URL+"/api/compare", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", body, resp.StatusCode)
		}
	}
	resp, _ := http.Get(api.URL + "/api/compare/nope")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("missing id: %d", resp.StatusCode)
	}
}

func TestCompareAPIUntilConfidentValidation(t *testing.T) {
	l := models.DefaultLimits()
	l.AllowPrivate = true
	s := New(l, nil)
	api := httptest.NewServer(s.Handler())
	defer api.Close()
	for body, want := range map[string]string{
		`{"targetA":"http://127.0.0.1:1/","targetB":"http://127.0.0.1:2/","maxRounds":20}`:                                          "--max-rounds needs --until-confident",
		`{"targetA":"http://127.0.0.1:1/","targetB":"http://127.0.0.1:2/","untilConfident":true,"rounds":8,"maxRounds":6}`:          "out of range",
		`{"targetA":"http://127.0.0.1:1/","targetB":"http://127.0.0.1:2/","untilConfident":true,"maxRounds":100,"roundSeconds":60}`: "over the",
	} {
		resp, err := http.Post(api.URL+"/api/compare", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(b), want) {
			t.Errorf("%s: %d %s, want 400 with %q", body, resp.StatusCode, b, want)
		}
	}
}

// A fixed comparison needs 3 rounds a side, as brench vs: refused before any
// load, not run and then reported as "not enough rounds".
func TestCompareAPIRefusesTooFewRounds(t *testing.T) {
	l := models.DefaultLimits()
	l.AllowPrivate = true
	s := New(l, nil)
	api := httptest.NewServer(s.Handler())
	defer api.Close()
	for _, body := range []string{
		`{"targetA":"http://127.0.0.1:1/","targetB":"http://127.0.0.1:2/","rounds":1}`,
		`{"targetA":"http://127.0.0.1:1/","targetB":"http://127.0.0.1:2/","rounds":2}`,
	} {
		resp, err := http.Post(api.URL+"/api/compare", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(b), "too few to compare: use 3 or more") {
			t.Errorf("%s: %d %s, want 400 too few", body, resp.StatusCode, b)
		}
	}
	// with untilConfident rounds is the batch per look: a small one is fine
	if err := compare.CheckRounds(2, true); err != nil {
		t.Errorf("until-confident batch of 2: %v", err)
	}
	if err := compare.CheckRounds(0, false); err != nil {
		t.Errorf("default rounds: %v", err)
	}
}
