package main

import (
	"strings"
	"testing"
)

func TestCanonical(t *testing.T) {
	for _, c := range []struct{ out, want string }{
		{"index.html", siteURL},
		{"docs/index.html", siteURL + "docs/"},
		{"docs/ci.html", siteURL + "docs/ci.html"},
		{"changelog.html", siteURL + "changelog.html"},
	} {
		if got := canonical(c.out); got != c.want {
			t.Errorf("canonical(%q) = %q, want %q", c.out, got, c.want)
		}
	}
}

func TestChangelogMarkdown(t *testing.T) {
	in := "# Changelog\n\n## [Unreleased]\n\n### Added\n\n- x\n\n## [0.2.0] - 2027-01-15\n\n[Unreleased]: https://example.com/a\n[0.2.0]: https://example.com/b\n"
	got := changelogMarkdown(in)
	for _, want := range []string{"## Unreleased\n", "## 0.2.0 - 2027-01-15\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "https://example.com") {
		t.Errorf("link definitions left in\n%s", got)
	}
}

func TestSPDX(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"Permission is hereby granted, free of charge, to any person", "MIT"},
		{"Apache License\n Version 2.0, January 2004", "Apache-2.0"},
		{"Redistribution and use in source and binary forms ... Neither the name of Google", "BSD-3-Clause"},
		{"Redistribution and use in source and binary forms, with or without", "BSD-2-Clause"},
		{"Permission is hereby granted, free of charge ... Apache License Version 2.0", "MIT and Apache-2.0"},
		{"All rights reserved.", "see text"},
	} {
		if got := spdx(c.text); got != c.want {
			t.Errorf("spdx(%q) = %q, want %q", c.text, got, c.want)
		}
	}
}

func TestPNGSourceHash(t *testing.T) {
	svg := `<svg xmlns="http://www.w3.org/2000/svg" width="4" height="4"><rect width="4" height="4" fill="#1f53b8"/></svg>`
	b, err := pngFromSVG(svg, true)
	if err != nil {
		t.Fatal(err)
	}
	h := pngSourceHash(b)
	if len(h) != 64 {
		t.Fatalf("hash %q", h)
	}
	if !same("x.png", b, b) {
		t.Error("a PNG is not the same as itself")
	}
	other, _ := pngFromSVG(strings.Replace(svg, "#1f53b8", "#c1291b", 1), true)
	if same("x.png", b, other) {
		t.Error("PNGs from different SVGs compare equal")
	}
}

func TestFeedDatesIgnored(t *testing.T) {
	a := []byte("<feed><updated>2026-12-27T00:00:00Z</updated><entry><updated>2026-12-27T00:00:00Z</updated></entry></feed>")
	b := []byte("<feed><updated>2027-01-02T00:00:00Z</updated><entry><updated>2027-01-02T00:00:00Z</updated></entry></feed>")
	if !same(feedOut, a, b) {
		t.Error("feeds differing only in dates compare unequal")
	}
	if same(feedOut, a, []byte("<feed></feed>")) {
		t.Error("different feeds compare equal")
	}
}

func TestIssueURL(t *testing.T) {
	got := issueURL("CI & gates", siteURL+"docs/ci.html")
	want := repoURL + "/issues/new?title=Docs%3A+CI+%26+gates&body=Page%3A+https%3A%2F%2Fsamanx10.github.io%2Fbrench%2Fdocs%2Fci.html%0A%0AWhat+is+wrong+or+unclear%3A%0A"
	if got != want {
		t.Errorf("issueURL =\n%s\nwant\n%s", got, want)
	}
}

func TestKeywords(t *testing.T) {
	h := `<p>Use <code>--rate 1000</code> or <code>-c</code> with <code>brench run</code>.</p>`
	got := keywords(h)
	for _, want := range []string{"--rate", "-c"} {
		if !strings.Contains(" "+got+" ", " "+want+" ") {
			t.Errorf("keywords = %q, missing %q", got, want)
		}
	}
}

func TestEscapeModPath(t *testing.T) {
	if got := escapeModPath("github.com/BurntSushi/toml"); got != "github.com/!burnt!sushi/toml" {
		t.Errorf("got %q", got)
	}
}

func TestMarkdownCopyDropsComments(t *testing.T) {
	g := &gen{files: map[string][]byte{}, bySrc: map[string]page{"docs/guide/a.md": {src: "docs/guide/a.md", out: "docs/a.html"}}}
	got := string(g.markdownCopy("docs/guide/a.md", "# A\n\nText. <!-- TODO(integrator): note -->\n<!-- only a note -->\n```\n<!-- kept in code -->\n```\n"))
	if strings.Contains(got, "TODO(integrator)") || strings.Contains(got, "only a note") || !strings.Contains(got, "<!-- kept in code -->") || !strings.Contains(got, "Text.") {
		t.Fatalf("markdown copy:\n%s", got)
	}
}
