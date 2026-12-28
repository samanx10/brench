package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// Unknown keys in a start body were dropped: "rate" or "duration": "3s"
// started a closed-loop run at full speed, or for the default 10 s.
func TestStartBodiesRefuseUnknownKeys(t *testing.T) {
	h := llmTestServer(t, false, t.TempDir())
	cases := []struct {
		path, body, want string
	}{
		{"/api/tests", `{"url":"https://example.com/","rate":100}`, `unknown field "rate"`},
		{"/api/tests", `{"url":"https://example.com/","duration":"3s"}`, `"durationSeconds"`},
		{"/api/tests", `{"url":"https://example.com/","allowPrivate":true}`, `the server decides`},
		{"/api/tests", `{"url":"https://example.com/","vars":{"a":"b"}}`, `"vars" is a config-file key`},
		{"/api/find", `{"url":"https://example.com/","slo":"p99<1s","steps":4}`, `unknown field "steps"`},
		{"/api/compare", `{"targetA":"https://a.example/","targetB":"https://b.example/","requestsPerSecond":100}`, `"requestsPerSecond" goes inside "base"`},
		{"/api/compare", `{"targetA":"https://a.example/","targetB":"https://b.example/","base":{"rps":100}}`, `base: unknown field "rps"`},
		{"/api/llm", `{"baseUrl":"https://api.example.com/v1","model":"m","levels":[1,2]}`, `unknown field "levels"`},
	}
	for _, tc := range cases {
		code, b := do(t, h, http.MethodPost, tc.path, tc.body)
		var got struct{ Error string }
		_ = json.Unmarshal(b, &got)
		if code != http.StatusBadRequest || !strings.Contains(got.Error, tc.want) {
			t.Errorf("%s %s: %d %s, want 400 with %s", tc.path, tc.body, code, b, tc.want)
		}
	}
}

// Every key the web UI sends (web/js/config.js collectConfig, proto.js,
// find.js readForm, compare.js, llm.js) and the ignored "$schema" and x-*
// keys still pass the check.
func TestStartBodiesKeepUIKeys(t *testing.T) {
	run := []string{"name", "url", "method", "headers", "body", "protocol", "websocket", "grpc", "executor",
		"durationSeconds", "warmupSeconds", "rampUpSeconds", "timeoutSeconds", "maxInFlight", "requestsPerSecond",
		"workers", "stages", "maxDialsPerSec", "arrival", "trace", "traceUrl", "assertions", "slo", "data", "check",
		"scenario", "tls", "http", "connection", "$schema", "x-note", "URL", "RequestsPerSecond"}
	for _, k := range run {
		if bad := unknownKey([]byte(`{"`+k+`":null}`), &models.TestConfig{}); bad != "" {
			t.Errorf("run key %q refused", k)
		}
	}
	for _, k := range []string{"url", "method", "slo", "headers", "body", "start", "max", "stepSeconds", "warmupSeconds", "precision", "name", "maxSteps"} {
		if bad := unknownKey([]byte(`{"`+k+`":null}`), &findRequest{}); bad != "" {
			t.Errorf("find key %q refused", k)
		}
	}
	for _, k := range []string{"base", "targetA", "targetB", "labelA", "labelB", "rounds", "roundSeconds", "alpha", "minChange", "untilConfident", "maxRounds"} {
		if bad := unknownKey([]byte(`{"`+k+`":null}`), &models.VsConfig{}); bad != "" {
			t.Errorf("compare key %q refused", k)
		}
	}
	var llmBody struct {
		models.LLMConfig
		Name string `json:"name"`
	}
	for _, k := range []string{"baseUrl", "model", "concurrency", "requestsPerLevel", "durationSeconds", "maxTokens", "prompt", "promptSet", "name"} {
		if bad := unknownKey([]byte(`{"`+k+`":null}`), &llmBody); bad != "" {
			t.Errorf("llm key %q refused", k)
		}
	}
}
