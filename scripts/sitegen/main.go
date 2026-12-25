// Command sitegen renders the Markdown docs into the static site.
//
//	go run ./scripts/sitegen          # write site/docs/ from docs/
//	go run ./scripts/sitegen -check   # fail if site/docs/ is stale or any link in site/ is broken
//
// It owns site/docs/: every file there is generated, and files that no page
// produces any more are removed. The landing page, gallery and assets are
// hand-written and only link-checked. Run it from the repository root.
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
	{"docs/guide/glossary.md", "docs/glossary.html", "Glossary", "Guides"},
	{"docs/guide/concepts.md", "docs/concepts.html", "Concepts", "Guides"},
	{"docs/guide/reading-results.md", "docs/reading-results.html", "Reading results", "Guides"},
	{"docs/guide/cli.md", "docs/cli.html", "CLI reference", "Guides"},
	{"docs/guide/config.md", "docs/config.html", "Config files", "Guides"},
	{"docs/guide/import.md", "docs/import.html", "Import curl, HAR, OpenAPI", "Guides"},
	{"docs/guide/web-ui.md", "docs/web-ui.html", "Web UI and API", "Guides"},
	{"docs/guide/compare.md", "docs/compare.html", "Compare two targets", "Guides"},
	{"docs/guide/ci.md", "docs/ci.html", "CI and load gates", "Guides"},
	{"docs/guide/llm.md", "docs/llm.html", "LLM endpoints", "Guides"},
	{"docs/guide/websocket.md", "docs/websocket.html", "WebSocket", "Guides"},
	{"docs/guide/grpc.md", "docs/grpc.html", "gRPC", "Guides"},
	{"docs/guide/mcp.md", "docs/mcp.html", "MCP and agents", "Guides"},
	{"docs/guide/metrics.md", "docs/metrics.html", "Metrics export", "Guides"},
	{"docs/guide/distributed.md", "docs/distributed.html", "Distributed load", "Guides"},
	{"docs/guide/share.md", "docs/share.html", "Share and badges", "Guides"},
	{"docs/guide/faq.md", "docs/faq.html", "FAQ and troubleshooting", "Guides"},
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
			fmt.Fprintf(os.Stderr, "sitegen: %d problem(s); run `go run ./scripts/sitegen` and commit site/docs\n", len(problems))
			os.Exit(1)
		}
		fmt.Printf("sitegen: %d pages and files up to date, links ok\n", len(files))
		return
	}
	if err := write(files); err != nil {
		fatal(err)
	}
	fmt.Printf("sitegen: wrote %d files to %s\n", len(files), outDir)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "sitegen:", err)
	os.Exit(1)
}

// build renders every page and returns the files of site/docs keyed by
// their path under site/.
func build() (map[string][]byte, error) {
	files := map[string][]byte{}
	bySrc := map[string]page{}
	for _, p := range pages {
		bySrc[p.src] = p
	}
	var errs []string
	for i, p := range pages {
		raw, err := os.ReadFile(filepath.FromSlash(p.src))
		if err != nil {
			return nil, err
		}
		srcDir := path.Dir(p.src)
		outPageDir := path.Dir(p.out)
		urlFn := func(dest string, image bool) string {
			u, err := rewrite(dest, srcDir, outPageDir, bySrc, files)
			if err != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", p.src, err))
			}
			return u
		}
		imgFn := func(src string) (int, int) {
			if strings.Contains(src, "://") {
				return 0, 0
			}
			return imageSize(files[path.Join(outPageDir, src)])
		}
		d := Render(string(raw), Options{URL: urlFn, Image: imgFn, SplitLede: true})
		if d.Title == "" {
			errs = append(errs, p.src+": no level-1 heading")
		}
		files[p.out] = []byte(layout(i, d))
	}
	if len(errs) > 0 {
		return nil, errors.New(strings.Join(errs, "\n"))
	}
	return files, nil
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

// ---------- layout ----------

func layout(i int, d *Doc) string {
	p := pages[i]
	dir := path.Dir(p.out)
	root := strings.Repeat("../", strings.Count(p.out, "/")) // to site/
	rel := func(to string) string {
		r, _ := filepath.Rel(filepath.FromSlash(dir), filepath.FromSlash(to))
		return filepath.ToSlash(r)
	}
	title := d.Title + " · brench docs"
	desc := d.LedeText
	if desc == "" {
		desc = d.Title
	}
	desc = strings.Join(strings.Fields(desc), " ")
	if len(desc) > 300 {
		cut := strings.LastIndex(desc[:297], " ")
		desc = desc[:cut] + "…"
	}

	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	w("<!DOCTYPE html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n")
	w("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n")
	w("<title>%s</title>\n", esc(title))
	w("<meta name=\"description\" content=\"%s\">\n", esc(desc))
	w("<meta property=\"og:type\" content=\"article\">\n<meta property=\"og:site_name\" content=\"brench\">\n")
	w("<meta property=\"og:title\" content=\"%s\">\n", esc(title))
	w("<meta property=\"og:description\" content=\"%s\">\n", esc(desc))
	w("<meta property=\"og:url\" content=\"%s%s\">\n", siteURL, p.out)
	w("<meta property=\"og:image\" content=\"%sog.png\">\n", siteURL)
	w("<meta name=\"twitter:card\" content=\"summary_large_image\">\n")
	w("<link rel=\"icon\" href=\"%sfavicon.svg\">\n", root)
	w("<script>try{var t=localStorage.getItem('brench-theme');if(t)document.documentElement.dataset.theme=t}catch(e){}</script>\n")
	w("<link rel=\"stylesheet\" href=\"%[1]sassets/base.css\"><link rel=\"stylesheet\" href=\"%[1]sassets/docs.css\">\n", root)
	w("<script src=\"%sassets/site.js\" defer></script>\n", root)
	w("<script src=\"%sassets/docs.js\" defer></script>\n", root)
	w("<!-- Generated by scripts/sitegen from %s. Edit the Markdown, then run go run ./scripts/sitegen. -->\n", p.src)
	w("</head>\n<body>\n<a class=\"skip-link\" href=\"#main\">Skip to content</a>\n")
	w("<header class=\"site-header\"><div class=\"wrap\">\n")
	w("  <a class=\"brand\" href=\"%[1]sindex.html\"><img src=\"%[1]sfavicon.svg\" alt=\"\" width=\"20\" height=\"20\"> brench</a>\n", root)
	w("  <nav class=\"site-nav\" aria-label=\"Main\">\n    ")
	navItem := func(href, label string, current bool) {
		cur := ""
		if current {
			cur = ` aria-current="page"`
		}
		w("<a href=\"%s\"%s>%s</a>", href, cur, label)
	}
	navItem(root+"docs/index.html", "Docs", p.group != "Case studies")
	navItem(root+"docs/case-studies/index.html", "Case studies", p.group == "Case studies")
	navItem(root+"gallery/index.html", "Gallery", false)
	navItem(repoURL, "GitHub", false)
	w("\n  </nav>\n  <button class=\"theme-toggle\" type=\"button\" data-theme-toggle aria-label=\"Switch colour theme\"></button>\n</div></header>\n")
	w("<div class=\"wrap docs\">\n")

	list := func() {
		for _, g := range groups {
			w("<p class=\"label\">%s</p><ul>\n", g)
			for _, q := range pages {
				if q.group != g {
					continue
				}
				cur := ""
				if q.out == p.out {
					cur = ` aria-current="page"`
				}
				w("<li><a href=\"%s\"%s>%s</a></li>\n", rel(q.out), cur, esc(q.nav))
			}
			w("</ul>\n")
		}
	}
	w("<details class=\"docs-menu\">\n<summary>Docs menu <span class=\"docs-menu-current\">%s</span></summary>\n", esc(p.nav))
	w("<nav aria-label=\"Docs pages (menu)\">\n")
	list()
	w("</nav>\n</details>\n")
	w("<aside class=\"docs-side\">\n<nav aria-label=\"Docs pages\">\n")
	list()
	w("</nav>\n</aside>\n")

	w("<main id=\"main\" class=\"docs-main\">\n<header class=\"doc-head\">\n")
	w("<p class=\"eyebrow\">%s</p>\n", p.group)
	w("<h1>%s</h1>\n", d.TitleHTML)
	if d.Lede != "" {
		w("<p class=\"lede\">%s</p>\n", unbold(d.Lede))
	}
	w("</header>\n")
	var h2 []Heading
	for _, h := range d.Headings {
		if h.Level == 2 {
			h2 = append(h2, h)
		}
	}
	if len(h2) >= 2 {
		w("<nav class=\"toc\" aria-label=\"On this page\"><p class=\"label\">On this page</p><ul>\n")
		for _, h := range h2 {
			w("<li><a href=\"#%s\">%s</a></li>\n", h.ID, esc(h.Text))
		}
		w("</ul></nav>\n")
	}
	w("<article class=\"doc\">\n%s", d.Body)
	w("<p class=\"doc-source\">Source: <a href=\"%s/blob/main/%s\">%s</a></p>\n", repoURL, p.src, p.src)
	w("</article>\n")
	w("<nav class=\"pager\" aria-label=\"Previous and next page\">")
	if i > 0 {
		q := pages[i-1]
		w("<a class=\"pager-prev\" href=\"%s\" rel=\"prev\"><span class=\"pager-dir\">Previous</span><span class=\"pager-title\">%s</span></a>", rel(q.out), esc(q.nav))
	}
	if i+1 < len(pages) {
		q := pages[i+1]
		w("<a class=\"pager-next\" href=\"%s\" rel=\"next\"><span class=\"pager-dir\">Next</span><span class=\"pager-title\">%s</span></a>", rel(q.out), esc(q.nav))
	}
	w("</nav>\n</main>\n</div>\n")
	w("<footer class=\"site-footer\"><div class=\"wrap\">MIT licence · <a href=\"%s\">GitHub</a> · <a href=\"%sdocs/index.html\">Docs</a> · <a href=\"%sdocs/case-studies/index.html\">Case studies</a> · <a href=\"%sgallery/index.html\">Gallery</a></div></footer>\n", repoURL, root, root, root)
	w("</body>\n</html>\n")
	return b.String()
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
		if old, err := os.ReadFile(dst); err == nil && bytes.Equal(old, b) {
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
		case !bytes.Equal(old, files[n]):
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
