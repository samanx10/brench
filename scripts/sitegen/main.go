// Command sitegen renders the Markdown docs into the static site.
//
//	go run ./scripts/sitegen          # write site/docs/ from docs/
//	go run ./scripts/sitegen -check   # fail if site/docs/ is stale or any link in site/ is broken
//
// It owns site/docs/: every file there is generated, and files that no page
// produces any more are removed. It also writes the site pages (changelog,
// roadmap, security, licence, privacy, accessibility, badges, 404), the
// changelog feed, the search index, sitemap.xml, llms.txt, llms-full.txt,
// social cards and icons, and the footer of hand-written pages that mark it
// with <!-- sitegen:footer -->. The landing page, gallery and assets are
// otherwise hand-written and only link-checked. Run it from the repository
// root.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"html"
	"image/png"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	siteURL = "https://samanx10.github.io/brench/"
	repoURL = "https://github.com/samanx10/brench"
	outDir  = "site/docs"
)

// page is one generated docs page. src and out are slash paths from the
// repository root and from site/.
type page struct {
	src, out, nav, group string
}

var groups = []string{"Guides", "Case studies", "Reference"}

var pages = []page{
	{"docs/guide/getting-started.md", "docs/index.html", "Getting started", "Guides"},
	{"docs/launch/tutorial-first-benchmark.md", "docs/tutorial.html", "Tutorial: first benchmark", "Guides"},
	{"docs/guide/recipes.md", "docs/recipes.html", "Recipes", "Guides"},
	{"docs/guide/in-your-project.md", "docs/in-your-project.html", "brench in your project", "Guides"},
	{"docs/guide/glossary.md", "docs/glossary.html", "Glossary", "Guides"},
	{"docs/guide/concepts.md", "docs/concepts.html", "Concepts", "Guides"},
	{"docs/guide/reading-results.md", "docs/reading-results.html", "Reading results", "Guides"},
	{"docs/guide/cli.md", "docs/cli.html", "CLI reference", "Guides"},
	{"docs/guide/config.md", "docs/config.html", "Config files", "Guides"},
	{"docs/guide/import.md", "docs/import.html", "Import: curl, HAR, OpenAPI, .http, Postman, Bruno, MCP", "Guides"},
	{"docs/guide/web-ui.md", "docs/web-ui.html", "Web UI and API", "Guides"},
	{"docs/guide/compare.md", "docs/compare.html", "Compare two targets", "Guides"},
	{"docs/guide/dev-loop.md", "docs/dev-loop.html", "Dev loop: last, again, watch", "Guides"},
	{"docs/guide/trends.md", "docs/trends.html", "Trends over time", "Guides"},
	{"docs/guide/find.md", "docs/find.html", "Find the highest rate under an SLO", "Guides"},
	{"docs/guide/ci.md", "docs/ci.html", "CI and load gates", "Guides"},
	{"docs/guide/go-library.md", "docs/go-library.html", "Go library and go test", "Guides"},
	{"docs/guide/llm.md", "docs/llm.html", "LLM endpoints", "Guides"},
	{"docs/guide/websocket.md", "docs/websocket.html", "WebSocket", "Guides"},
	{"docs/guide/grpc.md", "docs/grpc.html", "gRPC", "Guides"},
	{"docs/guide/mcp.md", "docs/mcp.html", "MCP and agents", "Guides"},
	{"docs/guide/metrics.md", "docs/metrics.html", "Metrics export", "Guides"},
	{"docs/guide/tracing.md", "docs/tracing.html", "Traces and Server-Timing", "Guides"},
	{"docs/guide/distributed.md", "docs/distributed.html", "Distributed load", "Guides"},
	{"docs/guide/share.md", "docs/share.html", "Share and badges", "Guides"},
	{"docs/guide/faq.md", "docs/faq.html", "FAQ", "Guides"},
	{"docs/guide/troubleshooting.md", "docs/troubleshooting.html", "Troubleshooting", "Guides"},
	{"docs/guide/from-k6.md", "docs/from-k6.html", "Coming from k6", "Guides"},
	{"docs/guide/from-vegeta.md", "docs/from-vegeta.html", "Coming from vegeta", "Guides"},
	{"docs/guide/from-oha-hey-wrk.md", "docs/from-oha-hey-wrk.html", "Coming from oha, hey, wrk", "Guides"},
	{"docs/guide/from-locust-artillery.md", "docs/from-locust-artillery.html", "Coming from Locust, Artillery", "Guides"},
	{"docs/case-studies/README.md", "docs/case-studies/index.html", "All case studies", "Case studies"},
	{"docs/case-studies/p99-your-load-tester-is-hiding.md", "docs/case-studies/p99-hiding.html", "The hidden p99", "Case studies"},
	{"docs/case-studies/is-it-actually-faster.md", "docs/case-studies/is-it-faster.html", "Is it actually faster?", "Case studies"},
	{"docs/case-studies/llm-streaming-knee.md", "docs/case-studies/llm-knee.html", "The knee of an LLM server", "Case studies"},
	{"docs/case-studies/reference-tools.md", "docs/case-studies/reference-tools.html", "Next to oha, k6, vegeta, wrk2, ghz", "Case studies"},
	{"docs/install.md", "docs/reference/install.html", "Install", "Reference"},
	{"docs/ci.md", "docs/reference/ci.html", "CI gates in depth", "Reference"},
	{"docs/distributed.md", "docs/reference/distributed.html", "Distributed runs", "Reference"},
	{"docs/agents.md", "docs/reference/agents.html", "Coding agents", "Reference"},
	{"docs/timing.md", "docs/reference/timing.html", "Timing and clocks", "Reference"},
	{"docs/performance.md", "docs/reference/performance.html", "Performance of brench", "Reference"},
	{"docs/report-schema.md", "docs/reference/report-schema.html", "Report schema", "Reference"},
}

// aliases are sources that are not pages but whose links go to one.
var aliases = map[string]string{
	"docs/guide/README.md": "docs/index.html",
}

// assetDirs maps source folders to site folders for images and files the
// pages link to (longest prefix wins).
var assetDirs = [][2]string{
	{"docs/case-studies/", "docs/case-studies/"},
	{"docs/guide/", "docs/"},
	{"docs/launch/", "docs/"},
	{"docs/", "docs/reference/"},
}

func main() {
	check := flag.Bool("check", false, "do not write: fail if site/docs is stale or a link in site/ is broken")
	root := flag.String("root", ".", "repository root")
	flag.Parse()
	if err := os.Chdir(*root); err != nil {
		fatal(err)
	}
	files, err := build()
	if err != nil {
		fatal(err)
	}
	if *check {
		var problems []string
		problems = append(problems, stale(files)...)
		problems = append(problems, checkLinks("site")...)
		for _, p := range problems {
			fmt.Fprintln(os.Stderr, p)
		}
		if len(problems) > 0 {
			fmt.Fprintf(os.Stderr, "sitegen: %d problem(s); run `go run ./scripts/sitegen` and commit site/\n", len(problems))
			os.Exit(1)
		}
		fmt.Printf("sitegen: %d pages and files up to date, links ok\n", len(files))
		return
	}
	if err := write(files); err != nil {
		fatal(err)
	}
	fmt.Printf("sitegen: wrote %d files under site/\n", len(files))
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "sitegen:", err)
	os.Exit(1)
}

// build renders every page and returns the generated files keyed by their
// path under site/.
func build() (map[string][]byte, error) {
	files := map[string][]byte{}
	g := &gen{files: files, bySrc: map[string]page{}}
	for _, p := range pages {
		g.bySrc[p.src] = p
	}
	for _, p := range sitePages {
		g.bySrc[p.src] = p
	}
	for i, p := range pages {
		raw, err := os.ReadFile(filepath.FromSlash(p.src))
		if err != nil {
			return nil, err
		}
		d := g.render(p.src, p.out, string(raw))
		g.docs = append(g.docs, d)
		files[p.out] = []byte(layout(i, d))
		files[mdOut(p.out)] = g.markdownCopy(p.src, string(raw))
	}
	if err := g.site(); err != nil {
		return nil, err
	}
	if len(g.errs) > 0 {
		return nil, errors.New(strings.Join(g.errs, "\n"))
	}
	return files, nil
}

// gen holds the state of one build.
type gen struct {
	files map[string][]byte
	bySrc map[string]page
	errs  []string
	docs  []*Doc // rendered docs pages, in the order of pages
	sites []*Doc // rendered site pages, in the order of sitePages
}

// render renders the Markdown of src for the page at out.
func (g *gen) render(src, out, raw string) *Doc {
	srcDir := path.Dir(src)
	outPageDir := path.Dir(out)
	urlFn := func(dest string, image bool) string {
		u, err := rewrite(dest, srcDir, outPageDir, g.bySrc, g.files)
		if err != nil {
			g.errs = append(g.errs, fmt.Sprintf("%s: %v", src, err))
		}
		return u
	}
	imgFn := func(s string) (int, int) {
		if strings.Contains(s, "://") {
			return 0, 0
		}
		return imageSize(g.files[path.Join(outPageDir, s)])
	}
	d := Render(raw, Options{URL: urlFn, Image: imgFn, SplitLede: true})
	if d.Title == "" {
		g.errs = append(g.errs, src+": no level-1 heading")
	}
	return d
}

// rewrite maps a Markdown link destination to a site URL, copying linked
// files into files as needed.
func rewrite(dest, srcDir, outPageDir string, bySrc map[string]page, files map[string][]byte) (string, error) {
	if dest == "" || strings.HasPrefix(dest, "#") {
		return dest, nil
	}
	if i := strings.Index(dest, ":"); i > 0 && !strings.ContainsAny(dest[:i], "/.#?") {
		return dest, nil // https:, mailto:, ...
	}
	target, frag := dest, ""
	if i := strings.IndexByte(target, '#'); i >= 0 {
		target, frag = target[:i], target[i:]
	}
	repoPath := path.Clean(path.Join(srcDir, target))
	if strings.HasPrefix(repoPath, "../") || strings.HasPrefix(dest, "/") {
		return dest, fmt.Errorf("link %q leaves the repository", dest)
	}
	rel := func(sitePath string) string {
		r, _ := filepath.Rel(filepath.FromSlash(outPageDir), filepath.FromSlash(sitePath))
		return filepath.ToSlash(r) + frag
	}
	if p, ok := bySrc[repoPath]; ok {
		return rel(p.out), nil
	}
	if out, ok := aliases[repoPath]; ok {
		return rel(out), nil
	}
	info, err := os.Stat(filepath.FromSlash(repoPath))
	if err != nil {
		return dest, fmt.Errorf("broken link %q: %s does not exist", dest, repoPath)
	}
	if strings.HasPrefix(repoPath, "site/") {
		return rel(strings.TrimPrefix(repoPath, "site/")), nil
	}
	if !info.IsDir() && !strings.HasSuffix(repoPath, ".md") {
		for _, m := range assetDirs {
			if strings.HasPrefix(repoPath, m[0]) {
				out := m[1] + strings.TrimPrefix(repoPath, m[0])
				if _, done := files[out]; !done {
					b, err := os.ReadFile(filepath.FromSlash(repoPath))
					if err != nil {
						return dest, err
					}
					files[out] = normalize(out, b)
				}
				return rel(out), nil
			}
		}
	}
	kind := "blob"
	if info.IsDir() {
		kind = "tree"
	}
	return repoURL + "/" + kind + "/main/" + strings.TrimSuffix(repoPath, "/") + frag, nil
}

// normalize gives text files LF line endings so output is the same on every OS.
func normalize(name string, b []byte) []byte {
	switch path.Ext(name) {
	case ".svg", ".txt", ".json", ".md", ".html", ".yaml", ".yml", ".sh":
		return bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
	}
	return b
}

var reSVGSize = regexp.MustCompile(`<svg[^>]*?\swidth="([0-9.]+)"[^>]*?\sheight="([0-9.]+)"`)

func imageSize(b []byte) (int, int) {
	if len(b) == 0 {
		return 0, 0
	}
	if m := reSVGSize.FindSubmatch(b); m != nil {
		w, _ := strconv.ParseFloat(string(m[1]), 64)
		h, _ := strconv.ParseFloat(string(m[2]), 64)
		return int(w), int(h)
	}
	if c, err := png.DecodeConfig(bytes.NewReader(b)); err == nil {
		return c.Width, c.Height
	}
	return 0, 0
}

func esc(s string) string { return html.EscapeString(s) }

// unbold drops a <strong> that wraps a whole lede: the lede is already set
// large, and a bold paragraph that size reads as shouting.
func unbold(h string) string {
	inner, ok := strings.CutPrefix(h, "<strong>")
	if ok && strings.HasSuffix(inner, "</strong>") && !strings.Contains(inner, "<strong>") {
		return strings.TrimSuffix(inner, "</strong>")
	}
	return h
}

// ---------- writing and checking ----------

func write(files map[string][]byte) error {
	// Remove generated files that no page produces any more.
	err := filepath.WalkDir(filepath.FromSlash(outDir), func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		rel := strings.TrimPrefix(filepath.ToSlash(p), "site/")
		if _, ok := files[rel]; !ok {
			return os.Remove(p)
		}
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for name, b := range files {
		dst := filepath.FromSlash("site/" + name)
		if old, err := os.ReadFile(dst); err == nil && same(name, old, b) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(dst, b, 0o644); err != nil {
			return err
		}
	}
	return removeEmptyDirs(filepath.FromSlash(outDir))
}

func removeEmptyDirs(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() {
			sub := filepath.Join(dir, e.Name())
			if err := removeEmptyDirs(sub); err != nil {
				return err
			}
			if left, _ := os.ReadDir(sub); len(left) == 0 {
				_ = os.Remove(sub)
			}
		}
	}
	return nil
}

// same reports whether a generated file on disk matches its new content.
// PNGs compare by the hash of their source SVG and the feed ignores its
// dates (see og.go and feed.go).
func same(name string, old, cur []byte) bool {
	switch {
	case strings.HasSuffix(name, ".png"):
		h := pngSourceHash(cur)
		return h != "" && h == pngSourceHash(old)
	case name == feedOut:
		return sameIgnoringDates(old, cur)
	}
	return bytes.Equal(old, cur)
}

// stale lists differences between files and site/docs on disk.
func stale(files map[string][]byte) []string {
	var out []string
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		old, err := os.ReadFile(filepath.FromSlash("site/" + n))
		switch {
		case err != nil:
			out = append(out, "stale: site/"+n+" is missing")
		case !same(n, old, files[n]):
			out = append(out, "stale: site/"+n+" differs from its source")
		}
	}
	_ = filepath.WalkDir(filepath.FromSlash(outDir), func(p string, e fs.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			rel := strings.TrimPrefix(filepath.ToSlash(p), "site/")
			if _, ok := files[rel]; !ok {
				out = append(out, "stale: "+filepath.ToSlash(p)+" is not generated by any page")
			}
		}
		return nil
	})
	return out
}

var (
	reRef = regexp.MustCompile(`\s(?:href|src)="([^"]*)"`)
	reID  = regexp.MustCompile(`\sid="([^"]+)"`)
)

var reAbs = regexp.MustCompile(regexp.QuoteMeta(siteURL) + "[^\"'<>()\\s&`]*")

// checkAbsolute checks the links to this site written as full URLs
// (canonical and og:image tags, the sitemap, the feed, llms.txt): each must
// name a file under dir.
func checkAbsolute(dir string, idsOf func(string) map[string]bool) []string {
	var out []string
	_ = filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		switch filepath.Ext(p) {
		case ".html", ".xml", ".txt", ".webmanifest", ".md":
		default:
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, m := range reAbs.FindAll(b, -1) {
			ref := html.UnescapeString(string(m))
			ref = strings.TrimRight(ref, ".,;:")
			if seen[ref] {
				continue
			}
			seen[ref] = true
			rest, frag := strings.TrimPrefix(ref, siteURL), ""
			if i := strings.IndexByte(rest, '#'); i >= 0 {
				rest, frag = rest[:i], rest[i+1:]
			}
			if i := strings.IndexByte(rest, '?'); i >= 0 {
				rest = rest[:i]
			}
			file := filepath.Join(dir, filepath.FromSlash(rest))
			if rest == "" || strings.HasSuffix(rest, "/") {
				file = filepath.Join(file, "index.html")
			}
			if _, err := os.Stat(file); err != nil {
				out = append(out, fmt.Sprintf("%s: broken link %s", filepath.ToSlash(p), ref))
				continue
			}
			if frag != "" && filepath.Ext(file) == ".html" && !idsOf(file)[frag] {
				out = append(out, fmt.Sprintf("%s: broken anchor %s", filepath.ToSlash(p), ref))
			}
		}
		return nil
	})
	return out
}

// checkLinks checks every relative href and src in the HTML files under
// dir: the file must exist and a #fragment must name an id in it.
func checkLinks(dir string) []string {
	ids := map[string]map[string]bool{}
	idsOf := func(file string) map[string]bool {
		if m, ok := ids[file]; ok {
			return m
		}
		m := map[string]bool{}
		if b, err := os.ReadFile(file); err == nil {
			for _, x := range reID.FindAllSubmatch(b, -1) {
				m[string(x[1])] = true
			}
		}
		ids[file] = m
		return m
	}
	var out []string
	out = append(out, checkAbsolute(dir, idsOf)...)
	_ = filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() || filepath.Ext(p) != ".html" {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, m := range reRef.FindAllSubmatch(b, -1) {
			ref := html.UnescapeString(string(m[1]))
			if ref == "" || ref == "#" {
				out = append(out, fmt.Sprintf("%s: empty link", filepath.ToSlash(p)))
				continue
			}
			if i := strings.Index(ref, ":"); i > 0 && !strings.ContainsAny(ref[:i], "/.#?") {
				continue // external
			}
			target, frag := ref, ""
			if i := strings.IndexByte(target, '#'); i >= 0 {
				target, frag = target[:i], target[i+1:]
			}
			if i := strings.IndexByte(target, '?'); i >= 0 {
				target = target[:i]
			}
			var file string
			switch {
			case target == "":
				file = p
			case strings.HasPrefix(target, "/brench/"): // 404.html works under the Pages sub-path
				file = filepath.Join(dir, filepath.FromSlash(strings.TrimPrefix(target, "/brench/")))
			case strings.HasPrefix(target, "/"):
				out = append(out, fmt.Sprintf("%s: absolute link %s", filepath.ToSlash(p), ref))
				continue
			default:
				file = filepath.Join(filepath.Dir(p), filepath.FromSlash(target))
			}
			if info, err := os.Stat(file); err == nil && info.IsDir() {
				file = filepath.Join(file, "index.html")
			}
			if _, err := os.Stat(file); err != nil {
				out = append(out, fmt.Sprintf("%s: broken link %s", filepath.ToSlash(p), ref))
				continue
			}
			if frag != "" && filepath.Ext(file) == ".html" && !idsOf(file)[frag] {
				out = append(out, fmt.Sprintf("%s: broken anchor %s", filepath.ToSlash(p), ref))
			}
		}
		return nil
	})
	return out
}
