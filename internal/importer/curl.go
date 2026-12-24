package importer

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/samanx10/brench/internal/flagx"
)

// Request is one HTTP request read from a curl command.
type Request struct {
	Method         string
	URL            string
	Headers        []Header // in the order given
	Body           string
	TimeoutSeconds int // from --max-time, 0 when not given
}

// Header is one request header.
type Header struct{ Name, Value string }

// CurlOptions controls how a curl command is read.
type CurlOptions struct {
	// ReadFile reads @file arguments (-d @body.json). Defaults to os.ReadFile.
	ReadFile func(string) ([]byte, error)
}

// curl options that take a value and that brench understands.
var curlValueOpts = map[string]string{
	"X": "request", "H": "header", "d": "data", "u": "user", "A": "user-agent",
	"b": "cookie", "e": "referer", "m": "max-time", "r": "range",
	// Value options brench ignores (noted) or refuses.
	"o": "output", "w": "write-out", "x": "proxy", "c": "cookie-jar", "D": "dump-header",
	"E": "cert", "F": "form", "T": "upload-file", "K": "config", "U": "proxy-user",
	"Y": "speed-limit", "y": "speed-time", "z": "time-cond", "C": "continue-at", "t": "telnet-option",
	"P": "ftp-port", "Q": "quote",
}

// curl short flags without a value.
var curlBoolShort = map[string]string{
	"G": "get", "I": "head", "k": "insecure", "L": "location", "s": "silent", "S": "show-error",
	"v": "verbose", "i": "include", "f": "fail", "g": "globoff", "N": "no-buffer", "4": "ipv4",
	"6": "ipv6", "#": "progress-bar", "0": "http1.0", "1": "tlsv1", "2": "sslv2", "3": "sslv3",
	"j": "junk-session-cookies", "l": "list-only", "n": "netrc", "O": "remote-name",
	"J": "remote-header-name", "R": "remote-time", "q": "disable", "Z": "parallel", "a": "append",
	"B": "use-ascii", "p": "proxytunnel", "V": "version", "M": "manual", "h": "help",
}

// long options with a value that brench reads.
var curlLongValue = map[string]bool{
	"request": true, "header": true, "data": true, "data-ascii": true, "data-binary": true,
	"data-raw": true, "data-urlencode": true, "json": true, "user": true, "user-agent": true,
	"cookie": true, "referer": true, "url": true, "max-time": true, "oauth2-bearer": true, "range": true,
}

// long options with a value that brench ignores, with a note.
var curlLongIgnoredValue = map[string]bool{
	"output": true, "write-out": true, "proxy": true, "cookie-jar": true, "dump-header": true,
	"connect-timeout": true, "retry": true, "retry-delay": true, "retry-max-time": true,
	"cacert": true, "capath": true, "cert": true, "cert-type": true, "key": true, "key-type": true,
	"resolve": true, "connect-to": true, "limit-rate": true, "max-redirs": true, "trace": true,
	"trace-ascii": true, "interface": true, "local-port": true, "proxy-user": true, "ciphers": true,
	"tls-max": true, "stderr": true, "speed-limit": true, "speed-time": true, "expect100-timeout": true,
	"happy-eyeballs-timeout-ms": true, "keepalive-time": true, "pinnedpubkey": true, "dns-servers": true,
	"aws-sigv4": true, "proto": true, "proto-redir": true, "proto-default": true, "time-cond": true,
	"output-dir": true, "create-file-mode": true, "user-agent-file": true, "unix-socket": true,
	"abstract-unix-socket": true, "noproxy": true, "preproxy": true, "socks5": true, "socks5-hostname": true,
	"socks4": true, "socks4a": true, "proxy-header": true, "parallel-max": true, "rate": true,
}

// long options with a value that brench cannot turn into a benchmark.
var curlLongRefused = map[string]string{
	"form":        "multipart forms (-F/--form) are not supported: send the body with --data-binary @file and set Content-Type yourself",
	"form-string": "multipart forms (--form-string) are not supported: send the body with --data-binary @file and set Content-Type yourself",
	"upload-file": "uploads (-T/--upload-file) are not supported: use -X PUT --data-binary @file",
	"config":      "curl config files (-K/--config) are not supported: paste the command instead",
	"variable":    "curl variables (--variable) are not supported: expand them first",
	"next":        "several requests in one command (--next) are not supported: run one brench curl per request, or use a config file with a scenario",
}

// long flags without a value. Most do not change the request; the ones that
// do are handled in ParseCurl.
var curlLongBool = map[string]bool{
	"get": true, "head": true, "insecure": true, "compressed": true, "location": true,
	"location-trusted": true, "silent": true, "show-error": true, "verbose": true, "include": true,
	"fail": true, "fail-with-body": true, "fail-early": true, "globoff": true, "no-buffer": true,
	"ipv4": true, "ipv6": true, "progress-bar": true, "http1.0": true, "http1.1": true, "http2": true,
	"http2-prior-knowledge": true, "http3": true, "http3-only": true, "http0.9": true,
	"no-keepalive": true, "tcp-nodelay": true, "tcp-fastopen": true, "path-as-is": true, "raw": true,
	"ssl-no-revoke": true, "ssl-revoke-best-effort": true, "no-progress-meter": true, "basic": true,
	"digest": true, "ntlm": true, "negotiate": true, "anyauth": true, "no-sessionid": true,
	"no-alpn": true, "no-npn": true, "tlsv1": true, "tlsv1.0": true, "tlsv1.1": true, "tlsv1.2": true,
	"tlsv1.3": true, "sslv2": true, "sslv3": true, "ssl": true, "ssl-reqd": true, "styled-output": true,
	"no-styled-output": true, "remote-name": true, "remote-name-all": true, "remote-header-name": true,
	"remote-time": true, "create-dirs": true, "disable": true, "netrc": true, "netrc-optional": true,
	"junk-session-cookies": true, "post301": true, "post302": true, "post303": true, "parallel": true,
	"parallel-immediate": true, "suppress-connect-headers": true, "proxytunnel": true, "compressed-ssh": true,
	"disallow-username-in-url": true, "false-start": true, "cert-status": true, "doh-insecure": true,
	"proxy-insecure": true, "xattr": true, "append": true, "list-only": true, "use-ascii": true,
	"retry-connrefused": true, "retry-all-errors": true, "trace-time": true, "ignore-content-length": true,
	"no-clobber": true, "skip-existing": true, "show-headers": true,
}

// flag effects worth telling the user about.
var curlBoolNotes = map[string]string{
	"insecure":   "-k/--insecure ignored: brench always verifies TLS certificates (test against a host with a valid certificate)",
	"compressed": "--compressed: no Accept-Encoding added; brench does not decompress responses, add -H 'Accept-Encoding: gzip' to measure compressed transfers",
	"location":   "-L/--location: brench follows up to 3 redirects on its own",
	"http2":      "--http2: brench negotiates HTTP/2 with ALPN when the server offers it",
	"http3":      "--http3 ignored: brench does not speak HTTP/3",
	"http1.0":    "--http1.0 ignored: brench uses HTTP/1.1 or HTTP/2",
	"digest":     "--digest ignored: digest auth is not supported",
	"ntlm":       "--ntlm ignored: NTLM auth is not supported",
	"negotiate":  "--negotiate ignored: Negotiate auth is not supported",
}

// ParseCurl reads curl arguments (without the leading "curl") into a Request.
// notes says what was ignored or adjusted. Unknown options are an error with
// a "did you mean" suggestion, because a value-taking option we do not know
// would otherwise be read as the URL.
func ParseCurl(args []string, opt CurlOptions) (req Request, notes []string, err error) {
	if opt.ReadFile == nil {
		opt.ReadFile = os.ReadFile
	}
	var (
		urls        []string
		method      string
		data        []string // -d family, joined with &
		jsonParts   []string
		hasData     bool
		get, head   bool
		user        string
		noteSet     = map[string]bool{}
		headerOrder []Header
	)
	note := func(n string) {
		if !noteSet[n] {
			noteSet[n] = true
			notes = append(notes, n)
		}
	}
	readAt := func(flag, v string, stripNewlines bool) (string, error) {
		if !strings.HasPrefix(v, "@") {
			return v, nil
		}
		name := v[1:]
		if name == "-" {
			return "", fmt.Errorf("%s @- (read from stdin) is not supported: save the body to a file and use @file", flag)
		}
		b, err := opt.ReadFile(name)
		if err != nil {
			return "", fmt.Errorf("%s %s: %v", flag, v, err)
		}
		s := string(b)
		if stripNewlines {
			s = strings.NewReplacer("\r", "", "\n", "").Replace(s)
		}
		return s, nil
	}
	apply := func(name, flagShown, v string) error {
		switch name {
		case "request":
			method = strings.ToUpper(v)
		case "header":
			n, val, ok := strings.Cut(v, ":")
			if !ok {
				if strings.HasSuffix(v, ";") { // "Name;" sends an empty header
					headerOrder = append(headerOrder, Header{strings.TrimSpace(strings.TrimSuffix(v, ";")), ""})
					return nil
				}
				if strings.HasPrefix(v, "@") {
					return fmt.Errorf("%s @file is not supported: pass each header with -H", flagShown)
				}
				return fmt.Errorf(`%s %q: want "Name: value"`, flagShown, v)
			}
			n, val = strings.TrimSpace(n), strings.TrimSpace(val)
			if n == "" {
				return fmt.Errorf(`%s %q: the header has no name`, flagShown, v)
			}
			if val == "" {
				return nil // "Name:" removes a header curl would add
			}
			headerOrder = append(headerOrder, Header{n, val})
		case "data", "data-ascii":
			s, err := readAt(flagShown, v, true)
			if err != nil {
				return err
			}
			data, hasData = append(data, s), true
		case "data-binary":
			s, err := readAt(flagShown, v, false)
			if err != nil {
				return err
			}
			data, hasData = append(data, s), true
		case "data-raw":
			data, hasData = append(data, v), true
		case "data-urlencode":
			s, err := urlencodeData(v, opt.ReadFile)
			if err != nil {
				return fmt.Errorf("%s: %v", flagShown, err)
			}
			data, hasData = append(data, s), true
		case "json":
			s, err := readAt(flagShown, v, false)
			if err != nil {
				return err
			}
			jsonParts, hasData = append(jsonParts, s), true
		case "user":
			user = v
		case "user-agent":
			headerOrder = append(headerOrder, Header{"User-Agent", v})
		case "cookie":
			if strings.Contains(v, "=") {
				headerOrder = append(headerOrder, Header{"Cookie", v})
			} else {
				note(fmt.Sprintf("%s %s ignored: cookie files are not read; pass the cookie as -b 'name=value'", flagShown, v))
			}
		case "referer":
			headerOrder = append(headerOrder, Header{"Referer", strings.TrimSuffix(v, ";auto")})
		case "url":
			urls = append(urls, v)
		case "max-time":
			f, err := strconv.ParseFloat(v, 64)
			if err != nil || f <= 0 {
				return fmt.Errorf("%s %q: want seconds, for example 5", flagShown, v)
			}
			req.TimeoutSeconds = max(1, min(60, int(f+0.999)))
			if f > 60 {
				note(fmt.Sprintf("%s %s capped at 60 s, the longest timeout brench allows", flagShown, v))
			}
		case "oauth2-bearer":
			headerOrder = append(headerOrder, Header{"Authorization", "Bearer " + v})
		case "range":
			headerOrder = append(headerOrder, Header{"Range", "bytes=" + v})
		default:
			if msg, ok := curlLongRefused[name]; ok {
				return fmt.Errorf("%s", msg)
			}
			note(fmt.Sprintf("%s ignored: it does not change the request brench sends", flagShown))
		}
		return nil
	}
	setBool := func(name, flagShown string) {
		switch name {
		case "get":
			get = true
		case "head":
			head = true
		default:
			if n, ok := curlBoolNotes[name]; ok {
				note(n)
			}
		}
	}

	endOfOpts := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case endOfOpts || a == "-" || !strings.HasPrefix(a, "-"):
			urls = append(urls, a)
		case a == "--":
			endOfOpts = true
		case strings.HasPrefix(a, "--"):
			name, val, hasVal := strings.Cut(a[2:], "=")
			// curl accepts --no-<flag> for booleans.
			if strings.HasPrefix(name, "no-") && curlLongBool[name[3:]] && !curlLongBool[name] {
				continue
			}
			switch {
			case curlLongBool[name]:
				setBool(name, "--"+name)
			case curlLongValue[name] || curlLongIgnoredValue[name] || curlLongRefused[name] != "":
				if !hasVal {
					// curl takes the next argument; "--data=x" is not curl syntax
					// but costs nothing to accept.
					if i+1 >= len(args) {
						return req, notes, fmt.Errorf("--%s needs a value", name)
					}
					i++
					val = args[i]
				}
				if err := apply(name, "--"+name, val); err != nil {
					return req, notes, err
				}
			default:
				return req, notes, unknownCurlOption(name)
			}
		default:
			// Short options: -sSL, -XPOST, -H 'a: b', -d@file.
			for j := 1; j < len(a); j++ {
				c := string(a[j])
				if long, ok := curlValueOpts[c]; ok {
					val := a[j+1:]
					if val == "" {
						if i+1 >= len(args) {
							return req, notes, fmt.Errorf("-%s needs a value", c)
						}
						i++
						val = args[i]
					}
					if err := apply(long, "-"+c, val); err != nil {
						return req, notes, err
					}
					break
				}
				if long, ok := curlBoolShort[c]; ok {
					setBool(long, "-"+c)
					continue
				}
				return req, notes, unknownCurlOption(c)
			}
		}
	}

	switch len(urls) {
	case 0:
		return req, notes, fmt.Errorf("the curl command has no URL")
	case 1:
	default:
		return req, notes, fmt.Errorf("the curl command has %d URLs (%s): brench curl benchmarks one request; run it once per URL", len(urls), strings.Join(urls, ", "))
	}
	u := urls[0]
	if !strings.Contains(u, "://") {
		u = "http://" + u
		note(fmt.Sprintf("no scheme in the URL: using %s, as curl does", u))
	}
	parsed, perr := url.Parse(u)
	if perr != nil || parsed.Host == "" {
		return req, notes, fmt.Errorf("the curl command's URL %q is not a valid URL", urls[0])
	}
	if s := strings.ToLower(parsed.Scheme); s != "http" && s != "https" {
		return req, notes, fmt.Errorf("the curl command's URL uses %s: brench benchmarks http and https only", parsed.Scheme)
	}
	// curl reads user:password@ in the URL as basic auth.
	if parsed.User != nil && user == "" {
		user = parsed.User.String()
		if p, ok := parsed.User.Password(); ok {
			user = parsed.User.Username() + ":" + p
		} else {
			user = parsed.User.Username()
		}
		parsed.User = nil
		u = parsed.String()
	}

	body := strings.Join(data, "&")
	if len(jsonParts) > 0 {
		body = strings.Join(jsonParts, "") + body
	}
	switch {
	case get && hasData:
		sep := "?"
		if strings.Contains(u, "?") {
			sep = "&"
		}
		u += sep + body
		body = ""
	}

	switch {
	case method != "":
	case head:
		method = "HEAD"
	case hasData && !get:
		method = "POST"
	default:
		method = "GET"
	}
	if head && method != "HEAD" {
		note(fmt.Sprintf("-I/--head with -X %s: sending %s", method, method))
	}

	has := func(name string) bool {
		for _, h := range headerOrder {
			if strings.EqualFold(h.Name, name) {
				return true
			}
		}
		return false
	}
	if len(jsonParts) > 0 {
		if !has("Content-Type") {
			headerOrder = append(headerOrder, Header{"Content-Type", "application/json"})
		}
		if !has("Accept") {
			headerOrder = append(headerOrder, Header{"Accept", "application/json"})
		}
	} else if body != "" && !has("Content-Type") {
		headerOrder = append(headerOrder, Header{"Content-Type", "application/x-www-form-urlencoded"})
	}
	if user != "" {
		if !strings.Contains(user, ":") {
			return req, notes, fmt.Errorf("-u %s has no password: curl would prompt for it; write -u user:password", user)
		}
		if !has("Authorization") {
			headerOrder = append(headerOrder, Header{"Authorization", "Basic " + base64.StdEncoding.EncodeToString([]byte(user))})
		}
	}

	req.Method, req.URL, req.Body, req.Headers = method, u, body, headerOrder
	return req, notes, nil
}

// urlencodeData implements --data-urlencode's forms: content, =content,
// name=content, @file and name@file.
func urlencodeData(v string, readFile func(string) ([]byte, error)) (string, error) {
	if i := strings.IndexAny(v, "=@"); i >= 0 {
		name, rest := v[:i], v[i+1:]
		content := rest
		if v[i] == '@' {
			b, err := readFile(rest)
			if err != nil {
				return "", err
			}
			content = string(b)
		}
		if name == "" {
			return url.QueryEscape(content), nil
		}
		return name + "=" + url.QueryEscape(content), nil
	}
	return url.QueryEscape(v), nil
}

func unknownCurlOption(name string) error {
	var known []string
	for _, m := range []map[string]bool{curlLongValue, curlLongBool, curlLongIgnoredValue} {
		for k := range m {
			known = append(known, k)
		}
	}
	for k := range curlLongRefused {
		known = append(known, k)
	}
	sort.Strings(known)
	msg := fmt.Sprintf("unknown curl option %s", flagx.Dash(name))
	if len([]rune(name)) > 1 {
		if s := flagx.Suggest(name, known); len(s) > 0 {
			msg += fmt.Sprintf(" (did you mean --%s?)", s[0])
		}
	}
	return fmt.Errorf("%s: brench reads the request options of curl (-X, -H, -d, --json, -u, -A, -b, -e, -G, -I, --url) and ignores output and transport ones; remove it and try again", msg)
}

// IsCurlWord reports whether s is the curl program itself ("curl",
// "curl.exe", "/usr/bin/curl"), so a pasted command can start with it.
func IsCurlWord(s string) bool {
	b := strings.ToLower(path.Base(strings.ReplaceAll(s, `\`, "/")))
	return b == "curl" || b == "curl.exe"
}
