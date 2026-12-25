package cli

import (
	"bytes"
	"fmt"
	"html"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/samanx10/brench/internal/models"
	share "github.com/samanx10/brench/internal/render"
)

// pageMeta is the link-preview metadata of a shared report page.
type pageMeta struct {
	Title, Desc string
	URL         string // canonical page URL ("" when unknown)
	Image       string // og.png URL
	ImageSVG    string // og.svg URL
	ImageAlt    string
}

var (
	svgTitleRe = regexp.MustCompile(`<title id="t">([^<]*)</title>`)
	svgDescRe  = regexp.MustCompile(`<desc id="d">([^<]*)</desc>`)
)

// docSummary returns a title and a one-paragraph description of d, taken
// from the accessible title and description of its Open Graph card.
func docSummary(d share.Doc) (title, desc string) {
	og := ogCard(d, share.Options{})
	if m := svgTitleRe.FindStringSubmatch(og); m != nil {
		title = html.UnescapeString(m[1])
	}
	if m := svgDescRe.FindStringSubmatch(og); m != nil {
		desc = html.UnescapeString(m[1])
	}
	return title, truncateRunes(desc, 280)
}

func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

// metaTags renders Open Graph and Twitter card tags. Every value is escaped.
// faviconSVG is the brench trace mark, the same glyph as web/index.html's
// favicon and the mark on posters.
const faviconSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path d="M3 18h4l3-12 4 12 3-6h4" fill="none" stroke="#3451c7" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"/></svg>`

// faviconDataURI is faviconSVG as a data: URI for a <link rel="icon">.
const faviconDataURI = "data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24'%3E%3Cpath d='M3 18h4l3-12 4 12 3-6h4' fill='none' stroke='%233451c7' stroke-width='2.4' stroke-linecap='round' stroke-linejoin='round'/%3E%3C/svg%3E"

func metaTags(m pageMeta) string {
	var b strings.Builder
	tag := func(attr, key, val string) {
		if val != "" {
			fmt.Fprintf(&b, "<meta %s=\"%s\" content=\"%s\">\n", attr, key, html.EscapeString(val))
		}
	}
	tag("name", "description", m.Desc)
	tag("property", "og:type", "website")
	tag("property", "og:site_name", "brench")
	tag("property", "og:title", m.Title)
	tag("property", "og:description", m.Desc)
	tag("property", "og:url", m.URL)
	tag("property", "og:image", m.Image)
	if m.Image != "" {
		tag("property", "og:image:type", "image/png")
		tag("property", "og:image:width", "1200")
		tag("property", "og:image:height", "630")
		tag("property", "og:image:alt", m.ImageAlt)
	}
	tag("name", "twitter:card", "summary_large_image")
	tag("name", "twitter:title", m.Title)
	tag("name", "twitter:description", m.Desc)
	tag("name", "twitter:image", m.Image)
	tag("name", "twitter:image:alt", m.ImageAlt)
	// The trace mark as an inline icon, the same as the web UI's favicon, so
	// the browser does not request /favicon.ico and log a 404. data: images
	// are allowed by the share server's CSP (img-src 'self' data:).
	fmt.Fprintf(&b, "<link rel=\"icon\" href=\"%s\">\n", faviconDataURI)
	if m.ImageSVG != "" {
		fmt.Fprintf(&b, "<link rel=\"alternate\" type=\"image/svg+xml\" href=\"%s\">\n", html.EscapeString(m.ImageSVG))
	}
	if m.URL != "" {
		fmt.Fprintf(&b, "<link rel=\"canonical\" href=\"%s\">\n", html.EscapeString(m.URL))
	}
	return b.String()
}

// writeSharePage writes the HTML report of d with link-preview tags in <head>.
func writeSharePage(w io.Writer, d share.Doc, m pageMeta) error {
	var buf bytes.Buffer
	if err := writeHTML(&buf, d); err != nil {
		return err
	}
	page := buf.Bytes()
	i := bytes.Index(page, []byte("</head>"))
	if i < 0 {
		_, err := w.Write(page)
		return err
	}
	if _, err := w.Write(page[:i]); err != nil {
		return err
	}
	if _, err := io.WriteString(w, metaTags(m)); err != nil {
		return err
	}
	_, err := w.Write(page[i:])
	return err
}

// siteFiles are the files `brench report --site` writes, in order.
var siteFiles = []string{"index.html", "og.png", "og.svg", "poster.png", "poster.svg", "badge.svg", "summary.md", "result.json", ".nojekyll"}

// checkBaseURL validates --base-url / --public-url: absolute http(s), no
// query or fragment. It returns the URL without a trailing slash.
func checkBaseURL(flagName, s string) (string, error) {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", usagef("%s must be an absolute http(s) URL such as https://you.github.io/bench, got %q", flagName, s)
	}
	if u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", usagef("%s must not have credentials, a query or a fragment: %q", flagName, s)
	}
	return strings.TrimRight(s, "/"), nil
}

// writeSite writes a self-contained static site for d into dir: the report
// page with link-preview tags, PNG and SVG cards, the badge and the JSON.
// baseURL (optional, already checked) makes the og:image and og:url absolute,
// which link previews need; without it the image URLs are relative.
func writeSite(dir, baseURL string, d share.Doc, o share.Options) ([]string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	d = scrubDoc(d)
	title, desc := docSummary(d)
	m := pageMeta{Title: title, Desc: desc, Image: "og.png", ImageSVG: "og.svg", ImageAlt: desc}
	if baseURL != "" {
		m.URL = baseURL + "/"
		m.Image = baseURL + "/og.png"
		m.ImageSVG = baseURL + "/og.svg"
	}
	renderers := map[string]func(io.Writer) error{
		"index.html":  func(w io.Writer) error { return writeSharePage(w, d, m) },
		"og.png":      func(w io.Writer) error { return share.PNG(w, ogCard(d, o)) },
		"og.svg":      func(w io.Writer) error { return writeString(w, ogCard(d, o)) },
		"poster.png":  func(w io.Writer) error { return share.PNG(w, poster(d, o)) },
		"poster.svg":  func(w io.Writer) error { return writeString(w, poster(d, o)) },
		"badge.svg":   func(w io.Writer) error { return writeString(w, badge(d)) },
		"summary.md":  func(w io.Writer) error { return writeMarkdownDoc(w, d) },
		"result.json": func(w io.Writer) error { return writeJSONDoc(w, d) },
		".nojekyll":   func(io.Writer) error { return nil },
	}
	return writeFiles(dir, siteFiles, renderers)
}

func writeFiles(dir string, names []string, renderers map[string]func(io.Writer) error) ([]string, error) {
	var written []string
	for _, name := range names {
		p := filepath.Join(dir, name)
		f, err := os.Create(p)
		if err != nil {
			return written, err
		}
		if err := renderers[name](f); err != nil {
			f.Close()
			return written, fmt.Errorf("%s: %w", name, err)
		}
		if err := f.Close(); err != nil {
			return written, err
		}
		written = append(written, p)
	}
	return written, nil
}

// scrubDoc is redactDoc plus what a public link must not carry: credentials
// and secret-looking query values in target URLs, request bodies of the
// comparison base config, and agent error strings (they can name addresses).
// Decoding into the typed models already drops any field brench does not know.
func scrubDoc(d share.Doc) share.Doc {
	d = redactDoc(d)
	switch d.Kind {
	case share.KindRun:
		r := scrubRun(*d.Run)
		d.Run = &r
	case share.KindComparison:
		c := *d.Comparison
		c.Config.Base.URL = scrubURL(c.Config.Base.URL)
		if c.Config.Base.Body != "" {
			c.Config.Base.Body = fmt.Sprintf("[redacted: %d bytes]", len(c.Config.Base.Body))
		}
		c.Config.TargetA, c.Config.TargetB = scrubURL(c.Config.TargetA), scrubURL(c.Config.TargetB)
		c.A.Target, c.B.Target = scrubURL(c.A.Target), scrubURL(c.B.Target)
		c.A.Result, c.B.Result = scrubRun(c.A.Result), scrubRun(c.B.Result)
		c.Environment = scrubEnv(c.Environment)
		d.Comparison = &c
	case share.KindLLM:
		l := *d.LLM
		l.Config.BaseURL = scrubURL(l.Config.BaseURL)
		l.Environment = scrubEnv(l.Environment)
		d.LLM = &l
	}
	return d
}

func scrubRun(r models.FinalResult) models.FinalResult {
	r.Test.Config.URL = scrubURL(r.Test.Config.URL)
	if r.Test.Config.Scenario != nil {
		sc := *r.Test.Config.Scenario
		sc.Steps = append([]models.Step(nil), sc.Steps...)
		for i := range sc.Steps {
			sc.Steps[i].URL = scrubURL(sc.Steps[i].URL)
		}
		r.Test.Config.Scenario = &sc
	}
	r.Environment = scrubEnv(r.Environment)
	return r
}

// scrubEnv drops agent error strings, which can name addresses or ports.
func scrubEnv(e *models.Environment) *models.Environment {
	if e == nil || len(e.Agents) == 0 {
		return e
	}
	c := *e
	c.Agents = append([]models.AgentEnv(nil), e.Agents...)
	for i := range c.Agents {
		if c.Agents[i].Error != "" {
			c.Agents[i].Error = "[redacted]"
		}
	}
	return &c
}

// scrubURL removes user info and replaces secret-looking query values.
func scrubURL(s string) string {
	if s == "" {
		return s
	}
	u, err := url.Parse(s)
	if err != nil {
		return "[unparseable URL]"
	}
	u.User = nil
	if u.RawQuery != "" {
		q := u.Query()
		for k := range q {
			if sensitiveHeader(k) || strings.EqualFold(k, "sig") || strings.EqualFold(k, "signature") {
				q[k] = []string{redacted}
			}
		}
		u.RawQuery = q.Encode()
	}
	return u.String()
}
