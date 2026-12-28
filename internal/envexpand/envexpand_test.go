package envexpand

import (
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestAllowlistRefusesOtherNames(t *testing.T) {
	read := map[string]bool{}
	getenv := func(k string) string { read[k] = true; return map[string]string{"TOKEN": "t0k", "HOME": "/home/me"}[k] }
	look := Allowlist([]string{"TOKEN"}, getenv, "brench serve --env-allow")
	if v, err := String("Bearer ${env:TOKEN}", look); err != nil || v != "Bearer t0k" {
		t.Fatalf("allowed: %q %v", v, err)
	}
	_, err := String("${env:HOME}", look)
	if err == nil || !strings.Contains(err.Error(), "refused") || !strings.Contains(err.Error(), "--env-allow") {
		t.Fatalf("non-allowlisted var: %v", err)
	}
	if read["HOME"] {
		t.Fatal("a refused name was read from the environment")
	}
}

func TestConfigNamesField(t *testing.T) {
	cfg := models.TestConfig{URL: "http://x/${env:A}", Headers: map[string]string{"X": "${env:B}"},
		Scenario: &models.Scenario{Steps: []models.Step{{URL: "http://x", Body: "$${env:LIT} ${env:A}"}}}}
	if err := Config(&cfg, FromEnv(env(map[string]string{"A": "1", "B": "2"}))); err != nil {
		t.Fatal(err)
	}
	if cfg.URL != "http://x/1" || cfg.Headers["X"] != "2" || cfg.Scenario.Steps[0].Body != "${env:LIT} 1" {
		t.Fatalf("%+v %+v", cfg, cfg.Scenario.Steps[0])
	}
	bad := models.TestConfig{Scenario: &models.Scenario{Steps: []models.Step{{}, {Headers: map[string]string{"Authorization": "${env:NOPE}"}}}}}
	err := Config(&bad, FromEnv(env(nil)))
	if err == nil || !strings.HasPrefix(err.Error(), "scenario.steps[1].headers.Authorization: ") {
		t.Fatalf("%v", err)
	}
}

func TestParseAllow(t *testing.T) {
	got, err := ParseAllow(" TOKEN, API_KEY,TOKEN,,")
	if err != nil || strings.Join(got, ",") != "API_KEY,TOKEN" {
		t.Fatalf("%v %v", got, err)
	}
	if _, err := ParseAllow("OK,not-valid"); err == nil {
		t.Fatal("invalid name accepted")
	}
	if !Has("a ${env:X}") || Has("a $${env:X}") || Has("plain") {
		t.Fatal("Has")
	}
}

func TestConfigFillsProtocolPayloads(t *testing.T) {
	ws := models.TestConfig{Protocol: models.ProtocolWebSocket, URL: "ws://x/", WebSocket: &models.WebSocketConfig{Message: `{"token":"${env:A}"}`, Expect: "${env:A}"}}
	g := models.TestConfig{Protocol: models.ProtocolGRPC, URL: "x:1", GRPC: &models.GRPCConfig{Method: "a.B/C", Data: `{"key":"${env:B}","lit":"$${env:B}"}`}}
	look := FromEnv(env(map[string]string{"A": "1", "B": "2"}))
	for _, c := range []models.TestConfig{ws, g} {
		if !Uses(c) {
			t.Fatalf("Uses misses the payload of %s", c.Protocol)
		}
	}
	shownWS, shownG := ws, g
	tws, tg := Save(ws), Save(g)
	if err := Config(&ws, look); err != nil {
		t.Fatal(err)
	}
	if err := Config(&g, look); err != nil {
		t.Fatal(err)
	}
	if ws.WebSocket.Message != `{"token":"1"}` || ws.WebSocket.Expect != "${env:A}" || g.GRPC.Data != `{"key":"2","lit":"${env:B}"}` {
		t.Fatalf("ws %+v grpc %+v", ws.WebSocket, g.GRPC)
	}
	// Copies taken before expansion keep their placeholders, and Restore
	// puts them back.
	if shownWS.WebSocket.Message != `{"token":"${env:A}"}` || shownG.GRPC.Data != `{"key":"${env:B}","lit":"$${env:B}"}` {
		t.Fatalf("expansion changed an earlier copy: %+v %+v", shownWS.WebSocket, shownG.GRPC)
	}
	if r := tws.Restore(ws); r.WebSocket.Message != `{"token":"${env:A}"}` || ws.WebSocket.Message != `{"token":"1"}` {
		t.Fatalf("restore ws %+v (run config %+v)", r.WebSocket, ws.WebSocket)
	}
	if r := tg.Restore(g); r.GRPC.Data != `{"key":"${env:B}","lit":"$${env:B}"}` {
		t.Fatalf("restore grpc %+v", r.GRPC)
	}
	bad := models.TestConfig{GRPC: &models.GRPCConfig{Data: "${env:NOPE}"}}
	if err := Config(&bad, look); err == nil || !strings.HasPrefix(err.Error(), "grpc.data: ") {
		t.Fatalf("%v", err)
	}
	bad = models.TestConfig{WebSocket: &models.WebSocketConfig{Message: "${env:NOPE}"}}
	if err := Config(&bad, look); err == nil || !strings.HasPrefix(err.Error(), "websocket.message: ") {
		t.Fatalf("%v", err)
	}
	if Uses(models.TestConfig{WebSocket: &models.WebSocketConfig{Message: "plain"}, GRPC: &models.GRPCConfig{Data: "$${env:X}"}}) {
		t.Fatal("no placeholder, Uses must be false")
	}
}

func TestStringDefaults(t *testing.T) {
	look := FromEnv(env(map[string]string{"SET": "v", "EMPTY": ""}))
	for in, want := range map[string]string{
		"${env:SET:-d}":               "v",
		"${env:NOPE:-d}":              "d",
		"${env:EMPTY:-d}":             "d",
		"${env:NOPE:-}":               "",
		"http://${env:NOPE:-a:8080}/": "http://a:8080/",
		"${env:NOPE:-x-y}z":           "x-yz",
		"$${env:NOPE:-d}":             "${env:NOPE:-d}",
		"${env:SET:?needed}":          "v",
	} {
		got, err := String(in, look)
		if err != nil || got != want {
			t.Errorf("String(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for in, want := range map[string]string{
		"${env:NOPE}":              "or give a default: ${env:NOPE:-value}",
		"${env:NOPE:?set a token}": "${env:NOPE}: NOPE is not set: set a token",
		"${env:NOPE:?}":            "NOPE is not set: it must be set",
		"${env:bad name:-x}":       `"bad name" is not a valid`,
	} {
		_, err := String(in, look)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("String(%q) error %v, want %q", in, err, want)
		}
	}
	// A default never hides a refusal: the allowlist still decides.
	allow := Allowlist([]string{"SET"}, env(map[string]string{"HOME": "/h"}), "brench serve --env-allow")
	if _, err := String("${env:HOME:-x}", allow); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("allowlist refusal replaced by the default: %v", err)
	}
	if v, err := String("${env:SET:-x}", allow); err != nil || v != "x" {
		t.Fatalf("allowed but unset: %q %v", v, err)
	}
}

func TestNames(t *testing.T) {
	got := strings.Join(Names("${env:A} $${env:B} ${env:C:-x} ${env:A} ${env:bad name}"), ",")
	if got != "A,C" {
		t.Fatalf("Names = %s", got)
	}
}

func TestRecorderHide(t *testing.T) {
	rec := Record(FromEnv(func(k string) string { return map[string]string{"A": "abc-long", "B": "abc", "C": "x"}[k] }))
	for _, n := range []string{"A", "B", "C"} {
		if _, err := rec.Lookup(n); err != nil {
			t.Fatal(err)
		}
	}
	if got := rec.Hide("u=abc-long&v=abc&w=x"); got != "u=${env:A}&v=${env:B}&w=x" {
		t.Errorf("Hide = %s", got)
	}
	var none *Recorder
	if none.Hide("abc") != "abc" || none.HideErr(nil) != nil {
		t.Error("a nil recorder changes nothing")
	}
}
