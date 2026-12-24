package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// chdirRepo runs the test from the repository root, like `go run ./scripts/sitegen`.
func chdirRepo(t *testing.T) {
	t.Helper()
	wd, _ := os.Getwd()
	t.Chdir(filepath.Join(wd, "..", ".."))
}

// TestSiteUpToDate fails when site/docs was not regenerated after a docs change.
func TestSiteUpToDate(t *testing.T) {
	chdirRepo(t)
	files, err := build()
	if err != nil {
		t.Fatal(err)
	}
	if p := stale(files); len(p) > 0 {
		t.Fatalf("site/docs is stale, run `go run ./scripts/sitegen`:\n%s", strings.Join(p, "\n"))
	}
	if p := checkLinks("site"); len(p) > 0 {
		t.Fatalf("broken links in site/:\n%s", strings.Join(p, "\n"))
	}
}

func TestRewrite(t *testing.T) {
	chdirRepo(t)
	bySrc := map[string]page{}
	for _, p := range pages {
		bySrc[p.src] = p
	}
	files := map[string][]byte{}
	cases := []struct{ dest, srcDir, outDir, want string }{
		{"compare.md#reading-the-verdict", "docs/guide", "docs", "compare.html#reading-the-verdict"},
		{"../report-schema.md", "docs/guide", "docs", "reference/report-schema.html"},
		{"README.md", "docs/guide", "docs", "index.html"},
		{"../guide/concepts.md", "docs/launch", "docs", "concepts.html"},
		{"../guide/concepts.md", "docs/case-studies", "docs/case-studies", "../concepts.html"},
		{"timing.md", "docs", "docs/reference", "timing.html"},
		{"../../site/gallery/index.html", "docs/guide", "docs", "../gallery/index.html"},
		{"../../examples/", "docs/guide", "docs", repoURL + "/tree/main/examples"},
		{"../packaging/brench.service", "docs", "docs/reference", repoURL + "/blob/main/packaging/brench.service"},
		{"p99-hiding/open/og.svg", "docs/case-studies", "docs/case-studies", "p99-hiding/open/og.svg"},
		{"https://example.com/x.md", "docs/guide", "docs", "https://example.com/x.md"},
		{"#local", "docs/guide", "docs", "#local"},
	}
	for _, c := range cases {
		got, err := rewrite(c.dest, c.srcDir, c.outDir, bySrc, files)
		if err != nil || got != c.want {
			t.Errorf("rewrite(%q from %s) = %q, %v; want %q", c.dest, c.srcDir, got, err, c.want)
		}
	}
	if _, ok := files["docs/case-studies/p99-hiding/open/og.svg"]; !ok {
		t.Error("linked image was not copied")
	}
	if _, err := rewrite("missing.md", "docs/guide", "docs", bySrc, files); err == nil {
		t.Error("a link to a missing file must fail")
	}
	if _, err := rewrite("../../../outside.md", "docs/guide", "docs", bySrc, files); err == nil {
		t.Error("a link outside the repository must fail")
	}
}

func TestCheckLinks(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		p := filepath.Join(dir, filepath.FromSlash(name))
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("index.html", `<a href="docs/a.html#ok">x</a> <a href="docs/a.html#nope">x</a> <img src="gone.png">
<a href="https://example.com/">x</a> <a href="docs/">dir</a> <a href="#top">x</a> <a id="top" href="/brench/docs/a.html">x</a> <a href="">x</a>`)
	write("docs/a.html", `<h2 id="ok">ok</h2>`)
	write("docs/index.html", `<p>dir index</p>`)
	got := strings.Join(checkLinks(dir), "\n")
	for _, want := range []string{"broken anchor docs/a.html#nope", "broken link gone.png", "empty link"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if n := len(checkLinks(dir)); n != 3 {
		t.Errorf("want 3 problems, got %d:\n%s", n, got)
	}
}

func TestImageSize(t *testing.T) {
	w, h := imageSize([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="1200" height="630" viewBox="0 0 1200 630">`))
	if w != 1200 || h != 630 {
		t.Fatalf("got %dx%d", w, h)
	}
}
