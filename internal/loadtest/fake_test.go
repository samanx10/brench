package loadtest

import (
	"context"
	"math/big"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	"github.com/samanx10/brench/internal/models"
)

func TestFakeKindsShape(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	shapes := map[string]*regexp.Regexp{
		"boolean":        regexp.MustCompile(`^(true|false)$`),
		"hexColor":       regexp.MustCompile(`^#[0-9a-f]{6}$`),
		"mac":            regexp.MustCompile(`^02(:[0-9a-f]{2}){5}$`),
		"password":       regexp.MustCompile(`^[A-Za-z0-9]{15}$`),
		"semver":         regexp.MustCompile(`^\d+\.\d+\.\d+$`),
		"email":          regexp.MustCompile(`^[a-z]+\.[a-z]+\d{1,2}@example\.(com|org|net)$`),
		"userName":       regexp.MustCompile(`^[A-Z][a-z]+\.[A-Z][a-z]+\d{1,2}$`),
		"domain":         regexp.MustCompile(`^[a-z]+\.example\.(com|org|net)$`),
		"url":            regexp.MustCompile(`^https://[a-z]+\.example\.(com|org|net)$`),
		"avatarUrl":      regexp.MustCompile(`^https://avatars\.example\.com/u/\d+$`),
		"imageUrl":       regexp.MustCompile(`^https://images\.example\.com/640/480/[a-z]+$`),
		"phone":          regexp.MustCompile(`^555-555-01\d\d$`),
		"phoneExt":       regexp.MustCompile(`^555-555-01\d\d x\d{3}$`),
		"zipCode":        regexp.MustCompile(`^\d{5}$`),
		"latitude":       regexp.MustCompile(`^-?\d{1,2}\.\d{4}$`),
		"longitude":      regexp.MustCompile(`^-?\d{1,3}\.\d{4}$`),
		"price":          regexp.MustCompile(`^\d{1,3}\.\d\d$`),
		"bankAccount":    regexp.MustCompile(`^\d{8}$`),
		"creditCardMask": regexp.MustCompile(`^\d{4}$`),
		"bic":            regexp.MustCompile(`^[A-Z]{6}[A-Z0-9]{2}$`),
		"iban":           regexp.MustCompile(`^GB\d\d[A-Z]{4}\d{14}$`),
		"dateFuture":     regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$`),
		"streetAddress":  regexp.MustCompile(`^\d+ [A-Z][a-z]+ [A-Z][a-z]+$`),
		"loremSlug":      regexp.MustCompile(`^[a-z]+-[a-z]+-[a-z]+$`),
		"loremSentence":  regexp.MustCompile(`^[A-Z][a-z]*( [a-z]+){3,8}\.$`),
		"filePath":       regexp.MustCompile(`^/[a-z/]+/[a-z ]+_[a-z]+\.[a-z0-9]+$`),
		"imageDataUri":   regexp.MustCompile(`^data:image/svg\+xml;charset=UTF-8,%3Csvg.*%23[0-9a-f]{6}%22%2F%3E%3C%2Fsvg%3E$`),
	}
	for _, kind := range FakeKinds() {
		for range 200 {
			v, err := fake(r, kind)
			if err != nil || v == "" {
				t.Fatalf("%s: %q, %v", kind, v, err)
			}
			// safe inside a JSON string and a header value
			for _, c := range v {
				if c == '"' || c == '\\' || unicode.IsControl(c) {
					t.Fatalf("%s: %q holds %q", kind, v, c)
				}
			}
			if re := shapes[kind]; re != nil && !re.MatchString(v) {
				t.Fatalf("%s: %q does not match %s", kind, v, re)
			}
		}
	}
}

// TestFakeKeepsToSafeValues: addresses in the documentation ranges, valid
// IBAN check digits, dates on the right side of now.
func TestFakeKeepsToSafeValues(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	v4 := []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24")}
	v6 := netip.MustParsePrefix("2001:db8::/32")
	now := time.Now().UTC()
	for range 500 {
		a, _ := fake(r, "ipv4")
		ip := netip.MustParseAddr(a)
		if !slices.ContainsFunc(v4, func(p netip.Prefix) bool { return p.Contains(ip) }) {
			t.Fatalf("ipv4 %s outside RFC 5737", a)
		}
		b, _ := fake(r, "ipv6")
		if ip6, err := netip.ParseAddr(b); err != nil || !v6.Contains(ip6) {
			t.Fatalf("ipv6 %s outside RFC 3849 (%v)", b, err)
		}
		m, _ := fake(r, "mac")
		if hw, err := net.ParseMAC(m); err != nil || hw[0]&2 == 0 {
			t.Fatalf("mac %s not locally administered (%v)", m, err)
		}
		iban, _ := fake(r, "iban")
		if !ibanValid(iban) {
			t.Fatalf("iban %s: check digits", iban)
		}
		for kind, future := range map[string]bool{"dateFuture": true, "datePast": false, "dateRecent": false} {
			s, _ := fake(r, kind)
			d, err := time.Parse(time.RFC3339, s)
			if err != nil || d.After(now.Add(-2*time.Second)) != future {
				t.Fatalf("%s %s (now %s, %v)", kind, s, now, err)
			}
			if kind == "dateRecent" && now.Sub(d) > 25*time.Hour {
				t.Fatalf("dateRecent %s is more than a day ago", s)
			}
		}
	}
}

func ibanValid(s string) bool {
	re := s[4:] + s[:4]
	var digits strings.Builder
	for _, c := range re {
		if c >= 'A' && c <= 'Z' {
			digits.WriteString(big.NewInt(int64(c-'A') + 10).String())
		} else {
			digits.WriteRune(c)
		}
	}
	n, _ := new(big.Int).SetString(digits.String(), 10)
	return new(big.Int).Mod(n, big.NewInt(97)).Int64() == 1
}

func TestFakeDeterministicWithSeed(t *testing.T) {
	draw := func(seed uint64) []string {
		r := rand.New(rand.NewPCG(seed, 0))
		var out []string
		for _, k := range FakeKinds() {
			if strings.HasPrefix(k, "date") {
				continue // relative to now
			}
			v, _ := fake(r, k)
			out = append(out, v)
		}
		out = append(out, randHex(r, 12), randAlpha(r, 12))
		f, _ := randFloat(r, 1.5, 2.5)
		return append(out, big.NewFloat(f).String())
	}
	if a, b := draw(7), draw(7); !slices.Equal(a, b) {
		t.Fatalf("same seed, different values:\n%v\n%v", a, b)
	}
	if a, b := draw(7), draw(8); slices.Equal(a, b) {
		t.Fatal("seeds 7 and 8 gave the same values")
	}
}

func TestRandHexAlphaFloat(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	if s := randHex(r, 32); !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(s) {
		t.Fatalf("randHex %q", s)
	}
	if s := randAlpha(r, 32); !regexp.MustCompile(`^[A-Za-z]{32}$`).MatchString(s) {
		t.Fatalf("randAlpha %q", s)
	}
	if n := len(randHex(r, 1<<20)); n != maxRandString {
		t.Fatalf("randHex is not bounded: %d", n)
	}
	if randAlpha(r, -1) != "" {
		t.Fatal("randAlpha -1")
	}
	for range 1000 {
		f, err := randFloat(r, 10.5, 20)
		if err != nil || f < 10.5 || f >= 20 {
			t.Fatalf("randFloat %v %v", f, err)
		}
	}
	if f, _ := randFloat(r, 5, 5); f != 5 {
		t.Fatalf("randFloat 5 5 = %v", f)
	}
	if _, err := randFloat(r, "x", 2); err == nil {
		t.Fatal("randFloat \"x\" accepted")
	}
}

func TestFakeUnknownKindRefusedBeforeRun(t *testing.T) {
	cases := []struct{ url, body, want string }{
		{"http://h.example/?e={{fake \"emial\"}}", "", `fake has no kind "emial" (did you mean "email"?)`},
		{"http://h.example/", `{"n": "{{fake "nope_at_all"}}"}`, `fake has no kind "nope_at_all"; see the templates`},
	}
	for _, c := range cases {
		cfg := models.TestConfig{URL: c.url, Body: c.body, Method: "POST", DurationSeconds: 1, Workers: 1}
		err := CheckTemplates(cfg, nil)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s %s: %v, want %q", c.url, c.body, err, c.want)
		}
	}
	ok := models.TestConfig{URL: `http://h.example/?e={{fake "email"}}&h={{randHex 8}}&a={{randAlpha 3}}&f={{randFloat 1 2.5}}`, DurationSeconds: 1, Workers: 1}
	if err := CheckTemplates(ok, nil); err != nil {
		t.Fatal(err)
	}
}

// TestFakeOnTheWire: fake values reach the server, escaped in the URL, new
// per request, and the same requests again under the same seed.
func TestFakeOnTheWire(t *testing.T) {
	run := func(seed uint64) ([]string, []string) {
		var mu sync.Mutex
		var qs, bodies []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b := make([]byte, 4096)
			n, _ := r.Body.Read(b)
			mu.Lock()
			qs = append(qs, r.URL.Query().Get("name")+"|"+r.Header.Get("X-Ip"))
			bodies = append(bodies, string(b[:n]))
			mu.Unlock()
		}))
		defer srv.Close()
		cfg := models.TestConfig{
			URL:             srv.URL + `/u?name={{fake "fullName"}}`,
			Method:          "POST",
			Headers:         map[string]string{"X-Ip": `{{fake "ipv4"}}`},
			Body:            `{"email":"{{fake "email"}}","city":"{{fake "city"}}","hex":"{{randHex 6}}","n":{{randFloat 0 1}}}`,
			DurationSeconds: 30, Workers: 1, TimeoutSeconds: 5,
		}
		e := NewEngine("fake", cfg, testLimits())
		e.SetMaxRequests(20)
		e.SetSeed(seed)
		if err := e.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		waitDone(t, e, 30*time.Second)
		mu.Lock()
		defer mu.Unlock()
		return qs, bodies
	}
	q1, b1 := run(11)
	q2, b2 := run(11)
	if len(q1) != 20 || !slices.Equal(q1, q2) || !slices.Equal(b1, b2) {
		t.Fatalf("same seed, different requests:\n%v\n%v", q1, q2)
	}
	body := regexp.MustCompile(`^\{"email":"[a-z]+\.[a-z]+\d+@example\.(com|org|net)","city":"[A-Z][a-z]+","hex":"[0-9a-f]{6}","n":0\.\d+(e-\d+)?\}$`)
	for i, q := range q1 {
		if !regexp.MustCompile(`^[A-Z][a-z]+ [A-Z][a-z]+\|(192\.0\.2|198\.51\.100|203\.0\.113)\.\d+$`).MatchString(q) {
			t.Fatalf("query/header %q", q)
		}
		if !body.MatchString(b1[i]) {
			t.Fatalf("body %q", b1[i])
		}
	}
	if u := slices.Compact(slices.Sorted(slices.Values(b1))); len(u) < 15 {
		t.Fatalf("values repeat across requests: %v", b1)
	}
}

func BenchmarkFake(b *testing.B) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, kind := range []string{"email", "fullName", "ipv4", "loremSentence", "iban"} {
		b.Run(kind, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_, _ = fake(r, kind)
			}
		})
	}
}
