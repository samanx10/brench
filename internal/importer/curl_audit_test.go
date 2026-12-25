package importer

import (
	"strings"
	"testing"
)

// -H 'Content-Type:' is curl's way to drop the header it adds itself; the
// import still added application/x-www-form-urlencoded.
func TestCurlEmptyHeaderRemovesDefault(t *testing.T) {
	for _, args := range [][]string{
		{"-d", "raw", "-H", "Content-Type:", "https://api.example.com/x"},
		{"-H", "Content-Type: text/plain", "-H", "Content-Type:", "-d", "raw", "https://api.example.com/x"},
		{"--json", "{}", "-H", "Accept:", "-H", "Content-Type:", "https://api.example.com/x"},
	} {
		req, _, err := ParseCurl(args, CurlOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range req.Headers {
			if strings.EqualFold(h.Name, "Content-Type") || strings.EqualFold(h.Name, "Accept") {
				t.Errorf("%v: kept %s: %s", args, h.Name, h.Value)
			}
		}
	}
	// A later value puts it back.
	req, _, _ := ParseCurl([]string{"-H", "Content-Type:", "-H", "Content-Type: text/csv", "-d", "a", "https://api.example.com/x"}, CurlOptions{})
	if len(req.Headers) != 1 || req.Headers[0].Value != "text/csv" {
		t.Errorf("headers %v", req.Headers)
	}
}

// With -u, credentials in the URL stayed in the URL (and so in configs and
// reports).
func TestCurlUserFlagStillStripsURLCredentials(t *testing.T) {
	req, _, err := ParseCurl([]string{"-u", "us er:p@ss", "https://u2:p2@api.example.com/s"}, CurlOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(req.URL, "p2") || strings.Contains(req.URL, "@") {
		t.Fatalf("URL %s", req.URL)
	}
	if len(req.Headers) != 1 || req.Headers[0].Name != "Authorization" {
		t.Fatalf("headers %v", req.Headers)
	}
}
