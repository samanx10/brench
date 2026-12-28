package cli

import (
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseReqItem(t *testing.T) {
	for _, tc := range []struct {
		in         string
		kind, k, v string
		ok         bool
	}{
		{"name=ada", "field", "name", "ada", true},
		{"age:=36", "json", "age", "36", true},
		{"q==x", "query", "q", "x", true},
		{"X-Api-Key:abc", "header", "X-Api-Key", "abc", true},
		{"Authorization:Bearer a=b", "header", "Authorization", "Bearer a=b", true},
		{"a=b:c", "field", "a", "b:c", true},
		{"tags:=[\"a\"]", "json", "tags", "[\"a\"]", true},
		{"f=@body.txt", "file", "f", "body.txt", true},
		{"j:=@x.json", "jsonfile", "j", "x.json", true},
		{`a\:b=1`, "field", "a:b", "1", true},
		{`a\=b==1`, "query", "a=b", "1", true},
		{"q===x", "query", "q", "=x", true},
		{"x-empty:", "header", "x-empty", "", true},
		{"http://b.example.com", "", "", "", false},
		{"api.example.com:443", "", "", "", false},
		{"plain", "", "", "", false},
		{"=x", "", "", "", false},
		{":8080", "", "", "", false},
	} {
		it, ok := parseReqItem(tc.in)
		if ok != tc.ok || (ok && (it.kind != tc.kind || it.key != tc.k || it.value != tc.v)) {
			t.Errorf("%q: got %+v %v, want %s %q %q %v", tc.in, it, ok, tc.kind, tc.k, tc.v, tc.ok)
		}
	}
}

func TestRequestItemsInRunArgs(t *testing.T) {
	dir := t.TempDir()
	body := filepath.Join(dir, "bio.txt")
	if err := os.WriteFile(body, []byte("likes \"maths\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		args    []string
		url     string
		method  string
		body    string
		headers []string
		err     string
	}{
		{name: "one URL is unchanged", args: []string{"https://x.example.com/a"}, url: "https://x.example.com/a"},
		{name: "local shorthand", args: []string{":8080/health"}, url: "http://localhost:8080/health"},
		{name: "local shorthand no port", args: []string{":/health"}, url: "http://localhost/health"},
		{name: "method and items", args: []string{"POST", ":8080/users", "name=ada", "age:=36", "q==a b", "X-Api-Key:abc", "-c", "2"},
			url: "http://localhost:8080/users?q=a+b", method: "POST", body: `{"name":"ada","age":36}`,
			headers: []string{"X-Api-Key: abc", "Content-Type: application/json", "Accept: application/json, */*;q=0.5"}},
		{name: "fields imply POST", args: []string{"https://x.example.com/u", "name=ada"}, method: "POST", url: "https://x.example.com/u", body: `{"name":"ada"}`},
		{name: "explicit -X wins over the POST default", args: []string{"-X", "PUT", "https://x.example.com/u", "name=ada"}, method: "PUT", url: "https://x.example.com/u", body: `{"name":"ada"}`},
		{name: "lower-case method", args: []string{"delete", "https://x.example.com/u/1"}, method: "DELETE", url: "https://x.example.com/u/1"},
		{name: "query added to an existing query", args: []string{"https://x.example.com/s?a=1#top", "b==2"}, url: "https://x.example.com/s?a=1&b=2#top"},
		{name: "own content type kept", args: []string{"https://x.example.com/u", "name=ada", "Content-Type:application/vnd.x+json"},
			body: `{"name":"ada"}`, method: "POST", url: "https://x.example.com/u", headers: []string{"Content-Type: application/vnd.x+json", "Accept: application/json, */*;q=0.5"}},
		{name: "string from a file", args: []string{"https://x.example.com/u", "bio=@" + body}, method: "POST", url: "https://x.example.com/u", body: `{"bio":"likes \"maths\""}`},
		{name: "two URLs keep the old error", args: []string{"https://a.example.com", "https://b.example.com"}, err: "expected one URL, got 2 arguments"},
		{name: "a word that is not an item", args: []string{"https://a.example.com", "nope"}, err: "expected one URL"},
		{name: "after a method a bad item is named", args: []string{"GET", "https://a.example.com", "nope"}, err: `"nope" is not a request item`},
		{name: "bad JSON", args: []string{"https://a.example.com", "n:=abc"}, err: "not JSON"},
		{name: "body and fields", args: []string{"https://a.example.com", "n=1", "-b", "x"}, err: "drop -b"},
		{name: "two methods", args: []string{"-X", "GET", "POST", "https://a.example.com"}, err: "method is given twice"},
		{name: "duplicate field", args: []string{"https://a.example.com", "n=1", "n=2"}, err: `field "n" is given twice`},
		{name: "missing file", args: []string{"https://a.example.com", "n=@" + filepath.Join(dir, "nope")}, err: "n=@"},
		{name: "url twice", args: []string{"--url", "https://a.example.com", "GET", "https://b.example.com"}, err: "URL given twice"},
		// Nested keys, as httpie writes them.
		{name: "nested object", args: []string{"https://x.example.com/u", "user[name]=ada", "user[age]:=36", "user[langs][]=go", "user[langs][]=c", "id=7"},
			method: "POST", url: "https://x.example.com/u", body: `{"user":{"name":"ada","age":36,"langs":["go","c"]},"id":"7"}`},
		{name: "list index", args: []string{"https://x.example.com/u", "pts[1]:=2", "pts[0]:=1", "pts[3][x]=a"},
			method: "POST", url: "https://x.example.com/u", body: `{"pts":[1,2,null,{"x":"a"}]}`},
		{name: "top-level list", args: []string{"https://x.example.com/u", "[]:=1", "[]=b"}, method: "POST", url: "https://x.example.com/u", body: `[1,"b"]`},
		{name: "escaped bracket", args: []string{"https://x.example.com/u", `a\[b]=1`}, method: "POST", url: "https://x.example.com/u", body: `{"a[b]":"1"}`},
		{name: "nested twice", args: []string{"https://a.example.com", "u[n]=1", "u[n]=2"}, err: `field "u[n]" is given twice`},
		{name: "object then list", args: []string{"https://a.example.com", "u[n]=1", "u[]=2"}, err: `u is an object, not a list`},
		{name: "value then object", args: []string{"https://a.example.com", "u=1", "u[n]=2"}, err: `u is a value, not an object`},
		{name: "list then key", args: []string{"https://a.example.com", "[]=1", "a=2"}, err: `the body is a list, not an object`},
		{name: "unclosed bracket", args: []string{"https://a.example.com", "u[n=1"}, err: `a [ without its ]`},
		// Uploads make a multipart body.
		{name: "upload and text field", args: []string{"https://x.example.com/u", "bio@" + body + ";type=text/x-bio", "name=ada"}, method: "POST", url: "https://x.example.com/u"},
		{name: "upload and json field", args: []string{"https://a.example.com", "f@" + body, "n:=1"}, err: "cannot go in a multipart form"},
		{name: "upload missing", args: []string{"https://a.example.com", "f@" + filepath.Join(dir, "nope")}, err: "f@"},
		{name: "upload with own content type", args: []string{"https://a.example.com", "f@" + body, "Content-Type:text/plain"}, err: "drop the Content-Type header"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o, err := parseRunArgs(tc.args)
			if tc.err != "" {
				var ue usageError
				if err == nil || !strings.Contains(err.Error(), tc.err) || !errors.As(err, &ue) {
					t.Fatalf("err %v, want usage error %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(tc.name, "upload") {
				ct := ""
				for _, h := range o.headers {
					if v, ok := strings.CutPrefix(h, "Content-Type: "); ok {
						ct = v
					}
				}
				_, params, err := mime.ParseMediaType(ct)
				if err != nil {
					t.Fatalf("content type %q: %v", ct, err)
				}
				mr := multipart.NewReader(strings.NewReader(o.body), params["boundary"])
				var got []string
				for {
					p, err := mr.NextPart()
					if err != nil {
						break
					}
					b, _ := io.ReadAll(p)
					got = append(got, p.FormName()+"|"+p.FileName()+"|"+p.Header.Get("Content-Type")+"|"+string(b))
				}
				want := "bio|bio.txt|text/x-bio|likes \"maths\"\n,name|||ada"
				if strings.Join(got, ",") != want || o.method != "POST" {
					t.Fatalf("parts %q (%s), want %q", got, o.method, want)
				}
				return
			}
			if o.url != tc.url || o.method != tc.method || o.body != tc.body {
				t.Fatalf("url %q method %q body %q", o.url, o.method, o.body)
			}
			if tc.headers != nil && strings.Join(o.headers, "|") != strings.Join(tc.headers, "|") {
				t.Fatalf("headers %q, want %q", o.headers, tc.headers)
			}
		})
	}
}

func TestPrintCurl(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		out  string
		err  string
	}{
		{"items", []string{"run", "POST", ":8080/users", "name=ada", "X-Api-Key:k-123", "--print-curl"},
			`curl http://localhost:8080/users -H 'Accept: application/json, */*;q=0.5' -H 'Content-Type: application/json' -H "X-Api-Key: $X_API_KEY" --data-raw '{"name":"ada"}'` + "\n",
			"secret headers print as shell variables"},
		{"bearer", []string{"run", "https://api.example.com/me", "--bearer", "s3cr3t", "--print-curl"},
			`curl https://api.example.com/me -H "Authorization: Bearer $TOKEN"` + "\n", ""},
		{"show", []string{"run", "https://api.example.com/me", "--bearer", "s3cr3t", "--print-curl", "--show-secrets"},
			`curl https://api.example.com/me -H 'Authorization: Bearer s3cr3t'` + "\n", ""},
		{"method", []string{"DELETE", "https://api.example.com/items/1", "--print-curl"},
			"curl -X DELETE https://api.example.com/items/1\n", ""},
		{"head", []string{"run", "-X", "HEAD", "https://api.example.com/", "--print-curl"},
			"curl -I https://api.example.com/\n", ""},
		{"template", []string{"run", "https://api.example.com/i/{{randInt 1 9}}", "--print-curl"},
			"curl 'https://api.example.com/i/{{randInt 1 9}}'\n", "curl sends them as written"},
		{"private target needs nothing to print", []string{"run", "http://127.0.0.1:9/x", "--print-curl"},
			"curl http://127.0.0.1:9/x\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, out, errb, _ := testApp(t)
			if code := a.Main(tc.args); code != ExitOK {
				t.Fatalf("exit %d\n%s", code, errb)
			}
			if out.String() != tc.out {
				t.Fatalf("got  %s\nwant %s", out, tc.out)
			}
			if tc.err != "" && !strings.Contains(errb.String(), tc.err) {
				t.Fatalf("stderr %s", errb)
			}
			if strings.Contains(out.String()+errb.String(), "s3cr3t") && !strings.Contains(strings.Join(tc.args, " "), "--show-secrets") {
				t.Fatal("secret printed")
			}
		})
	}
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"run", "https://api.example.com/", "--show-secrets"}); code != ExitUsage || !strings.Contains(errb.String(), "goes with --print-curl") {
		t.Fatalf("exit %d %s", code, errb)
	}
	for _, args := range [][]string{
		{"vs", "https://a.example.com", "https://b.example.com", "--print-curl"},
		{"ws", "wss://a.example.com/ws", "--print-curl"},
		{"gate", "https://a.example.com", "--baseline-target", "https://b.example.com", "--print-curl"},
	} {
		a, _, errb, _ = testApp(t)
		if code := a.Main(args); code != ExitUsage {
			t.Fatalf("%v: exit %d %s", args, code, errb)
		}
	}
}

func TestSecretHeaderArg(t *testing.T) {
	for _, tc := range [][3]string{
		{"Authorization", "Bearer x", `"Authorization: Bearer $TOKEN"`},
		{"Authorization", "Basic eA==", `"Authorization: Basic $BASIC_AUTH"`},
		{"Authorization", "Token x", `"Authorization: Token $TOKEN_CREDENTIALS"`},
		{"Cookie", "a=b", `"Cookie: $COOKIE"`},
		{"X-Api-Key", "k", `"X-Api-Key: $X_API_KEY"`},
	} {
		if got := secretHeaderArg(tc[0], tc[1]); got != tc[2] {
			t.Errorf("%s: got %s want %s", tc[0], got, tc[2])
		}
	}
}

// Request items reach the wire.
func TestRequestItemsRun(t *testing.T) {
	var rec recorder
	srv := rec.server(t)
	a, out, errb, _ := testApp(t)
	code := a.Main([]string{"PUT", srv.URL + "/users/7", "name=ada", "admin:=true", "v==2", "X-Trace:abc", "-n", "2", "-c", "1", "--allow-private", "-q"})
	if code != ExitOK {
		t.Fatalf("exit %d\n%s\n%s", code, out, errb)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.method != "PUT" || rec.path != "/users/7" || rec.query != "v=2" || rec.body != `{"name":"ada","admin":true}` ||
		rec.headers.Get("X-Trace") != "abc" || rec.headers.Get("Content-Type") != "application/json" {
		t.Fatalf("%s %s?%s body %q headers %v", rec.method, rec.path, rec.query, rec.body, rec.headers)
	}
}
