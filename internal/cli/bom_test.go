package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

// utf16le is text as Windows PowerShell 5.1 saves it with > or Out-File.
func utf16le(s string) []byte {
	b := []byte{0xff, 0xfe}
	for _, u := range utf16.Encode([]rune(s)) {
		b = append(b, byte(u), byte(u>>8))
	}
	return b
}

// Files saved by Windows tools start with a byte order mark (UTF-8 from
// Notepad or Set-Content -Encoding utf8, UTF-16 from PowerShell 5.1's >):
// configs, reports, baselines and imports read them like plain UTF-8.
func TestReadsFilesWithAByteOrderMark(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	run, err := os.ReadFile(filepath.Join(renderTestdata, "run-constant.json"))
	if err != nil {
		t.Fatal(err)
	}
	har, err := os.ReadFile(filepath.Join("..", "importer", "testdata", "session.har"))
	if err != nil {
		t.Fatal(err)
	}
	postman := `{"info":{"name":"Shop","schema":"https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},"item":[{"name":"one","request":{"method":"GET","url":"https://api.example.com/items"}}]}`
	bom := func(b []byte) []byte { return append([]byte("\xef\xbb\xbf"), b...) }
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"config json, utf-8 bom", []string{"run", "-f", write("c.json", bom([]byte(`{"url": "https://api.example.com/", "workers": 2}`))), "--dry-run"}},
		{"config yaml, utf-16", []string{"run", "-f", write("c16.yaml", utf16le("url: https://api.example.com/\nworkers: 2\n")), "--dry-run"}},
		{"report, utf-8 bom", []string{"report", write("r.json", bom(run)), "--md", filepath.Join(dir, "r.md")}},
		{"report, utf-16", []string{"report", write("r16.json", utf16le(string(run))), "--md", filepath.Join(dir, "r16.md")}},
		{"gate baseline, utf-16", []string{"gate", "--baseline", write("b16.json", utf16le(string(run))), "--current", filepath.Join(renderTestdata, "run-constant.json")}},
		{"har, utf-8 bom", []string{"import", "har", write("s.har", bom(har)), "-o", filepath.Join(dir, "s.yaml")}},
		{"postman, utf-8 bom", []string{"import", "postman", write("p.json", bom([]byte(postman))), "-o", filepath.Join(dir, "p.yaml")}},
	} {
		a, _, errb, _ := testApp(t)
		if code := a.Main(tc.args); code != ExitOK || strings.Contains(errb.String(), "invalid character") {
			t.Errorf("%s: exit %d: %s", tc.name, code, errb)
		}
	}
}

// A folder where a file belongs says so, not Windows' "Incorrect function.".
func TestDirectoryWhereAFileBelongs(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		{"run", "-f", dir},
		{"validate", dir},
		{"import", "har", dir},
		{"import", "postman", dir},
		{"https://api.example.com/", "-b", "@" + dir, "--dry-run"},
		{"https://api.example.com/", "--body-file", dir, "--dry-run"},
		{"https://api.example.com/", "--data", dir, "--dry-run"},
	} {
		a, out, errb, _ := testApp(t)
		code := a.Main(args)
		msg := errb.String() + out.String()
		if code != ExitUsage || !strings.Contains(msg, "is a directory") || strings.Contains(msg, "Incorrect function") {
			t.Errorf("%v: exit %d: %s", args, code, msg)
		}
	}
}

// A header file saved with a byte order mark: the first header keeps its
// name, so Authorization is sent as Authorization and redacted as one.
func TestHeaderFileWithAByteOrderMark(t *testing.T) {
	dir := t.TempDir()
	for name, data := range map[string][]byte{
		"utf8.txt":  []byte("\xef\xbb\xbfAuthorization: Bearer tok\r\nX-B: two\r\n"),
		"utf16.txt": utf16le("Authorization: Bearer tok\r\nX-B: two\r\n"),
	} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		a, out, errb, _ := testApp(t)
		if code := a.Main([]string{"https://api.example.com/", "--header-file", p, "--print-curl"}); code != ExitOK {
			t.Fatalf("%s: exit %d: %s", name, code, errb)
		}
		if s := out.String(); !strings.Contains(s, `-H "Authorization: Bearer $TOKEN"`) || !strings.Contains(s, "-H 'X-B: two'") || strings.Contains(s, "tok'") {
			t.Errorf("%s: %s", name, s)
		}
	}
}
