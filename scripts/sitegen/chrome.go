package main

// The parts every generated page shares: <head>, the site header and the
// footer. Hand-written pages (the landing page, the gallery) get the same
// footer through the sitegen:footer markers (see inject.go).

import (
	"fmt"
	"strings"
)

// Theme colours for the browser chrome (the --bg token of each theme).
const (
	themeLight = "#f8faff"
	themeDark  = "#0b0d14"
)

// head describes the <head> of one page.
type head struct {
	out     string // path under site/, e.g. docs/ci.html
	title   string // full <title>
	desc    string // meta description, also og:description
	kind    string // og:type: article or website
	ogImage string // path under site/ of the 1200x630 PNG card
	ogAlt   string
	jsonLD  []string // JSON-LD blocks, already marshalled
	noindex bool
	docs    bool // load docs.css and docs.js
	root    string
}

// canonical is the public URL of a page under site/.
func canonical(out string) string {
	switch {
	case out == "index.html":
		return siteURL
	case strings.HasSuffix(out, "/index.html"):
		return siteURL + strings.TrimSuffix(out, "index.html")
	}
	return siteURL + out
}

func (h head) render(b *strings.Builder) {
	w := func(format string, a ...any) { fmt.Fprintf(b, format, a...) }
	root := h.root
	w("<!DOCTYPE html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n")
	w("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n")
	w("<meta name=\"color-scheme\" content=\"light dark\">\n")
	w("<title>%s</title>\n", esc(h.title))
	w("<meta name=\"description\" content=\"%s\">\n", esc(h.desc))
	if h.noindex {
		w("<meta name=\"robots\" content=\"noindex\">\n")
	} else {
		w("<link rel=\"canonical\" href=\"%s\">\n", canonical(h.out))
	}
	w("<meta name=\"theme-color\" content=\"%s\" media=\"(prefers-color-scheme: light)\">\n", themeLight)
	w("<meta name=\"theme-color\" content=\"%s\" media=\"(prefers-color-scheme: dark)\">\n", themeDark)
	kind := h.kind
	if kind == "" {
		kind = "article"
	}
	w("<meta property=\"og:type\" content=\"%s\">\n<meta property=\"og:site_name\" content=\"brench\">\n", kind)
	w("<meta property=\"og:title\" content=\"%s\">\n", esc(h.title))
	w("<meta property=\"og:description\" content=\"%s\">\n", esc(h.desc))
	w("<meta property=\"og:url\" content=\"%s\">\n", canonical(h.out))
	img := h.ogImage
	if img == "" {
		img = "og.png"
	}
	w("<meta property=\"og:image\" content=\"%s%s\">\n", siteURL, img)
	w("<meta property=\"og:image:type\" content=\"image/png\">\n<meta property=\"og:image:width\" content=\"1200\">\n<meta property=\"og:image:height\" content=\"630\">\n")
	if h.ogAlt != "" {
		w("<meta property=\"og:image:alt\" content=\"%s\">\n", esc(h.ogAlt))
	}
	w("<meta name=\"twitter:card\" content=\"summary_large_image\">\n")
	w("<meta name=\"twitter:image\" content=\"%s%s\">\n", siteURL, img)
	w("<link rel=\"icon\" href=\"%sfavicon.svg\" type=\"image/svg+xml\">\n", root)
	w("<link rel=\"icon\" href=\"%sfavicon-32.png\" type=\"image/png\" sizes=\"32x32\">\n", root)
	w("<link rel=\"apple-touch-icon\" href=\"%sapple-touch-icon.png\">\n", root)
	w("<link rel=\"manifest\" href=\"%ssite.webmanifest\">\n", root)
	w("<link rel=\"alternate\" type=\"application/atom+xml\" title=\"brench changelog\" href=\"%schangelog.xml\">\n", root)
	w("<script>try{var t=localStorage.getItem('brench-theme');if(t)document.documentElement.dataset.theme=t}catch(e){}</script>\n")
	w("<link rel=\"stylesheet\" href=\"%[1]sassets/base.css\"><link rel=\"stylesheet\" href=\"%[1]sassets/docs.css\">\n", root)
	w("<script src=\"%sassets/site.js\" defer></script>\n", root)
	w("<script src=\"%sassets/docs.js\" defer></script>\n", root)
	w("<script src=\"%sassets/search.js\" defer data-root=\"%s\"></script>\n", root, root)
	for _, j := range h.jsonLD {
		w("<script type=\"application/ld+json\">%s</script>\n", j)
	}
}

// header writes the skip link and the sticky site header. current is the
// nav entry to mark: "docs", "case-studies", "gallery" or "".
func header(b *strings.Builder, root, current string) {
	w := func(format string, a ...any) { fmt.Fprintf(b, format, a...) }
	w("<a class=\"skip-link\" href=\"#main\">Skip to content</a>\n")
	w("<header class=\"site-header\"><div class=\"wrap\">\n")
	w("  <a class=\"brand\" href=\"%[1]sindex.html\"><img src=\"%[1]sfavicon.svg\" alt=\"\" width=\"20\" height=\"20\"> brench</a>\n", root)
	w("  <nav class=\"site-nav\" aria-label=\"Main\">\n    ")
	item := func(href, label, key string) {
		cur := ""
		if key != "" && key == current {
			cur = ` aria-current="page"`
		}
		w("<a href=\"%s\"%s>%s</a>", href, cur, label)
	}
	item(root+"docs/index.html", "Docs", "docs")
	item(root+"docs/case-studies/index.html", "Case studies", "case-studies")
	item(root+"gallery/index.html", "Gallery", "gallery")
	item(repoURL, "GitHub", "")
	w("\n  </nav>\n  <button class=\"theme-toggle\" type=\"button\" data-theme-toggle aria-label=\"Switch colour theme\"></button>\n</div></header>\n")
}

// footer is the site footer: the same three columns on every page. root is
// the relative (or absolute, for 404.html) path to site/.
func footer(root string) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	w("<footer class=\"site-footer site-footer-cols\"><div class=\"wrap\">\n")
	w("<div class=\"footer-brand\"><a class=\"brand\" href=\"%[1]sindex.html\"><img src=\"%[1]sfavicon.svg\" alt=\"\" width=\"20\" height=\"20\"> brench</a>\n", root)
	w("<p>Honest load tests for HTTP, WebSocket and gRPC from one Go binary. Free and MIT licensed: no accounts, no cookies, no tracking.</p>\n")
	w("<p>Only test systems you own or have permission to test.</p></div>\n")
	col := func(title string, links [][2]string) {
		w("<nav class=\"footer-col\" aria-label=\"%s\"><p class=\"label\">%s</p><ul>\n", title, title)
		for _, l := range links {
			href := l[0]
			if !strings.Contains(href, "://") {
				href = root + href
			}
			w("<li><a href=\"%s\">%s</a></li>\n", href, l[1])
		}
		w("</ul></nav>\n")
	}
	col("Product", [][2]string{
		{"docs/index.html", "Docs"},
		{"docs/case-studies/index.html", "Case studies"},
		{"gallery/index.html", "Gallery"},
		{"changelog.html", "Changelog"},
		{"roadmap.html", "Roadmap"},
	})
	col("Project", [][2]string{
		{repoURL, "GitHub"},
		{repoURL + "/issues/new/choose", "Report a problem"},
		{"badges.html", "README badges"},
		{"security.html", "Security"},
		{"license.html", "Licence"},
	})
	col("Site", [][2]string{
		{"privacy.html", "Privacy"},
		{"accessibility.html", "Accessibility"},
		{"changelog.xml", "Changelog feed (Atom)"},
		{"llms.txt", "llms.txt"},
	})
	w("</div></footer>\n")
	return b.String()
}
