package main

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

// TestGolden renders testdata/*.md and compares with testdata/*.html.
// Run `go test ./scripts/sitegen -update` after an intended change and
// review the diff.
func TestGolden(t *testing.T) {
	inputs, err := filepath.Glob("testdata/*.md")
	if err != nil || len(inputs) == 0 {
		t.Fatalf("no golden inputs: %v", err)
	}
	for _, in := range inputs {
		name := strings.TrimSuffix(filepath.Base(in), ".md")
		t.Run(name, func(t *testing.T) {
			src, err := os.ReadFile(in)
			if err != nil {
				t.Fatal(err)
			}
			opt := Options{
				SplitLede: true,
				URL: func(dest string, image bool) string {
					if strings.HasSuffix(strings.SplitN(dest, "#", 2)[0], ".md") {
						return strings.Replace(dest, ".md", ".html", 1)
					}
					return dest
				},
				Image: func(src string) (int, int) {
					if src == "img/card.svg" {
						return 1200, 630
					}
					return 0, 0
				},
			}
			d := Render(string(src), opt)
			var b strings.Builder
			b.WriteString("title: " + d.Title + "\n")
			b.WriteString("lede: " + d.Lede + "\n")
			for _, h := range d.Headings {
				b.WriteString("heading: " + strings.Repeat("#", h.Level) + " " + h.ID + " | " + h.Text + "\n")
			}
			b.WriteString("---\n" + d.Body)
			got := b.String()
			golden := strings.TrimSuffix(in, ".md") + ".html"
			if *update {
				if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("%v (run with -update to create it)", err)
			}
			if got != strings.ReplaceAll(string(want), "\r\n", "\n") {
				t.Errorf("%s differs from its golden file\n--- got\n%s\n--- want\n%s", in, got, want)
			}
		})
	}
}

func TestCRLFInputMatchesLF(t *testing.T) {
	lf := "# T\n\nLede.\n\n- a\n- b\n\n```go\nx := 1\n```\n"
	a := Render(lf, Options{SplitLede: true})
	b := Render(strings.ReplaceAll(lf, "\n", "\r\n"), Options{SplitLede: true})
	if a.Body != b.Body || a.Lede != b.Lede {
		t.Fatalf("CRLF input renders differently:\n%q\n%q", a.Body, b.Body)
	}
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{
		"Live dashboard (--live)":  "live-dashboard---live",
		"brench vs":                "brench-vs",
		"What's new? v0.2.0":       "whats-new-v020",
		"Timing: which clock":      "timing-which-clock",
		"snake_case and-hyphen":    "snake_case-and-hyphen",
		"Omission (omission in a)": "omission-omission-in-a",
	} {
		if got := slug(in); got != want {
			t.Errorf("slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEscapesRawHTML(t *testing.T) {
	d := Render("<script>alert(1)</script>\n\n[x](javascript:alert(1) \"t\\\"\")", Options{})
	if strings.Contains(d.Body, "<script>") {
		t.Fatalf("raw HTML not escaped: %s", d.Body)
	}
}

func TestStripComments(t *testing.T) {
	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{"inline", []string{"Text. <!-- TODO: link -->"}, []string{"Text."}},
		{"own line", []string{"a", "<!-- note -->", "b"}, []string{"a", "b"}},
		{"middle", []string{"a <!-- x --> b"}, []string{"a  b"}},
		{"code span", []string{"write `<!-- x -->` here"}, []string{"write `<!-- x -->` here"}},
		{"fence", []string{"```html", "<!-- kept -->", "```", "<!-- gone -->"}, []string{"```html", "<!-- kept -->", "```"}},
		{"unclosed", []string{"a <!-- open"}, []string{"a <!-- open"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := stripComments(tt.in)
			if strings.Join(got, "\n") != strings.Join(tt.want, "\n") {
				t.Errorf("stripComments(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}
