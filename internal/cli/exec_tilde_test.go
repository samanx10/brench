package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A Windows 8.3 short path (C:\Users\RUNNER~1\...) holds a ~: --exec must
// start it, and a cmd command with quoted paths must reach cmd unescaped.
func TestExecTildePath(t *testing.T) {
	if runtime.GOOS == "windows" && needsShell(`C:\Users\RUNNER~1\AppData\server.exe --port 8080`) {
		t.Error("a ~ in a Windows path sends the command to cmd")
	}
	if testing.Short() {
		t.Skip("starts a process")
	}
	dir := filepath.Join(t.TempDir(), "RUNNER~1")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "helper"+filepath.Ext(os.Args[0]))
	copyFile(t, os.Args[0], exe)

	cmds := map[string]string{"direct": fmt.Sprintf("%q -test.run=TestHelperServer -test.count=1", exe)}
	if runtime.GOOS == "windows" {
		// Shell syntax (&) with quoted paths: runs through cmd /s /c.
		cmds["cmd"] = fmt.Sprintf(`"%s" -test.run=TestHelperServer -test.count=1 & rem "a b"`, exe)
	}
	for name, command := range cmds {
		t.Run(name, func(t *testing.T) {
			addr := freeAddr(t)
			t.Setenv("BRENCH_TEST_HELPER_ADDR", addr)
			a, _, errb, _ := loopApp(t, nil)
			code := a.Main([]string{"run", "http://" + addr + "/", "-c", "1", "-d", "1s", "-q", "--exec", command, "--exec-log", filepath.Join(t.TempDir(), "s.log")})
			if code != ExitOK || !strings.Contains(errb.String(), "exec: ready after") {
				t.Fatalf("exit %d: %s", code, errb)
			}
		})
	}
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	in, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}
