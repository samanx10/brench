package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	helpPathRE  = regexp.MustCompile(`\b((?:docs|examples)/[A-Za-z0-9_./-]*[A-Za-z0-9_/])(?: \(([A-Z][A-Za-z ]+)\))?`)
	helpTopicRE = regexp.MustCompile(`brench help ([a-z-]+)`)
	mdHeadingRE = regexp.MustCompile(`(?m)^#{1,4} (.+)$`)
)

// Every docs/ or examples/ path a help page names exists, a "(Section)"
// after a Markdown page is one of its headings, and every 'brench help X'
// is a command or a topic: a beginner who follows a pointer finds the page.
func TestHelpLinksExist(t *testing.T) {
	pages := helpPages()
	pages["start"], pages["glossary"] = firstRunHelp, glossaryHelp
	known := append(slices.Clone(commandNames), helpTopicNames()...)
	known = append(known, "glossary", "topics")
	root := filepath.Join("..", "..")
	for name, page := range pages {
		for _, m := range helpPathRE.FindAllStringSubmatch(page, -1) {
			p := strings.TrimSuffix(m[1], ".")
			b, err := os.ReadFile(filepath.Join(root, p))
			if err != nil {
				if st, serr := os.Stat(filepath.Join(root, p)); serr != nil || !st.IsDir() {
					t.Errorf("%s help names %s, which does not exist", name, p)
				}
				continue
			}
			if m[2] == "" || !strings.HasSuffix(p, ".md") {
				continue
			}
			found := false
			for _, h := range mdHeadingRE.FindAllStringSubmatch(string(b), -1) {
				if strings.Contains(h[1], m[2]) {
					found = true
				}
			}
			if !found {
				t.Errorf("%s help points at %s (%s), which has no such heading", name, p, m[2])
			}
		}
		for _, m := range helpTopicRE.FindAllStringSubmatch(page, -1) {
			if !slices.Contains(known, m[1]) {
				t.Errorf("%s help says 'brench help %s', which is no command or topic", name, m[1])
			}
		}
	}
}

// brench help lists every help topic.
func TestMainHelpListsTopics(t *testing.T) {
	_, topics, ok := strings.Cut(mainHelp, "\nHelp topics")
	if !ok {
		t.Fatal("brench help has no Help topics list")
	}
	topics, _, _ = strings.Cut(topics, "\n\n")
	for name := range featureTopics {
		if name != "check" && !regexp.MustCompile(`\b`+name+`\b`).MatchString(topics) {
			t.Errorf("brench help does not list the %s topic", name)
		}
	}
}
