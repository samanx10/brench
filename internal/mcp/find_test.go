package mcp

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/find"
	"github.com/samanx10/brench/internal/models"
)

// kneeTarget answers at once up to 120 requests in the last second and in
// 300 ms above that.
func kneeTarget(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var seen []time.Time
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
		_, _ = io.WriteString(w, "ok")
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return "http://" + ln.Addr().String()
}

func TestFindRateArgs(t *testing.T) {
	lim := models.DefaultLimits()
	lim.AllowPrivate = true
	c := startInProcess(t, Options{Limits: lim})
	url := "http://127.0.0.1:1/"
	cases := []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"url": url}, "slo is required"},
		{map[string]any{"url": url, "slo": "rps>10"}, "find sets the rate"},
		{map[string]any{"url": url, "slo": "p99<1s", "start": 200, "max": 100}, "max 100 is below start 200"},
		{map[string]any{"url": url, "slo": "p99<1s", "max": lim.MaxRPS + 1}, fmt.Sprintf("over the rate limit of %d", lim.MaxRPS)},
		{map[string]any{"url": url, "slo": "p99<1s", "precision": 0.9}, "precision must be between"},
		{map[string]any{"url": url, "slo": "p99<1s", "durationSeconds": 5}, "unknown field"},
		{map[string]any{"slo": "p99<1s"}, "url is required"},
		{map[string]any{"url": url, "slo": "p99<1s"}, "allowPrivate"},
	}
	for _, tc := range cases {
		r := c.tool("find_rate", tc.args)
		if !r.IsError || !strings.Contains(r.Content[0].Text, tc.want) {
			t.Errorf("%v: isError %v %q, want %q", tc.args, r.IsError, r.Content[0].Text, tc.want)
		}
	}
}

// find_rate brackets the knee like brench find, returns find.Result and
// sends one progress notification per step.
func TestFindRateAgainstServer(t *testing.T) {
	if testing.Short() {
		t.Skip("runs several 1 s steps")
	}
	lim := models.DefaultLimits()
	lim.AllowPrivate = true
	c := startInProcess(t, Options{Limits: lim, Version: "v9.9.9"})
	url := kneeTarget(t)
	c.id++
	c.send(map[string]any{"jsonrpc": "2.0", "id": c.id, "method": "tools/call", "params": map[string]any{
		"name": "find_rate",
		"arguments": map[string]any{"url": url + "/?token=secret", "slo": "p99<150ms", "start": 40, "max": 400, "stepSeconds": 1, "warmupSeconds": 1,
			"precision": 0.2, "allowPrivate": true},
		"_meta": map[string]any{"progressToken": "f1"},
	}})
	progress := 0
	var reply rpcMsg
	for {
		line, err := c.out.ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}
		var m rpcMsg
		if err := json.Unmarshal(line, &m); err != nil {
			t.Fatal(err)
		}
		if m.Method == "notifications/progress" {
			progress++
			continue
		}
		reply = m
		break
	}
	var r callResult
	if err := json.Unmarshal(reply.Result, &r); err != nil {
		t.Fatal(err)
	}
	var res find.Result
	if err := json.Unmarshal(r.Structured, &res); err != nil || r.IsError {
		t.Fatalf("%v %s", err, r.Content[0].Text)
	}
	if res.Status != find.StatusFound || res.Sustains < 20 || res.Sustains > 160 || res.StepSeconds != 1 || res.WarmupSec != 1 {
		t.Fatalf("status %s sustains %d steps %+v", res.Status, res.Sustains, res.Steps)
	}
	if progress != len(res.Steps) {
		t.Errorf("%d progress notifications for %d steps", progress, len(res.Steps))
	}
	if strings.Contains(string(r.Structured), "secret") || strings.Contains(r.Content[0].Text, "secret") {
		t.Error("the URL's token leaked into the result")
	}
	if res.Environment == nil || res.Environment.BrenchVersion != "v9.9.9" {
		t.Errorf("environment %+v", res.Environment)
	}
	if !strings.Contains(r.Content[0].Text, "Verdict: Sustains") {
		t.Errorf("text:\n%s", r.Content[0].Text)
	}
}
