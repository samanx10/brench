package cli

import (
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// partsSeen records every multipart part a server gets: name, file name,
// Content-Type and bytes, in order, one line per part.
type partsSeen struct {
	mu   sync.Mutex
	reqs [][]string
}

func (p *partsSeen) handler(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var got []string
	_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		got = append(got, "content-type: "+err.Error())
	} else {
		mr := multipart.NewReader(r.Body, params["boundary"])
		for {
			part, err := mr.NextPart()
			if err != nil {
				if err != io.EOF {
					got = append(got, "error: "+err.Error())
				}
				break
			}
			b, _ := io.ReadAll(part)
			// curl writes text/plain;charset=utf-8 for the same type.
			ct := strings.ReplaceAll(part.Header.Get("Content-Type"), "; ", ";")
			got = append(got, r.Method+" "+part.FormName()+" file="+part.FileName()+" type="+ct+" "+string(b))
		}
	}
	p.reqs = append(p.reqs, got)
}

// TestPrintCurlUploadRoundTrip: --print-curl writes an upload as curl -F
// parts that read the file (binary bytes and a {{ included) and text
// fields as --form-string, and that command, run through brench curl,
// sends the same parts as the request items did.
func TestPrintCurlUploadRoundTrip(t *testing.T) {
	seen := &partsSeen{}
	srv := httptest.NewServer(http.HandlerFunc(seen.handler))
	defer srv.Close()
	dir := t.TempDir()
	bin := filepath.Join(dir, "logo.bin")
	_ = os.WriteFile(bin, append(binaryBytes(), "{{uuid}}"...), 0o600)
	odd := filepath.Join(dir, "my;notes, v2.txt")
	_ = os.WriteFile(odd, []byte("line 1\nline 2\n"), 0o600)
	items := []string{"PUT", srv.URL + "/up", "logo@" + bin, "notes@" + odd + ";type=text/markdown", "owner=ada", "raw=<x;type=y", "-H", "Authorization: Bearer s3cret"}

	a, out, errb, _ := testApp(t)
	if code := a.Main(append(items, "--print-curl")); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, errb)
	}
	cmd := strings.TrimSpace(out.String())
	for _, want := range []string{"-X PUT", "-F 'logo=@", "--form-string owner=ada", "--form-string 'raw=<x;type=y'", `"Authorization: Bearer $TOKEN"`} {
		if !strings.Contains(cmd, want) {
			t.Errorf("command lacks %s:\n%s", want, cmd)
		}
	}
	if strings.Contains(cmd, "--data-raw") || strings.Contains(cmd, "boundary=") || strings.Contains(cmd, "\x00") {
		t.Fatalf("multipart body printed raw:\n%q", cmd)
	}

	// The same items sent by brench, then the printed command by brench curl.
	a, out, errb, _ = testApp(t)
	if code := a.Main(append(items, "-n", "1", "-c", "1", "--allow-private", "-q")); code != ExitOK {
		t.Fatalf("run: exit %d\n%s\n%s", code, out, errb)
	}
	a, out, errb, _ = testApp(t)
	a.getenv = func(k string) string {
		if k == "TOKEN" {
			return "s3cret"
		}
		return ""
	}
	cmd = strings.ReplaceAll(cmd, "$TOKEN", "s3cret")
	if code := a.Main([]string{"curl", "-n", "1", "-c", "1", "--allow-private", "-q", cmd}); code != ExitOK {
		t.Fatalf("brench curl: exit %d\n%s\n%s\n%s", code, out, errb, cmd)
	}
	seen.mu.Lock()
	defer seen.mu.Unlock()
	if len(seen.reqs) != 2 {
		t.Fatalf("%d requests", len(seen.reqs))
	}
	direct, viaCurl := strings.Join(seen.reqs[0], "\n"), strings.Join(seen.reqs[1], "\n")
	if direct != viaCurl {
		t.Fatalf("brench curl of the printed command sent other parts\ndirect:\n%q\nprinted:\n%q\ncommand: %s", direct, viaCurl, cmd)
	}
	if len(seen.reqs[0]) != 4 || !strings.Contains(direct, "file=my;notes, v2.txt type=text/markdown") || !strings.Contains(direct, "{{uuid}}") {
		t.Fatalf("parts:\n%s", direct)
	}
}

// TestPrintCurlBodyFile: a body read from a file prints as --data-binary
// @file, so bytes a shell argument cannot carry still go out exactly.
func TestPrintCurlBodyFile(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "blob.bin")
	_ = os.WriteFile(f, binaryBytes(), 0o600)
	for _, args := range [][]string{{"--body-file", f}, {"-b", "@" + f}} {
		a, out, errb, _ := testApp(t)
		if code := a.Main(append([]string{"run", "-X", "PUT", "https://api.example.com/blob", "--print-curl"}, args...)); code != ExitOK {
			t.Fatalf("exit %d\n%s", code, errb)
		}
		if got := out.String(); !strings.Contains(got, "--data-binary "+shellQuote("@"+f)) || strings.Contains(got, "--data-raw") {
			t.Fatalf("%v printed:\n%q", args, got)
		}
	}
}
