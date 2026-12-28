package mcp

import (
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// brench mcp has no --allow-loopback flag: a refused loopback target must
// name ALLOW_LOOPBACK in the server's environment instead.
func TestLoopbackHintNamesWhatMCPTakes(t *testing.T) {
	c := startInProcess(t, Options{Limits: models.DefaultLimits()})
	r := c.tool("run_benchmark", map[string]any{"url": "http://127.0.0.1:1/", "durationSeconds": 1, "allowPrivate": true})
	if !r.IsError {
		t.Fatalf("loopback target allowed: %+v", r.Content)
	}
	text := r.Content[0].Text
	if strings.Contains(text, "--allow-loopback") {
		t.Errorf("hint names a flag brench mcp does not have:\n%s", text)
	}
	if !strings.Contains(text, "ALLOW_LOOPBACK=true in its environment") {
		t.Errorf("hint does not say how to allow this machine only:\n%s", text)
	}
}
