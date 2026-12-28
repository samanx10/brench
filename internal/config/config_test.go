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
	c, err := ApplyFlags(Default(), []string{"--expand-env", "--env-allow", "TOKEN, API_KEY", "--env-hosts", "API.example.com, *.svc.example.com"})
	if err != nil || !c.ExpandEnv || strings.Join(c.EnvAllow, ",") != "API_KEY,TOKEN" || c.EnvHosts.String() != "api.example.com,*.svc.example.com" {
		t.Fatalf("%v %v %v %v", c.ExpandEnv, c.EnvAllow, c.EnvHosts, err)
	}
	if d, err := ApplyFlags(Default(), nil); err != nil || d.ExpandEnv || len(d.EnvAllow) != 0 {
		t.Fatal("expansion must be off by default")
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--expand-env"}, "needs --env-allow"},
		{[]string{"--env-allow", "TOKEN"}, "no effect without --expand-env"},
		{[]string{"--expand-env", "--env-allow", "bad-name"}, "not a valid environment variable name"},
		{[]string{"--expand-env", "--env-allow", "TOKEN"}, "needs --env-hosts HOST[,HOST2]"},
		{[]string{"--env-hosts", "api.example.com"}, "--env-hosts has no effect without --expand-env"},
		{[]string{"--expand-env", "--env-allow", "TOKEN", "--env-hosts", "https://api.example.com"}, "--env-hosts: \"https://api.example.com\": not a host"},
	} {
		_, err := ApplyFlags(Default(), tc.args)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: error %v, want %q", tc.args, err, tc.want)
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
