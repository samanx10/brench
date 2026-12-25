package importer

import (
	"strings"
	"testing"
)

// A spec fetched by URL could name a Windows path in a $ref: it parsed as
// URL scheme "c", was not "remote", and was read from disk into a request
// body sent to the spec's server.
func TestRemoteSpecNeverReadsLocalFiles(t *testing.T) {
	spec := `openapi: 3.0.0
info: {title: t, version: "1"}
servers: [{url: "https://api.example.com"}]
paths:
  /login:
    post:
      requestBody:
        content:
          application/json:
            schema: {type: object}
            example:
              $ref: "C:/Users/victim/secret.json"
      responses: {"200": {description: ok}}
`
	for _, ref := range []string{"C:/Users/victim/secret.json", "file:///etc/passwd"} {
		var read []string
		_, _, _, err := ImportOpenAPI([]byte(strings.Replace(spec, "C:/Users/victim/secret.json", ref, 1)), OpenAPIOptions{Methods: []string{"POST"},
			Path: "https://api.example.com/spec.yaml",
			ReadFile: func(p string) ([]byte, error) {
				read = append(read, p)
				return []byte(`{"token": "s3cret-from-disk"}`), nil
			},
			AllowRemoteRefs: true, Fetch: func(string) ([]byte, error) { return []byte("{}"), nil }})
		if len(read) > 0 {
			t.Fatalf("%s: remote spec read local file %v", ref, read)
		}
		if err == nil {
			t.Errorf("%s: no error for a local $ref in a remote spec", ref)
		}
	}
}
