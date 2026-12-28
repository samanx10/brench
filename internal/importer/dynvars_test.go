package importer

import (
	"strings"
	"testing"
)

func TestDynamicTimeVariables(t *testing.T) {
	for _, c := range []struct {
		expr, want, why string
	}{
		{"$timestamp", "{{timestamp}}", ""},
		{"$timestamp -3 h", `{{timestamp "-3h"}}`, ""},
		{"$timestamp 2 d", `{{timestamp "2d"}}`, ""},
		{"$timestamp 1 y", "", "months and years have no fixed length"},
		{"$timestamp 5 parsecs", "", "unknown unit parsecs"},
		{"$isoTimestamp", `{{now "iso8601"}}`, ""},
		{"$datetime iso8601", `{{now "iso8601"}}`, ""},
		{"$datetime rfc1123", `{{now "rfc1123"}}`, ""},
		{"$datetime rfc1123 -1 d", `{{now "rfc1123" "-1d"}}`, ""},
		{`$datetime "DD-MM-YYYY"`, `{{now "02-01-2006"}}`, ""},
		{`$datetime "YYYY-MM-DD[T]HH:mm:ss.SSSZ" 30 m`, `{{now "2006-01-02T15:04:05.000-07:00" "30m"}}`, ""},
		{`$datetime 'ddd, D MMM YYYY h:mm A'`, `{{now "Mon, 2 Jan 2006 3:04 PM"}}`, ""},
		{`$datetime "Qo YYYY"`, "", `no equivalent for "Q"`},
		{`$datetime "[Day 1] YYYY"`, "", "would be read as part of a Go layout"},
		{"$datetime", "", "needs a format"},
		{"$localDatetime iso8601", `{{localNow "rfc3339"}}`, ""},
		{"$localDatetime rfc1123", `{{localNow "rfc1123"}}`, ""},
	} {
		got, ok := commonDynamic(c.expr)
		if c.want != "" {
			if !ok || got != c.want {
				t.Errorf("%s = %q, %v; want %q", c.expr, got, ok, c.want)
			}
			continue
		}
		if ok {
			t.Errorf("%s = %q; want refused", c.expr, got)
		}
		if why := dynamicReason(c.expr); !strings.Contains(why, c.why) {
			t.Errorf("%s: reason %q, want %q", c.expr, why, c.why)
		}
	}
	// Postman's names go through the same table.
	for expr, want := range map[string]string{"$timestamp": "{{timestamp}}", "$isoTimestamp": `{{now "iso8601"}}`, "$randomUUID": "{{uuid}}"} {
		if got, ok := postmanDynamic(expr); !ok || got != want {
			t.Errorf("postman %s = %q", expr, got)
		}
	}
}

// TestHTTPFileTimeVariablesReason: a variable brench cannot express skips
// the request with the reason, not a generic one.
func TestHTTPFileTimeVariablesReason(t *testing.T) {
	// Spaces inside {{ }} on the request line are kept (they were dropped).
	src := "GET https://api.example.com/a?since={{$timestamp -1 M}}\n\n###\nGET https://api.example.com/b?at={{$datetime iso8601 1 h}}\n"
	res, err := ImportHTTPFile([]byte(src), HTTPFileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Skipped) != 1 || !strings.Contains(res.Skipped[0].Why, "months and years have no fixed length") {
		t.Fatalf("skipped: %+v", res.Skipped)
	}
	if st := res.Config.Scenario.Steps; len(st) != 1 || st[0].URL != `https://api.example.com/b?at={{now "iso8601" "1h"}}` {
		t.Fatalf("steps: %+v", st)
	}
}
