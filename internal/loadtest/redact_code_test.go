package loadtest

import "testing"

// ?code= is an OAuth authorization code on a callback, but a status code on
// a status endpoint: a short number stays, anything else is redacted.
func TestRedactURLCodeParameter(t *testing.T) {
	for in, want := range map[string]string{
		"https://api.example.com/status?code=503":                    "https://api.example.com/status?code=503",
		"https://api.example.com/status?code=200&x=1":                "https://api.example.com/status?code=200&x=1",
		"https://app.example.com/callback?code=4/0AX4XfWh&state=xyz": "https://app.example.com/callback?code=redacted&state=xyz",
		"https://app.example.com/verify?code=482913":                 "https://app.example.com/verify?code=redacted",
		"https://app.example.com/cb?CODE=abc":                        "https://app.example.com/cb?CODE=redacted",
		"https://app.example.com/cb?code={{.Vars.code}}":             "https://app.example.com/cb?code=redacted",
	} {
		if got := RedactURL(in); got != want {
			t.Errorf("RedactURL(%q) = %q, want %q", in, got, want)
		}
	}
}
