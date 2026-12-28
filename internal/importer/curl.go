package importer

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"os"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/samanx10/brench/internal/flagx"
)

// Request is one HTTP request read from a curl command.
type Request struct {
	Method         string
	URL            string
	URLs           []string // every URL when the URL was a glob ([1-3], {a,b}); URL is the first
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
	// LookupEnv backs --variable %NAME. Defaults to os.LookupEnv.
	LookupEnv func(string) (string, bool)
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
	"form": true, "form-string": true, "variable": true, "config": true,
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
	"upload-file": "uploads (-T/--upload-file) are not supported: use -X PUT --data-binary @file",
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
	if opt.LookupEnv == nil {
		opt.LookupEnv = os.LookupEnv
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
		removed     = map[string]bool{} // lower-case names removed with -H "Name:"
		forms       []formPart
		vars        = map[string]string{}
		globoff     bool
		configDepth int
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
			if val == "" { // "Name:" removes a header curl would add, and earlier -H Name: value
				removed[strings.ToLower(n)] = true
				headerOrder = slices.DeleteFunc(headerOrder, func(h Header) bool { return strings.EqualFold(h.Name, n) })
				return nil
			}
			delete(removed, strings.ToLower(n))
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
		case "form", "form-string":
			p, err := parseForm(v, name == "form-string", opt.ReadFile, note)
			if err != nil {
				return err
			}
			forms = append(forms, p)
		case "variable":
			return setVariable(vars, v, opt.ReadFile, opt.LookupEnv)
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
		case "globoff":
			globoff = true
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
			expand := false
			if base, ok := strings.CutPrefix(name, "expand-"); ok && curlLongValue[base] && base != "variable" && base != "config" {
				name, expand = base, true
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
				if expand {
					var err error
					if val, err = expandVars(val, vars, note); err != nil {
						return req, notes, fmt.Errorf("--expand-%s: %v", name, err)
					}
				}
				if name == "config" {
					more, err := readCurlConfig(val, opt.ReadFile, &configDepth)
					if err != nil {
						return req, notes, err
					}
					args = append(args[:i+1:i+1], append(more, args[i+1:]...)...)
					continue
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
					if long == "config" {
						more, err := readCurlConfig(val, opt.ReadFile, &configDepth)
						if err != nil {
							return req, notes, err
						}
						args = append(args[:i+1:i+1], append(more, args[i+1:]...)...)
						break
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
	var globbed []string
	if !globoff && strings.ContainsAny(u, "[{") {
		var err error
		if globbed, err = expandGlob(u, MaxGlobURLs); err != nil {
			return req, notes, err
		}
		u = globbed[0]
		if len(globbed) == 1 {
			globbed = nil
		}
	}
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
	// curl reads user:password@ in the URL as basic auth (-u wins). The
	// URL never keeps them: they would end up in configs and reports.
	if parsed.User != nil {
		if user == "" {
			if p, ok := parsed.User.Password(); ok {
				user = parsed.User.Username() + ":" + p
			} else {
				user = parsed.User.Username()
			}
		}
		parsed.User = nil
		u = parsed.String()
	}

	if len(forms) > 0 {
		if hasData {
			return req, notes, fmt.Errorf("-F/--form and -d/--data/--json cannot be combined: curl sends one or the other")
		}
		if get {
			return req, notes, fmt.Errorf("-F/--form and -G/--get cannot be combined")
		}
	}
	body := strings.Join(data, "&")
	getQuery := ""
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
		getQuery, body = body, ""
	}

	switch {
	case method != "":
	case head:
		method = "HEAD"
	case (hasData && !get) || len(forms) > 0:
		method = "POST"
	default:
		method = "GET"
	}
	if head && method != "HEAD" {
		note(fmt.Sprintf("-I/--head with -X %s: sending %s", method, method))
	}

	has := func(name string) bool {
		if removed[strings.ToLower(name)] {
			return true // removed on purpose: no default either
		}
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
	} else if len(forms) > 0 {
		var boundary string
		for i := range forms {
			// An uploaded file's bytes are sent as they are: a {{ in
			// them is not a brench template.
			if forms[i].isFile && strings.Contains(forms[i].value, "{{") {
				forms[i].value = strings.ReplaceAll(forms[i].value, "{{", `{{"{{"}}`)
			}
		}
		body, boundary = multipartBody(forms)
		ct := "multipart/form-data; boundary=" + boundary
		replaced := false
		for i, h := range headerOrder {
			if strings.EqualFold(h.Name, "Content-Type") {
				// curl keeps a user's multipart subtype and adds the boundary.
				if strings.HasPrefix(strings.ToLower(h.Value), "multipart/") && !strings.Contains(h.Value, "boundary=") {
					headerOrder[i].Value = h.Value + "; boundary=" + boundary
				} else if strings.HasPrefix(strings.ToLower(h.Value), "multipart/") {
					note("-H Content-Type with its own boundary: the generated body uses " + boundary + ", so the header is replaced")
					headerOrder[i].Value = ct
				}
				replaced = true
			}
		}
		if !replaced {
			headerOrder = append(headerOrder, Header{"Content-Type", ct})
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

	if len(globbed) > 1 {
		out := make([]string, len(globbed))
		out[0] = u
		for i, g := range globbed[1:] {
			if !strings.Contains(g, "://") {
				g = "http://" + g
			}
			if pu, err := url.Parse(g); err == nil && pu.User != nil {
				pu.User = nil
				g = pu.String()
			}
			if getQuery != "" {
				sep := "?"
				if strings.Contains(g, "?") {
					sep = "&"
				}
				g += sep + getQuery
			}
			out[i+1] = g
		}
		req.URLs = out
		note(fmt.Sprintf("the URL glob expands to %d URLs: one weighted scenario step each", len(out)))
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
	for k := range curlLongValue { // --expand-header, --expand-data, ...
		if k != "variable" && k != "config" {
			known = append(known, "expand-"+k)
		}
	}
	sort.Strings(known)
	msg := fmt.Sprintf("unknown curl option %s", flagx.Dash(name))
	if len([]rune(name)) > 1 {
		if s := flagx.Suggest(name, known); len(s) > 0 {
			msg += fmt.Sprintf(" (did you mean --%s?)", s[0])
		}
	}
	return fmt.Errorf("%s: brench reads the request options of curl (-X, -H, -d, --json, -F, -u, -A, -b, -e, -G, -I, --url, --variable, --expand-*, -K) and ignores output and transport ones; remove it and try again", msg)
}

// IsCurlWord reports whether s is the curl program itself ("curl",
// "curl.exe", "/usr/bin/curl"), so a pasted command can start with it.
func IsCurlWord(s string) bool {
	b := strings.ToLower(path.Base(strings.ReplaceAll(s, `\`, "/")))
	return b == "curl" || b == "curl.exe"
}

// readCurlConfig reads a -K/--config file into arguments. Nested -K lines
// are followed up to 4 deep.
func readCurlConfig(file string, readFile func(string) ([]byte, error), depth *int) ([]string, error) {
	if file == "-" {
		return nil, fmt.Errorf("-K - (config from stdin) is not supported: save it to a file")
	}
	*depth++
	if *depth > 4 {
		return nil, fmt.Errorf("-K %s: config files nest more than 4 deep", file)
	}
	b, err := readFile(file)
	if err != nil {
		return nil, fmt.Errorf("-K %s: %v", file, err)
	}
	args, err := parseCurlConfig(string(b))
	if err != nil {
		return nil, fmt.Errorf("-K %s: %v", file, err)
	}
	return args, nil
}
