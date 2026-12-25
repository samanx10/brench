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
