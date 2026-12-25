package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestActionInstall runs the action's download step (scripts/action/install.sh)
// against the fake release server: the newest release, a pinned tag, the tag
// from `uses: ...@vX`, a tampered archive, a missing checksums.txt, no release
// at all (falls back to building from source) and version: source.
func TestActionInstall(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not on PATH")
	}
	if runtime.GOOS == "windows" && strings.Contains(strings.ToLower(bash), `\windows\system32`) {
		t.Skip("bash on PATH is WSL's launcher, not Git Bash")
	}
	needTools(t, "curl", "go")
	runnerOS, ext, exe := map[string]string{"linux": "Linux", "darwin": "macOS", "windows": "Windows"}[runtime.GOOS], "tar.gz", "brench"
	if runnerOS == "" {
		t.Skipf("no runner OS for %s", runtime.GOOS)
	}
	runnerArch := map[string]string{"amd64": "X64", "arm64": "ARM64"}[runtime.GOARCH]
	if runnerArch == "" {
		t.Skipf("no release build for %s", runtime.GOARCH)
	}
	if runtime.GOOS == "windows" {
		ext, exe = "zip", "brench.exe"
	}
	name := func(v string) string { return "brench_" + v + "_" + runtime.GOOS + "_" + runtime.GOARCH + "." + ext }
	pack := func(v string) []byte {
		bin := buildStub(t, v, exe)
		if ext == "zip" {
			return zipOf(t, bin)
		}
		return tarGz(t, bin)
	}
	fake := &fakeRelease{latest: "v0.2.0"}
	srv := newLocalServer(t, fake)
	fake.add(t, "v0.2.0", name("0.2.0"), pack("v0.2.0"))
	fake.add(t, "v0.3.0", name("0.3.0"), pack("v0.3.0"))

	type result struct {
		out, outputs, env string
		err               error
	}
	run := func(version, actionRef string) result {
		dir := t.TempDir()
		ghOut, ghEnv := filepath.Join(dir, "output"), filepath.Join(dir, "env")
		cmd := exec.Command(bash, "scripts/action/install.sh")
		cmd.Env = append(os.Environ(),
			"VERSION="+version, "ACTION_REF="+actionRef,
			"BIN_DIR="+filepath.ToSlash(filepath.Join(dir, "bin")),
			"RUNNER_OS="+runnerOS, "RUNNER_ARCH="+runnerArch,
			"GH_TOKEN=", "GITHUB_API_URL="+srv, "GITHUB_SERVER_URL="+srv,
			"GITHUB_OUTPUT="+filepath.ToSlash(ghOut), "GITHUB_ENV="+filepath.ToSlash(ghEnv))
		b, err := cmd.CombinedOutput()
		o, _ := os.ReadFile(ghOut)
		e, _ := os.ReadFile(ghEnv)
		return result{string(b), string(o), string(e), err}
	}
	check := func(t *testing.T, r result, installed bool, tag, versionLine string) {
		t.Helper()
		if r.err != nil {
			t.Fatalf("install.sh: %v\n%s", r.err, r.out)
		}
		if want := "installed=" + map[bool]string{true: "true", false: "false"}[installed]; !strings.Contains(r.outputs, want) {
			t.Fatalf("outputs %q lack %s\n%s", r.outputs, want, r.out)
		}
		if tag != "" && !strings.Contains(r.outputs, "tag="+tag) {
			t.Errorf("outputs %q lack tag=%s", r.outputs, tag)
		}
		if versionLine != "" && !strings.Contains(r.out, versionLine) {
			t.Errorf("output lacks %q:\n%s", versionLine, r.out)
		}
		if installed && !strings.Contains(r.env, "BRENCH=") {
			t.Errorf("GITHUB_ENV %q has no BRENCH=", r.env)
		}
	}

	t.Run("latest", func(t *testing.T) {
		r := run("latest", "main")
		check(t, r, true, "v0.2.0", "brench v0.2.0 (stub)")
		if !strings.Contains(r.out, "verified "+name("0.2.0")+" sha256") {
			t.Errorf("no checksum line:\n%s", r.out)
		}
	})
	t.Run("pinned", func(t *testing.T) { check(t, run("v0.3.0", "main"), true, "v0.3.0", "brench v0.3.0 (stub)") })
	t.Run("uses ref tag", func(t *testing.T) { check(t, run("latest", "v0.3.0"), true, "v0.3.0", "brench v0.3.0 (stub)") })
	t.Run("source", func(t *testing.T) { check(t, run("source", ""), false, "", "") })
	t.Run("no such release builds from source", func(t *testing.T) {
		check(t, run("v9.9.9", ""), false, "", "no release archive")
	})
	t.Run("tampered archive fails", func(t *testing.T) {
		fake.tamper("v0.3.0", name("0.3.0"))
		r := run("v0.3.0", "")
		if r.err == nil || !strings.Contains(r.out, "checksum mismatch") || strings.Contains(r.outputs, "installed=true") {
			t.Fatalf("want a checksum failure, got err=%v outputs=%q:\n%s", r.err, r.outputs, r.out)
		}
	})
	t.Run("missing checksums fails", func(t *testing.T) {
		fake.mu.Lock()
		delete(fake.files, "v0.2.0/checksums.txt")
		fake.mu.Unlock()
		r := run("v0.2.0", "")
		if r.err == nil || !strings.Contains(r.out, "no checksums.txt") {
			t.Fatalf("want a refusal, got err=%v:\n%s", r.err, r.out)
		}
	})
	t.Run("no release yet builds from source", func(t *testing.T) {
		fake.mu.Lock()
		fake.latest = ""
		fake.mu.Unlock()
		check(t, run("latest", "main"), false, "", "has no published release yet")
	})
}
