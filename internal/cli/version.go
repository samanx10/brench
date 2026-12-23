package cli

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
)

// BuildInfo identifies the running binary. Version, Commit and Date come from
// -ldflags "-X main.version=… -X main.commit=… -X main.date=…"; Resolve fills
// the gaps from the build info the Go toolchain embeds.
type BuildInfo struct {
	Version   string
	Commit    string
	Date      string
	Dirty     bool
	GoVersion string
	OS        string
	Arch      string
}

// Resolve fills empty fields from runtime/debug build info and the runtime.
func (b BuildInfo) Resolve() BuildInfo {
	if info, ok := debug.ReadBuildInfo(); ok {
		if b.Version == "" && info.Main.Version != "" && info.Main.Version != "(devel)" {
			b.Version = info.Main.Version
		}
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				if b.Commit == "" {
					b.Commit = s.Value
				}
			case "vcs.time":
				if b.Date == "" {
					b.Date = s.Value
				}
			case "vcs.modified":
				b.Dirty = s.Value == "true"
			}
		}
	}
	if b.Version == "" {
		b.Version = "dev"
	}
	if len(b.Commit) > 12 {
		b.Commit = b.Commit[:12]
	}
	b.GoVersion = runtime.Version()
	b.OS = runtime.GOOS
	b.Arch = runtime.GOARCH
	return b
}

// Line is the one-line form printed by `brench version`.
func (b BuildInfo) Line() string {
	var parts []string
	if b.Commit != "" {
		c := "commit " + b.Commit
		if b.Dirty {
			c += "-dirty"
		}
		parts = append(parts, c)
	}
	if b.Date != "" {
		parts = append(parts, "built "+b.Date)
	}
	parts = append(parts, b.GoVersion, b.OS+"/"+b.Arch)
	return fmt.Sprintf("brench %s (%s)", b.Version, strings.Join(parts, ", "))
}
