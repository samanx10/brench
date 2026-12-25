package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

// Every --share-dir help text must name exactly the files writeShareDir writes.
func TestShareDirHelpNamesEveryFile(t *testing.T) {
	for name, help := range map[string]string{"run": runHelp, "vs": vsHelp, "llm": llmHelp} {
		i := strings.Index(help, "--share-dir DIR")
		if i < 0 {
			t.Fatalf("%s help has no --share-dir", name)
		}
		text := help[i:]
		text = text[:strings.Index(text, "into DIR")]
		for _, f := range shareFiles {
			ext := filepath.Ext(f)
			base := strings.TrimSuffix(f, ext)
			if !strings.Contains(text, f) && !strings.Contains(text, base+".svg/"+ext) {
				t.Errorf("%s help for --share-dir does not mention %s: %q", name, f, text)
			}
		}
	}
}

// brench run --share-dir writes the PNGs its help promises.
func TestWriteShareDirRunWritesPNGs(t *testing.T) {
	dir := t.TempDir()
	files, err := WriteShareDirRun(dir, fixtureConstantRate())
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(files, "\n")
	for _, f := range []string{"poster.png", "og.png", "badge.png"} {
		if !strings.Contains(got, f) {
			t.Errorf("share dir missing %s: %v", f, files)
		}
	}
}
