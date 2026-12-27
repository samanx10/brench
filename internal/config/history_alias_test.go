package config

import "testing"

func TestHistoryIsStorePath(t *testing.T) {
	c, err := ApplyFlags(Default(), []string{"--history", "h.json"})
	if err != nil || c.StorePath != "h.json" {
		t.Fatalf("--history: %v %q", err, c.StorePath)
	}
}
