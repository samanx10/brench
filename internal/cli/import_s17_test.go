package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// multipartSeen is what a test server read from multipart requests.
type multipartSeen struct {
	mu     sync.Mutex
	fields []map[string]string // field name -> value
	files  []map[string][]byte // file field name -> content
	names  []map[string]string // file field name -> file name
	errs   []string
}

func (m *multipartSeen) handler(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		m.errs = append(m.errs, err.Error())
		w.WriteHeader(400)
		return
	}
	f, fl, nm := map[string]string{}, map[string][]byte{}, map[string]string{}
	for k, v := range r.MultipartForm.Value {
		f[k] = v[0]
	}
	for k, v := range r.MultipartForm.File {
		h, _ := v[0].Open()
		b, _ := io.ReadAll(h)
		_ = h.Close()
		fl[k], nm[k] = b, v[0].Filename
	}
	m.fields, m.files, m.names = append(m.fields, f), append(m.files, fl), append(m.names, nm)
}

// importAndRun imports with args into dir/out.yaml and runs it n times.
func importAndRun(t *testing.T, dir string, n string, args ...string) {
	t.Helper()
	cfg := filepath.Join(dir, "out.yaml")
	a, _, errb, _ := testApp(t)
	if code := a.Main(append(append([]string{"import"}, args...), "-o", cfg)); code != ExitOK {
		t.Fatalf("import: exit %d\n%s", code, errb)
	}
	a, out, errb, _ := testApp(t)
	if code := a.Main([]string{"run", "-f", cfg, "-c", "1", "-n", n, "--allow-private", "-q"}); code != ExitOK {
		y, _ := os.ReadFile(cfg)
		t.Fatalf("run: exit %d\n%s\n%s\n%s", code, out, errb, y)
	}
}

func binaryBytes() []byte {
	b := make([]byte, 256)
	for i := range b {
		b[i] = byte(i)
	}
	return b
}

// TestImportHTTPFileMultipart: a JetBrains-style multipart body with a text
// field, a JSON file and a binary file reaches the server as the client
// would send it (CRLF lines, files read when importing).
func TestImportHTTPFileMultipart(t *testing.T) {
	seen := &multipartSeen{}
	srv := httptest.NewServer(http.HandlerFunc(seen.handler))
	defer srv.Close()
	dir := t.TempDir()
	write := func(name string, b []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("data.json", []byte(`{"name": "{{user}}"}`+"\n"))
	write("logo.bin", binaryBytes())
	write("api.http", []byte(`@user = ada
### upload
POST `+srv.URL+`/upload
Content-Type: multipart/form-data; boundary=WebAppBoundary

--WebAppBoundary
Content-Disposition: form-data; name="owner"

{{user}}
--WebAppBoundary
Content-Disposition: form-data; name="meta"; filename="data.json"
Content-Type: application/json

< ./data.json
--WebAppBoundary
Content-Disposition: form-data; name="logo"; filename="logo.bin"
Content-Type: application/octet-stream

< ./logo.bin
--WebAppBoundary--
`))
	importAndRun(t, dir, "2", "http", filepath.Join(dir, "api.http"))
	seen.mu.Lock()
	defer seen.mu.Unlock()
	if len(seen.errs) > 0 || len(seen.fields) != 2 {
		t.Fatalf("errors %v, %d requests", seen.errs, len(seen.fields))
	}
	if got := seen.fields[0]["owner"]; got != "ada" {
		t.Errorf("owner = %q", got)
	}
	// < file is sent as it is: its {{user}} is not filled in.
	if got := string(seen.files[0]["meta"]); got != `{"name": "{{user}}"}`+"\n" || seen.names[0]["meta"] != "data.json" {
		t.Errorf("meta = %q (%s)", got, seen.names[0]["meta"])
	}
	if !bytes.Equal(seen.files[0]["logo"], binaryBytes()) {
		t.Errorf("logo: %d bytes, not the file", len(seen.files[0]["logo"]))
	}
}

// TestImportHTTPFileMultipartVarsFile: <@ fills in the file's variables.
func TestImportHTTPFileMultipartVarsFile(t *testing.T) {
	seen := &multipartSeen{}
	srv := httptest.NewServer(http.HandlerFunc(seen.handler))
	defer srv.Close()
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "data.json"), []byte(`{"name": "{{user}}"}`), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "api.http"), []byte("@user = ada\nPOST "+srv.URL+"/u\nContent-Type: multipart/form-data; boundary=b\n\n--b\nContent-Disposition: form-data; name=\"meta\"; filename=\"d.json\"\n\n<@ ./data.json\n--b--\n"), 0o600)
	importAndRun(t, dir, "1", "http", filepath.Join(dir, "api.http"))
	seen.mu.Lock()
	defer seen.mu.Unlock()
	if len(seen.files) != 1 || !strings.Contains(string(seen.files[0]["meta"]), `"ada"`) {
		t.Fatalf("errs %v files %q", seen.errs, seen.files)
	}
}

// TestImportPostmanTestsRun imports the Postman test-script fixture and runs
// it: every translated check passes against a server that behaves as the
// scripts expect, the time variables are fresh numbers and dates, and the
// form-data part carries the chained id and the file.
func TestImportPostmanTestsRun(t *testing.T) {
	var mu sync.Mutex
	var problems []string
	avatars := 0
	user := `{"id":"u7","name":"Ada","age":36,"roles":["a","b"]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == "POST" && r.URL.Path == "/api/users":
			var body struct{ ClientTs int64 }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || time.Since(time.Unix(body.ClientTs, 0)).Abs() > time.Minute {
				problems = append(problems, fmt.Sprintf("clientTs %d (%v)", body.ClientTs, err))
			}
			if _, err := time.Parse(time.RFC3339, r.Header.Get("X-Request-Time")); err != nil {
				problems = append(problems, "X-Request-Time "+r.Header.Get("X-Request-Time"))
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(201)
			_, _ = io.WriteString(w, user)
		case r.Method == "GET" && r.URL.Path == "/api/users/u7":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, user)
		case r.Method == "POST" && r.URL.Path == "/api/users/u7/avatar":
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				problems = append(problems, "avatar: "+err.Error())
				break
			}
			f, h, err := r.FormFile("avatar")
			if err != nil {
				problems = append(problems, "avatar file: "+err.Error())
				break
			}
			b, _ := io.ReadAll(f)
			if string(b) != "AVATAR\x00\x01\x02" || h.Filename != "avatar.bin" || r.FormValue("userId") != "u7" || r.FormValue("note") != "first upload" {
				problems = append(problems, fmt.Sprintf("avatar %q %s userId %q", b, h.Filename, r.FormValue("userId")))
			}
			avatars++
		default:
			problems = append(problems, r.Method+" "+r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	src := filepath.Join("..", "importer", "testdata", "postman")
	for _, f := range []string{"users-tests.postman_collection.json", "avatar.bin"} {
		b, err := os.ReadFile(filepath.Join(src, f))
		if err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(dir, f), b, 0o600)
	}
	env := filepath.Join(dir, "local.postman_environment.json")
	_ = os.WriteFile(env, []byte(`{"name":"local","values":[{"key":"baseUrl","value":"`+srv.URL+`","enabled":true}]}`), 0o600)
	cfg := filepath.Join(dir, "out.yaml")
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"import", "postman", filepath.Join(dir, "users-tests.postman_collection.json"), "-e", env, "-o", cfg}); code != ExitOK {
		t.Fatalf("import: exit %d\n%s", code, errb)
	}
	report := filepath.Join(dir, "r.json")
	a, out, errb, _ := testApp(t)
	if code := a.Main([]string{"run", "-f", cfg, "-c", "1", "-n", "6", "--allow-private", "-q", "--json", report}); code != ExitOK {
		t.Fatalf("run: exit %d\n%s\n%s", code, out, errb)
	}
	var res struct {
		Checks []struct {
			Step, Name    string
			Passes, Fails int64
		}
	}
	b, _ := os.ReadFile(report)
	if err := json.Unmarshal(b, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Checks) < 10 {
		t.Fatalf("only %d checks: %s", len(res.Checks), b)
	}
	for _, c := range res.Checks {
		if c.Fails != 0 || c.Passes == 0 {
			t.Errorf("check %s / %s: %d passes, %d fails", c.Step, c.Name, c.Passes, c.Fails)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(problems) > 0 || avatars == 0 {
		t.Fatalf("server saw %v (avatars %d)", problems, avatars)
	}
}

// copyTree copies the fixture folder src into dst.
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), b, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestImportBrunoFoldersRun imports the bruno-shop fixture and runs it: the
// folder's bearer token and headers reach the server, the request that
// overrides them does not get them, the multipart file arrives whole and
// every assert check passes.
func TestImportBrunoFoldersRun(t *testing.T) {
	var mu sync.Mutex
	var problems []string
	logos := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		want := map[string]string{"X-Client": "brench-test", "X-Tenant": "acme", "Authorization": "Bearer adm-secret", "Accept": "application/vnd.shop+json"}
		switch r.URL.Path {
		case "/admin/orders":
			if r.URL.Query().Get("limit") != "50" {
				problems = append(problems, "limit "+r.URL.RawQuery)
			}
			w.Header().Set("Content-Type", "application/vnd.shop+json")
			_, _ = io.WriteString(w, `{"total": 2, "items": [1, 2], "next": "/admin/orders?page=2"}`)
		case "/admin/logo":
			f, h, err := r.FormFile("logo")
			if err != nil {
				problems = append(problems, "logo: "+err.Error())
				break
			}
			b, _ := io.ReadAll(f)
			if string(b) != "LOGO\x00\xff\x10" || h.Filename != "logo.bin" || r.FormValue("tenant") != "acme" || r.FormValue("caption") != "Spring sale" || r.FormValue("draft") != "" {
				problems = append(problems, fmt.Sprintf("logo %q %s tenant %q caption %q", b, h.Filename, r.FormValue("tenant"), r.FormValue("caption")))
			}
			logos++
			w.WriteHeader(201)
		case "/admin/notes":
			want = map[string]string{"Accept": "text/plain", "Content-Type": "text/plain", "Authorization": ""}
			if b, _ := io.ReadAll(r.Body); string(b) != "page size 50" {
				problems = append(problems, "note body "+string(b))
			}
		case "/admin/reports/daily":
			want["X-Report"] = "daily"
		}
		for k, v := range want {
			if got := r.Header.Get(k); got != v {
				problems = append(problems, fmt.Sprintf("%s: %s = %q, want %q", r.URL.Path, k, got, v))
			}
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	coll := filepath.Join(dir, "shop")
	copyTree(t, filepath.Join("..", "importer", "testdata", "bruno-shop"), coll)
	_ = os.WriteFile(filepath.Join(coll, "environments", "local.bru"), []byte("vars {\n  baseUrl: "+srv.URL+"\n  tenant: acme\n}\nvars:secret [\n  userToken,\n  adminToken\n]\n"), 0o600)
	cfg := filepath.Join(dir, "out.yaml")
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"import", "bruno", coll, "--env", "local", "-o", cfg}); code != ExitOK {
		t.Fatalf("import: exit %d\n%s", code, errb)
	}
	report := filepath.Join(dir, "r.json")
	a, out, errb, _ := testApp(t)
	a.getenv = func(k string) string {
		if k == "ADMIN_TOKEN" {
			return "adm-secret"
		}
		return ""
	}
	if code := a.Main([]string{"run", "-f", cfg, "-c", "1", "-n", "8", "--allow-private", "-q", "--json", report}); code != ExitOK {
		t.Fatalf("run: exit %d\n%s\n%s", code, out, errb)
	}
	var res struct {
		Checks []struct {
			Step, Name    string
			Passes, Fails int64
		}
	}
	b, _ := os.ReadFile(report)
	if err := json.Unmarshal(b, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Checks) < 8 {
		t.Fatalf("only %d checks", len(res.Checks))
	}
	for _, c := range res.Checks {
		if c.Fails != 0 || c.Passes == 0 {
			t.Errorf("check %s / %s: %d passes, %d fails", c.Step, c.Name, c.Passes, c.Fails)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(problems) > 0 || logos == 0 {
		t.Fatalf("server saw %v (logos %d)", problems, logos)
	}
}

// TestRequestItemsUploadRun: brench POST URL field@file name=x sends a
// multipart form the server can read, binary file included.
func TestRequestItemsUploadRun(t *testing.T) {
	seen := &multipartSeen{}
	srv := httptest.NewServer(http.HandlerFunc(seen.handler))
	defer srv.Close()
	dir := t.TempDir()
	f := filepath.Join(dir, "logo.bin")
	_ = os.WriteFile(f, append(binaryBytes(), "{{uuid}}"...), 0o600)
	a, out, errb, _ := testApp(t)
	if code := a.Main([]string{"POST", srv.URL + "/up", "logo@" + f, "owner=ada", "tags[]=x", "-n", "2", "-c", "1", "--allow-private", "-q"}); code != ExitOK {
		t.Fatalf("exit %d\n%s\n%s", code, out, errb)
	}
	seen.mu.Lock()
	defer seen.mu.Unlock()
	if len(seen.errs) > 0 || len(seen.files) != 2 {
		t.Fatalf("errs %v, %d requests", seen.errs, len(seen.files))
	}
	// The file is sent byte for byte: its {{uuid}} is not a template.
	if got := seen.files[0]["logo"]; !bytes.Equal(got, append(binaryBytes(), "{{uuid}}"...)) || seen.names[0]["logo"] != "logo.bin" {
		t.Fatalf("logo %d bytes %q, name %s", len(got), got[len(got)-min(10, len(got)):], seen.names[0]["logo"])
	}
	if seen.fields[0]["owner"] != "ada" || seen.fields[0]["tags[]"] != "x" {
		t.Fatalf("fields %v", seen.fields[0])
	}
}
