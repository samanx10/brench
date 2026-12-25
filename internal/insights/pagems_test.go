package insights

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// pageMs is the page's fmtMs (web/js/util.js) in Go, so the live line and
// the tiles show the same digits.
func TestPageMsMatchesTheWebFormatter(t *testing.T) {
	vals := []float64{0, 0.0004, 0.003, 0.0035, 0.04, 0.5, 0.629, 1, 1.5, 17.49, 17.5, 99.99, 201, 999.4, 1000, 12345.6}
	want := []string{"0", "< 0.001", "0.003", "0.0035", "0.040", "0.500", "0.629", "1.000", "1.500", "17.49", "17.50", "99.99", "201.0", "999.4", "1,000", "12,346"}
	for i, v := range vals {
		if got := pageMs(v); got != want[i] {
			t.Errorf("pageMs(%v) = %q, want %q", v, got, want[i])
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	src, err := os.ReadFile(filepath.Join("..", "..", "web", "js", "util.js"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(src)
	start := strings.Index(s, "export function fmtMs(")
	end := strings.Index(s[start:], "\n}\n")
	script := "const isNum = (v) => typeof v === 'number' && isFinite(v); const nf0 = new Intl.NumberFormat('en-US', { maximumFractionDigits: 0 });\n" +
		strings.TrimPrefix(s[start:start+end+3], "export ") +
		"console.log(" + jsArray(vals) + ".map(fmtMs).join('|'));"
	path := filepath.Join(t.TempDir(), "ms.js")
	if err := os.WriteFile(path, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, path).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != strings.Join(want, "|") {
		t.Fatalf("page fmtMs %s\nGo pageMs  %s", got, strings.Join(want, "|"))
	}
}

func jsArray(v []float64) string {
	parts := make([]string, len(v))
	for i, x := range v {
		parts[i] = strings.TrimRight(strings.TrimRight(strconvF(x), "0"), ".")
		if parts[i] == "" {
			parts[i] = "0"
		}
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func strconvF(x float64) string { return strconv.FormatFloat(x, 'f', 6, 64) }
