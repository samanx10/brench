package cli

import (
	"bytes"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// secretRun is a run fixture with every kind of secret a share must drop.
func secretRun(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(renderTestdata, "run-constant.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	cfg := m["test"].(map[string]any)["config"].(map[string]any)
	cfg["url"] = "https://user:hunter2pass@api.example.com/orders?api_key=SEKRITKEY&page=2"
	cfg["headers"] = map[string]any{"Authorization": "Bearer SEKRITBEARER", "X-Api-Key": "SEKRITXKEY", "Accept": "application/json"}
	cfg["body"] = `{"password":"SEKRITBODY"}`
	m["test"].(map[string]any)["agentFingerprint"] = "SHA256:SEKRITFP"
	m["unknownField"] = "SEKRITUNKNOWN"
	env, _ := m["environment"].(map[string]any)
	if env == nil {
		env = map[string]any{}
		m["environment"] = env
	}
	env["agents"] = []any{map[string]any{"label": "agent 1", "requests": 10, "status": "failed", "error": "dial 10.0.0.7:7700 SEKRITADDR", "fingerprint": "SEKRITFP2"}}
	out, _ := json.Marshal(m)
	return out
}

func assertNoSecrets(t *testing.T, where string, b []byte) {
	t.Helper()
	for _, s := range []string{"SEKRIT", "hunter2pass", "10.0.0.7"} {
		if bytes.Contains(b, []byte(s)) {
			t.Errorf("%s contains %q", where, s)
		}
	}
}

func newTestShareServer(t *testing.T, token string, maxBytes int64, perMin int) (*httptest.Server, string) {
	t.Helper()
	dir := t.TempDir()
	ss := newShareServer(dir, "", token, maxBytes, perMin, "")
	srv := httptest.NewServer(ss.handler())
	t.Cleanup(srv.Close)
	return srv, dir
}

func postShare(t *testing.T, url string, body []byte, token string) (*http.Response, shareResponse) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url+"/api/share", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var sr shareResponse
	_ = json.NewDecoder(resp.Body).Decode(&sr)
	return resp, sr
}

func get(t *testing.T, url string) (*http.Response, []byte) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func TestShareServerUploadFetchDelete(t *testing.T) {
	srv, dir := newTestShareServer(t, "", defaultShareMaxBody, 100)
	resp, sr := postShare(t, srv.URL, secretRun(t), "")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("upload: %s %s", resp.Status, sr.Error)
	}
	if !validShareID(sr.ID) || sr.URL != srv.URL+"/r/"+sr.ID || len(sr.DeleteToken) < 32 {
		t.Fatalf("bad response %+v", sr)
	}
	// Stored file is redacted; the delete token is stored only as a hash.
	stored, _ := os.ReadFile(filepath.Join(dir, sr.ID+".json"))
	assertNoSecrets(t, "stored json", stored)
	del, _ := os.ReadFile(filepath.Join(dir, sr.ID+".del"))
	if bytes.Contains(del, []byte(sr.DeleteToken)) {
		t.Error("delete token stored in clear")
	}

	r, page := get(t, sr.URL)
	if r.StatusCode != 200 || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("page: %s %s", r.Status, r.Header.Get("Content-Type"))
	}
	if csp := r.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("CSP = %q", csp)
	}
	if r.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Error("no nosniff")
	}
	for _, want := range []string{
		`<meta property="og:image" content="` + sr.URL + `/og.png">`,
		`<meta name="twitter:card" content="summary_large_image">`,
		`<meta property="og:url" content="` + sr.URL + `">`,
		`<meta property="og:title" content="orders API at 500 req/s · brench">`,
		`href="` + sr.URL + `/og.svg"`,
	} {
		if !strings.Contains(string(page), want) {
			t.Errorf("page lacks %s", want)
		}
	}
	assertNoSecrets(t, "page", page)

	for file, ctype := range map[string]string{"og.svg": "image/svg+xml", "poster.svg": "image/svg+xml", "badge.svg": "image/svg+xml", "og.png": "image/png", "poster.png": "image/png"} {
		r, b := get(t, sr.URL+"/"+file)
		if r.StatusCode != 200 || r.Header.Get("Content-Type") != ctype {
			t.Errorf("%s: %s %s", file, r.Status, r.Header.Get("Content-Type"))
			continue
		}
		if ctype == "image/png" {
			img, err := png.Decode(bytes.NewReader(b))
			if err != nil {
				t.Errorf("%s: %v", file, err)
			} else if file == "og.png" && (img.Bounds().Dx() != 1200 || img.Bounds().Dy() != 630) {
				t.Errorf("og.png is %v", img.Bounds())
			}
		}
	}
	r, js := get(t, srv.URL+"/r/"+sr.ID+".json")
	if r.StatusCode != 200 || !json.Valid(js) {
		t.Fatalf("json: %s", r.Status)
	}
	assertNoSecrets(t, "json", js)

	// Unknown, malformed and traversal ids are 404.
	for _, p := range []string{"/r/AAAAAAAAAAAAAAAAAAAAAA", "/r/..%2F..%2Fetc", "/r/" + sr.ID + "/secret.txt", "/r/short.json"} {
		if r, _ := get(t, srv.URL+p); r.StatusCode != 404 {
			t.Errorf("%s: %s, want 404", p, r.Status)
		}
	}

	// Delete: wrong token refused, right token deletes.
	delReq := func(tok string) int {
		req, _ := http.NewRequest(http.MethodDelete, srv.URL+"/api/share/"+sr.ID, nil)
		req.Header.Set(deleteTokenHeader, tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if c := delReq("wrong"); c != http.StatusForbidden {
		t.Errorf("wrong delete token: %d", c)
	}
	if c := delReq(sr.DeleteToken); c != http.StatusNoContent {
		t.Errorf("delete: %d", c)
	}
	if r, _ := get(t, sr.URL); r.StatusCode != 404 {
		t.Errorf("after delete: %s", r.Status)
	}
	if c := delReq(sr.DeleteToken); c != http.StatusNotFound {
		t.Errorf("second delete: %d", c)
	}
}

func TestShareServerLimits(t *testing.T) {
	srv, _ := newTestShareServer(t, "s3cret-upload", 4096, 5)
	body := secretRun(t)
	// Token required.
	if r, _ := postShare(t, srv.URL, body, ""); r.StatusCode != http.StatusUnauthorized {
		t.Errorf("no token: %s", r.Status)
	}
	if r, _ := postShare(t, srv.URL, body, "nope"); r.StatusCode != http.StatusUnauthorized {
		t.Errorf("wrong token: %s", r.Status)
	}
	// Too large (fixture is bigger than 4 KiB).
	if len(body) <= 4096 {
		t.Fatalf("fixture only %d bytes", len(body))
	}
	if r, sr := postShare(t, srv.URL, body, "s3cret-upload"); r.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("large: %s %s", r.Status, sr.Error)
	}
	// Every attempt uses the 5/min bucket: two bad tokens, the large one, two schema errors.
	for range 2 {
		if r, _ := postShare(t, srv.URL, []byte(`{"hello":"world"}`), "s3cret-upload"); r.StatusCode != http.StatusBadRequest {
			t.Errorf("not a brench document: %s", r.Status)
		}
	}
	if r, _ := postShare(t, srv.URL, []byte(`{"hello":"world"}`), "s3cret-upload"); r.StatusCode != http.StatusTooManyRequests {
		t.Errorf("sixth upload in a minute: %s, want 429", r.Status)
	}
}

func TestShareServerSchemaCheck(t *testing.T) {
	srv, _ := newTestShareServer(t, "", defaultShareMaxBody, 100)
	for _, b := range []string{`not json`, `{"hello":"world"}`, `{"runs":[]}`, `{"levels":[]}`, `[1,2]`, `{"a":{},"b":{},"metrics":[]}`} {
		if r, sr := postShare(t, srv.URL, []byte(b), ""); r.StatusCode != http.StatusBadRequest || sr.Error == "" {
			t.Errorf("%s: %s %q", b, r.Status, sr.Error)
		}
	}
	for _, f := range []string{"vs-node-rust", "llm-ollama"} {
		b, _ := os.ReadFile(filepath.Join(renderTestdata, f+".json"))
		if r, sr := postShare(t, srv.URL, b, ""); r.StatusCode != http.StatusCreated {
			t.Errorf("%s: %s %s", f, r.Status, sr.Error)
		}
	}
}

func TestShareDryRunNeedsNoServer(t *testing.T) {
	a, out, errb, _ := testApp(t)
	p := filepath.Join(t.TempDir(), "run.json")
	if err := os.WriteFile(p, secretRun(t), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := a.Main([]string{"share", p, "--dry-run"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if !strings.Contains(errb.String(), "nothing was uploaded") || !json.Valid(out.Bytes()) {
		t.Errorf("stderr %q / stdout valid json %v", errb, json.Valid(out.Bytes()))
	}
	assertNoSecrets(t, "dry-run body", out.Bytes())
	if !strings.Contains(out.String(), "page=2") {
		t.Error("harmless query values should stay")
	}
}

func TestShareRefusesWithoutServer(t *testing.T) {
	a, _, errb, _ := testApp(t)
	code := a.Main([]string{"share", filepath.Join(renderTestdata, "run-closed.json")})
	if code != ExitUsage || !strings.Contains(errb.String(), "no share server") {
		t.Fatalf("exit %d: %s", code, errb)
	}
}

func TestShareUploadAndDeleteCLI(t *testing.T) {
	srv, _ := newTestShareServer(t, "tok123", defaultShareMaxBody, 100)
	a, out, errb, _ := testApp(t)
	env := map[string]string{"BRENCH_SHARE_SERVER": srv.URL, "BRENCH_SHARE_TOKEN": "tok123"}
	a.getenv = func(k string) string { return env[k] }
	p := filepath.Join(t.TempDir(), "run.json")
	_ = os.WriteFile(p, secretRun(t), 0o600)
	if code := a.Main([]string{"share", p}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	m := regexp.MustCompile(`shared: (\S+)\n.*: (\S+)\n`).FindStringSubmatch(out.String())
	if m == nil {
		t.Fatalf("output: %q", out)
	}
	link, tok := m[1], m[2]
	if r, page := get(t, link); r.StatusCode != 200 {
		t.Fatalf("link %s: %s", link, r.Status)
	} else {
		assertNoSecrets(t, "uploaded page", page)
	}
	out.Reset()
	if code := a.Main([]string{"share", "--delete", link, "--delete-token", tok}); code != ExitOK {
		t.Fatalf("delete exit %d: %s", code, errb)
	}
	if r, _ := get(t, link); r.StatusCode != 404 {
		t.Errorf("after CLI delete: %s", r.Status)
	}
	// Wrong token: refused upload.
	env["BRENCH_SHARE_TOKEN"] = "bad"
	errb.Reset()
	if code := a.Main([]string{"share", p}); code != ExitRunFailed || !strings.Contains(errb.String(), "refused") {
		t.Errorf("bad token: exit %d %s", code, errb)
	}
}

func TestReportSiteExport(t *testing.T) {
	a, _, errb, _ := testApp(t)
	dir := t.TempDir()
	in := filepath.Join(dir, "run.json")
	_ = os.WriteFile(in, secretRun(t), 0o600)
	site := filepath.Join(dir, "site")
	if code := a.Main([]string{"report", in, "--site", site, "--base-url", "https://me.github.io/bench/"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	for _, f := range siteFiles {
		if _, err := os.Stat(filepath.Join(site, f)); err != nil {
			t.Errorf("missing %s", f)
		}
	}
	idx, _ := os.ReadFile(filepath.Join(site, "index.html"))
	for _, want := range []string{
		`<meta property="og:image" content="https://me.github.io/bench/og.png">`,
		`<meta property="og:url" content="https://me.github.io/bench/">`,
		`twitter:card`,
	} {
		if !strings.Contains(string(idx), want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	for _, f := range []string{"index.html", "result.json", "summary.md", "og.svg", "poster.svg"} {
		b, _ := os.ReadFile(filepath.Join(site, f))
		assertNoSecrets(t, f, b)
	}
	og, _ := os.ReadFile(filepath.Join(site, "og.png"))
	if img, err := png.Decode(bytes.NewReader(og)); err != nil || img.Bounds().Dx() != 1200 {
		t.Errorf("og.png: %v", err)
	}

	// Relative without --base-url, with a note.
	errb.Reset()
	site2 := filepath.Join(dir, "site2")
	if code := a.Main([]string{"report", in, "--site", site2}); code != ExitOK {
		t.Fatal(errb)
	}
	idx2, _ := os.ReadFile(filepath.Join(site2, "index.html"))
	if !strings.Contains(string(idx2), `<meta property="og:image" content="og.png">`) || !strings.Contains(errb.String(), "relative") {
		t.Error("relative og:image or note missing")
	}
	// Bad base URLs.
	for _, bad := range []string{"ftp://x", "/rel", "https://x/?q=1", "https://u:p@x"} {
		if code := a.Main([]string{"report", in, "--site", site2, "--base-url", bad}); code != ExitUsage {
			t.Errorf("--base-url %s: exit %d", bad, code)
		}
	}
}

func TestReportPNGFlags(t *testing.T) {
	a, _, errb, _ := testApp(t)
	dir := t.TempDir()
	og, post, bdg := filepath.Join(dir, "og.png"), filepath.Join(dir, "poster.png"), filepath.Join(dir, "badge.png")
	if code := a.Main([]string{"report", filepath.Join(renderTestdata, "vs-node-rust.json"), "--og-png", og, "--png", post, "--badge-png", bdg}); code != ExitOK {
		t.Fatal(errb)
	}
	for p, w := range map[string]int{og: 1200, post: 1080} {
		f, _ := os.ReadFile(p)
		img, err := png.Decode(bytes.NewReader(f))
		if err != nil || img.Bounds().Dx() != w {
			t.Errorf("%s: %v", p, err)
		}
	}
	f, _ := os.ReadFile(bdg)
	if img, err := png.Decode(bytes.NewReader(f)); err != nil || img.Bounds().Dy() != 40 {
		t.Errorf("badge.png: %v", err)
	}
}

func TestMetaTagsEscape(t *testing.T) {
	s := metaTags(pageMeta{Title: `"><script>x</script>`, Desc: "a&b", Image: "https://x/og.png"})
	if strings.Contains(s, "<script>") || !strings.Contains(s, "&#34;&gt;&lt;script&gt;") || !strings.Contains(s, "a&amp;b") {
		t.Errorf("not escaped: %s", s)
	}
}

func TestRunShareFlagUploads(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }))
	defer target.Close()
	srv, dir := newTestShareServer(t, "", defaultShareMaxBody, 100)
	a, _, errb, _ := testApp(t)
	code := a.Main([]string{"run", target.URL, "--allow-private", "-c", "1", "-d", "1s", "-q", "-H", "Authorization: Bearer SEKRITRUN", "--share", srv.URL})
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if !strings.Contains(errb.String(), "shared: "+srv.URL+"/r/") {
		t.Errorf("no link on stderr: %s", errb)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	if len(files) != 1 {
		t.Fatalf("stored %d files", len(files))
	}
	b, _ := os.ReadFile(files[0])
	assertNoSecrets(t, "run --share upload", b)
}

// The shared page links an inline icon (allowed by its CSP) and the server
// also answers /favicon.ico, so a browser never logs a 404 for it.
func TestShareServerFavicon(t *testing.T) {
	srv, _ := newTestShareServer(t, "", defaultShareMaxBody, 100)
	_, sr := postShare(t, srv.URL, secretRun(t), "")
	_, page := get(t, sr.URL)
	if !strings.Contains(string(page), `<link rel="icon" href="data:image/svg+xml,`) {
		t.Error("share page has no inline icon link")
	}
	if !strings.Contains(shareCSP, "img-src 'self' data:") {
		t.Error("CSP must allow the data: icon")
	}
	r, body := get(t, srv.URL+"/favicon.ico")
	if r.StatusCode != 200 || r.Header.Get("Content-Type") != "image/svg+xml" || !strings.Contains(string(body), "M3 18h4l3-12 4 12 3-6h4") {
		t.Fatalf("favicon: %s %s %q", r.Status, r.Header.Get("Content-Type"), body)
	}
}
