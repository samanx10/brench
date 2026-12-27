package loadtest

import "testing"

func TestSniffContentType(t *testing.T) {
	for body, want := range map[string]string{
		`{"a":1}`:                    ContentTypeJSON,
		` [1, 2] `:                   ContentTypeJSON,
		`{"id": {{.Data.id}}}`:       ContentTypeJSON,
		`{"name": "{{.Data.name}}"}`: ContentTypeJSON,
		`{"broken": }`:               ContentTypeJSON, // shaped like JSON
		`a=b&c=d`:                    ContentTypeForm,
		`user={{.Data.u}}&pw=x`:      ContentTypeForm,
		"name,qty\nalice,1\n":        ContentTypeText,
		`hello world`:                ContentTypeText,
		`<note><to>x</to></note>`:    ContentTypeText,
		`a=b c`:                      ContentTypeText,
	} {
		if got := SniffContentType(body); got != want {
			t.Errorf("SniffContentType(%q) = %q, want %q", body, got, want)
		}
	}
	for path, want := range map[string]string{"x.csv": "text/csv; charset=utf-8", "B.JSON": ContentTypeJSON, "a.xml": "application/xml", "noext": ""} {
		if got := ContentTypeForFile(path); got != want {
			t.Errorf("ContentTypeForFile(%q) = %q, want %q", path, got, want)
		}
	}
	// An explicit header always wins.
	st, err := prepareStep("POST", "http://x/", map[string]string{"content-type": "text/csv"}, nil, `{"a":1}`, "")
	if err != nil || st.header.Get("Content-Type") != "text/csv" {
		t.Fatalf("explicit Content-Type: %v %q", err, st.header.Get("Content-Type"))
	}
	st, _ = prepareStep("POST", "http://x/", nil, nil, "a=b&c=d", "")
	if got := st.header.Get("Content-Type"); got != ContentTypeForm {
		t.Fatalf("form body sent as %q", got)
	}
}
