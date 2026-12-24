package importer

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// fakeFiles backs @file arguments in the tests.
var fakeFiles = map[string]string{
	"body.json": "{\"a\": 1,\n \"b\": 2}\n",
	"form.txt":  "x=1\r\ny=2\n",
	"note.txt":  "hello world & more",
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
		{`curl -F file=@a.png https://example.com/up`, "multipart"},
		{`curl --hedaer 'a: b' https://example.com/`, "did you mean --header?"},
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
