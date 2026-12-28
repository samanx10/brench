package mcp

import (
	"encoding/json"
	"strings"
	"testing"
)

// explain_result on an LLM run or a comparison (both carry schemaVersion)
// said "no requests completed"; it now says what the file is.
func TestExplainRefusesOtherKinds(t *testing.T) {
	c := startInProcess(t, Options{})
	for _, doc := range []string{
		`{"schemaVersion":2,"id":"llm-1","status":"completed","levels":[{"concurrency":1,"requests":5}],"verdict":"ok"}`,
		`{"schemaVersion":2,"id":"cmp-1","status":"completed","a":{"label":"A"},"b":{"label":"B"},"metrics":[],"verdict":"same"}`,
	} {
		r := c.tool("explain_result", map[string]any{"report": json.RawMessage(doc)})
		if !r.IsError || !strings.Contains(r.Content[0].Text, "LLM run or a comparison") {
			t.Errorf("%.30s: %+v", doc, r.Content)
		}
	}
}
