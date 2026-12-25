package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestGeneratedUpToDate fails when a help text changed and the man pages or
// completion scripts in packaging/ were not regenerated.
func TestGeneratedUpToDate(t *testing.T) {
	wd, _ := os.Getwd()
	t.Chdir(filepath.Join(wd, "..", ".."))
	files, err := build()
	if err != nil {
		t.Fatal(err)
	}
	if p := stale(files); len(p) > 0 {
		t.Fatalf("stale, run `go run ./scripts/mangen`:\n%s", strings.Join(p, "\n"))
	}
	// The Homebrew cask lists the pages one by one; keep it in step.
	cfg, err := os.ReadFile(".goreleaser.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for name := range files {
		if strings.HasPrefix(name, "man/") && !strings.Contains(string(cfg), "- "+name+"\n") {
			t.Errorf(".goreleaser.yaml homebrew_casks.manpages lacks %s", name)
		}
	}
}

func TestPages(t *testing.T) {
	files, err := build()
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1+len(pages)+len(completions) {
		t.Fatalf("%d files", len(files))
	}
	run := string(files["man/brench-run.1"])
	for _, want := range []string{".TH BRENCH\\-RUN 1", ".SH NAME\nbrench\\-run \\- ", `\-\-concurrency`, ".BR brench (1)"} {
		if !strings.Contains(run, want) {
			t.Errorf("brench-run.1 lacks %q", want)
		}
	}
	main := string(files["man/brench.1"])
	for _, want := range []string{".SH EXIT STATUS", ".BR brench\\-version (1)", ".SH TERMS"} {
		if !strings.Contains(main, want) {
			t.Errorf("brench.1 lacks %q", want)
		}
	}
	for name, b := range files {
		for i, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(name, "man/") && strings.HasPrefix(line, "'") {
				t.Errorf("%s:%d starts with a quote, roff reads it as a request", name, i+1)
			}
		}
	}
	if !strings.HasPrefix(string(files["completions/_brench"]), "#compdef brench") {
		t.Error("zsh completion lacks #compdef")
	}
}

func TestEscape(t *testing.T) {
	for in, want := range map[string]string{
		`.hidden`: `\&.hidden`, `'x`: `\&'x`, `a\b`: `a\eb`, `--rate`: `\-\-rate`,
	} {
		if got := escape(in); got != want {
			t.Errorf("escape(%q) = %q, want %q", in, got, want)
		}
	}
}
