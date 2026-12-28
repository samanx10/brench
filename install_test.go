package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// The tests below run scripts/install.sh (Linux, macOS) and
// scripts/install.ps1 (Windows) end to end against a fake GitHub release
// server on 127.0.0.1: the latest-release API, the archives and checksums.txt,
// laid out like github.com/samanx10/brench/releases/download/<tag>/. The
// "brench" in the archives is a small Go program that prints its version.

// fakeRelease serves /api/latest and /download/<tag>/<asset>, and the same
// under GitHub's paths (/repos/OWNER/REPO/releases/latest,
// /OWNER/REPO/releases/download/<tag>/<asset>).
type fakeRelease struct {
	mu     sync.Mutex
	latest string
	files  map[string][]byte // "v0.2.0/checksums.txt" -> bytes
}

func (f *fakeRelease) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	// GitHub's own paths too, for scripts/action/install.sh
	// (GITHUB_API_URL and GITHUB_SERVER_URL point here).
	path := strings.Replace(r.URL.Path, "/samanx10/brench/releases/download/", "/download/", 1)
	if path == "/api/latest" || path == "/repos/samanx10/brench/releases/latest" {
		if f.latest == "" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"tag_name":%q,"html_url":"https://example.invalid/%s"}`, f.latest, f.latest)
		return
	}
	b, ok := f.files[strings.TrimPrefix(path, "/download/")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	_, _ = w.Write(b)
}

// add publishes one release: the archive (tar.gz or zip with the stub binary
// as name) and a checksums.txt that lists it (and a decoy line).
func (f *fakeRelease) add(t *testing.T, tag, archive string, data []byte) {
	t.Helper()
	sum := sha256.Sum256(data)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.files == nil {
		f.files = map[string][]byte{}
	}
	f.files[tag+"/"+archive] = data
	f.files[tag+"/checksums.txt"] = []byte(strings.Repeat("0", 64) + "  brench_other.tar.gz\n" +
		hex.EncodeToString(sum[:]) + "  " + archive + "\n")
}

// tamper flips a byte of a published archive, leaving checksums.txt alone.
func (f *fakeRelease) tamper(tag, archive string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b := append([]byte(nil), f.files[tag+"/"+archive]...)
	b[len(b)/2] ^= 0xff
	f.files[tag+"/"+archive] = b
}

// buildStub compiles a tiny program that answers "version" like brench.
func buildStub(t *testing.T, version, exe string) []byte {
	t.Helper()
	dir := t.TempDir()
	src := `package main

import ("fmt"; "os")

func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println("brench ` + version + ` (stub)")
		return
	}
	os.Exit(2)
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module stub\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, exe)
	cmd := exec.Command("go", "build", "-o", out, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the stub: %v\n%s", err, b)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func tarGz(t *testing.T, bin []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range []struct {
		name string
		mode int64
		data []byte
	}{{"LICENSE", 0o644, []byte("MIT\n")}, {"brench", 0o755, bin}, {"man/brench.1", 0o644, []byte(".TH BRENCH 1\n")}} {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: f.mode, Size: int64(len(f.data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(f.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func zipOf(t *testing.T, bin []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range map[string][]byte{"LICENSE": []byte("MIT\n"), "brench.exe": bin} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// newLocalServer serves h on 127.0.0.1 for the test and returns its URL.
func newLocalServer(t *testing.T, h http.Handler) string {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL
}

func needTools(t *testing.T, tools ...string) {
	t.Helper()
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
}

func TestInstallSh(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is for Linux and macOS (TestInstallPs1 covers Windows)")
	}
	needTools(t, "sh", "curl", "tar", "go")
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skipf("no release build for %s", runtime.GOARCH)
	}
	script, err := filepath.Abs("scripts/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeRelease{latest: "v0.2.0"}
	srvURL := newLocalServer(t, fake)
	name := func(v string) string {
		return "brench_" + v + "_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
	}
	fake.add(t, "v0.2.0", name("0.2.0"), tarGz(t, buildStub(t, "v0.2.0", "brench")))
	fake.add(t, "v0.2.1", name("0.2.1"), tarGz(t, buildStub(t, "v0.2.1", "brench")))

	dir := filepath.Join(t.TempDir(), "bin")
	run := func(tag string, env []string, args ...string) (string, error) {
		cmd := exec.Command("sh", append([]string{script, "--dir", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"BRENCH_API_URL="+srvURL+"/api/latest",
			"BRENCH_DOWNLOAD_URL="+srvURL+"/download/"+tag,
			"BRENCH_ALLOW_HTTP=1",
			"BRENCH_VERSION=",
			"PATH="+os.Getenv("PATH"), // dir is not on it: the PATH note must show
		)
		cmd.Env = append(cmd.Env, env...)
		b, err := cmd.CombinedOutput()
		return string(b), err
	}
	installed := func() string {
		b, err := exec.Command(filepath.Join(dir, "brench"), "version").Output()
		if err != nil {
			return "missing: " + err.Error()
		}
		return strings.TrimSpace(string(b))
	}

	t.Run("dry run changes nothing", func(t *testing.T) {
		out, err := run("v0.2.0", nil, "--dry-run")
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		for _, want := range []string{"release:   v0.2.0", "/download/v0.2.0/" + name("0.2.0"), "checksums.txt", dir + "/brench"} {
			if !strings.Contains(out, want) {
				t.Errorf("dry run output lacks %q:\n%s", want, out)
			}
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("dry run created %s", dir)
		}
	})
	t.Run("version latest is the latest release", func(t *testing.T) {
		// CI files written by brench init ci keep BRENCH_VERSION=latest.
		for _, env := range [][]string{{"BRENCH_VERSION=latest"}, nil} {
			args := []string{"--dry-run"}
			if env == nil {
				args = append(args, "--version", "latest")
			}
			out, err := run("v0.2.0", env, args...)
			if err != nil || !strings.Contains(out, "release:   v0.2.0") {
				t.Fatalf("%v %v\n%s", env, err, out)
			}
		}
	})
	t.Run("latest installs and verifies", func(t *testing.T) {
		out, err := run("v0.2.0", nil)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if !strings.Contains(out, "checksum ok") || !strings.Contains(out, "is not on your PATH") {
			t.Errorf("output:\n%s", out)
		}
		if got := installed(); got != "brench v0.2.0 (stub)" {
			t.Fatalf("installed brench says %q", got)
		}
		if entries, _ := os.ReadDir(dir); len(entries) != 1 {
			t.Errorf("install dir holds %v, want only brench", entries)
		}
	})
	t.Run("pinned upgrade replaces it", func(t *testing.T) {
		out, err := run("v0.2.1", nil, "--version", "0.2.1")
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if got := installed(); got != "brench v0.2.1 (stub)" {
			t.Fatalf("after the upgrade brench says %q", got)
		}
	})
	t.Run("on PATH no note", func(t *testing.T) {
		out, err := run("v0.2.1", []string{"PATH=" + dir + ":" + os.Getenv("PATH")}, "--version", "v0.2.1")
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if strings.Contains(out, "not on your PATH") {
			t.Errorf("PATH note shown although %s is on PATH:\n%s", dir, out)
		}
	})
	t.Run("tampered archive is refused", func(t *testing.T) {
		fake.tamper("v0.2.0", name("0.2.0"))
		out, err := run("v0.2.0", nil, "--version", "v0.2.0")
		if err == nil || !strings.Contains(out, "checksum mismatch") {
			t.Fatalf("want a checksum failure, got err=%v:\n%s", err, out)
		}
		if got := installed(); got != "brench v0.2.1 (stub)" {
			t.Fatalf("a refused download changed the installed brench: %q", got)
		}
	})
	t.Run("plain http needs the test switch", func(t *testing.T) {
		out, err := run("v0.2.1", []string{"BRENCH_ALLOW_HTTP="}, "--version", "v0.2.1", "--dry-run")
		if err == nil || !strings.Contains(out, "refusing plain-http URL") {
			t.Fatalf("want an http refusal, got err=%v:\n%s", err, out)
		}
		out, err = run("v0.2.1", []string{"BRENCH_ALLOW_HTTP="}, "--dry-run")
		if err == nil || !strings.Contains(out, "refusing plain-http URL "+srvURL+"/api/latest") {
			t.Fatalf("want the API URL refused, got err=%v:\n%s", err, out)
		}
	})
	t.Run("bad tags and missing releases", func(t *testing.T) {
		for _, tag := range []string{"v1/../../x", "v0.2.1\n", "v0.2.1 x"} {
			if out, err := run("v0.2.1", nil, "--version", tag, "--dry-run"); err == nil || !strings.Contains(out, "not a release tag") {
				t.Errorf("%q: want a tag refusal, got err=%v:\n%s", tag, err, out)
			}
		}
		if out, err := run("v9.9.9", nil, "--version", "v9.9.9"); err == nil || !strings.Contains(out, "download failed") {
			t.Errorf("want a download failure, got err=%v:\n%s", err, out)
		}
		fake.mu.Lock()
		fake.latest = ""
		fake.mu.Unlock()
		if out, err := run("v0.2.1", nil, "--dry-run"); err == nil || !strings.Contains(out, "could not find the latest release") {
			t.Errorf("want no-release error, got err=%v:\n%s", err, out)
		}
	})
}

// toolDir is a directory of links to the tools install.sh uses, with only
// the downloader dl (curl or wget), so the script takes that path whatever
// else is installed. It skips when a tool is missing.
func toolDir(t *testing.T, dl string) string {
	t.Helper()
	dir := t.TempDir()
	for _, tool := range []string{"sh", dl, "tar", "gzip", "awk", "sed", "grep", "head", "cat", "mkdir", "cp", "chmod", "mv", "rm",
		"mktemp", "uname", "id", "dirname", "sha256sum", "shasum", "openssl", "ssl_client"} {
		p, err := exec.LookPath(tool)
		if err != nil {
			switch tool {
			case "sha256sum", "shasum", "openssl", "gzip", "ssl_client":
				// one checksum tool is enough; busybox tar has gzip built in;
				// busybox wget runs ssl_client (from PATH) for https
				continue
			}
			t.Skipf("%s not on PATH", tool)
		}
		if err := os.Symlink(p, filepath.Join(dir, tool)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// A redirect from the https release to plain http is refused with curl and
// with wget (GNU and busybox): nothing from the http answer is installed,
// and an https-to-https redirect (GitHub's own, to its download host) still
// works. Run with the fake release behind TLS, trusted through the CA file
// each tool reads (WGETRC for GNU wget, SSL_CERT_FILE for curl and busybox).
func TestInstallShRefusesHTTPRedirects(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is for Linux and macOS (TestInstallPs1 covers Windows)")
	}
	needTools(t, "sh", "tar", "go")
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skipf("no release build for %s", runtime.GOARCH)
	}
	script, err := filepath.Abs("scripts/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	archive := "brench_0.3.0_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
	plain := &fakeRelease{}
	plain.add(t, "v0.3.0", archive, tarGz(t, buildStub(t, "v0.3.0 (over http)", "brench")))
	plainURL := newLocalServer(t, plain)
	good := &fakeRelease{}
	good.add(t, "v0.3.0", archive, tarGz(t, buildStub(t, "v0.3.0", "brench")))
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/downgrade/"): // to plain http
			http.Redirect(w, r, plainURL+"/download/"+strings.TrimPrefix(r.URL.Path, "/downgrade/"), http.StatusFound)
		case strings.HasPrefix(r.URL.Path, "/moved/"): // to https, like GitHub's download host
			http.Redirect(w, r, "/download/"+strings.TrimPrefix(r.URL.Path, "/moved/"), http.StatusFound)
		default:
			good.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(tlsSrv.Close)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	var pemBuf bytes.Buffer
	_ = pem.Encode(&pemBuf, &pem.Block{Type: "CERTIFICATE", Bytes: tlsSrv.Certificate().Raw})
	if err := os.WriteFile(ca, pemBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	wgetrc := filepath.Join(t.TempDir(), "wgetrc")
	if err := os.WriteFile(wgetrc, []byte("ca_certificate = "+ca+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, dl := range []string{"curl", "wget"} {
		t.Run(dl, func(t *testing.T) {
			if _, err := exec.LookPath(dl); err != nil {
				t.Skipf("%s not on PATH", dl)
			}
			tools := toolDir(t, dl)
			dir := filepath.Join(t.TempDir(), "bin")
			run := func(path string) (string, error) {
				cmd := exec.Command(filepath.Join(tools, "sh"), script, "--dir", dir, "--version", "v0.3.0")
				cmd.Env = []string{"PATH=" + tools, "HOME=" + t.TempDir(), "TMPDIR=" + t.TempDir(),
					"BRENCH_DOWNLOAD_URL=" + tlsSrv.URL + path + "v0.3.0", "WGETRC=" + wgetrc, "SSL_CERT_FILE=" + ca, "CURL_CA_BUNDLE=" + ca}
				b, err := cmd.CombinedOutput()
				return string(b), err
			}
			out, err := run("/downgrade/")
			if err == nil || strings.Contains(out, "installed") {
				t.Fatalf("an https to http redirect was followed: err=%v\n%s", err, out)
			}
			if dl == "wget" && !strings.Contains(out, "redirected to plain http") {
				t.Errorf("wget: the refusal does not say why:\n%s", out)
			}
			if _, err := os.Stat(filepath.Join(dir, "brench")); err == nil {
				t.Fatal("brench was installed from the http answer")
			}
			out, err = run("/moved/")
			if err != nil || !strings.Contains(out, "checksum ok") {
				t.Fatalf("an https to https redirect: err=%v\n%s", err, out)
			}
			if b, err := exec.Command(filepath.Join(dir, "brench"), "version").Output(); err != nil || strings.TrimSpace(string(b)) != "brench v0.3.0 (stub)" {
				t.Fatalf("installed brench says %q (%v)", b, err)
			}
		})
	}
}

func TestInstallPs1(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("install.ps1 targets Windows")
	}
	needTools(t, "powershell", "go")
	script, err := filepath.Abs(`scripts\install.ps1`)
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeRelease{latest: "v0.2.0"}
	srvURL := newLocalServer(t, fake)
	name := func(v string) string { return "brench_" + v + "_windows_" + runtime.GOARCH + ".zip" }
	fake.add(t, "v0.2.0", name("0.2.0"), zipOf(t, buildStub(t, "v0.2.0", "brench.exe")))
	fake.add(t, "v0.2.1", name("0.2.1"), zipOf(t, buildStub(t, "v0.2.1", "brench.exe")))

	// A scratch key under HKCU stands in for HKCU\Environment.
	envKey := fmt.Sprintf(`Software\brench-install-test-%d`, os.Getpid())
	ps := func(command string) string {
		b, err := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", command).CombinedOutput()
		if err != nil {
			t.Fatalf("powershell %s: %v\n%s", command, err, b)
		}
		return strings.TrimSpace(string(b))
	}
	ps(`$k = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('` + envKey + `'); $k.SetValue('Path', '%USERPROFILE%\keep-me;C:\tools', [Microsoft.Win32.RegistryValueKind]::ExpandString); $k.Close()`)
	t.Cleanup(func() { ps(`[Microsoft.Win32.Registry]::CurrentUser.DeleteSubKeyTree('` + envKey + `', $false)`) })
	readPath := func() string {
		return ps(`$k = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('` + envKey + `'); $k.GetValueKind('Path').ToString() + '|' + $k.GetValue('Path', '', 'DoNotExpandEnvironmentNames')`)
	}

	dir := filepath.Join(t.TempDir(), "brench")
	run := func(tag string, env []string, args ...string) (string, error) {
		cmd := exec.Command("powershell", append([]string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", script, "-Dir", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"BRENCH_API_URL="+srvURL+"/api/latest",
			"BRENCH_DOWNLOAD_URL="+srvURL+"/download/"+tag,
			"BRENCH_ALLOW_HTTP=1",
			"BRENCH_TEST_ENV_KEY="+envKey,
			"BRENCH_VERSION=",
			"BRENCH_ADD_TO_PATH=",
		)
		cmd.Env = append(cmd.Env, env...)
		b, err := cmd.CombinedOutput()
		return string(b), err
	}
	exe := filepath.Join(dir, "brench.exe")
	installed := func() string {
		b, err := exec.Command(exe, "version").Output()
		if err != nil {
			return "missing: " + err.Error()
		}
		return strings.TrimSpace(string(b))
	}
	const origPath = `ExpandString|%USERPROFILE%\keep-me;C:\tools`

	t.Run("dry run changes nothing", func(t *testing.T) {
		out, err := run("v0.2.0", nil, "-DryRun", "-AddToPath")
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		for _, want := range []string{"release:   v0.2.0", "/download/v0.2.0/" + name("0.2.0"), exe, "add to your user PATH (-AddToPath)"} {
			if !strings.Contains(out, want) {
				t.Errorf("dry run output lacks %q:\n%s", want, out)
			}
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("dry run created %s", dir)
		}
		if got := readPath(); got != origPath {
			t.Fatalf("dry run changed PATH: %s", got)
		}
	})
	t.Run("version latest is the latest release", func(t *testing.T) {
		for _, c := range []struct {
			env  []string
			args []string
		}{{[]string{"BRENCH_VERSION=latest"}, []string{"-DryRun"}}, {nil, []string{"-DryRun", "-Version", "latest"}}} {
			out, err := run("v0.2.0", c.env, c.args...)
			if err != nil || !strings.Contains(out, "release:   v0.2.0") {
				t.Fatalf("%v %v: %v\n%s", c.env, c.args, err, out)
			}
		}
	})
	t.Run("no consent leaves PATH alone", func(t *testing.T) {
		out, err := run("v0.2.0", nil)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if !strings.Contains(out, "checksum ok") || !strings.Contains(out, "PATH not changed") {
			t.Errorf("output:\n%s", out)
		}
		if got := installed(); got != "brench v0.2.0 (stub)" {
			t.Fatalf("installed brench says %q", got)
		}
		if got := readPath(); got != origPath {
			t.Fatalf("PATH changed without consent: %s", got)
		}
	})
	// CI runs these tests from PowerShell 7, whose PSModulePath powershell.exe
	// (5.1) inherits: 5.1 then finds PS7's Core-only Microsoft.PowerShell.Utility
	// first, cannot load it, and Get-FileHash is "not recognized". A Core-only
	// stand-in module reproduces that without PS7 installed.
	t.Run("PS7 PSModulePath does not break 5.1", func(t *testing.T) {
		mods := t.TempDir()
		util := filepath.Join(mods, "Microsoft.PowerShell.Utility")
		if err := os.MkdirAll(util, 0o755); err != nil {
			t.Fatal(err)
		}
		manifest := "@{ ModuleVersion='7.0.0.0'; PowerShellVersion='7.0'; CompatiblePSEditions=@('Core'); FunctionsToExport=@(); CmdletsToExport=@('Get-FileHash') }\n"
		if err := os.WriteFile(filepath.Join(util, "Microsoft.PowerShell.Utility.psd1"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		// The stand-in breaks Get-FileHash only when no other Utility command
		// ran first, so also check the script source: no command that 5.1
		// provides from a script module (loaded by autoload, not the snap-in).
		src, err := os.ReadFile(script)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(src), "\n") {
			code, _, _ := strings.Cut(line, "#")
			for _, c := range []string{"Get-FileHash", "Expand-Archive", "Compress-Archive", "Format-Hex", "New-Guid", "Import-PowerShellDataFile", "ConvertFrom-SddlString"} {
				if strings.Contains(code, c) {
					t.Errorf("install.ps1 uses %s, which does not autoload in 5.1 under PS7's PSModulePath: %s", c, strings.TrimSpace(line))
				}
			}
		}
		psmp := mods + `;C:\Program Files\PowerShell\7\Modules;` + os.Getenv("PSModulePath")
		out, err := run("v0.2.0", []string{"PSModulePath=" + psmp}, "-NoPath")
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if !strings.Contains(out, "checksum ok") {
			t.Errorf("output:\n%s", out)
		}
		if got := installed(); got != "brench v0.2.0 (stub)" {
			t.Fatalf("installed brench says %q", got)
		}
	})
	t.Run("AddToPath keeps the raw entries", func(t *testing.T) {
		out, err := run("v0.2.1", nil, "-Version", "0.2.1", "-AddToPath")
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if got := installed(); got != "brench v0.2.1 (stub)" {
			t.Fatalf("after the upgrade brench says %q", got)
		}
		if got, want := readPath(), origPath+";"+dir; got != want {
			t.Fatalf("PATH = %s, want %s", got, want)
		}
		out, err = run("v0.2.1", []string{"BRENCH_ADD_TO_PATH=1"}, "-Version", "v0.2.1")
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if got, want := readPath(), origPath+";"+dir; got != want {
			t.Fatalf("reinstall added PATH twice: %s", got)
		}
	})
	t.Run("tampered archive is refused", func(t *testing.T) {
		fake.tamper("v0.2.0", name("0.2.0"))
		out, err := run("v0.2.0", nil, "-Version", "v0.2.0", "-NoPath")
		if err == nil || !strings.Contains(out, "checksum mismatch") {
			t.Fatalf("want a checksum failure, got err=%v:\n%s", err, out)
		}
		if got := installed(); got != "brench v0.2.1 (stub)" {
			t.Fatalf("a refused download changed the installed brench: %q", got)
		}
	})
	t.Run("plain http needs the test switch", func(t *testing.T) {
		out, err := run("v0.2.1", []string{"BRENCH_ALLOW_HTTP="}, "-Version", "v0.2.1", "-DryRun")
		if err == nil || !strings.Contains(out, "refusing plain-http URL") {
			t.Fatalf("want an http refusal, got err=%v:\n%s", err, out)
		}
	})
	t.Run("bad tag", func(t *testing.T) {
		// a trailing newline too: .NET's $ matches before one
		for _, tag := range []string{`v1\..\x`, "v0.2.1\n"} {
			out, err := run("v0.2.1", nil, "-Version", tag, "-DryRun")
			if err == nil || !strings.Contains(out, "not a release tag") {
				t.Fatalf("%q: want a tag refusal, got err=%v:\n%s", tag, err, out)
			}
		}
	})
}

// install.ps1 refuses a redirect from the https release to plain http, for
// the downloads and the release API (Windows PowerShell 5.1's
// Invoke-WebRequest and Invoke-RestMethod follow one), and still follows
// https-to-https redirects (GitHub's own, to its download host). The fake
// release is behind TLS; the script runs inside a PowerShell whose
// certificate callback trusts that one certificate (by thumbprint), so
// nothing is added to the Windows certificate store. The PATH key is a
// scratch name that does not exist, and -NoPath: the user's PATH is never
// read or written.
func TestInstallPs1RefusesHTTPRedirects(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("install.ps1 targets Windows")
	}
	needTools(t, "powershell", "go")
	script, err := filepath.Abs(`scripts\install.ps1`)
	if err != nil {
		t.Fatal(err)
	}
	archive := "brench_0.3.0_windows_" + runtime.GOARCH + ".zip"
	plain := &fakeRelease{latest: "v0.3.0"}
	plain.add(t, "v0.3.0", archive, zipOf(t, buildStub(t, "v0.3.0 (over http)", "brench.exe")))
	plainURL := newLocalServer(t, plain)
	good := &fakeRelease{latest: "v0.3.0"}
	good.add(t, "v0.3.0", archive, zipOf(t, buildStub(t, "v0.3.0", "brench.exe")))
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/downgrade-api":
			http.Redirect(w, r, plainURL+"/api/latest", http.StatusFound)
		case strings.HasPrefix(r.URL.Path, "/downgrade/"): // to plain http
			http.Redirect(w, r, plainURL+"/download/"+strings.TrimPrefix(r.URL.Path, "/downgrade/"), http.StatusFound)
		case strings.HasPrefix(r.URL.Path, "/moved/"): // to https, a relative Location
			http.Redirect(w, r, "/download/"+strings.TrimPrefix(r.URL.Path, "/moved/"), http.StatusFound)
		case r.URL.Path == "/moved-api":
			http.Redirect(w, r, "/api/latest", http.StatusMovedPermanently)
		default:
			good.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(tlsSrv.Close)
	thumb := strings.ToUpper(hex.EncodeToString(sha1Sum(tlsSrv.Certificate().Raw)))
	trust := `Add-Type -TypeDefinition @"
using System.Net.Security; using System.Security.Cryptography.X509Certificates;
public static class BrenchTestTrust {
  public static string Thumb;
  public static bool Check(object s, X509Certificate c, X509Chain ch, SslPolicyErrors e) { return c != null && new X509Certificate2(c).Thumbprint == Thumb; }
}
"@
[BrenchTestTrust]::Thumb = '` + thumb + `'
[Net.ServicePointManager]::ServerCertificateValidationCallback = [BrenchTestTrust].GetMethod('Check').CreateDelegate([System.Net.Security.RemoteCertificateValidationCallback])
`
	envKey := fmt.Sprintf(`Software\brench-install-test-none-%d`, os.Getpid()) // never created
	dir := filepath.Join(t.TempDir(), "brench")
	run := func(api, download, version string) (string, error) {
		args := ""
		if version != "" {
			args = " -Version '" + version + "'"
		}
		cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command",
			trust+"& '"+script+"' -Dir '"+dir+"' -NoPath"+args)
		cmd.Env = append(os.Environ(),
			"BRENCH_API_URL="+tlsSrv.URL+api,
			"BRENCH_DOWNLOAD_URL="+tlsSrv.URL+download,
			"BRENCH_ALLOW_HTTP=",
			"BRENCH_TEST_ENV_KEY="+envKey,
			"BRENCH_VERSION=",
			"BRENCH_ADD_TO_PATH=",
		)
		b, err := cmd.CombinedOutput()
		return string(b), err
	}
	exe := filepath.Join(dir, "brench.exe")
	installed := func() string {
		b, err := exec.Command(exe, "version").Output()
		if err != nil {
			return "missing"
		}
		return strings.TrimSpace(string(b))
	}

	out, err := run("/api/latest", "/downgrade/v0.3.0", "v0.3.0")
	if err == nil || !strings.Contains(out, "redirected to plain http") {
		t.Fatalf("an https to http redirect of the download was followed: err=%v\n%s", err, out)
	}
	if got := installed(); got != "missing" {
		t.Fatalf("brench was installed from the http answer: %q", got)
	}
	out, err = run("/downgrade-api", "/download/v0.3.0", "")
	if err == nil || !strings.Contains(out, "redirected to plain http") {
		t.Fatalf("an https to http redirect of the release API was followed: err=%v\n%s", err, out)
	}
	if got := installed(); got != "missing" {
		t.Fatalf("brench was installed after the API's http answer: %q", got)
	}
	out, err = run("/moved-api", "/moved/v0.3.0", "")
	if err != nil || !strings.Contains(out, "checksum ok") {
		t.Fatalf("https to https redirects: err=%v\n%s", err, out)
	}
	if got := installed(); got != "brench v0.3.0 (stub)" {
		t.Fatalf("installed brench says %q", got)
	}
}

func sha1Sum(b []byte) []byte {
	s := sha1.Sum(b)
	return s[:]
}
