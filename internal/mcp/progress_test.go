package mcp

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// MCP: "The progress value MUST increase with each notification". A run that
// drains past its planned time sent progress == total every second.
func TestProgressOnlyIncreases(t *testing.T) {
	var out bytes.Buffer
	c := &callContext{conn: &conn{srv: &Server{log: silentLogger()}, out: &out}, progressToken: json.RawMessage(`"p"`)}
	for _, v := range []float64{1, 2, 2, 3, 3, 3, 2.5} {
		c.progress(v, 3, "x")
	}
	var got []float64
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var m struct {
			Params struct{ Progress float64 } `json:"params"`
		}
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatal(err)
		}
		got = append(got, m.Params.Progress)
	}
	if len(got) != 3 || got[0] != 1 || got[1] != 2 || got[2] != 3 {
		t.Fatalf("progress values %v, want [1 2 3]", got)
	}
}
