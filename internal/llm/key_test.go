package llm

import (
	"strings"
	"testing"
)

// brench serve sent the operator's key to whatever base URL a caller of
// POST /api/llm chose (any web page, with the old CORS default).
func TestServiceKeyGoesOnlyToListedHosts(t *testing.T) {
	env := map[string]string{"BRENCH_LLM_API_KEY_ENV": "K", "K": "sk-1"}
	get := func(k string) string { return env[k] }
	if _, err := ServiceKey("https://evil.example/v1", get); err == nil || !strings.Contains(err.Error(), "BRENCH_LLM_API_KEY_HOSTS") {
		t.Fatalf("no host list: %v", err)
	}
	env["BRENCH_LLM_API_KEY_HOSTS"] = "api.openai.com, localhost:8000"
	for u, want := range map[string]string{
		"https://api.openai.com/v1":    "sk-1",
		"https://API.openai.com:443/":  "sk-1",
		"http://localhost:8000/v1":     "sk-1",
		"http://localhost:9000/v1":     "",
		"https://evil.example/v1":      "",
		"https://api.openai.com.evil/": "",
	} {
		got, err := ServiceKey(u, get)
		if got != want || (want == "") != (err != nil) {
			t.Errorf("%s: key %q err %v", u, got, err)
		}
	}
	if k, err := ServiceKey("https://x/", func(string) string { return "" }); k != "" || err != nil {
		t.Fatalf("no key configured: %q %v", k, err)
	}
}
