package importer

import (
	"strings"
	"testing"
)

// TestHARLeavesOutUnsentEntries: a Chrome recording holds entries the
// server never answered or never saw (a preflight, a request an ad blocker
// stopped, a cancelled fetch, a memory-cache hit, a service-worker answer,
// a WebSocket). They are skipped with a reason, and each --keep-* flag
// brings back its kind.
func TestHARLeavesOutUnsentEntries(t *testing.T) {
	data := readFixture(t, "har/chrome-shop.har")
	cases := []struct {
		name  string
		o     HAROptions
		kept  []string // URL fragments that must be steps
		gone  []string // URL fragments that must not
		whys  []string // reasons that must be listed
		steps int
	}{
		{
			name:  "default",
			kept:  []string{"/api/products", "/v2/cart", "/checkout"},
			gone:  []string{"/api/config", "/api/recommendations", "/collect", "/api/search", "/live"},
			whys:  []string{"memory cache", "service worker", "CORS preflight", "net::ERR_BLOCKED_BY_CLIENT", "net::ERR_ABORTED", "WebSocket"},
			steps: 4,
		},
		{name: "keep preflight", o: HAROptions{KeepPreflight: true}, steps: 5},
		{name: "keep failed", o: HAROptions{KeepFailed: true}, kept: []string{"/collect", "/api/search"}, steps: 6},
		{name: "keep cached", o: HAROptions{KeepCached: true}, kept: []string{"/api/config", "/api/recommendations"}, steps: 6},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.o.NoCorrelate = true
			res, err := ImportHARWith(data, tc.o)
			if err != nil {
				t.Fatal(err)
			}
			var urls []string
			for _, st := range res.Config.Scenario.Steps {
				urls = append(urls, st.Method+" "+st.URL)
				if strings.HasPrefix(st.URL, "ws") {
					t.Fatalf("WebSocket kept as a step: %s", st.URL)
				}
			}
			all := strings.Join(urls, "\n")
			if len(urls) != tc.steps {
				t.Fatalf("%d steps, want %d:\n%s", len(urls), tc.steps, all)
			}
			for _, k := range tc.kept {
				if !strings.Contains(all, k) {
					t.Errorf("%s not kept:\n%s", k, all)
				}
			}
			for _, g := range tc.gone {
				if strings.Contains(all, g) {
					t.Errorf("%s kept:\n%s", g, all)
				}
			}
			var why strings.Builder
			for _, s := range res.Skipped {
				why.WriteString(s.What + ": " + s.Why + "\n")
			}
			for _, w := range tc.whys {
				if !strings.Contains(why.String(), w) {
					t.Errorf("no skip reason mentions %q:\n%s", w, why.String())
				}
			}
			if tc.o.KeepFailed {
				for _, st := range res.Config.Scenario.Steps {
					if strings.Contains(st.URL, "/collect") && len(st.Check) != 0 {
						t.Errorf("a status-0 entry kept with --keep-failed checks %v; there is no recorded status to check", st.Check)
					}
				}
			}
		})
	}
}

// TestHARNarrowsAcceptEncodingForExtracts: Chrome records
// "gzip, deflate, br, zstd"; a step that extracts a value must get a body
// brench can decode, so it asks for gzip and deflate only, with a note.
func TestHARNarrowsAcceptEncodingForExtracts(t *testing.T) {
	res, err := ImportHARWith(readFixture(t, "har/chrome-shop.har"), HAROptions{})
	if err != nil {
		t.Fatal(err)
	}
	st := res.Config.Scenario.Steps[1]
	if len(st.Extract) == 0 || st.Headers["accept-encoding"] != "gzip, deflate" {
		t.Fatalf("step %s extract %v accept-encoding %q", st.Name, st.Extract, st.Headers["accept-encoding"])
	}
	if !strings.Contains(strings.Join(res.Notes, "\n"), "Accept-Encoding narrowed") {
		t.Fatalf("notes %v", res.Notes)
	}
	off, _ := ImportHARWith(readFixture(t, "har/chrome-shop.har"), HAROptions{NoCorrelate: true})
	if got := off.Config.Scenario.Steps[1].Headers["accept-encoding"]; got != "gzip, deflate, br, zstd" {
		t.Fatalf("without extracts the recorded header stays: %q", got)
	}
	for in, want := range map[string]string{"br": "", "gzip;q=1.0, br;q=0.9": "gzip;q=1.0", "*": ""} {
		if got, ok := decodableEncodings(in); got != want || !ok {
			t.Errorf("decodableEncodings(%q) = %q, %v", in, got, ok)
		}
	}
}
