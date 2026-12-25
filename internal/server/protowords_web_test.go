package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/protowords"
)

// protoOf in web/js/proto.js and internal/protowords are one vocabulary in two
// languages: the browser, the HTML report, the terminal and the share images
// must call the same record the same thing.
func TestWordsMatchWebProtoOf(t *testing.T) {
	type c struct {
		Cfg models.TestConfig   `json:"cfg"`
		Env *models.Environment `json:"env"`
	}
	ws := func(mode string) models.TestConfig {
		return models.TestConfig{Protocol: models.ProtocolWebSocket, WebSocket: &models.WebSocketConfig{Mode: mode}}
	}
	grpc := models.TestConfig{Protocol: models.ProtocolGRPC}
	cases := []c{
		{models.TestConfig{URL: "http://h/"}, nil},
		{ws(models.WSModeEcho), nil}, {ws(models.WSModeConnect), nil}, {ws(models.WSModeSubscribe), nil},
		{models.TestConfig{}, &models.Environment{Protocol: "websocket subscribe"}},
		{grpc, nil},
		{grpc, &models.Environment{Protocol: "grpc server-streaming"}},
		{grpc, &models.Environment{Protocol: "grpc client-streaming"}},
		{grpc, &models.Environment{Protocol: "grpc bidi-streaming"}},
		{models.TestConfig{}, &models.Environment{Protocol: "grpc bidi-streaming"}},
	}
	in, err := json.Marshal(cases)
	if err != nil {
		t.Fatal(err)
	}
	got := runWebFuncs(t, "proto.js", []string{"protoOf"}, `
for (const c of `+string(in)+`) { const w = protoOf(c.cfg, c.env); console.log([w.proto, w.mode, w.one, w.many, w.rate, w.Many, w.label, !!w.gap].join('|')); }
`)
	lines := strings.Split(got, "\n")
	if len(lines) != len(cases) {
		t.Fatalf("node printed %d lines for %d cases:\n%s", len(lines), len(cases), got)
	}
	for i, k := range cases {
		w := protowords.Of(k.Cfg, k.Env, nil)
		want := strings.Join([]string{w.Proto, w.Mode, w.One, w.Many, w.Rate, w.Title(), w.Label, map[bool]string{true: "true", false: "false"}[w.Gap]}, "|")
		if strings.TrimSpace(lines[i]) != want {
			t.Errorf("case %d (%+v %+v):\n  web %s\n  go  %s", i, k.Cfg.Protocol, k.Env, lines[i], want)
		}
	}
}

// say in web/js/report.js and protowords.Words.Say rewrite the engine's
// verdict sentences the same way, so the web UI, the HTML report and the
// terminal read alike.
func TestWebSayMatchesGoSay(t *testing.T) {
	in := "Users waited 1.54 ms at p99 from the intended send time, 2.4x the service-time p99 (send to response) of 0.629 ms: " +
		"requests queued before they could be sent, so the slow responses are in service time itself, waiting for a response, its response, the full response. 40 req/s. Requests: 4."
	w := protowords.Of(models.TestConfig{Protocol: models.ProtocolGRPC}, &models.Environment{Protocol: "grpc bidi-streaming"}, nil)
	words, err := json.Marshal(map[string]string{"proto": w.Proto, "one": w.One, "many": w.Many, "Many": w.Title(), "rate": w.Rate})
	if err != nil {
		t.Fatal(err)
	}
	src, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	got := runWebFuncs(t, "report.js", []string{"say"}, `console.log(say(`+string(src)+`, `+string(words)+`));`)
	if want := w.Say(in); got != want {
		t.Fatalf("web %s\n go %s", got, want)
	}
}
