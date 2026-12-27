package importer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestHARStatusChecks(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "sessionapp.har"))
	if err != nil {
		t.Fatal(err)
	}
	res, err := ImportHARWith(data, HAROptions{})
	if err != nil {
		t.Fatal(err)
	}
	steps := res.Config.Scenario.Steps
	if res.Checked != len(steps) {
		t.Fatalf("checked %d of %d", res.Checked, len(steps))
	}
	for _, st := range steps {
		if len(st.Check) != 1 || st.Check[0].Status == "" {
			t.Fatalf("%s: checks %+v", st.Name, st.Check)
		}
		// A folded redirect checks the final status, not the 3xx.
		if strings.Contains(st.Name, " -> ") && strings.HasPrefix(string(st.Check[0].Status), "3") {
			t.Fatalf("%s checks %s", st.Name, st.Check[0].Status)
		}
	}
	res, err = ImportHARWith(data, HAROptions{NoChecks: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range res.Config.Scenario.Steps {
		if len(st.Check) != 0 || res.Checked != 0 {
			t.Fatalf("--no-checks: %s has %+v", st.Name, st.Check)
		}
	}
}

func TestIDLike(t *testing.T) {
	for v, want := range map[string]bool{
		"3f2b9c1e-8d4a-4f6b-9c2e-1a2b3c4d5e6f":                  true,
		"5f1a2b3c4d5e6f7a8b9c":                                  true,
		"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.c2lnbmF0dXJlMTIz": true,
		"aB3dE5fG7hI9jK1lM3nO5pQ7":                              true,
		"items":                                                 false,
		"12345":                                                 false,
		"v1":                                                    false,
		"main.bundle.4f3a2b.js":                                 false,
		"2026-01-02":                                            false,
		"{{.Vars.id}}":                                          false,
		"${env:TOKEN}":                                          false,
		"very-long-plain-words-in-a-slug":                       false,
	} {
		if got := idLike(v); got != want {
			t.Errorf("idLike(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestUnchainedValues(t *testing.T) {
	steps := []models.Step{
		{Name: "GET /orders/{id}", URL: "https://x.example.com/orders/3f2b9c1e-8d4a-4f6b-9c2e-1a2b3c4d5e6f?v=1"},
		{Name: "GET /a", URL: "https://x.example.com/a/{{.Vars.id}}?cursor=aB3dE5fG7hI9jK1lM3nO5pQ7"},
		{Name: "GET /again", URL: "https://x.example.com/orders/3f2b9c1e-8d4a-4f6b-9c2e-1a2b3c4d5e6f"},
	}
	got := unchainedValues(steps)
	if len(got) != 2 || !strings.HasPrefix(got[0], "step 1 (GET /orders/{id}) sends 3f2b9c1e-8d4...") || !strings.Contains(got[1], "step 2") {
		t.Fatalf("%q", got)
	}
}
