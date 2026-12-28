package mcp

import (
	"strings"
	"testing"
)

// Bad params get a message a client can act on, without Go type names.
func TestBadParamsArePlain(t *testing.T) {
	c := startInProcess(t, Options{})
	for _, tc := range []struct {
		method string
		params any
		want   string
	}{
		{"tools/call", "x", "tools/call: params must be a JSON object, not a string"},
		{"tools/call", []int{1}, "params must be a JSON object, not an array"},
		{"tools/call", map[string]any{"name": 5}, `params "name" must be a string, not a number`},
		{"initialize", 7, "initialize: params must be a JSON object, not a number"},
	} {
		m := c.call(tc.method, tc.params)
		if m.Error == nil || !strings.Contains(m.Error.Message, tc.want) || strings.Contains(m.Error.Message, "Go ") || strings.Contains(m.Error.Message, "jsontext") {
			t.Errorf("%s %v: %+v, want %q", tc.method, tc.params, m.Error, tc.want)
		}
	}
	for _, tc := range []struct {
		args any
		want string
	}{
		{"x", "list_runs: invalid arguments: need a JSON object, not a string"},
		{map[string]any{"limit": "5"}, `invalid arguments: "limit" must be a whole number, not a string`},
		{map[string]any{"nope": 1}, `unknown field "nope"`},
	} {
		r := c.tool("list_runs", tc.args)
		if !r.IsError || !strings.Contains(r.Content[0].Text, tc.want) || strings.Contains(r.Content[0].Text, "Go ") {
			t.Errorf("%v: %+v, want %q", tc.args, r, tc.want)
		}
	}
}
