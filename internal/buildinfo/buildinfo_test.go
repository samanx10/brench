package buildinfo

import (
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
)

func fakeBuildInfo(version string, settings map[string]string) func() (*debug.BuildInfo, bool) {
	return func() (*debug.BuildInfo, bool) {
		bi := &debug.BuildInfo{Main: debug.Module{Path: "github.com/samanx10/brench", Version: version}}
		for k, v := range settings {
			bi.Settings = append(bi.Settings, debug.BuildSetting{Key: k, Value: v})
		}
		return bi, true
	}
}

func withBuildInfo(t *testing.T, f func() (*debug.BuildInfo, bool)) {
	t.Helper()
	old := readBuildInfo
	readBuildInfo = f
	t.Cleanup(func() { readBuildInfo = old })
}

func TestResolveLdflagsWin(t *testing.T) {
	withBuildInfo(t, fakeBuildInfo("v9.9.9", map[string]string{
		"vcs.revision": "0123456789abcdef0123", "vcs.time": "2020-01-01T00:00:00Z", "vcs.modified": "true",
	}))
	b := Info{Version: "v0.2.0", Commit: "abc1234", Date: "2026-12-24T00:00:00Z"}.Resolve()
	if b.Version != "v0.2.0" || b.Commit != "abc1234" || b.Date != "2026-12-24T00:00:00Z" || b.Dirty {
		t.Fatalf("ldflags values lost: %+v", b)
	}
	if b.GoVersion != runtime.Version() || b.OS != runtime.GOOS || b.Arch != runtime.GOARCH {
		t.Fatalf("runtime fields: %+v", b)
	}
}

func TestResolveGoInstallFallback(t *testing.T) {
	withBuildInfo(t, fakeBuildInfo("v0.2.0", map[string]string{
		"vcs.revision": "0123456789abcdef0123", "vcs.time": "2026-12-24T10:00:00Z", "vcs.modified": "true",
	}))
	b := Info{}.Resolve()
	if b.Version != "v0.2.0" || b.Commit != "0123456789ab" || b.Date != "2026-12-24T10:00:00Z" || !b.Dirty {
		t.Fatalf("fallback: %+v", b)
	}
	if !strings.HasPrefix(b.Line(), "brench v0.2.0 (commit 0123456789ab-dirty, built 2026-12-24T10:00:00Z, go") {
		t.Fatalf("line %q", b.Line())
	}
}

func TestResolveDevel(t *testing.T) {
	withBuildInfo(t, fakeBuildInfo("(devel)", nil))
	if b := (Info{}).Resolve(); b.Version != "dev" || b.Commit != "" {
		t.Fatalf("devel: %+v", b)
	}
}

func TestUserAgent(t *testing.T) {
	if ua := (Info{Version: "v0.2.0"}).UserAgent(); ua != "brench/v0.2.0" {
		t.Fatalf("ua %q", ua)
	}
	if ua := (Info{}).UserAgent(); ua != "brench/dev" {
		t.Fatalf("ua %q", ua)
	}
}

func TestSetCurrent(t *testing.T) {
	Set(Info{Version: "v1.0.0", GoVersion: "go1.x"})
	t.Cleanup(func() { mu.Lock(); set = false; mu.Unlock() })
	if c := Current(); c.Version != "v1.0.0" {
		t.Fatalf("current %+v", c)
	}
}
