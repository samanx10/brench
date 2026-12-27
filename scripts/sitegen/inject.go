package main

// Hand-written pages (the landing page, the gallery) share the generated
// footer: sitegen replaces whatever is between these two markers with it.
// A page without the markers is left alone.

import (
	"os"
	"strings"
)

const (
	footerStart = "<!-- sitegen:footer -->"
	footerEnd   = "<!-- /sitegen:footer -->"
)

func (g *gen) injectFooters() error {
	for _, p := range handPages {
		b, ok := g.files[p] // already rewritten by an earlier step (see landing.go)
		if !ok {
			var err error
			if b, err = os.ReadFile("site/" + p); err != nil {
				continue
			}
		}
		s := string(b)
		i := strings.Index(s, footerStart)
		j := strings.Index(s, footerEnd)
		if i < 0 || j < i {
			continue
		}
		root := strings.Repeat("../", strings.Count(p, "/"))
		s = s[:i+len(footerStart)] + "\n" + footer(root) + s[j:]
		g.files[p] = normalize(p, []byte(s))
	}
	return nil
}
