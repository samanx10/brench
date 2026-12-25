package loadtest

import "testing"

func TestRedactURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://u:p@h.example/a?b=1":                             "https://redacted@h.example/a?b=1",
		"https://tok@h.example/":                                  "https://redacted@h.example/",
		"https://h.example/a?api_key=s1&page=2&token=s2#f":        "https://h.example/a?api_key=redacted&page=2&token=redacted#f",
		"https://h.example/a?author=x&keyword=y":                  "https://h.example/a?author=x&keyword=y",
		"https://h.example/{{.Vars.id}}?access_token={{.Vars.t}}": "https://h.example/{{.Vars.id}}?access_token=redacted",
		"https://h.example/p@th?x=1":                              "https://h.example/p@th?x=1",
		"http://[::1]:8080/?sig=abc":                              "http://[::1]:8080/?sig=redacted",
		"/relative?password=x":                                    "/relative?password=redacted",
	} {
		if got := RedactURL(in); got != want {
			t.Errorf("RedactURL(%q) = %q, want %q", in, got, want)
		}
	}
}
