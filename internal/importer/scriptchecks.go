package importer

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/samanx10/brench/internal/models"
)

// Test-script assertions that map onto brench checks. Postman's chai style
// (pm.expect(X).to.eql(Y), pm.response.to.have.header("X")), its legacy
// tests["..."] = ... lines, JetBrains' client.assert(X === Y) and Bruno's
// expect(res...) all read the same few subjects: the status, the body or a
// JSON path in it, a header, the response time.

// scriptSubject is what an assertion looks at.
type scriptSubject struct {
	kind   string // status, json, body, header, time
	path   string // json: the extract path ("" is the whole body)
	header string
}

var (
	// header reads: pm.response.headers.get("X"), response.headers.valueOf("X"),
	// res.getHeader("x"), res.headers["x"], res.headers.x, postman.getResponseHeader("X")
	subjHeaderRe = regexp.MustCompile(`^(?:pm\.response\.headers\.get|response\.headers\.valueOf|res\.getHeader|postman\.getResponseHeader)\(\s*["'\x60]([^"'\x60]+)["'\x60]\s*\)$|^res\.headers(?:\[\s*["']([^"']+)["']\s*\]|\.([\w-]+))$`)
)

// subject reads the expression an assertion is about. roots are the names
// that mean the parsed JSON body.
func subject(expr string, roots map[string]bool) (scriptSubject, bool) {
	e := strings.TrimSpace(expr)
	switch e {
	case "pm.response.code", "responseCode.code", "response.status", "res.status", "res.getStatus()", "pm.response.status":
		if e == "pm.response.status" {
			return scriptSubject{}, false // the reason text ("OK"), not the code
		}
		return scriptSubject{kind: "status"}, true
	case "pm.response.text()", "responseBody", "response.body", "res.body", "res.getBody()":
		if roots[e] {
			break // a JSON body root: handled below
		}
		return scriptSubject{kind: "body"}, true
	case "pm.response.responseTime", "responseTime", "res.getResponseTime()", "res.responseTime":
		return scriptSubject{kind: "time"}, true
	}
	if m := subjHeaderRe.FindStringSubmatch(e); m != nil {
		return scriptSubject{kind: "header", header: m[1] + m[2] + m[3]}, true
	}
	// The longest root first: jsonData.items vs jsonData.
	best := ""
	for r := range roots {
		if strings.HasPrefix(e, r) && len(r) > len(best) {
			rest := e[len(r):]
			if rest == "" || rest[0] == '.' || rest[0] == '[' {
				best = r
			}
		}
	}
	if best == "" {
		return scriptSubject{}, false
	}
	rest := e[len(best):]
	if rest == "" {
		return scriptSubject{kind: "json"}, true
	}
	spec := jsonPathSpec(rest)
	if spec == "" || strings.ContainsAny(spec, "()") || spec == "length" || strings.HasSuffix(spec, ".length") {
		// .length is an array's or a string's length in JavaScript, not a key
		return scriptSubject{}, false
	}
	return scriptSubject{kind: "json", path: spec}, true
}

// jsLiteral reads a JavaScript literal: a quoted string, a number, true,
// false. ok false for anything else (variables, objects, null).
func jsLiteral(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'' || s[0] == '`') && s[len(s)-1] == s[0] {
		in := s[1 : len(s)-1]
		if s[0] == '`' && strings.Contains(in, "${") {
			return "", false
		}
		if s[0] == '"' {
			var out string
			if json.Unmarshal([]byte(s), &out) == nil {
				return out, true
			}
			return "", false
		}
		if strings.Contains(in, `\`) {
			return "", false
		}
		return in, true
	}
	if s == "true" || s == "false" {
		return s, true
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return strconv.FormatFloat(f, 'f', -1, 64), true
	}
	return "", false
}

// safeCheckText: a value written into a check must not read as a template
// or a placeholder.
func safeCheckText(s string) bool {
	return s != "" && !strings.Contains(s, "{{") && !strings.Contains(s, "${")
}

// buildCheck makes the check for subject op value. op is one of eq, ne,
// contains, notContains, matches, exists, absent, gt, gte, lt, lte, oneOf.
func buildCheck(sub scriptSubject, op, val string) (models.Check, bool) {
	var c models.Check
	num := func() (*float64, bool) {
		f, err := strconv.ParseFloat(val, 64)
		if err != nil {
			return nil, false
		}
		return &f, true
	}
	t := true
	f := false
	switch sub.kind {
	case "status":
		switch op {
		case "eq":
			if _, err := strconv.Atoi(val); err != nil {
				return c, false
			}
			c.Status = models.Text(val)
		case "oneOf":
			c.Status = models.Text(val)
		default:
			return c, false
		}
		return c, true
	case "time":
		n, ok := num()
		if !ok || *n <= 0 {
			return c, false
		}
		switch op {
		case "lt", "lte":
			c.MaxMs = *n // brench's latency check is "at most"
			return c, true
		}
		return c, false
	case "body":
		if !safeCheckText(val) {
			return c, false
		}
		switch op {
		case "contains":
			c.Contains = val
		case "notContains":
			c.NotContains = val
		case "matches":
			c.Matches = val
		default:
			return c, false
		}
		return c, true
	case "header":
		c.Header = sub.header
		switch op {
		case "exists":
			return c, true
		case "absent":
			c.Exists = &f
			return c, true
		}
		if !safeCheckText(val) {
			return c, false
		}
		switch op {
		case "eq":
			eq := models.Text(val)
			c.Equals = &eq
		case "contains":
			c.Contains = val
		case "matches":
			c.Matches = val
		default:
			return c, false
		}
		return c, true
	case "json":
		if sub.path == "" {
			return c, false // the whole body: brench checks paths
		}
		c.JSON = sub.path
		switch op {
		case "exists":
			c.Exists = &t
			return c, true
		case "absent":
			c.Exists = &f
			return c, true
		case "gt", "gte", "lt", "lte":
			n, ok := num()
			if !ok {
				return c, false
			}
			switch op {
			case "gt":
				c.GT = n
			case "gte":
				c.GTE = n
			case "lt":
				c.LT = n
			case "lte":
				c.LTE = n
			}
			return c, true
		}
		if !safeCheckText(val) {
			return c, false
		}
		switch op {
		case "eq":
			eq := models.Text(val)
			c.Equals = &eq
		case "contains":
			c.Contains = val
		case "matches":
			c.Matches = val
		default:
			return c, false
		}
		return c, true
	}
	return c, false
}

// chaiWords are chai's chain words that change nothing.
var chaiWords = map[string]bool{"to": true, "be": true, "been": true, "is": true, "that": true, "which": true, "and": true, "has": true, "have": true, "with": true, "at": true, "of": true, "same": true, "does": true, "still": true, "deep": true, "an": false, "a": false}

// chaiOp reads the chain after expect(X): ".to.eql(5)", ".to.not.exist",
// ".to.be.above(3)" -> op, its argument, ok.
func chaiOp(chain string) (op, arg string, ok bool) {
	chain = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(chain), ";"))
	neg := false
	for chain != "" {
		if chain[0] != '.' {
			return "", "", false
		}
		chain = chain[1:]
		i := strings.IndexAny(chain, ".(")
		word := chain
		if i >= 0 {
			word = chain[:i]
		}
		rest := chain[len(word):]
		if word == "not" {
			neg = true
			chain = rest
			continue
		}
		if chaiWords[word] {
			chain = rest
			continue
		}
		// The assertion word, with or without (arg).
		if strings.HasPrefix(rest, "(") {
			end := matchParen(rest, 0)
			if end < 0 || strings.TrimSpace(rest[end+1:]) != "" {
				return "", "", false
			}
			arg = rest[1:end]
		} else if rest != "" {
			return "", "", false
		}
		switch word {
		case "eql", "equal", "equals", "eq":
			op = "eq"
		case "include", "includes", "contain", "contains", "string":
			op = "contains"
		case "match", "matches":
			op = "matches"
		case "exist", "exists", "ok":
			op = "exists"
		case "undefined":
			op = "absent"
		case "above", "gt", "greaterThan":
			op = "gt"
		case "least", "gte":
			op = "gte"
		case "below", "lt", "lessThan":
			op = "lt"
		case "most", "lte":
			op = "lte"
		case "oneOf":
			op = "oneOf"
		case "property":
			op = "property"
		default:
			return "", "", false
		}
		if neg {
			switch op {
			case "contains":
				op = "notContains"
			case "exists":
				op = "absent"
			case "absent":
				op = "exists"
			default:
				return "", "", false
			}
		}
		return op, arg, true
	}
	return "", "", false
}

// matchParen returns the index of the ) that closes s[open], or -1. Quoted
// text is skipped.
func matchParen(s string, open int) int {
	depth := 0
	var quote byte
	for i := open; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			switch c {
			case '\\':
				i++
			case quote:
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'', '`':
			quote = c
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// regexLiteral reads /re/ (no flags) as a Go regular expression.
func regexLiteral(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if len(s) < 2 || s[0] != '/' || s[len(s)-1] != '/' {
		return "", false
	}
	re := s[1 : len(s)-1]
	if _, err := regexp.Compile(re); err != nil {
		return "", false
	}
	return re, true
}

var (
	expectRe      = regexp.MustCompile(`^(?:pm\.)?expect\(`)
	pmResponseRe  = regexp.MustCompile(`^pm\.response((?:\.(?:to|be|have|not|and))+)\.(\w+)(?:\((.*)\))?;?$`)
	clientAssert  = regexp.MustCompile(`^client\.assert\((.*)\);?$`)
	legacyTestsRe = regexp.MustCompile(`^tests\[\s*["'\x60]([^"'\x60]*)["'\x60]\s*\]\s*=\s*(.*?);?$`)
	compareRe     = regexp.MustCompile(`^(.+?)\s*(===|!==|==|!=|>=|<=|>|<)\s*(.+)$`)
	hasRe         = regexp.MustCompile(`^(responseBody|pm\.response\.text\(\))\.(?:has|includes|indexOf)\(\s*(["'][^"']*["'])\s*\)(\s*(?:>=\s*0|!==?\s*-1|>\s*-1))?$`)
	pmStatusWords = map[string]string{
		"ok": "200", "success": "2xx", "info": "1xx", "redirection": "3xx", "clientError": "4xx", "serverError": "5xx",
		"accepted": "202", "badRequest": "400", "unauthorized": "401", "forbidden": "403", "notFound": "404", "rateLimited": "429", "created": "201",
	}
)

// scriptCheck reads one script statement as a check. name labels it when
// it sits inside a pm.test / client.test block.
func scriptCheck(t string, roots map[string]bool) (models.Check, bool) {
	t = strings.TrimSpace(t)
	t = strings.TrimSuffix(strings.TrimSpace(strings.TrimSuffix(t, ";")), ";")
	// pm.expect(X).to....
	if loc := expectRe.FindStringIndex(t); loc != nil {
		open := loc[1] - 1
		end := matchParen(t, open)
		if end < 0 {
			return models.Check{}, false
		}
		sub, ok := subject(t[open+1:end], roots)
		if !ok {
			return models.Check{}, false
		}
		op, arg, ok := chaiOp(t[end+1:])
		if !ok {
			return models.Check{}, false
		}
		return assertion(sub, op, arg)
	}
	// pm.response.to.have.header("X"[, "v"]), pm.response.to.be.ok, ...
	if m := pmResponseRe.FindStringSubmatch(t); m != nil {
		neg := strings.Contains(m[1], ".not")
		word, args := m[2], splitArgs(m[3])
		switch {
		case word == "header" && len(args) >= 1:
			name, ok := jsLiteral(args[0])
			if !ok {
				break
			}
			sub := scriptSubject{kind: "header", header: name}
			if len(args) == 1 {
				if neg {
					return buildCheck(sub, "absent", "")
				}
				return buildCheck(sub, "exists", "")
			}
			if v, ok := jsLiteral(args[1]); ok && !neg && len(args) == 2 {
				return buildCheck(sub, "eq", v)
			}
		case word == "jsonBody" && len(args) >= 1 && len(args) <= 2:
			p, ok := jsLiteral(args[0])
			spec := jsonPathSpec(p)
			if !ok || spec == "" {
				break
			}
			sub := scriptSubject{kind: "json", path: spec}
			if len(args) == 1 {
				if neg {
					return buildCheck(sub, "absent", "")
				}
				return buildCheck(sub, "exists", "")
			}
			if v, ok := jsLiteral(args[1]); ok && !neg {
				return buildCheck(sub, "eq", v)
			}
		case word == "json" && len(args) == 0 && !neg:
			return buildCheck(scriptSubject{kind: "header", header: "Content-Type"}, "contains", "json")
		case len(args) == 0 && !neg && pmStatusWords[word] != "" && m[3] == "":
			return models.Check{Status: models.Text(pmStatusWords[word])}, true
		}
		return models.Check{}, false
	}
	// client.assert(response.body.x === 1, "message") (JetBrains).
	if m := clientAssert.FindStringSubmatch(t); m != nil {
		args := splitArgs(m[1])
		if len(args) == 0 {
			return models.Check{}, false
		}
		return comparison(args[0], roots)
	}
	// tests["Status code is 200"] = responseCode.code === 200; (Postman's old API)
	if m := legacyTestsRe.FindStringSubmatch(t); m != nil {
		c, ok := comparison(m[2], roots)
		c.Name = strings.TrimSpace(m[1])
		return c, ok
	}
	return models.Check{}, false
}

// comparison reads `A op B` (or responseBody.has("x")) as a check.
func comparison(expr string, roots map[string]bool) (models.Check, bool) {
	expr = strings.TrimSpace(expr)
	if m := hasRe.FindStringSubmatch(expr); m != nil {
		v, ok := jsLiteral(m[2])
		if !ok {
			return models.Check{}, false
		}
		if strings.Contains(expr, ".indexOf(") && m[3] == "" {
			return models.Check{}, false // indexOf alone is a number, not a test
		}
		return buildCheck(scriptSubject{kind: "body"}, "contains", v)
	}
	m := compareRe.FindStringSubmatch(expr)
	if m == nil {
		return models.Check{}, false
	}
	sub, ok := subject(m[1], roots)
	if !ok {
		return models.Check{}, false
	}
	v, ok := jsLiteral(m[3])
	if !ok {
		return models.Check{}, false
	}
	op := map[string]string{"===": "eq", "==": "eq", ">": "gt", ">=": "gte", "<": "lt", "<=": "lte"}[m[2]]
	if op == "" {
		return models.Check{}, false // != has no check
	}
	return buildCheck(sub, op, v)
}

// assertion builds the check for expect(sub).op(arg).
func assertion(sub scriptSubject, op, arg string) (models.Check, bool) {
	switch op {
	case "exists", "absent":
		if arg != "" {
			return models.Check{}, false
		}
		return buildCheck(sub, op, "")
	case "property":
		args := splitArgs(arg)
		if sub.kind != "json" || len(args) == 0 || len(args) > 2 {
			return models.Check{}, false
		}
		p, ok := jsLiteral(args[0])
		if !ok || p == "" || strings.ContainsAny(p, ".[]") {
			return models.Check{}, false
		}
		path := p
		if sub.path != "" {
			path = sub.path + "." + p
		}
		inner := scriptSubject{kind: "json", path: path}
		if len(args) == 1 {
			return buildCheck(inner, "exists", "")
		}
		v, ok := jsLiteral(args[1])
		if !ok {
			return models.Check{}, false
		}
		return buildCheck(inner, "eq", v)
	case "oneOf":
		a := strings.TrimSpace(arg)
		if !strings.HasPrefix(a, "[") || !strings.HasSuffix(a, "]") || sub.kind != "status" {
			return models.Check{}, false
		}
		var codes []string
		for _, x := range splitArgs(a[1 : len(a)-1]) {
			v, ok := jsLiteral(x)
			if _, err := strconv.Atoi(v); !ok || err != nil {
				return models.Check{}, false
			}
			codes = append(codes, v)
		}
		if len(codes) == 0 {
			return models.Check{}, false
		}
		return buildCheck(sub, "oneOf", strings.Join(codes, ","))
	case "matches":
		re, ok := regexLiteral(arg)
		if !ok {
			return models.Check{}, false
		}
		return buildCheck(sub, op, re)
	}
	v, ok := jsLiteral(arg)
	if !ok {
		return models.Check{}, false
	}
	return buildCheck(sub, op, v)
}

// splitArgs splits a call's arguments at top-level commas.
func splitArgs(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	var out []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			switch c {
			case '\\':
				i++
			case quote:
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'', '`':
			quote = c
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	return append(out, strings.TrimSpace(s[start:]))
}
