package importer

import (
	"strings"
	"testing"
)

// A login in servers[0].url (or --base-url) is a credential like any other
// in an import: the config gets ${env:URL_PASSWORD} (or URL_USERINFO for a
// lone user part) and the variable is listed, as the .http, Postman, Bruno
// and HAR imports do.
func TestOpenAPIServerLoginBecomesPlaceholder(t *testing.T) {
	spec := func(server string) []byte {
		return []byte(`{"openapi":"3.0.0","info":{"title":"t","version":"1"},"servers":[{"url":"` + server + `"}],
"paths":{"/a":{"get":{"responses":{"200":{"description":"ok"}}}}}}`)
	}
	for _, tc := range []struct {
		server, base, want, env string
	}{
		{"https://ann:spec-s3cret@api.example.com/v1", "", "https://ann:${env:URL_PASSWORD}@api.example.com/v1/a", "URL_PASSWORD"},
		{"https://tok-s3cret@api.example.com", "", "https://${env:URL_USERINFO}@api.example.com/a", "URL_USERINFO"},
		{"https://api.example.com", "https://ann:flag-s3cret@staging.example.com", "https://ann:${env:URL_PASSWORD}@staging.example.com/a", "URL_PASSWORD"},
		{"https://api.example.com", "", "https://api.example.com/a", ""},
	} {
		cfg, env, _, err := ImportOpenAPI(spec(tc.server), OpenAPIOptions{BaseURL: tc.base})
		if err != nil {
			t.Fatal(err)
		}
		got := cfg.Scenario.Steps[0].URL
		if got != tc.want || strings.Contains(got, "s3cret") {
			t.Errorf("%s %s: url %q, want %q", tc.server, tc.base, got, tc.want)
		}
		if has := strings.Contains(strings.Join(env, ","), tc.env); tc.env != "" && !has || tc.env == "" && len(env) != 0 {
			t.Errorf("%s: env %v, want %q", tc.server, env, tc.env)
		}
	}
}
