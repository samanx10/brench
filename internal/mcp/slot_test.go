package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// Two load tools called at once (agents often call tools in parallel)
// would measure each other's load: the second is refused, like a second
// run in brench serve, and says what is running.
func TestOneLoadAtATime(t *testing.T) {
	lim := models.DefaultLimits()
	lim.AllowPrivate = true
	c := startInProcess(t, Options{Limits: lim})
	url := target(t)
	args := map[string]any{"url": url, "durationSeconds": 2, "requestsPerSecond": 50, "allowPrivate": true, "save": false}
	c.send(map[string]any{"jsonrpc": "2.0", "id": 101, "method": "tools/call", "params": map[string]any{"name": "run_benchmark", "arguments": args, "_meta": map[string]any{"progressToken": "first"}}})
	// Tool calls run concurrently: send the second only once the first
	// reports progress, so it is the first that holds the slot.
	got := map[string]callResult{}
	for sent := false; len(got) < 2; {
		line, err := c.out.ReadBytes('\n')
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		var m rpcMsg
		if err := json.Unmarshal(line, &m); err != nil {
			t.Fatal(err)
		}
		if m.Method == "notifications/progress" && !sent {
			sent = true
			c.send(map[string]any{"jsonrpc": "2.0", "id": 102, "method": "tools/call", "params": map[string]any{"name": "find_rate", "arguments": map[string]any{"url": url, "slo": "p99<1s", "allowPrivate": true}}})
		}
		if m.Method != "" {
			continue
		}
		if !sent {
			t.Fatalf("call %s ended before any progress", m.ID)
		}
		var r callResult
		if err := json.Unmarshal(m.Result, &r); err != nil {
			t.Fatal(err)
		}
		got[string(m.ID)] = r
	}
	if r := got["101"]; r.IsError {
		t.Fatalf("first call: %s", r.Content[0].Text)
	}
	r := got["102"]
	if !r.IsError || !strings.Contains(r.Content[0].Text, "run_benchmark is running") {
		t.Fatalf("second call during the first: isError %v %q", r.IsError, r.Content[0].Text)
	}
	// once the first is done, the slot is free again; reading tools never wait
	if r := c.tool("run_benchmark", map[string]any{"url": url, "durationSeconds": 1, "allowPrivate": true, "save": false}); r.IsError {
		t.Fatalf("after the first: %s", r.Content[0].Text)
	}
}
