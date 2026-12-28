package importer

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
)

// MaxGlobURLs is the most URLs a globbed curl URL may expand to: each one
// becomes a weighted scenario step, and a scenario holds at most MaxSteps.
const MaxGlobURLs = MaxSteps

// formPart is one -F/--form field.
type formPart struct {
	name, value     string
	filename, ctype string
	isFile          bool
}

// parseForm reads a -F value: name=value, name=@file, name=<file, with
// ;type=, ;filename= and ;headers= ignored with a note. literal is
// --form-string (no @ or < and no ;type parsing).
func parseForm(v string, literal bool, readFile func(string) ([]byte, error), note func(string)) (formPart, error) {
	name, rest, ok := strings.Cut(v, "=")
	if !ok || name == "" {
		return formPart{}, fmt.Errorf("-F %q: want name=value, name=@file or name=<file", v)
	}
	p := formPart{name: name}
	if literal {
		p.value = rest
		return p, nil
	}
	// Split off ;type= / ;filename= options. A quoted value keeps its semicolons.
	// A file name after @ or < may be quoted, as curl reads it:
	// name=@"a;b.txt";type=x, with \" and \\ inside.
	val, opts := rest, ""
	prefix := ""
	if len(rest) > 1 && (rest[0] == '@' || rest[0] == '<') && rest[1] == '"' {
		prefix, rest = rest[:1], rest[1:]
	}
	if q, after, ok := cutQuoted(rest); ok {
		val, opts = prefix+q, after
	} else if i := strings.Index(rest, ";"); i >= 0 {
		val, opts = prefix+rest[:i], rest[i:]
	} else {
		val = prefix + rest
	}
	lastType := false
	for _, o := range splitFormOpts(opts) {
		o = strings.TrimSpace(o)
		if o == "" {
			continue
		}
		k, ov, _ := strings.Cut(o, "=")
		switch strings.ToLower(k) {
		case "type":
			p.ctype, lastType = ov, true
			continue
		case "filename":
			if q, _, ok := cutQuoted(ov); ok {
				ov = q
			}
			p.filename = ov
		case "headers", "encoder":
			note(fmt.Sprintf("-F ;%s= ignored", strings.ToLower(k)))
		default:
			if lastType {
				// curl reads type=text/plain;charset=utf-8 as one type.
				p.ctype += ";" + o
				continue
			}
			return formPart{}, fmt.Errorf("-F %q: unknown option ;%s (curl knows type, filename, headers, encoder)", v, k)
		}
		lastType = false
	}
	switch {
	case strings.HasPrefix(val, "@"):
		file := val[1:]
		if file == "-" {
			return formPart{}, fmt.Errorf("-F %s=@- (read from stdin) is not supported: save it to a file and use @file", name)
		}
		b, err := readFile(file)
		if err != nil {
			return formPart{}, fmt.Errorf("-F %s=@%s: %v", name, file, err)
		}
		p.value, p.isFile = string(b), true
		if p.filename == "" {
			p.filename = filepath.Base(file)
		}
		if p.ctype == "" {
			p.ctype = guessType(file)
		}
	case strings.HasPrefix(val, "<"):
		b, err := readFile(val[1:])
		if err != nil {
			return formPart{}, fmt.Errorf("-F %s=<%s: %v", name, val[1:], err)
		}
		p.value = string(b)
	default:
		p.value = val
	}
	return p, nil
}

// splitFormOpts splits ;a=b;c="d;e" at the semicolons outside quotes.
func splitFormOpts(s string) []string {
	var out []string
	start, quoted := 0, false
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			if quoted {
				i++
			}
		case '"':
			quoted = !quoted
		case ';':
			if !quoted {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return append(out, s[start:])
}

// cutQuoted reads a double-quoted word at the start of s, with \" and \\
// escapes, and returns it and what follows the closing quote.
func cutQuoted(s string) (word, after string, ok bool) {
	if !strings.HasPrefix(s, `"`) {
		return "", "", false
	}
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\\'):
			b.WriteByte(s[i+1])
			i++
		case c == '"':
			return b.String(), s[i+1:], true
		default:
			b.WriteByte(c)
		}
	}
	return "", "", false
}

// guessType is curl's small extension table for file uploads.
func guessType(file string) string {
	switch strings.ToLower(filepath.Ext(file)) {
	case ".gif":
		return "image/gif"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".svg":
		return "image/svg+xml"
	case ".txt":
		return "text/plain"
	case ".htm", ".html":
		return "text/html"
	case ".json":
		return "application/json"
	case ".xml":
		return "application/xml"
	case ".pdf":
		return "application/pdf"
	}
	return "application/octet-stream"
}

// Multipart renders parts as a multipart/form-data body. The boundary is
// derived from the content, so the same command gives the same config, and
// it is checked not to occur in any part.
func multipartBody(parts []formPart) (body, boundary string) {
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00", p.name, p.filename, p.ctype, p.value)
	}
	sum := hex.EncodeToString(h.Sum(nil))
	for i := 0; ; i++ {
		boundary = "------------------------brench" + sum[i%40:i%40+24]
		clash := false
		for _, p := range parts {
			if strings.Contains(p.value, boundary) {
				clash = true
				break
			}
		}
		if !clash {
			break
		}
		next := sha256.Sum256([]byte(sum))
		sum = hex.EncodeToString(next[:])
	}
	var b strings.Builder
	for _, p := range parts {
		b.WriteString("--" + boundary + "\r\n")
		b.WriteString(`Content-Disposition: form-data; name="` + quoteMIME(p.name) + `"`)
		if p.isFile || p.filename != "" {
			b.WriteString(`; filename="` + quoteMIME(p.filename) + `"`)
		}
		b.WriteString("\r\n")
		if p.ctype != "" {
			b.WriteString("Content-Type: " + p.ctype + "\r\n")
		}
		b.WriteString("\r\n" + p.value + "\r\n")
	}
	b.WriteString("--" + boundary + "--\r\n")
	return b.String(), boundary
}

// multipartBodyParts is multipartBody for bodies whose text values hold
// {{variables}}: the part headers and file contents are literal pieces,
// the text values are filled in per request. The boundary is derived from
// the parts as written.
func multipartBodyParts(parts []formPart) ([]bodyPart, string) {
	_, boundary := multipartBody(parts)
	var out []bodyPart
	add := func(text string, literal bool) {
		if n := len(out); n > 0 && out[n-1].Literal == literal {
			out[n-1].Text += text
			return
		}
		out = append(out, bodyPart{Text: text, Literal: literal})
	}
	for _, p := range parts {
		var h strings.Builder
		h.WriteString("--" + boundary + "\r\n")
		h.WriteString(`Content-Disposition: form-data; name="` + quoteMIME(p.name) + `"`)
		if p.isFile || p.filename != "" {
			h.WriteString(`; filename="` + quoteMIME(p.filename) + `"`)
		}
		h.WriteString("\r\n")
		if p.ctype != "" {
			h.WriteString("Content-Type: " + p.ctype + "\r\n")
		}
		h.WriteString("\r\n")
		add(h.String(), true)
		add(p.value, p.isFile)
		add("\r\n", true)
	}
	add("--"+boundary+"--\r\n", true)
	return out, boundary
}

func quoteMIME(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\r", "%0D", "\n", "%0A").Replace(s)
}

// expandGlob expands curl URL globbing: [1-10], [01-10], [a-z], [1-10:2]
// and {a,b,c}. It returns the URLs in curl's order (the rightmost pattern
// varies fastest). \[ \] \{ \} are literal.
func expandGlob(u string, limit int) ([]string, error) {
	type seg struct{ alts []string }
	var segs []seg
	lit := strings.Builder{}
	flush := func() {
		segs = append(segs, seg{[]string{lit.String()}})
		lit.Reset()
	}
	globs := 0
	for i := 0; i < len(u); i++ {
		c := u[i]
		switch c {
		case '\\':
			if i+1 < len(u) && strings.IndexByte("[]{}", u[i+1]) >= 0 {
				lit.WriteByte(u[i+1])
				i++
				continue
			}
			lit.WriteByte(c)
		case '{':
			end := strings.IndexByte(u[i:], '}')
			if end < 0 {
				return nil, fmt.Errorf("URL %q: unmatched { in a glob pattern (use -g/--globoff to send braces as written)", u)
			}
			flush()
			alts := strings.Split(u[i+1:i+end], ",")
			segs = append(segs, seg{alts})
			globs++
			i += end
		case '[':
			end := strings.IndexByte(u[i:], ']')
			if end < 0 {
				return nil, fmt.Errorf("URL %q: unmatched [ in a glob pattern (use -g/--globoff to send brackets as written)", u)
			}
			inner := u[i+1 : i+end]
			alts, err := globRange(inner)
			if err != nil {
				if strings.Contains(inner, ":") && !strings.Contains(inner, "-") {
					// An IPv6 host such as [::1]: send as written.
					lit.WriteString(u[i : i+end+1])
					i += end
					continue
				}
				return nil, fmt.Errorf("URL %q: [%s]: %v (use -g/--globoff to send brackets as written)", u, inner, err)
			}
			flush()
			segs = append(segs, seg{alts})
			globs++
			i += end
		default:
			lit.WriteByte(c)
		}
	}
	flush()
	if globs == 0 {
		return []string{segs[0].alts[0]}, nil
	}
	total := 1
	for _, s := range segs {
		total *= len(s.alts)
		if total > limit {
			return nil, fmt.Errorf("URL %q expands to more than %d URLs: brench turns each into a scenario step and keeps at most %d; narrow the range", u, limit, limit)
		}
	}
	out := []string{""}
	for _, s := range segs {
		next := make([]string, 0, len(out)*len(s.alts))
		for _, prefix := range out {
			for _, a := range s.alts {
				next = append(next, prefix+a)
			}
		}
		out = next
	}
	return out, nil
}

// globRange expands "1-10", "001-100", "a-z" and "1-10:2".
func globRange(s string) ([]string, error) {
	step := 1
	if r, st, ok := strings.Cut(s, ":"); ok {
		n, err := strconv.Atoi(st)
		if err != nil || n < 1 {
			return nil, fmt.Errorf("bad step %q", st)
		}
		s, step = r, n
	}
	lo, hi, ok := strings.Cut(s, "-")
	if !ok || lo == "" || hi == "" {
		return nil, fmt.Errorf("want a range such as [1-10] or [a-z]")
	}
	var out []string
	if len(lo) == 1 && len(hi) == 1 && !isDigit(lo[0]) && !isDigit(hi[0]) {
		if lo[0] > hi[0] {
			return nil, fmt.Errorf("the range goes backwards")
		}
		for c := int(lo[0]); c <= int(hi[0]); c += step {
			out = append(out, string(rune(c)))
			if len(out) > 1<<16 {
				break
			}
		}
		return out, nil
	}
	a, err1 := strconv.Atoi(lo)
	b, err2 := strconv.Atoi(hi)
	if err1 != nil || err2 != nil || a < 0 {
		return nil, fmt.Errorf("want a range such as [1-10] or [a-z]")
	}
	if a > b {
		return nil, fmt.Errorf("the range goes backwards")
	}
	if (b-a)/step > 1<<16 {
		return nil, fmt.Errorf("the range is too large")
	}
	width := 0
	if len(lo) > 1 && lo[0] == '0' {
		width = len(lo)
	}
	for n := a; n <= b; n += step {
		out = append(out, fmt.Sprintf("%0*d", width, n))
	}
	return out, nil
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// setVariable handles --variable: name=content, name@file, %NAME (from the
// environment), %NAME=default, %NAME@file default.
func setVariable(vars map[string]string, v string, readFile func(string) ([]byte, error), getenv func(string) (string, bool)) error {
	fromEnv := strings.HasPrefix(v, "%")
	if fromEnv {
		v = v[1:]
	}
	i := strings.IndexAny(v, "=@")
	name, op, rest := v, byte(0), ""
	if i >= 0 {
		name, op, rest = v[:i], v[i], v[i+1:]
	}
	if name == "" || strings.Trim(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_") != "" {
		return fmt.Errorf("--variable %q: the name may hold letters, digits and _ only", v)
	}
	if fromEnv {
		if val, ok := getenv(name); ok {
			vars[name] = val
			return nil
		}
		if op == 0 {
			return fmt.Errorf("--variable %%%s: the environment variable %s is not set", name, name)
		}
	}
	switch op {
	case '=':
		vars[name] = rest
	case '@':
		if rest == "-" {
			return fmt.Errorf("--variable %s@- (read from stdin) is not supported: use @file", name)
		}
		b, err := readFile(rest)
		if err != nil {
			return fmt.Errorf("--variable %s@%s: %v", name, rest, err)
		}
		vars[name] = string(b)
	default:
		vars[name] = ""
	}
	return nil
}

// expandVars fills {{name}} and {{name:fn:fn}} (trim, json, url, b64,
// 64dec) as curl 8.3+ does for --expand-* options. \{{ is a literal {{.
func expandVars(s string, vars map[string]string, note func(string)) (string, error) {
	var b strings.Builder
	for {
		i := strings.Index(s, "{{")
		if i < 0 {
			b.WriteString(s)
			return b.String(), nil
		}
		if i > 0 && s[i-1] == '\\' {
			b.WriteString(s[:i-1] + "{{")
			s = s[i+2:]
			continue
		}
		end := strings.Index(s[i:], "}}")
		if end < 0 {
			b.WriteString(s)
			return b.String(), nil
		}
		b.WriteString(s[:i])
		expr := s[i+2 : i+end]
		s = s[i+end+2:]
		parts := strings.Split(expr, ":")
		name := parts[0]
		val, ok := vars[name]
		if !ok {
			note(fmt.Sprintf("{{%s}} is not set by --variable: it expands to nothing, as in curl", name))
		}
		for _, fn := range parts[1:] {
			switch fn {
			case "trim":
				val = strings.TrimSpace(val)
			case "json":
				q, _ := json.Marshal(val)
				val = string(q[1 : len(q)-1])
			case "url":
				val = url.QueryEscape(val)
				val = strings.ReplaceAll(val, "+", "%20")
			case "b64":
				val = base64.StdEncoding.EncodeToString([]byte(val))
			case "64dec":
				d, err := base64.StdEncoding.DecodeString(val)
				if err != nil {
					return "", fmt.Errorf("{{%s}}: :64dec on a value that is not base64", expr)
				}
				val = string(d)
			default:
				return "", fmt.Errorf("{{%s}}: unknown function %q (curl knows trim, json, url, b64, 64dec)", expr, fn)
			}
		}
		b.WriteString(val)
	}
}

// parseCurlConfig reads a curl config file (-K/--config) into arguments:
// one option per line as "name value", "name = value" or "name: value",
// with or without leading dashes; # starts a comment; values may be
// double-quoted with \\ \" \t \n \r \v escapes.
func parseCurlConfig(text string) ([]string, error) {
	var out []string
	for n, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		i := strings.IndexAny(line, " \t=:")
		name, rest := line, ""
		if i >= 0 {
			name, rest = line[:i], strings.TrimLeft(line[i:], " \t")
			if rest != "" && (rest[0] == '=' || rest[0] == ':') {
				rest = strings.TrimLeft(rest[1:], " \t")
			}
		}
		opt := name
		switch {
		case strings.HasPrefix(name, "--"):
		case strings.HasPrefix(name, "-"):
			if len(name) > 2 {
				if _, takesValue := curlValueOpts[name[1:2]]; takesValue { // -XPOST
					rest, opt = name[2:], name[:2]
				} else { // -sS
					out = append(out, name)
					continue
				}
			}
		default:
			opt = "--" + name
		}
		long := strings.TrimLeft(opt, "-")
		isBool := curlLongBool[long] || (len(long) == 1 && curlBoolShort[long] != "")
		if strings.HasPrefix(long, "no-") && curlLongBool[long[3:]] {
			isBool = true
		}
		if isBool {
			out = append(out, opt)
			continue
		}
		if rest == "" {
			return nil, fmt.Errorf("line %d: %s needs a value", n+1, name)
		}
		var val string
		if rest[0] == '"' {
			var b strings.Builder
			closed := false
			for j := 1; j < len(rest); j++ {
				c := rest[j]
				if c == '\\' && j+1 < len(rest) {
					j++
					switch rest[j] {
					case 't':
						b.WriteByte('\t')
					case 'n':
						b.WriteByte('\n')
					case 'r':
						b.WriteByte('\r')
					case 'v':
						b.WriteByte('\v')
					default:
						b.WriteByte(rest[j])
					}
					continue
				}
				if c == '"' {
					closed = true
					break
				}
				b.WriteByte(c)
			}
			if !closed {
				return nil, fmt.Errorf("line %d: unterminated quoted value", n+1)
			}
			val = b.String()
		} else {
			val = rest
			if k := strings.IndexAny(val, " \t"); k >= 0 {
				val = val[:k]
			}
		}
		out = append(out, opt, val)
	}
	return out, nil
}
