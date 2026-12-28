package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"testing"
)

// TestImportFakeVariablesRun: a Postman collection and a .http file full of
// faker variables import (nothing skipped), run against a local server with
// plausible values in every request, and repeat request for request under
// the same --seed.
func TestImportFakeVariablesRun(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	var problems []string
	shapes := map[string]*regexp.Regexp{
		"email":   regexp.MustCompile(`^[a-z]+\.[a-z]+\d+@example\.(com|org|net)$`),
		"first":   regexp.MustCompile(`^[A-Z][a-z]+$`),
		"full":    regexp.MustCompile(`^[A-Z][a-z]+ [A-Z][a-z]+$`),
		"phone":   regexp.MustCompile(`^555-555-01\d\d$`),
		"ip":      regexp.MustCompile(`^(192\.0\.2|198\.51\.100|203\.0\.113)\.\d+$`),
		"uuid":    regexp.MustCompile(`^[0-9a-f-]{36}$`),
		"bool":    regexp.MustCompile(`^(true|false)$`),
		"hex":     regexp.MustCompile(`^[0-9a-f]{8}$`),
		"letters": regexp.MustCompile(`^[A-Za-z]{6}$`),
		"url":     regexp.MustCompile(`^https://[a-z]+\.example\.(com|org|net)$`),
		"key":     regexp.MustCompile(`^k-123$`),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		if err := json.Unmarshal(b, &body); err != nil {
			mu.Lock()
			problems = append(problems, "body "+string(b)+": "+err.Error())
			mu.Unlock()
			return
		}
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, r.URL.RawQuery+" "+string(b))
		for k, v := range body {
			s, _ := v.(string)
			if k == "price" || k == "score" {
				if _, ok := v.(float64); !ok {
					problems = append(problems, k+" not a number: "+string(b))
				}
				continue
			}
			if re := shapes[k]; re != nil && !re.MatchString(s) {
				problems = append(problems, k+"="+s)
			}
		}
		if r.Header.Get("X-Key") != "" && r.Header.Get("X-Key") != "k-123" {
			problems = append(problems, "X-Key "+r.Header.Get("X-Key"))
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	pm := `{"info":{"name":"signup","schema":"https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},
"item":[{"name":"signup","request":{"method":"POST","url":"` + srv.URL + `/signup?ref={{$randomAlphaNumeric}}",
"header":[{"key":"Content-Type","value":"application/json"}],
"body":{"mode":"raw","raw":"{\"first\":\"{{$randomFirstName}}\",\"full\":\"{{$randomFullName}}\",\"email\":\"{{$randomEmail}}\",\"phone\":\"{{$randomPhoneNumber}}\",\"ip\":\"{{$randomIP}}\",\"uuid\":\"{{$guid}}\",\"bool\":\"{{$randomBoolean}}\",\"url\":\"{{$randomUrl}}\",\"city\":\"{{$randomCity}}\",\"bio\":\"{{$randomLoremParagraphs}}\",\"price\":{{$randomPrice}}}"}}}]}`
	pmFile := filepath.Join(dir, "signup.postman_collection.json")
	_ = os.WriteFile(pmFile, []byte(pm), 0o600)
	httpFile := filepath.Join(dir, "api.http")
	_ = os.WriteFile(httpFile, []byte(`POST `+srv.URL+`/items?tag={{$random.alphabetic(6)}}
Content-Type: application/json
X-Key: {{$dotenv API_KEY}}

{"email": "{{$random.email}}", "full": "{{$random.name.fullName}}", "hex": "{{$random.hexadecimal(8)}}", "letters": "{{$random.alphabetic(6)}}", "ip": "{{$random.internet.ipV4Address}}", "score": {{$random.float(1, 5)}}}
`), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "keys.env"), []byte("API_KEY=k-123\n"), 0o600)

	runSeeded := func(cfg string, extra ...string) []string {
		t.Helper()
		mu.Lock()
		seen = nil
		mu.Unlock()
		a, out, errb, _ := testApp(t)
		args := append([]string{"run", "-f", cfg, "-c", "1", "-n", "15", "--allow-private", "-q", "--seed", "42"}, extra...)
		if code := a.Main(args); code != ExitOK {
			y, _ := os.ReadFile(cfg)
			t.Fatalf("run: exit %d\n%s\n%s\n%s", code, out, errb, y)
		}
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(seen)
	}
	for _, c := range []struct {
		name  string
		args  []string
		extra []string
	}{
		{"postman", []string{"postman", pmFile}, nil},
		{"http", []string{"http", httpFile}, []string{"--env-file", filepath.Join(dir, "keys.env")}},
	} {
		cfg := filepath.Join(dir, c.name+".yaml")
		a, out, errb, _ := testApp(t)
		if code := a.Main(append(append([]string{"import"}, c.args...), "-o", cfg)); code != ExitOK {
			t.Fatalf("%s import: exit %d\n%s\n%s", c.name, code, out, errb)
		}
		if regexp.MustCompile(`(?i)skipp`).MatchString(errb.String()) {
			t.Fatalf("%s import skipped something:\n%s", c.name, errb)
		}
		first := runSeeded(cfg, c.extra...)
		second := runSeeded(cfg, c.extra...)
		if len(first) != 15 || !slices.Equal(first, second) {
			t.Fatalf("%s: --seed 42 twice sent different requests:\n%v\n%v", c.name, first, second)
		}
		if u := slices.Compact(slices.Sorted(slices.Values(first))); len(u) < 14 {
			t.Fatalf("%s: values repeat across requests: %v", c.name, first)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(problems) > 0 {
		t.Fatalf("server saw: %v", problems)
	}
}
