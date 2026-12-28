package loadtest

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/samanx10/brench/internal/models"
)

// RedactProtocol hides WebSocket messages and gRPC request data the way
// bodies are hidden (size only), and keeps only the file name of a protoset
// and of .proto files, and drops import paths and inline descriptor sets
// (a full path can name the user). gRPC metadata is in Headers. Values that
// are already redacted are left as they are. Test data keeps only its file
// name, row count and column names (RedactData).
func RedactProtocol(c models.TestConfig) models.TestConfig {
	c = RedactData(c)
	if c.WebSocket != nil {
		ws := *c.WebSocket
		ws.Message = redactSize(ws.Message)
		ws.Expect = redactSize(ws.Expect)
		c.WebSocket = &ws
	}
	if c.GRPC != nil {
		g := *c.GRPC
		g.Data = redactSize(g.Data)
		if g.Protoset != "" {
			g.Protoset = fileName(g.Protoset)
		}
		if len(g.ProtoFiles) > 0 {
			files := make([]string, len(g.ProtoFiles))
			for i, f := range g.ProtoFiles {
				files[i] = fileName(f)
			}
			g.ProtoFiles = files
		}
		g.ImportPaths = nil   // directories can name the user
		g.DescriptorSet = nil // compiled descriptors: large, and not a setting
		c.GRPC = &g
	}
	return c
}

// fileName keeps the last element of a path, for either separator on any OS.
func fileName(p string) string { return p[strings.LastIndexAny(p, `/\`)+1:] }

func redactSize(s string) string {
	if s == "" || (strings.HasPrefix(s, "[redacted: ") && strings.HasSuffix(s, " bytes]")) {
		return s
	}
	return fmt.Sprintf("[redacted: %d bytes]", len(s))
}

// RedactCredentials hides what can be a credential in a config that is
// stored or served (brench serve history, its API and WebSocket frames):
// secret-looking header values (also in scenario steps), the userinfo of a
// URL and secret-looking query values. Bodies are left as sent.
func RedactCredentials(c models.TestConfig) models.TestConfig {
	c = RedactData(c)
	c.Headers = redactHeaderMap(c.Headers)
	c.URL = RedactURL(c.URL)
	if c.Scenario != nil {
		sc := *c.Scenario
		sc.Steps = make([]models.Step, len(c.Scenario.Steps))
		for i, st := range c.Scenario.Steps {
			st.Headers = redactHeaderMap(st.Headers)
			st.URL = RedactURL(st.URL)
			sc.Steps[i] = st
		}
		c.Scenario = &sc
	}
	return RedactClientOptions(c)
}

// SensitiveHeader reports whether a header's value is a credential.
func SensitiveHeader(name string) bool {
	n := strings.ToLower(name)
	switch n {
	case "authorization", "proxy-authorization", "cookie", "set-cookie":
		return true
	}
	for _, part := range []string{"token", "secret", "key", "auth", "session", "password", "signature", "csrf", "xsrf"} {
		if strings.Contains(n, part) {
			return true
		}
	}
	return false
}

func redactHeaderMap(h map[string]string) map[string]string {
	if len(h) == 0 {
		return h
	}
	out := make(map[string]string, len(h))
	for k, v := range h {
		if SensitiveHeader(k) && v != "" && !strings.HasPrefix(v, "[redacted") {
			v = "[redacted]"
		}
		out[k] = v
	}
	return out
}

// sensitiveQuery reports whether a query parameter name holds a credential
// (strict, so ordinary names such as "author" or "keyword" stay).
func sensitiveQuery(name string) bool {
	n := strings.ToLower(name)
	switch n {
	case "key", "sig", "pwd", "pass", "auth", "code":
		return true
	}
	for _, s := range []string{"token", "secret", "password", "passwd", "apikey", "api_key", "api-key", "signature", "credential", "session",
		"privatekey", "private_key", "private-key", "accesskey", "access_key", "access-key"} {
		if strings.Contains(n, s) {
			return true
		}
	}
	return false
}

// statusLikeCode reports whether name=val is a "code" parameter holding a
// short number (?code=503 on a status endpoint): kept, because it is the
// meaning of the URL. An OAuth code or a one-time code is longer than three
// digits or not a number, and stays redacted.
func statusLikeCode(name, val string) bool {
	if !strings.EqualFold(name, "code") || len(val) == 0 || len(val) > 3 {
		return false
	}
	for _, c := range val {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// RedactTarget is RedactURL for a target as typed, which may lack a scheme
// (api.example.com/x, a gRPC host:port): a user:password@ before the first
// / ? or # is replaced too. For quoting a target in an error message.
func RedactTarget(raw string) string {
	if strings.Contains(raw, "://") {
		return RedactURL(raw)
	}
	end := strings.IndexAny(raw, "/?#")
	if end < 0 {
		end = len(raw)
	}
	if at := strings.LastIndex(raw[:end], "@"); at >= 0 {
		raw = "redacted" + raw[at:]
	}
	return RedactURL(raw)
}

// RedactURL replaces the userinfo of raw (user:pass@) and the values of
// secret-looking query parameters with "redacted". The rest of the URL,
// templates included, is kept byte for byte.
func RedactURL(raw string) string {
	s := raw
	if i := strings.Index(s, "://"); i >= 0 {
		rest := s[i+3:]
		end := strings.IndexAny(rest, "/?#")
		if end < 0 {
			end = len(rest)
		}
		if at := strings.LastIndex(rest[:end], "@"); at >= 0 {
			s = s[:i+3] + "redacted" + rest[at:]
		}
	}
	q := strings.IndexByte(s, '?')
	if q < 0 {
		return s
	}
	query, frag := s[q+1:], ""
	if h := strings.IndexByte(query, '#'); h >= 0 {
		query, frag = query[:h], query[h:]
	}
	parts := strings.Split(query, "&")
	changed := false
	for i, p := range parts {
		name, val, ok := strings.Cut(p, "=")
		if !ok || val == "" || val == "redacted" {
			continue
		}
		if un, err := url.QueryUnescape(name); err == nil {
			name = un
		}
		if sensitiveQuery(name) && !statusLikeCode(name, val) {
			parts[i] = p[:strings.IndexByte(p, '=')+1] + "redacted"
			changed = true
		}
	}
	if !changed {
		return s
	}
	return s[:q+1] + strings.Join(parts, "&") + frag
}
