package importer

import "testing"

// Swagger 2.0: "If the schemes is not included, the default scheme to be
// used is the one used to access the Swagger definition itself." A spec
// fetched from http:// without schemes (springfox writes none) was imported
// as https:// and every request failed the TLS handshake.
func TestSwaggerWithoutSchemesUsesTheDocumentScheme(t *testing.T) {
	doc := []byte(`{"swagger":"2.0","host":"api.example.com:8080","basePath":"/v2","paths":{"/pets":{"get":{"responses":{"200":{"description":"ok"}}}}}}`)
	for path, want := range map[string]string{
		"http://api.example.com:8080/v2/api-docs": "http://api.example.com:8080/v2/pets",
		"https://docs.example.com/swagger.json":   "https://api.example.com:8080/v2/pets",
		"swagger.json":                            "https://api.example.com:8080/v2/pets",
	} {
		cfg, _, _, err := ImportOpenAPI(doc, OpenAPIOptions{Path: path})
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		got := cfg.URL
		if cfg.Scenario != nil && len(cfg.Scenario.Steps) > 0 {
			got = cfg.Scenario.Steps[0].URL
		}
		if got != want {
			t.Errorf("spec from %s: URL %q, want %q", path, got, want)
		}
	}
}
