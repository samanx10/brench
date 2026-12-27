package main

// The docs search index: site/search.json, read by assets/search.js. One
// entry per page, with its sections (heading, anchor, the start of the
// section's text and the flags and code words in it). The whole index is
// matched in the browser; nothing is sent anywhere.

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"
)

const searchOut = "search.json"

var (
	reSection = regexp.MustCompile(`<h([23]) id="([^"]+)">(.*?)</h[23]>`)
	reCode    = regexp.MustCompile(`<code[^>]*>([^<]{2,40})</code>`)
	reFlag    = regexp.MustCompile(`(?:^|\s)(--?[a-z][a-z0-9-]{1,30})`)
)

type searchPage struct {
	Title   string          `json:"t"`
	URL     string          `json:"u"`
	Group   string          `json:"g"`
	Lede    string          `json:"l,omitempty"`
	Section []searchSection `json:"s"`
}

// searchSection is [anchor, heading, text, keywords].
type searchSection [4]string

func (g *gen) search() error {
	var idx []searchPage
	add := func(p page, d *Doc) {
		sp := searchPage{Title: d.Title, URL: p.out, Group: p.group, Lede: clip(oneLine(d.LedeText), 200)}
		body := d.Body
		locs := reSection.FindAllStringSubmatchIndex(body, -1)
		for i, l := range locs {
			end := len(body)
			if i+1 < len(locs) {
				end = locs[i+1][0]
			}
			chunk := body[l[1]:end]
			sp.Section = append(sp.Section, searchSection{
				body[l[4]:l[5]],
				oneLine(plain(body[l[6]:l[7]])),
				clip(oneLine(plain(chunk)), 160),
				keywords(chunk),
			})
		}
		idx = append(idx, sp)
	}
	for i, p := range pages {
		add(p, g.docs[i])
	}
	for i, p := range sitePages {
		add(p, g.sites[i])
	}
	b, err := json.Marshal(idx)
	if err != nil {
		return err
	}
	g.files[searchOut] = append(b, '\n')
	return nil
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := strings.LastIndex(s[:n], " ")
	if cut < n/2 {
		cut = n
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
	}
	return s[:cut] + "…"
}

// keywords are the flags and short code words of a section, for matching.
func keywords(h string) string {
	seen := map[string]bool{}
	var out []string
	addW := func(w string) {
		w = strings.TrimSpace(w)
		if w == "" || seen[w] || len(out) >= 40 {
			return
		}
		seen[w] = true
		out = append(out, w)
	}
	for _, m := range reCode.FindAllStringSubmatch(h, -1) {
		code := plain(m[1])
		if !strings.ContainsAny(code, " \n") {
			addW(code)
		}
		for _, f := range reFlag.FindAllStringSubmatch(code, -1) {
			addW(f[1])
		}
	}
	return strings.Join(out, " ")
}
