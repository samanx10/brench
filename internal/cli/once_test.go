package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func onceServer(t *testing.T) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/login":
			b, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(b), "ann") {
				w.WriteHeader(400)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{"token":"tok-123"}}`))
		case "/me":
			if r.Header.Get("Authorization") != "Bearer tok-123" {
				w.WriteHeader(401)
				return
			}
			_, _ = w.Write([]byte("hello ann " + strings.Repeat("x", 3000)))
		default:
			_, _ = w.Write([]byte("ok"))
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestOnceScenario(t *testing.T) {
	srv, hits := onceServer(t)
	dir := t.TempDir()
	p := filepath.Join(dir, "b.yaml")
	text := "baseUrl: " + srv.URL + "\nvars: {user: ann}\nheaders: {X-Api-Key: \"${env:KEY}\"}\nscenario:\n  mode: sequence\n  steps:\n" +
		"    - name: login\n      method: POST\n      url: /login\n      body: '{\"user\":\"{{.Vars.user}}\"}'\n      extract: {token: data.token, nope: data.missing}\n" +
		"    - name: me\n      url: /me\n      headers: {Authorization: \"Bearer {{.Vars.token}}\"}\n      check: [{status: 2xx}, {contains: hello}]\n"
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	a, out, errb, _ := testApp(t)
	a.getenv = func(k string) string { return map[string]string{"KEY": "key-secret-1"}[k] }
	if code := a.Main([]string{"run", "-f", p, "--once", "--allow-private"}); code != ExitOK {
		t.Fatalf("exit %d\n%s\n%s", code, out, errb)
	}
	if hits.Load() != 2 {
		t.Fatalf("sent %d requests, want 2", hits.Load())
	}
	s := out.String()
	for _, want := range []string{
		"== step 1 of 2: login", "> POST " + srv.URL + "/login", `> {"user":"ann"}`, "< HTTP/1.1 200 OK", `< {"data":{"token":"tok-123"}}`,
		"extract  token = tok-123", "extract  nope not found in the response", "== step 2 of 2: me", "> Authorization: [redacted]",
		"> X-Api-Key: [redacted]", "check    pass  status is 2xx", "first 2048 of 3010 bytes", "timing   ", "total ",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("output lacks %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "key-secret-1") {
		t.Fatal("a secret was printed")
	}
}

func TestOnceFailures(t *testing.T) {
	srv, _ := onceServer(t)
	for name, tc := range map[string]struct {
		args []string
		code int
		want string
	}{
		"check fails":    {[]string{srv.URL + "/x", "--check", "contains=nope"}, ExitAssertions, "check    FAIL  body contains \"nope\""},
		"401 hint":       {[]string{srv.URL + "/me"}, ExitOK, "hint     the server refused the credentials"},
		"no response":    {[]string{"http://127.0.0.1:1/"}, ExitAssertions, "x connection refused"},
		"refused flag":   {[]string{srv.URL, "--rate", "10"}, ExitUsage, "--rate does not apply to --once"},
		"with dry-run":   {[]string{srv.URL, "--dry-run"}, ExitUsage, "pick one"},
		"blocked target": {[]string{"http://127.0.0.1:1/", "--no-allow"}, ExitUsage, ""},
	} {
		t.Run(name, func(t *testing.T) {
			args := append([]string{"probe"}, tc.args...)
			if name != "blocked target" {
				args = append(args, "--allow-private")
			} else {
				args = []string{"probe", "http://127.0.0.1:1/"}
			}
			a, out, errb, _ := testApp(t)
			if code := a.Main(args); code != tc.code {
				t.Fatalf("exit %d, want %d\n%s\n%s", code, tc.code, out, errb)
			}
			if !strings.Contains(out.String()+errb.String(), tc.want) {
				t.Fatalf("lacks %q:\n%s\n%s", tc.want, out, errb)
			}
		})
	}
}

func TestOnceJSON(t *testing.T) {
	srv, _ := onceServer(t)
	a, out, errb, _ := testApp(t)
	if code := a.Main([]string{"probe", srv.URL + "/x", "--allow-private", "-o", "json", "--check", "status=200"}); code != ExitOK {
		t.Fatalf("exit %d %s", code, errb)
	}
	var got struct {
		OK    bool       `json:"ok"`
		Steps []onceStep `json:"steps"`
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !got.OK || len(got.Steps) != 1 || got.Steps[0].Status != 200 || got.Steps[0].ResponseBody != "ok" || got.Steps[0].TimingsMs["total"] == nil {
		t.Fatalf("%+v", got)
	}
}

func TestProbeHelp(t *testing.T) {
	a, out, _, _ := testApp(t)
	if code := a.Main([]string{"probe", "--help"}); code != ExitOK || !strings.Contains(out.String(), "Sends ONE request") {
		t.Fatalf("exit %d\n%s", code, out)
	}
}

func TestBodyText(t *testing.T) {
	if got := bodyText([]byte{0xff, 0, 1}, 10, 3, false); got != "(3 bytes of binary data)" {
		t.Fatalf("%q", got)
	}
	if got := bodyText([]byte("abcdef"), 0, 6, false); got != "abcdef" {
		t.Fatalf("%q", got)
	}
	if got := bodyText([]byte("abcdef"), 2, 99, true); !strings.HasPrefix(got, "ab\n… (first 2 of more than 99 bytes") {
		t.Fatalf("%q", got)
	}
}
