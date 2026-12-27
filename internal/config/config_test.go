package config

import (
	"errors"
	"flag"
	"strings"
	"testing"
)

func TestLoadFromEnvFunc(t *testing.T) {
	env := map[string]string{"PORT": "9999", "ALLOW_PRIVATE": "1", "MAX_WORKERS": "nope", "SHUTDOWN_TIMEOUT": "3"}
	c := LoadFromEnvFunc(func(k string) string { return env[k] })
	if c.Port != "9999" || !c.Limits.AllowPrivate || c.Limits.MaxWorkers != Default().Limits.MaxWorkers || c.ShutdownTimeout.Seconds() != 3 {
		t.Fatalf("config %+v", c)
	}
}

func TestApplyFlags(t *testing.T) {
	c, err := ApplyFlags(Default(), []string{"--port", "18080", "--allow-private", "--store-path", ""})
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != "18080" || !c.Limits.AllowPrivate || c.StorePath != "" || c.Host != "127.0.0.1" {
		t.Fatalf("config %+v", c)
	}
	if _, err := ApplyFlags(Default(), []string{"-h"}); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("want ErrHelp, got %v", err)
	}
	if _, err := ApplyFlags(Default(), []string{"extra"}); err == nil {
		t.Fatal("want error for stray argument")
	}
}

func TestExpandEnvFlags(t *testing.T) {
	c, err := ApplyFlags(Default(), []string{"--expand-env", "--env-allow", "TOKEN, API_KEY"})
	if err != nil || !c.ExpandEnv || strings.Join(c.EnvAllow, ",") != "API_KEY,TOKEN" {
		t.Fatalf("%v %v %v", c.ExpandEnv, c.EnvAllow, err)
	}
	if d, err := ApplyFlags(Default(), nil); err != nil || d.ExpandEnv || len(d.EnvAllow) != 0 {
		t.Fatal("expansion must be off by default")
	}
	for _, args := range [][]string{{"--expand-env"}, {"--env-allow", "TOKEN"}, {"--expand-env", "--env-allow", "bad-name"}} {
		if _, err := ApplyFlags(Default(), args); err == nil {
			t.Fatalf("%v accepted", args)
		}
	}
}

func TestBrenchAllowPrivate(t *testing.T) {
	for v, want := range map[string]bool{"1": true, "true": true, "0": false, "": false, "nope": false} {
		c := LoadFromEnvFunc(func(k string) string {
			if k == "BRENCH_ALLOW_PRIVATE" {
				return v
			}
			return ""
		})
		if c.Limits.AllowPrivate != want {
			t.Errorf("BRENCH_ALLOW_PRIVATE=%q: AllowPrivate %v, want %v", v, c.Limits.AllowPrivate, want)
		}
	}
}
