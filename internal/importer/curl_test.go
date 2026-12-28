package importer

import (
	"errors"
	"io"
	"mime/multipart"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// fakeFiles backs @file arguments in the tests.
var fakeFiles = map[string]string{
	"body.json": "{\"a\": 1,\n \"b\": 2}\n",
	"form.txt":  "x=1\r\ny=2\n",
	"note.txt":  "hello world & more",
	"a.txt":     "file body\n",
	"api.cfg": "# curl config\n" +
		"url = \"https://api.example.com/items\"\n" +
		"-X POST\n" +
		"header: \"Authorization: Bearer abc\\tdef\"\n" +
		"silent\n" +
		"data-raw = {\"a\":1}\n",
	"loop.cfg": "config = loop.cfg\n",
}

func readFake(name string) ([]byte, error) {
	if s, ok := fakeFiles[name]; ok {
		return []byte(s), nil
	}
	return nil, errors.New("no such file")
}

// parseCmd splits a pasted command and parses it like brench curl does.
func parseCmd(t *testing.T, cmd string) (Request, []string, error) {
	t.Helper()
	args, err := SplitCommand(cmd)
	if err != nil {
		return Request{}, nil, err
	}
	if len(args) > 0 && IsCurlWord(args[0]) {
		args = args[1:]
	}
	return ParseCurl(args, CurlOptions{ReadFile: readFake})
}

func TestParseCurlRealWorld(t *testing.T) {
	cases := []struct {
		name    string
		cmd     string
		method  string
		url     string
		headers map[string]string // subset that must match; "" value = must be absent
		body    string
		timeout int
	}{
		{
			name: "plain GET", cmd: `curl https://api.example.com/health`,
			method: "GET", url: "https://api.example.com/health",
		},
		{
			name: "no scheme defaults to http like curl", cmd: `curl example.com/x`,
			method: "GET", url: "http://example.com/x",
		},
		{
			name: "form post", cmd: `curl -X POST https://example.com/login -d user=ann -d pass=x`,
			method: "POST", url: "https://example.com/login",
			headers: map[string]string{"Content-Type": "application/x-www-form-urlencoded"},
			body:    "user=ann&pass=x",
		},
		{
			name: "-d implies POST", cmd: `curl https://example.com/items -d 'a=1'`,
			method: "POST", url: "https://example.com/items", body: "a=1",
		},
		{
			name: "--json sets content type and accept", cmd: `curl --json '{"name":"x"}' https://example.com/items`,
			method: "POST", url: "https://example.com/items", body: `{"name":"x"}`,
			headers: map[string]string{"Content-Type": "application/json", "Accept": "application/json"},
		},
		{
			name: "-d @file strips newlines", cmd: `curl -d @form.txt https://example.com/f`,
			method: "POST", url: "https://example.com/f", body: "x=1y=2",
		},
		{
			name: "--data-binary @file keeps bytes", cmd: `curl --data-binary @body.json -H 'Content-Type: application/json' https://example.com/j`,
			method: "POST", url: "https://example.com/j", body: "{\"a\": 1,\n \"b\": 2}\n",
			headers: map[string]string{"Content-Type": "application/json"},
		},
		{
			name: "--data-raw keeps a leading @", cmd: `curl --data-raw '@not-a-file' https://example.com/r`,
			method: "POST", url: "https://example.com/r", body: "@not-a-file",
		},
		{
			name: "--data-urlencode forms", cmd: `curl --data-urlencode 'q=a b&c' --data-urlencode 'note@note.txt' https://example.com/s`,
			method: "POST", url: "https://example.com/s", body: "q=a+b%26c&note=hello+world+%26+more",
		},
		{
			name: "basic auth", cmd: `curl -u ann:s3cret https://example.com/me`,
			method: "GET", url: "https://example.com/me",
			headers: map[string]string{"Authorization": "Basic YW5uOnMzY3JldA=="},
		},
		{
			name: "user agent, referer and cookie", cmd: `curl -A 'bench/1' -e https://example.com/ -b 'sid=1; theme=dark' https://example.com/p`,
			method: "GET", url: "https://example.com/p",
			headers: map[string]string{"User-Agent": "bench/1", "Referer": "https://example.com/", "Cookie": "sid=1; theme=dark"},
		},
		{
			name: "-G moves data to the query", cmd: `curl -G https://example.com/search -d q=go -d page=2`,
			method: "GET", url: "https://example.com/search?q=go&page=2",
		},
		{
			name: "-G appends to an existing query", cmd: `curl -G 'https://example.com/search?lang=en' --data-urlencode 'q=a b'`,
			method: "GET", url: "https://example.com/search?lang=en&q=a+b",
		},
		{
			name: "-I is HEAD", cmd: `curl -I https://example.com/`,
			method: "HEAD", url: "https://example.com/",
		},
		{
			name: "combined short flags and attached value", cmd: `curl -sSLk -XPUT -H'X-Trace: 1' https://example.com/t -d@body.json`,
			method: "PUT", url: "https://example.com/t", body: `{"a": 1, "b": 2}`,
			headers: map[string]string{"X-Trace": "1"},
		},
		{
			name: "repeated header is joined", cmd: `curl -H 'Accept: a/b' -H 'accept: c/d' https://example.com/`,
			method: "GET", url: "https://example.com/", headers: map[string]string{"Accept": "a/b, c/d"},
		},
		{
			name: "empty header removes it, Name; sends empty", cmd: `curl -H 'X-Gone:' -H 'X-Empty;' https://example.com/`,
			method: "GET", url: "https://example.com/", headers: map[string]string{"X-Gone": "", "X-Empty": ""},
		},
		{
			name: "max-time rounds up", cmd: `curl -m 2.5 https://example.com/`,
			method: "GET", url: "https://example.com/", timeout: 3,
		},
		{
			name: "--url and --oauth2-bearer", cmd: `curl --oauth2-bearer tok123 --url https://example.com/api`,
			method: "GET", url: "https://example.com/api", headers: map[string]string{"Authorization": "Bearer tok123"},
		},
		{
			name: "user:password in the URL becomes basic auth", cmd: `curl https://ann:pw@example.com/x`,
			method: "GET", url: "https://example.com/x", headers: map[string]string{"Authorization": "Basic YW5uOnB3"},
		},
		{
			name: "bash continuation lines with CRLF", cmd: "curl https://example.com/a \\\r\n  -H 'X-A: 1' \\\r\n  -X DELETE",
			method: "DELETE", url: "https://example.com/a", headers: map[string]string{"X-A": "1"},
		},
		{
			name: "Chrome copy as cURL (bash), GET",
			cmd: `curl 'https://api.example.com/v1/items?page=2&size=10' \
  -H 'accept: application/json, text/plain, */*' \
  -H 'accept-language: en-US,en;q=0.9' \
  -H 'authorization: Bearer eyJhbGciOi.fake.sig' \
  -H 'cookie: sid=abc123; theme=dark' \
  -H 'priority: u=1, i' \
  -H 'sec-ch-ua: "Chromium";v="124", "Google Chrome";v="124", "Not-A.Brand";v="99"' \
  -H 'sec-ch-ua-mobile: ?0' \
  -H 'user-agent: Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36'`,
			method: "GET", url: "https://api.example.com/v1/items?page=2&size=10",
			headers: map[string]string{
				"authorization": "Bearer eyJhbGciOi.fake.sig",
				"cookie":        "sid=abc123; theme=dark",
				"sec-ch-ua":     `"Chromium";v="124", "Google Chrome";v="124", "Not-A.Brand";v="99"`,
			},
		},
		{
			name: "Chrome copy as cURL (bash), POST with an escaped single quote",
			cmd: `curl 'https://api.example.com/v1/notes' \
  -H 'content-type: application/json' \
  --data-raw '{"text":"it'\''s fine","tags":["a","b"]}'`,
			method: "POST", url: "https://api.example.com/v1/notes", body: `{"text":"it's fine","tags":["a","b"]}`,
			headers: map[string]string{"content-type": "application/json"},
		},
		{
			name: "Chrome copy as cURL (bash), $'...' body with escapes",
			cmd: `curl 'https://api.example.com/v1/notes' \
  -H 'content-type: application/json' \
  --data-raw $'{"text":"line1\\nline2","emoji":"\u00e9","q":"it\'s"}'`,
			method: "POST", url: "https://api.example.com/v1/notes", body: `{"text":"line1\nline2","emoji":"é","q":"it's"}`,
		},
		{
			name: "Chrome copy as cURL (cmd), GET",
			cmd: `curl ^"https://api.example.com/v1/items?page=2^&size=10^&q=50%^25^" ^
  -H ^"accept: application/json, text/plain, */*^" ^
  -H ^"sec-ch-ua: ^\^"Chromium^\^";v=^\^"124^\^", ^\^"Not-A.Brand^\^";v=^\^"99^\^"^" ^
  -H ^"user-agent: Mozilla/5.0 (Windows NT 10.0; Win64; x64)^"`,
			method: "GET", url: "https://api.example.com/v1/items?page=2&size=10&q=50%25",
			headers: map[string]string{
				"accept":     "application/json, text/plain, */*",
				"sec-ch-ua":  `"Chromium";v="124", "Not-A.Brand";v="99"`,
				"user-agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64)",
			},
		},
		{
			name: "Chrome copy as cURL (cmd), POST JSON",
			cmd: `curl ^"https://api.example.com/v1/items^" ^
  -H ^"content-type: application/json^" ^
  --data-raw ^"^{^\^"name^\^":^\^"widget^\^",^\^"price^\^":9.5^}^" ^
  --compressed`,
			method: "POST", url: "https://api.example.com/v1/items", body: `{"name":"widget","price":9.5}`,
			headers: map[string]string{"content-type": "application/json"},
		},
		{
			name:   "Chrome copy as cURL (cmd), body with a newline",
			cmd:    "curl ^\"https://example.com/n^\" ^\r\n  --data-raw ^\"a^\r\n\r\nb^\"",
			method: "POST", url: "https://example.com/n", body: "a\nb",
		},
		{
			name:   "Firefox copy as cURL (POSIX)",
			cmd:    `curl 'https://shop.example.com/api/cart' -X POST -H 'User-Agent: Mozilla/5.0 (X11; Linux x86_64; rv:126.0) Gecko/20100101 Firefox/126.0' -H 'Accept: */*' -H 'Accept-Language: en-US,en;q=0.5' -H 'Accept-Encoding: gzip, deflate, br, zstd' -H 'Content-Type: application/json' -H 'Origin: https://shop.example.com' -H 'Connection: keep-alive' -H 'Sec-Fetch-Dest: empty' --data-raw '{"sku":"A-1","qty":2}'`,
			method: "POST", url: "https://shop.example.com/api/cart", body: `{"sku":"A-1","qty":2}`,
			headers: map[string]string{"Accept-Encoding": "gzip, deflate, br, zstd", "Origin": "https://shop.example.com"},
		},
		{
			name:   "Firefox copy as cURL (Windows)",
			cmd:    `curl.exe ^"https://shop.example.com/api/cart^" -X POST -H ^"Accept: */*^" -H ^"Content-Type: application/json^" --data-raw ^"^{^\^"sku^\^":^\^"A-1^\^",^\^"qty^\^":2^}^"`,
			method: "POST", url: "https://shop.example.com/api/cart", body: `{"sku":"A-1","qty":2}`,
			headers: map[string]string{"Accept": "*/*"},
		},
		{
			name:   "hand-written cmd with plain double quotes",
			cmd:    `curl -X POST "https://example.com/a" -H "Content-Type: application/json" -d "{\"a\":1}"`,
			method: "POST", url: "https://example.com/a", body: `{"a":1}`,
		},
		{
			name: "comments and an absolute curl path", cmd: "/usr/bin/curl https://example.com/c # trailing comment",
			method: "GET", url: "https://example.com/c",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, _, err := parseCmd(t, tc.cmd)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if req.Method != tc.method || req.URL != tc.url {
				t.Fatalf("got %s %s, want %s %s", req.Method, req.URL, tc.method, tc.url)
			}
			if req.Body != tc.body {
				t.Fatalf("body = %q, want %q", req.Body, tc.body)
			}
			if req.TimeoutSeconds != tc.timeout {
				t.Fatalf("timeout = %d, want %d", req.TimeoutSeconds, tc.timeout)
			}
			got := joinHeaders(req.Headers)
			for k, want := range tc.headers {
				v, ok := got[k]
				if want == "" && k != "X-Empty" {
					if ok {
						t.Fatalf("header %s should be absent, got %q", k, v)
					}
					continue
				}
				if !ok || v != want {
					t.Fatalf("header %s = %q (present %v), want %q; all: %v", k, v, ok, want, got)
				}
			}
		})
	}
}

func TestParseCurlErrors(t *testing.T) {
	cases := []struct{ cmd, want string }{
		{`curl -F file=@a.png https://example.com/up`, "a.png"},
		{`curl -F a=1 -d b=2 https://example.com/up`, "cannot be combined"},
		{`curl 'https://example.com/[1-100]'`, "more than 20 URLs"},
		{`curl 'https://example.com/{a,b'`, "unmatched {"},
		{`curl 'https://example.com/[9-1]'`, "backwards"},
		{`curl --variable %NOPE_UNSET_X --expand-url 'https://example.com/{{NOPE_UNSET_X}}'`, "not set"},
		{`curl --variable v=x --expand-url 'https://example.com/{{v:shout}}'`, "unknown function"},
		{`curl -K missing.cfg`, "missing.cfg"},
		{`curl -K loop.cfg`, "4 deep"},
		{`curl --hedaer 'a: b' https://example.com/`, "did you mean --header?"},
		{`curl --expand-heder 'a: {{x}}' https://example.com/`, "did you mean --expand-header?"},
		{`curl --variablx x=1 https://example.com/`, "did you mean --variable?"},
		{`curl https://a.example.com https://b.example.com`, "2 URLs"},
		{`curl -u ann https://example.com/`, "no password"},
		{`curl -X POST`, "no URL"},
		{`curl ftp://example.com/file`, "http and https only"},
		{`curl -d @missing.txt https://example.com/`, "missing.txt"},
		{`curl -d @- https://example.com/`, "stdin"},
		{`curl 'https://example.com/`, "unterminated single quote"},
		{`curl -H nocolon https://example.com/`, `want "Name: value"`},
		{`curl https://example.com/ --next https://example.com/b`, "--next"},
	}
	for _, tc := range cases {
		_, _, err := parseCmd(t, tc.cmd)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to mention %q", tc.cmd, err, tc.want)
		}
	}
}

func TestParseCurlNotes(t *testing.T) {
	_, notes, err := parseCmd(t, `curl -k --compressed -o out.txt -b cookies.txt https://example.com/`)
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(notes, "\n")
	for _, want := range []string{"--insecure", "--compressed", "-o ignored", "cookie files"} {
		if !strings.Contains(all, want) {
			t.Errorf("notes %q do not mention %q", all, want)
		}
	}
}

func TestSplitCommand(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{`a 'b c' "d e" f\ g`, []string{"a", "b c", "d e", "f g"}},
		{`a "x\"y\\z\$" 'q\n'`, []string{"a", `x"y\z$`, `q\n`}},
		{`a $'t\tx\x41\101'`, []string{"a", "t\txAA"}},
		{"a \\\n b", []string{"a", "b"}},
		{`a '' b`, []string{"a", "", "b"}},
		{`x ^"a b^" ^"c^\^"d^"`, []string{"x", "a b", `c"d`}},
		{`x ^"y^" "a ""quoted"" b"`, []string{"x", "y", `a "quoted" b`}},
	}
	for _, tc := range cases {
		got, err := SplitCommand(tc.in)
		if err != nil {
			t.Fatalf("%q: %v", tc.in, err)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%q: got %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestIsCurlWord(t *testing.T) {
	for _, s := range []string{"curl", "CURL.EXE", "/usr/bin/curl", `C:\Windows\System32\curl.exe`} {
		if !IsCurlWord(s) {
			t.Errorf("%s should be curl", s)
		}
	}
	for _, s := range []string{"curly", "https://curl.se", "-c"} {
		if IsCurlWord(s) {
			t.Errorf("%s should not be curl", s)
		}
	}
}

func TestParseCurlForm(t *testing.T) {
	req, _, err := parseCmd(t, `curl -F name=ann -F 'upload=@a.txt;type=text/x-test' -F 'note=<note.txt' --form-string 'raw=@literal;x' https://example.com/up`)
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "POST" {
		t.Fatalf("method %s", req.Method)
	}
	var ct string
	for _, h := range req.Headers {
		if h.Name == "Content-Type" {
			ct = h.Value
		}
	}
	_, boundary, ok := strings.Cut(ct, "multipart/form-data; boundary=")
	if !ok || boundary == "" {
		t.Fatalf("Content-Type %q", ct)
	}
	want := "--" + boundary + "\r\n" +
		"Content-Disposition: form-data; name=\"name\"\r\n\r\nann\r\n" +
		"--" + boundary + "\r\n" +
		"Content-Disposition: form-data; name=\"upload\"; filename=\"a.txt\"\r\nContent-Type: text/x-test\r\n\r\nfile body\n\r\n" +
		"--" + boundary + "\r\n" +
		"Content-Disposition: form-data; name=\"note\"\r\n\r\nhello world & more\r\n" +
		"--" + boundary + "\r\n" +
		"Content-Disposition: form-data; name=\"raw\"\r\n\r\n@literal;x\r\n" +
		"--" + boundary + "--\r\n"
	if req.Body != want {
		t.Fatalf("body\n%q\nwant\n%q", req.Body, want)
	}
	again, _, _ := parseCmd(t, `curl -F name=ann -F 'upload=@a.txt;type=text/x-test' -F 'note=<note.txt' --form-string 'raw=@literal;x' https://example.com/up`)
	if again.Body != req.Body {
		t.Fatal("the boundary is not deterministic")
	}
	// The body parses back with the standard library.
	mr := multipart.NewReader(strings.NewReader(req.Body), boundary)
	n := 0
	for {
		p, err := mr.NextPart()
		if err != nil {
			break
		}
		n++
		if p.FormName() == "upload" && p.FileName() != "a.txt" {
			t.Fatalf("filename %q", p.FileName())
		}
	}
	if n != 4 {
		t.Fatalf("%d parts, want 4", n)
	}
}

func TestParseCurlGlob(t *testing.T) {
	req, notes, err := parseCmd(t, `curl 'https://example.com/items/[01-03]?f={a,b}'`)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"https://example.com/items/01?f=a", "https://example.com/items/01?f=b",
		"https://example.com/items/02?f=a", "https://example.com/items/02?f=b",
		"https://example.com/items/03?f=a", "https://example.com/items/03?f=b",
	}
	if !reflect.DeepEqual(req.URLs, want) || req.URL != want[0] {
		t.Fatalf("urls %q", req.URLs)
	}
	if !strings.Contains(strings.Join(notes, "\n"), "6 URLs") {
		t.Fatalf("notes %q", notes)
	}
	cfg := FromRequest(req)
	if cfg.Scenario == nil || len(cfg.Scenario.Steps) != 6 || cfg.Scenario.Steps[5].Name != "GET /items/03?f=b" || cfg.URL != "" {
		t.Fatalf("config %+v", cfg)
	}
	for _, tc := range []struct{ in, want string }{
		{`curl 'https://example.com/[a-c]'`, "https://example.com/a https://example.com/b https://example.com/c"},
		{`curl 'https://example.com/[0-10:5]'`, "https://example.com/0 https://example.com/5 https://example.com/10"},
		{`curl -g 'https://example.com/[1-3]'`, "https://example.com/[1-3]"},
		{`curl 'http://[::1]:8080/x'`, "http://[::1]:8080/x"},
		{`curl 'https://example.com/\{x\}'`, "https://example.com/{x}"},
	} {
		req, _, err := parseCmd(t, tc.in)
		if err != nil {
			t.Fatalf("%s: %v", tc.in, err)
		}
		got := req.URL
		if len(req.URLs) > 0 {
			got = strings.Join(req.URLs, " ")
		}
		if got != tc.want {
			t.Errorf("%s: %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseCurlVariables(t *testing.T) {
	env := map[string]string{"API_HOST": "api.example.com", "TOKEN": "  t0k\n"}
	args, _ := SplitCommand(`--variable %API_HOST --variable %TOKEN --variable %MISSING=dflt --variable 'q=a b&c' --variable body@body.json ` +
		`--expand-url 'https://{{API_HOST}}/s?q={{q:url}}&m={{MISSING}}' --expand-header 'Authorization: Bearer {{TOKEN:trim}}' ` +
		`--expand-data '{"b":"{{q:json}}","raw":"{{q:b64}}","lit":"\{{x}}"}' -H 'X-Plain: {{q}}'`)
	req, _, err := ParseCurl(args, CurlOptions{ReadFile: readFake, LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }})
	if err != nil {
		t.Fatal(err)
	}
	if req.URL != "https://api.example.com/s?q=a%20b%26c&m=dflt" {
		t.Fatalf("url %q", req.URL)
	}
	h := joinHeaders(req.Headers)
	if h["Authorization"] != "Bearer t0k" || h["X-Plain"] != "{{q}}" {
		t.Fatalf("headers %v", h)
	}
	if req.Body != `{"b":"a b\u0026c","raw":"YSBiJmM=","lit":"{{x}}"}` {
		t.Fatalf("body %q", req.Body)
	}
}

func TestParseCurlConfigFile(t *testing.T) {
	req, notes, err := parseCmd(t, `curl -K api.cfg -H 'X-Extra: 1'`)
	if err != nil {
		t.Fatal(err)
	}
	h := joinHeaders(req.Headers)
	if req.Method != "POST" || req.URL != "https://api.example.com/items" || req.Body != `{"a":1}` || h["Authorization"] != "Bearer abc\tdef" || h["X-Extra"] != "1" {
		t.Fatalf("%+v %v", req, notes)
	}
	args, err := parseCurlConfig("--max-time 5\nuser-agent: \"my agent\"   # comment\n-sS\nurl http://x/ trailing\n")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(args, []string{"--max-time", "5", "--user-agent", "my agent", "-sS", "--url", "http://x/"}) {
		t.Fatalf("%q", args)
	}
}

// TestParseCurlFormQuotedAndTyped: -F reads a quoted file name after @
// (a path with ; or ,) and a type with parameters, as curl does, and an
// uploaded file's {{ is sent as written, not as a template.
func TestParseCurlFormQuotedAndTyped(t *testing.T) {
	fakeFiles[`dir\my;notes, v2.txt`] = "a {{uuid}} b"
	defer delete(fakeFiles, `dir\my;notes, v2.txt`)
	cases := []struct {
		arg, value, file, ctype string
	}{
		// FileName applies filepath.Base: a backslash splits only on Windows.
		{`n=@"dir\\my;notes, v2.txt";type=text/markdown`, `a {{"{{"}}uuid}} b`, filepath.Base(`dir\my;notes, v2.txt`), "text/markdown"},
		{`n=@a.txt;type=text/plain;charset=utf-8`, "file body\n", "a.txt", "text/plain;charset=utf-8"},
		{`n=@a.txt;type=text/plain;charset=utf-8;filename="x;y.txt"`, "file body\n", "x;y.txt", "text/plain;charset=utf-8"},
		{`n="a;b"`, "a;b", "", ""},
	}
	for _, tc := range cases {
		req, _, err := parseCmd(t, `curl -F '`+tc.arg+`' https://example.com/up`)
		if err != nil {
			t.Fatalf("%s: %v", tc.arg, err)
		}
		ct := ""
		for _, h := range req.Headers {
			if h.Name == "Content-Type" {
				ct = h.Value
			}
		}
		_, boundary, _ := strings.Cut(ct, "boundary=")
		p, err := multipart.NewReader(strings.NewReader(req.Body), boundary).NextPart()
		if err != nil {
			t.Fatalf("%s: %v", tc.arg, err)
		}
		b, _ := io.ReadAll(p)
		if string(b) != tc.value || p.FileName() != tc.file || p.Header.Get("Content-Type") != tc.ctype {
			t.Errorf("%s: value %q file %q type %q", tc.arg, b, p.FileName(), p.Header.Get("Content-Type"))
		}
	}
}
