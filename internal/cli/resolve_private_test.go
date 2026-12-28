package cli

import (
	"strings"
	"testing"
)

// --resolve HOST:PORT:127.0.0.1 without --allow-private ran the whole
// duration and reported 100% "blocked: private address"; it is now refused
// before the run, with the usage exit code the URL check uses.
func TestResolveToPrivateAddressIsRefusedUpFront(t *testing.T) {
	a, out, errb, _ := testApp(t)
	code := a.Main([]string{"run", "http://example.com/", "--resolve", "example.com:80:127.0.0.1", "-d", "1s", "-q"})
	if code != ExitUsage || !strings.Contains(errb.String(), "--allow-private") {
		t.Fatalf("exit %d, stderr %s, stdout %s", code, errb.String(), out.String())
	}
}

// A blocked loopback target is followed by the same command with
// --allow-loopback (enough for this machine), ready to copy; a private
// network target under --allow-loopback gets --allow-private in its place.
func TestPrivateTargetPrintsRetry(t *testing.T) {
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"http://127.0.0.1:19849/a?b=1&c=2", "-d", "1s"}); code != ExitUsage {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	want := "If the server is yours:\n  brench run 'http://127.0.0.1:19849/a?b=1&c=2' -d 1s --allow-loopback\n"
	if !strings.Contains(errb.String(), want) {
		t.Fatalf("no retry line in %q", errb.String())
	}
	a, _, errb, _ = testApp(t)
	if code := a.Main([]string{"http://10.0.0.1/", "--allow-loopback", "-d", "1s"}); code != ExitUsage {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if want := "If the server is yours:\n  brench run http://10.0.0.1/ -d 1s --allow-private\n"; !strings.Contains(errb.String(), want) {
		t.Fatalf("no private retry line in %q", errb.String())
	}
}
