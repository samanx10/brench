package loadtest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"text/template"
	"time"

	"github.com/samanx10/brench/internal/models"
)

func TestTimeTemplateFuncs(t *testing.T) {
	fixed := time.Date(2026, 12, 28, 10, 20, 30, 456_000_000, time.UTC)
	old := timeNow
	timeNow = func() time.Time { return fixed }
	defer func() { timeNow = old }()

	for _, c := range []struct {
		tmpl, want string
	}{
		{`{{timestamp}}`, "1798453230"},
		{`{{timestamp "-1h"}}`, "1798449630"},
		{`{{timestamp "1d"}}`, "1798539630"},
		{`{{timestamp "-2w"}}`, "1797243630"},
		{`{{now "iso8601"}}`, "2026-12-28T10:20:30.456Z"},
		{`{{now "rfc1123"}}`, "Mon, 28 Dec 2026 10:20:30 GMT"},
		{`{{now "rfc3339" "-30m"}}`, "2026-12-28T09:50:30Z"},
		{`{{now "2006-01-02"}}`, "2026-12-28"},
	} {
		tp := compileTemplate("t", c.tmpl)
		if tp == nil {
			t.Fatalf("%s does not parse", c.tmpl)
		}
		got, err := execTmpl(tp)
		if err != nil || got != c.want {
			t.Errorf("%s = %q, %v; want %q", c.tmpl, got, err, c.want)
		}
	}
	// A bad offset is an error when the request is built, not a silent value.
	if _, err := execTmpl(compileTemplate("t", `{{timestamp "soon"}}`)); err == nil {
		t.Error(`{{timestamp "soon"}}: no error`)
	}
	// ... and refused before the run when it is written out.
	if _, err := compileChecked("the URL", `/x?t={{timestamp "soon"}}`); err == nil || !strings.Contains(err.Error(), `offset "soon"`) {
		t.Errorf("compileChecked: %v", err)
	}
	if _, err := compileChecked("the body", `{{if true}}{{now "iso8601" "-3d"}}{{end}}`); err != nil {
		t.Errorf("good offset refused: %v", err)
	}
	if _, err := timeOffset([]string{"1h", "2h"}); err == nil {
		t.Error("two offsets: no error")
	}
}

func execTmpl(tp *template.Template) (string, error) {
	var b strings.Builder
	err := tp.Execute(&b, nil)
	return b.String(), err
}

// TestTimestampFreshPerRequest: each request gets the time it was built.
func TestTimestampFreshPerRequest(t *testing.T) {
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.URL.Query().Get("ts")+" "+r.Header.Get("X-Date"))
		mu.Unlock()
	}))
	defer srv.Close()
	var n int64
	old := timeNow
	timeNow = func() time.Time { n++; return time.Unix(1_700_000_000+n, 0) }
	defer func() { timeNow = old }()
	cfg := models.TestConfig{URL: srv.URL + `/?ts={{timestamp}}`, Headers: map[string]string{"X-Date": `{{now "iso8601"}}`},
		DurationSeconds: 30, Workers: 1, TimeoutSeconds: 5}
	e := NewEngine("time", cfg, testLimits())
	e.SetMaxRequests(3)
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitDone(t, e, 30*time.Second)
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 3 {
		t.Fatalf("got %d requests: %v", len(got), got)
	}
	seen := map[string]bool{}
	for _, g := range got {
		ts, _, _ := strings.Cut(g, " ")
		if _, err := strconv.ParseInt(ts, 10, 64); err != nil {
			t.Fatalf("ts %q not a number (%v)", ts, got)
		}
		seen[ts] = true
	}
	if len(seen) != 3 {
		t.Fatalf("the same timestamp was sent twice: %v", got)
	}
}
