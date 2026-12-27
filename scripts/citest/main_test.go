package main

import (
	"bytes"
	"strings"
	"testing"
)

const events = `{"Action":"start","Package":"x/a"}
{"Action":"run","Package":"x/a","Test":"TestOK"}
{"Action":"output","Package":"x/a","Test":"TestOK","Output":"=== RUN   TestOK\n"}
{"Action":"pass","Package":"x/a","Test":"TestOK"}
{"Action":"output","Package":"x/a","Output":"ok  \tx/a\t0.1s\n"}
{"Action":"pass","Package":"x/a"}
{"Action":"run","Package":"x/b","Test":"TestBad"}
{"Action":"run","Package":"x/b","Test":"TestBad/one"}
{"Action":"output","Package":"x/b","Test":"TestBad/one","Output":"=== RUN   TestBad/one\n"}
{"Action":"output","Package":"x/b","Test":"TestBad/one","Output":"    b_test.go:9: got 2, want 1\n"}
{"Action":"output","Package":"x/b","Test":"TestBad/one","Output":"--- FAIL: TestBad/one (0.00s)\n"}
{"Action":"fail","Package":"x/b","Test":"TestBad/one"}
{"Action":"output","Package":"x/b","Test":"TestBad","Output":"--- FAIL: TestBad (0.00s)\n"}
{"Action":"fail","Package":"x/b","Test":"TestBad"}
{"Action":"output","Package":"x/b","Output":"FAIL\tx/b\t0.2s\n"}
{"Action":"fail","Package":"x/b"}
{"ImportPath":"x/c [x/c.test]","Action":"build-output","Output":"c.go:1: undefined: f\n"}
{"ImportPath":"x/c [x/c.test]","Action":"build-fail"}
{"Action":"output","Package":"x/c","Output":"FAIL\tx/c [build failed]\n"}
{"Action":"fail","Package":"x/c"}
not json: a crash before test2json
`

func TestSummarize(t *testing.T) {
	var log bytes.Buffer
	fails := summarize(strings.NewReader(events), &log)
	for _, want := range []string{"ok  \tx/a\t0.1s", "b_test.go:9: got 2, want 1", "FAIL\tx/b\t0.2s", "FAIL\tx/c [build failed]", "not json"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, log.String())
		}
	}
	if strings.Contains(log.String(), "=== RUN   TestOK") {
		t.Errorf("passing test output in the log:\n%s", log.String())
	}
	var out bytes.Buffer
	report(&out, fails, "error", true)
	got := out.String()
	for _, want := range []string{
		"2 failing:",
		"::error title=TestBad/one (x/b)::    b_test.go:9: got 2, want 1%0A--- FAIL: TestBad/one (0.00s)\n",
		"::error title=x/c::c.go:1: undefined: f\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("report lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "title=TestBad (") {
		t.Errorf("the parent of a failing subtest is reported too:\n%s", got)
	}
}

func TestEscape(t *testing.T) {
	if got := escape("a:b,c 100%\nnext", true); got != "a%3Ab%2Cc 100%25%0Anext" {
		t.Fatalf("property: %s", got)
	}
	if got := escape("a:b\r\n", false); got != "a:b%0D%0A" {
		t.Fatalf("message: %s", got)
	}
}
