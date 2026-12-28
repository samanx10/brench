package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/find"
)

func TestFindUsage(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private"}, "--slo is required"},
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private", "--slo", "p99<1s", "--rate", "100"}, "--rate is a brench run flag find does not use"},
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private", "--slo", "p99<1s", "-d", "5s"}, "--duration is a brench run flag find does not use"},
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private", "--slo", "p99<1s", "--stages", "1s:10"}, "--stages is a brench run flag"},
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private", "--slo", "rps>10"}, "find sets the rate"},
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private", "--slo", "p99<1s", "--start", "0"}, "invalid value \"0\" for --start"},
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private", "--slo", "p99<1s", "--max", "20000"}, "over the rate limit of 10000"},
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private", "--slo", "p99<1s", "--start", "500", "--max", "100"}, "--max 100 is below --start 500"},
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private", "--slo", "p99<1s", "--precision", "90%"}, "--precision must be between"},
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private", "--slo", "p99<1s", "-o", "html"}, "-o \"html\": give a format (json, md, text)"},
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private", "--slo", "p99<1s", "--step-duration"}, "flag --step-duration needs a value"},
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private", "--slo", "p99<1s", "--stpe-duration", "5s"}, "step-duration"},
		{[]string{"find", "http://127.0.0.1:1/", "--slo", "p99<1s"}, "allow-private"},
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private", "--slo", "p99<1s", "--start", "2", "--agents", "127.0.0.1:1,127.0.0.1:2,127.0.0.1:3"}, "--start 2 is below 3 req/s, the lowest rate 3 agents can share"},
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private", "--slo", "p99<1s", "--agents", "127.0.0.1:1", "--agent-insecure", "--agent-fingerprint", "sha256:" + strings.Repeat("ab", 32)}, "--agent-insecure turns TLS off"},
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private", "--slo", "p99<1s", "--agents"}, "flag --agents needs a value"},
	}
	for _, tc := range cases {
		a, out, errb := gateApp()
		if code := a.Main(tc.args); code != ExitUsage {
			t.Errorf("%v: exit %d, want 2\n%s%s", tc.args, code, out, errb)
			continue
		}
		if !strings.Contains(errb.String(), tc.want) {
			t.Errorf("%v: stderr %q missing %q", tc.args, errb.String(), tc.want)
		}
	}
	a, out, _ := gateApp()
	if code := a.Main([]string{"find", "--help"}); code != ExitOK || !strings.Contains(out.String(), "Usage: brench find URL --slo LIST") {
		t.Errorf("find --help: exit %d\n%s", code, out)
	}
	a, out, _ = gateApp()
	if code := a.Main([]string{"help", "find"}); code != ExitOK || !strings.Contains(out.String(), "--step-duration D") {
		t.Errorf("help find: exit %d\n%s", code, out)
	}
}

// A target that answers at once below 120 req/s and in 300 ms above it: the
// search must bracket 120 and exit 0 with the steps in JSON.
func TestFindAgainstServer(t *testing.T) {
	if testing.Short() {
		t.Skip("runs several 1 s steps")
	}
	// The server counts the requests of the last second: over 120 it is slow.
	var mu sync.Mutex
	var seen []time.Time
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		now := time.Now()
		seen = append(seen, now)
		for len(seen) > 0 && now.Sub(seen[0]) > time.Second {
			seen = seen[1:]
		}
		slow := len(seen) > 120
		mu.Unlock()
		if slow {
			time.Sleep(300 * time.Millisecond)
		}
		w.Write([]byte("ok"))
	}))
	defer srv.Close()
	a, out, errb := gateApp()
	code := a.Main([]string{"find", srv.URL, "--allow-private", "--slo", "p99<150ms", "--start", "40", "--max", "400",
		"--step-duration", "1s", "--warmup", "1s", "--precision", "20%", "-o", "json"})
	if code != ExitOK {
		t.Fatalf("exit %d\n%s", code, errb)
	}
	var r find.Result
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if r.Status != find.StatusFound || r.Sustains < 20 || r.Sustains > 160 || r.StepSeconds != 1 || r.WarmupSec != 1 {
		t.Fatalf("status %s sustains %d steps %+v", r.Status, r.Sustains, r.Steps)
	}
	if !strings.Contains(errb.String(), "brench find: "+srv.URL) || !strings.Contains(errb.String(), "Verdict: Sustains") {
		t.Errorf("stderr:\n%s", errb)
	}
}

// find --agents: every step comes from the agents (two in-process TLS
// agents), the result says so and the search still brackets the knee.
func TestFindWithAgents(t *testing.T) {
	if testing.Short() {
		t.Skip("runs several 1 s distributed steps")
	}
	var mu sync.Mutex
	var seen []time.Time
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		now := time.Now()
		seen = append(seen, now)
		for len(seen) > 0 && now.Sub(seen[0]) > time.Second {
			seen = seen[1:]
		}
		slow := len(seen) > 120
		mu.Unlock()
		if slow {
			time.Sleep(300 * time.Millisecond)
		}
		w.Write([]byte("ok"))
	}))
	defer srv.Close()
	a1, fp1 := tlsTestAgent(t, "127.0.0.1:0")
	a2, fp2 := tlsTestAgent(t, "127.0.0.1:0")
	a, out, errb := gateApp()
	code := a.Main([]string{"find", srv.URL, "--allow-private", "--slo", "p99<150ms", "--start", "40", "--max", "400",
		"--step-duration", "1s", "--warmup", "1s", "--precision", "20%", "-o", "json",
		"--agents", a1 + "#" + fp1 + "," + a2 + "#" + fp2, "--agent-token", "t"})
	if code != ExitOK {
		t.Fatalf("exit %d\n%s", code, errb)
	}
	var r find.Result
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if r.Status != find.StatusFound || r.Sustains < 20 || r.Sustains > 160 || r.Agents != 2 {
		t.Fatalf("status %s sustains %d agents %d steps %+v", r.Status, r.Sustains, r.Agents, r.Steps)
	}
	if r.Environment == nil || len(r.Environment.Agents) != 2 {
		t.Fatalf("environment %+v: want the two agents of the last step", r.Environment)
	}
	if !strings.Contains(errb.String(), "from 2 agents") || !strings.Contains(errb.String(), "the same --agents") {
		t.Errorf("stderr does not say the steps came from 2 agents:\n%s", errb)
	}
}

// A dead agent stops the search at the first step with exit 3, and does not
// blame the target.
func TestFindWithDeadAgent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }))
	defer srv.Close()
	ln := httptest.NewUnstartedServer(nil).Listener // a port nobody accepts on once closed
	dead := ln.Addr().String()
	ln.Close()
	a, out, errb := gateApp()
	code := a.Main([]string{"find", srv.URL, "--allow-private", "--slo", "p99<150ms", "--start", "10",
		"--step-duration", "1s", "--warmup", "0s", "--agents", dead, "--agent-token", "t", "--agent-insecure"})
	if code != ExitRunFailed {
		t.Fatalf("exit %d, want 3\n%s\n%s", code, out, errb)
	}
	if !strings.Contains(out.String()+errb.String(), "The search stopped") {
		t.Errorf("no plain stop verdict:\n%s\n%s", out, errb)
	}
}

// find, vs and gate never suggest a flag they then refuse: find suggested
// --no-live for --no-save, then refused --no-live.
func TestNoRefusedFlagSuggested(t *testing.T) {
	for _, args := range [][]string{
		{"find", "http://127.0.0.1:1/", "--slo", "p99<1s", "--no-save"},
		{"find", "http://127.0.0.1:1/", "--slo", "p99<1s", "--no-liv"},
		{"vs", "http://a.example/", "http://b.example/", "--no-sav"},
		{"gate", "--baseline", "b.json", "--dry-ru"},
	} {
		a, _, errb, _ := testApp(t)
		if code := a.Main(args); code != ExitUsage || !strings.Contains(errb.String(), "unknown flag") || strings.Contains(errb.String(), "did you mean") {
			t.Errorf("%v: exit %d, %q", args, code, errb.String())
		}
	}
	// a flag the command takes is still suggested
	usage(t, "did you mean --step-duration?", "find", "http://127.0.0.1:1/", "--slo", "p99<1s", "--step-duraton", "5s")
}
