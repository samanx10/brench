package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// --open shows a report or the web UI in the default browser. Only local
// targets are opened (a file brench wrote, or the 127.0.0.1 web UI), and
// never in CI or without a display: then brench prints what to open
// instead.

// openBrowser starts the platform's opener for target; tests replace it.
var openBrowser = func(target string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	case "darwin":
		cmd = exec.Command("open", target)
	default:
		cmd = exec.Command("xdg-open", target)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// headlessReason says why no browser can be opened here, "" when one can.
func (a *App) headlessReason() string {
	switch {
	case truthy(a.getenv("CI")) || a.getenv("GITHUB_ACTIONS") == "true" || a.getenv("GITLAB_CI") != "" || a.getenv("BUILDKITE") != "":
		return "this is a CI job"
	case truthy(a.getenv("BRENCH_NO_OPEN")):
		return "BRENCH_NO_OPEN is set"
	case runtime.GOOS == "linux" && a.getenv("DISPLAY") == "" && a.getenv("WAYLAND_DISPLAY") == "":
		return "there is no display (DISPLAY is not set)"
	case runtime.GOOS != "windows" && runtime.GOOS != "darwin" && a.getenv("SSH_CONNECTION") != "" && a.getenv("DISPLAY") == "":
		return "this is an SSH session"
	}
	return ""
}

// open opens a file or a local URL in the browser, or says why it did not
// and what to open by hand. It never fails the command.
func (a *App) open(target string) {
	shown := target
	if !strings.Contains(target, "://") {
		if abs, err := filepath.Abs(target); err == nil {
			target, shown = abs, abs
		}
	}
	if why := a.headlessReason(); why != "" {
		fmt.Fprintf(a.stderr, "note: not opening a browser (%s); open %s yourself\n", why, shown)
		return
	}
	if err := openBrowser(target); err != nil {
		fmt.Fprintf(a.stderr, "note: could not open a browser (%v); open %s yourself\n", err, shown)
		return
	}
	fmt.Fprintf(a.stderr, "opened %s\n", shown)
}

// reportFile is where --open writes an HTML report that has no other home:
// reports/<short id>.html next to the run history (or the temp folder).
func (a *App) reportFile(shortID string) string {
	dir := os.TempDir()
	if p := a.defaultStore().Path; p != "" {
		dir = filepath.Dir(p)
	}
	return filepath.Join(dir, "reports", "run-"+shortID+".html")
}
