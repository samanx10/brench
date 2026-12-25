package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// actionFile is the part of action.yml the checks below read.
type actionFile struct {
	Name    string                    `yaml:"name"`
	Inputs  map[string]map[string]any `yaml:"inputs"`
	Outputs map[string]struct {
		Value string `yaml:"value"`
	} `yaml:"outputs"`
	Runs struct {
		Using string `yaml:"using"`
		Steps []struct {
			Name  string `yaml:"name"`
			ID    string `yaml:"id"`
			Uses  string `yaml:"uses"`
			Run   string `yaml:"run"`
			Shell string `yaml:"shell"`
			If    string `yaml:"if"`
		} `yaml:"steps"`
	} `yaml:"runs"`
}

// TestActionMetadata lints action.yml beyond what actionlint checks for a
// local action: composite, bash on every run step, actions pinned to a
// major, every inputs.X and steps.X it uses defined, and the scripts it
// calls present.
func TestActionMetadata(t *testing.T) {
	data, err := os.ReadFile("action.yml")
	if err != nil {
		t.Fatal(err)
	}
	var a actionFile
	if err := yaml.Unmarshal(data, &a); err != nil {
		t.Fatalf("action.yml: %v", err)
	}
	if a.Runs.Using != "composite" {
		t.Fatalf("runs.using = %q, want composite (no JS build)", a.Runs.Using)
	}
	ids := map[string]bool{}
	pinned := regexp.MustCompile(`^[\w.-]+/[\w./-]+@v\d+$`)
	sawUpload := false
	for _, s := range a.Runs.Steps {
		if s.ID != "" {
			ids[s.ID] = true
		}
		switch {
		case s.Run != "" && s.Shell != "bash":
			t.Errorf("step %q: run steps need shell: bash (composite actions have no default)", s.Name)
		case s.Uses != "" && !pinned.MatchString(s.Uses):
			t.Errorf("step %q: pin %q to a major version (owner/repo@vN)", s.Name, s.Uses)
		}
		if strings.HasPrefix(s.Uses, "actions/upload-artifact@") {
			sawUpload = true
		}
		for _, m := range regexp.MustCompile(`GITHUB_ACTION_PATH/(scripts/[\w/.-]+\.sh)`).FindAllStringSubmatch(s.Run, -1) {
			if _, err := os.Stat(filepath.FromSlash(m[1])); err != nil {
				t.Errorf("step %q runs %s, which does not exist", s.Name, m[1])
			}
		}
	}
	if !sawUpload {
		t.Error("the reports are not uploaded with actions/upload-artifact")
	}
	for _, m := range regexp.MustCompile(`inputs\.([\w-]+)`).FindAllStringSubmatch(string(data), -1) {
		if _, ok := a.Inputs[m[1]]; !ok {
			t.Errorf("action.yml uses inputs.%s, which is not defined", m[1])
		}
	}
	for _, m := range regexp.MustCompile(`steps\.([\w-]+)\.outputs`).FindAllStringSubmatch(string(data), -1) {
		if !ids[m[1]] {
			t.Errorf("action.yml reads steps.%s, but no step has that id", m[1])
		}
	}
	for _, in := range []string{"args", "config", "slo", "working-directory", "comment-on-pr", "version", "command", "baseline-target"} {
		if _, ok := a.Inputs[in]; !ok {
			t.Errorf("input %s is missing", in)
		}
	}
	if d, _ := a.Inputs["comment-on-pr"]["default"].(string); d != "false" {
		t.Errorf("comment-on-pr must be off by default, got %q", d)
	}
	if d, _ := a.Inputs["version"]["default"].(string); d != "latest" {
		t.Errorf("version defaults to latest, got %q", d)
	}
	for _, out := range []string{"exit-code", "p99_ms", "slo_pass", "report-json"} {
		if _, ok := a.Outputs[out]; !ok {
			t.Errorf("output %s is missing", out)
		}
	}
}

// TestWorkflowsPinActions keeps every workflow's actions on a major tag
// (or an exact version), as the repo's Node 24 bumps did.
func TestWorkflowsPinActions(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(".github", "workflows", "*.yml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no workflows: %v", err)
	}
	uses := regexp.MustCompile(`(?m)^\s*(?:-\s*)?uses:\s*(\S+)`)
	ok := regexp.MustCompile(`^(\./.*|[\w.-]+/[\w./-]+@v\d+(\.\d+){0,2})$`)
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]any
		if err := yaml.Unmarshal(data, &doc); err != nil {
			t.Errorf("%s: %v", f, err)
		}
		for _, m := range uses.FindAllStringSubmatch(string(data), -1) {
			if !ok.MatchString(m[1]) {
				t.Errorf("%s: %s is not pinned to a version tag", f, m[1])
			}
		}
	}
}
