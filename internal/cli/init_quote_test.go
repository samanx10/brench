package cli

import (
	"strings"
	"testing"
)

// init prints the command to run what it wrote: the file name and URLs must
// be quoted for a shell (a space or {a,b} split or expanded the command).
func TestInitCommandQuotesFileAndURLs(t *testing.T) {
	got := strings.Join(initCommand(initOpts{mode: initCompare, url: "https://a.example/{x}", urlB: "https://b.example/"}, "my setups/vs.yaml"), " ")
	want := "brench vs 'https://a.example/{x}' https://b.example/ -f 'my setups/vs.yaml'"
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}
