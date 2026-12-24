package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExpandEnv(t *testing.T) {
	env := map[string]string{"TOKEN": "abc", "B": "x y"}
	get := func(k string) string { return env[k] }
	cases := []struct{ in, want, err string }{
		{"plain", "plain", ""},
		{"Bearer ${env:TOKEN}", "Bearer abc", ""},
		{"${env:TOKEN}-${env:B}", "abc-x y", ""},
		{"$${env:TOKEN}", "${env:TOKEN}", ""},
		{"a $${env:X} ${env:TOKEN}", "a ${env:X} abc", ""},
		{"${env:MISSING}", "", "MISSING is not set"},
		{"${env:TOKEN", "", "unterminated"},
		{"${env:1BAD}", "", "not a valid environment variable name"},
		{"${HOME} and $TOKEN", "${HOME} and $TOKEN", ""},
	}
	for _, tc := range cases {
		got, err := expandEnv(tc.in, get)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%q: err %v, want %q", tc.in, err, tc.err)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("%q: got %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
}

func TestConfigFileEnvExpansion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.yaml")
	body := "url: https://example.com/?k=${env:K}\nheaders:\n  Authorization: Bearer ${env:T}\nbody: '{\"p\":\"${env:T}\"}'\nscenario:\n  steps:\n    - url: https://example.com/${env:K}\n      headers:\n        X-Key: ${env:K}\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"K": "kk", "T": "tt"}
	cfg, err := LoadConfigFileEnv(path, func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	st := cfg.Scenario.Steps[0]
	if cfg.URL != "https://example.com/?k=kk" || cfg.Headers["Authorization"] != "Bearer tt" || cfg.Body != `{"p":"tt"}` || st.URL != "https://example.com/kk" || st.Headers["X-Key"] != "kk" {
		t.Fatalf("expanded %+v", cfg)
	}
	delete(env, "K")
	_, err = LoadConfigFileEnv(path, func(k string) string { return env[k] })
	if err == nil || !strings.Contains(err.Error(), "c.yaml") || !strings.Contains(err.Error(), "url") {
		t.Fatalf("missing K: %v", err)
	}
	// brench run reports it as a usage error.
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"run", "-f", path}); code != ExitUsage || !strings.Contains(errb.String(), "${env:K}") {
		t.Fatalf("run: exit %d %s", code, errb)
	}
}
