package config

import (
	"errors"
	"flag"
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
