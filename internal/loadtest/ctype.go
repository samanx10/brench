package loadtest

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
)

// Content types brench picks for a body sent without a Content-Type header.
const (
	ContentTypeJSON = "application/json"
	ContentTypeForm = "application/x-www-form-urlencoded"
	ContentTypeText = "text/plain; charset=utf-8"
)

// templateAction matches one {{ ... }} action, for sniffing a templated body.
var templateAction = regexp.MustCompile(`\{\{.*?\}\}`)

// formBody is a=b&c=d: names without spaces, values without spaces.
var formBody = regexp.MustCompile(`^[^=&\s]+=[^&\s]*(&[^=&\s]+=[^&\s]*)*$`)

// SniffContentType picks the Content-Type for a body that has none: JSON
// when the body parses as JSON (template actions count as a value: a
// templated JSON body is still JSON), a form for a=b&c=d, plain text
// otherwise. brench used to send application/json for every body, so a CSV
// or form body reached the server mislabelled.
func SniffContentType(body string) string {
	b := strings.TrimSpace(body)
	if b == "" {
		return ContentTypeJSON
	}
	probe := b
	if strings.Contains(probe, "{{") {
		probe = templateAction.ReplaceAllString(probe, "1")
	}
	if json.Valid([]byte(probe)) {
		return ContentTypeJSON
	}
	if (b[0] == '{' && b[len(b)-1] == '}') || (b[0] == '[' && b[len(b)-1] == ']') {
		// Shaped like JSON: a template inside a string or a typo; JSON is
		// what was meant (and what brench always sent).
		return ContentTypeJSON
	}
	if formBody.MatchString(probe) {
		return ContentTypeForm
	}
	return ContentTypeText
}

// ContentTypeForFile is the Content-Type a body read from path most likely
// has, by its extension; "" when the extension says nothing (then the body
// is sniffed).
func ContentTypeForFile(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json":
		return ContentTypeJSON
	case ".ndjson", ".jsonl":
		return "application/x-ndjson"
	case ".csv":
		return "text/csv; charset=utf-8"
	case ".xml":
		return "application/xml"
	case ".txt":
		return ContentTypeText
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".yaml", ".yml":
		return "application/yaml"
	case ".graphql", ".gql":
		return "application/graphql"
	}
	return ""
}
