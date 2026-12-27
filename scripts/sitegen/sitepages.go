package main

// Site pages: the changelog, roadmap, security, privacy, accessibility and
// badge pages are rendered from Markdown like the docs, without the docs
// sidebar. The licence page and the 404 page are assembled here too.

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// sitePages are Markdown files rendered as top-level pages of the site.
var sitePages = []page{
	{"CHANGELOG.md", "changelog.html", "Changelog", "Project"},
	{"docs/ROADMAP.md", "roadmap.html", "Roadmap", "Project"},
	{"SECURITY.md", "security.html", "Security", "Project"},
	{"docs/site/badges.md", "badges.html", "README badges", "Project"},
	{"docs/site/privacy.md", "privacy.html", "Privacy", "Site"},
	{"docs/site/accessibility.md", "accessibility.html", "Accessibility", "Site"},
}

// safetySrc is appended to the security page.
const safetySrc = "docs/site/safety.md"

func init() {
	aliases[safetySrc] = "security.html"
}

var (
	reRefDef     = regexp.MustCompile(`(?m)^\[[^\]]+\]:\s+\S+\s*$\n?`)
	reVersionH2  = regexp.MustCompile(`(?m)^## \[([^\]]+)\]`)
	reMDLink     = regexp.MustCompile(`\]\(([^()\s]+)\)`)
	reFenceStart = regexp.MustCompile("^\\s*(```|~~~)")
)

// site renders everything outside the docs pages.
func (g *gen) site() error {
	for _, p := range sitePages {
		raw, err := os.ReadFile(filepath.FromSlash(p.src))
		if err != nil {
			return err
		}
		src := string(raw)
		v := view{out: p.out, src: p.src, nav: p.nav, group: p.group, docsIdx: -1, ogImage: ogPath(p.out)}
		switch p.src {
		case "CHANGELOG.md":
			src = changelogMarkdown(src)
			v.tocLevel = 3
			v.intro = `<p class="doc-follow">Follow new entries with the <a href="changelog.xml">Atom feed</a>, or watch releases on <a href="` + repoURL + `/releases">GitHub</a>.</p>` + "\n"
		case "SECURITY.md":
			extra, err := os.ReadFile(filepath.FromSlash(safetySrc))
			if err != nil {
				return err
			}
			// The extra file's own title becomes a section of the page.
			// Its links are relative to docs/site; make them relative to the root.
			more := reMDLink.ReplaceAllStringFunc(normalizeNL(string(extra)), func(m string) string {
				dest := m[2 : len(m)-1]
				if strings.Contains(dest, ":") || strings.HasPrefix(dest, "#") {
					return m
				}
				return "](" + path.Join(path.Dir(safetySrc), dest) + ")"
			})
			src = strings.TrimRight(src, "\n") + "\n\n" + strings.Replace(more, "# ", "## ", 1)
		}
		d := g.render(p.src, p.out, src)
		g.sites = append(g.sites, d)
		v.d = d
		v.ogAlt = d.Title + ", brench"
		g.files[p.out] = []byte(renderView(v))
	}
	steps := []func() error{g.license, g.notFound, g.feed, g.search, g.sitemap, g.llms, g.ogImages, g.icons, g.landing, g.injectFooters}
	for i, step := range steps {
		t0 := time.Now()
		err := step()
		if os.Getenv("SITEGEN_TRACE") != "" {
			fmt.Fprintf(os.Stderr, "step %d: %v\n", i, time.Since(t0))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func normalizeNL(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

// changelogMarkdown turns Keep a Changelog headings ("## [0.2.0] - date")
// into plain ones and drops the link reference definitions, which the
// renderer does not support.
func changelogMarkdown(s string) string {
	s = normalizeNL(s)
	s = reRefDef.ReplaceAllString(s, "")
	return reVersionH2.ReplaceAllString(s, "## $1")
}

// markdownCopy is the Markdown source of a page as published next to it,
// with relative links made absolute so the file reads well on its own (for
// example to a coding agent that fetched it through llms.txt).
func (g *gen) markdownCopy(src, raw string) []byte {
	raw = normalizeNL(raw)
	out := g.bySrc[src].out
	lines := stripComments(strings.Split(raw, "\n")) // maintainer notes stay in the repo, as on the HTML page
	inFence := false
	for i, l := range lines {
		if reFenceStart.MatchString(l) {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		lines[i] = reMDLink.ReplaceAllStringFunc(l, func(m string) string {
			dest := m[2 : len(m)-1]
			return "](" + g.absURL(dest, src, out) + ")"
		})
	}
	return []byte(strings.Join(lines, "\n"))
}

// absURL is the public URL of a link destination written in src, preferring
// the Markdown copy of a docs page.
func (g *gen) absURL(dest, src, out string) string {
	u, err := rewrite(dest, path.Dir(src), path.Dir(out), g.bySrc, g.files)
	if err != nil || u == "" || strings.HasPrefix(u, "#") || strings.Contains(u, "://") || strings.HasPrefix(u, "mailto:") {
		return u
	}
	target, frag := u, ""
	if i := strings.IndexByte(u, '#'); i >= 0 {
		target, frag = u[:i], u[i:]
	}
	full := path.Clean(path.Join(path.Dir(out), target))
	for _, p := range pages {
		if p.out == full {
			return siteURL + mdOut(full) + frag
		}
	}
	return canonical(full) + frag
}

// ---------- licence ----------

func (g *gen) license() error {
	mit, err := os.ReadFile("LICENSE")
	if err != nil {
		return err
	}
	deps, err := thirdParty()
	if err != nil {
		return err
	}
	fonts := siteFonts()

	var md strings.Builder
	md.WriteString("# Licence\n\n")
	md.WriteString("brench is free software under the MIT licence. This page has its full text, the licences of the Go modules compiled into the brench binary, and the licences of the fonts this site uses.\n\n")
	md.WriteString("## brench: MIT licence\n\n")
	md.WriteString("The licence of brench itself, from [LICENSE](LICENSE):\n\n")
	md.WriteString("```text\n" + strings.TrimRight(normalizeNL(string(mit)), "\n") + "\n```\n\n")
	md.WriteString("## Third-party software\n\n")
	md.WriteString("The brench binary is built with Go and these modules, listed in [go.mod](go.mod). The list and the licence texts below are generated from the module sources by `go run ./scripts/sitegen`, not written by hand.\n\n")
	md.WriteString("| Module | Version | Licence |\n|---|---|---|\n")
	for _, d := range deps {
		link := d.Path
		if d.URL != "" {
			link = "[" + d.Path + "](" + d.URL + ")"
		}
		fmt.Fprintf(&md, "| %s | %s | %s |\n", link, d.Version, d.SPDX)
	}
	md.WriteString("\n")
	d := g.render("LICENSE", "license.html", md.String())

	// The licence texts go after the rendered table, each in a <details>.
	var body strings.Builder
	body.WriteString(d.Body)
	body.WriteString("<h3 id=\"licence-texts\">Licence texts</h3>\n<p>The full licence text of each one, with its NOTICE file where it has one.</p>\n")
	for _, dep := range deps {
		fmt.Fprintf(&body, "<details class=\"licence-text\"><summary><span class=\"mono\">%s</span> <span class=\"muted\">%s · %s</span></summary>\n", esc(dep.Path), esc(dep.Version), esc(dep.SPDX))
		fmt.Fprintf(&body, "<pre data-no-copy tabindex=\"0\"><code>%s</code></pre></details>\n", esc(dep.Text))
	}
	body.WriteString("<h2 id=\"fonts-and-icons\">Fonts and icons</h2>\n")
	if len(fonts) == 0 {
		body.WriteString("<p>This site uses your system's fonts. It loads no web fonts.</p>\n")
	} else {
		body.WriteString("<p>This site serves its own copies of these fonts, so no font is loaded from another site. Their licence must travel with the fonts, so its text is here and next to the font files.</p>\n<ul>\n")
		for _, f := range fonts {
			if f.File != "" {
				fmt.Fprintf(&body, "<li><span class=\"mono\">%s</span></li>\n", esc(f.File))
			}
		}
		body.WriteString("</ul>\n")
		for _, f := range fonts {
			if f.License == "" {
				continue
			}
			// The file link sits outside <summary>: a link inside it is a control inside a control.
			fmt.Fprintf(&body, "<details class=\"licence-text\"><summary><span class=\"mono\">%s</span></summary>\n<p><a href=\"assets/fonts/%s\">%s as a file</a>, next to the fonts.</p>\n<pre data-no-copy tabindex=\"0\"><code>%s</code></pre></details>\n", esc(f.License), esc(f.License), esc(f.License), esc(f.Text))
		}
	}
	body.WriteString("<p>The icons on this site (the logo, theme and menu icons) are drawn for brench and are covered by its MIT licence. The PNG images that brench and this site draw use the Go fonts from <span class=\"mono\">golang.org/x/image</span>, under the BSD-style licence listed above.</p>\n")
	d.Body = body.String()
	headings := append([]Heading{}, d.Headings...)
	d.Headings = append(headings, Heading{Level: 2, ID: "fonts-and-icons", Text: "Fonts and icons"})
	g.files["license.html"] = []byte(renderView(view{
		out: "license.html", src: "LICENSE", nav: "Licence", group: "Project", d: d, docsIdx: -1,
		ogImage: ogPath("license.html"), ogAlt: "Licence, brench",
	}))
	g.sites = append(g.sites, d)
	return nil
}

// ---------- 404 ----------

// notFound writes 404.html. GitHub Pages serves it for any missing path
// under /brench/, so every link in it is absolute.
func (g *gen) notFound() error {
	root := "/brench/"
	var b strings.Builder
	head{out: "404.html", title: "Page not found · brench", desc: "This page does not exist on the brench site.", kind: "website", root: root, noindex: true}.render(&b)
	b.WriteString("<!-- Generated by scripts/sitegen (sitepages.go). GitHub Pages serves this file for any missing path, so links are absolute to /brench/. -->\n</head>\n<body>\n")
	header(&b, root, "")
	b.WriteString(`<main id="main" class="wrap nf">
<p class="nf-code" aria-hidden="true">404</p>
<h1>This request was never sent.</h1>
<p class="lede">No page lives at this address. The link may be old, or the page moved when the docs were reorganised.</p>
<figure class="nf-strip">
<svg viewBox="0 0 400 48" role="img" aria-labelledby="nf-strip-cap" preserveAspectRatio="none">
<defs><pattern id="nf-hatch" width="4" height="4" patternUnits="userSpaceOnUse" patternTransform="rotate(45)"><line x1="0" y1="0" x2="0" y2="4" class="nf-hatch-line"/></pattern></defs>
`)
	// 40 sample ticks, one missing: drawn as a hatched gap.
	for i := 0; i < 40; i++ {
		x := 5 + i*10
		if i == 26 {
			fmt.Fprintf(&b, "<rect class=\"nf-gap\" x=\"%d\" y=\"6\" width=\"8\" height=\"36\"/>\n", x-4)
			continue
		}
		h := 10 + (i*7)%9
		fmt.Fprintf(&b, "<line class=\"nf-tick\" x1=\"%d\" x2=\"%d\" y1=\"%d\" y2=\"42\"/>\n", x, x, 42-h)
	}
	b.WriteString(`</svg>
<figcaption id="nf-strip-cap">Forty requests, one never sent. Like the requests a closed-loop load tester never sends, this page was never measured.</figcaption>
</figure>
<p class="nf-search" data-search-hint hidden>Looking for something in the docs? Press <kbd>/</kbd> to search.</p>
<div class="nf-row">
<a class="btn btn-primary" href="/brench/index.html">Go to the home page</a>
<a class="btn" href="/brench/docs/index.html">Open the docs</a>
<a class="btn" href="/brench/docs/concepts.html#coordinated-omission">What is coordinated omission?</a>
</div>
</main>
`)
	b.WriteString(footer(root))
	b.WriteString("</body>\n</html>\n")
	g.files["404.html"] = []byte(b.String())
	return nil
}
