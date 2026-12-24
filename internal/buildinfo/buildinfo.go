// Package buildinfo identifies the running brench binary: version, commit,
// build date, Go version and platform.
//
// Release builds stamp Version, Commit and Date with -ldflags (see main.go,
// the Makefile and .goreleaser.yaml). Builds without ldflags (go install,
// go run) fall back to the module version and VCS stamp the Go toolchain
// embeds, read with runtime/debug.
package buildinfo

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
)

// Info identifies a brench binary. The JSON form is served by /health.
type Info struct {
	Version   string `json:"version"`
	Commit    string `json:"commit,omitempty"`
	Date      string `json:"date,omitempty"`
	Dirty     bool   `json:"dirty,omitempty"`
	GoVersion string `json:"goVersion"`
	OS        string `json:"os"`
	Arch      string `json:"arch"`
}

// readBuildInfo is replaced in tests.
var readBuildInfo = debug.ReadBuildInfo

// Resolve fills empty fields from runtime/debug build info and the runtime.
// Values set by -ldflags always win over the embedded VCS stamp.
func (b Info) Resolve() Info {
	if info, ok := readBuildInfo(); ok {
		if b.Version == "" && info.Main.Version != "" && info.Main.Version != "(devel)" {
			b.Version = info.Main.Version
		}
		stamped := b.Commit != ""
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
				if !stamped {
					b.Dirty = s.Value == "true"
				}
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
func (b Info) Line() string {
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

// UserAgent is the User-Agent brench sends when the user sets none, so the
// owner of a target can tell benchmark traffic apart in their logs.
func (b Info) UserAgent() string {
	v := b.Version
	if v == "" {
		v = "dev"
	}
	return "brench/" + v
}

var (
	mu      sync.RWMutex
	current Info
	set     bool
)

// Set records the binary's resolved build info for packages that cannot get
// it passed in (the HTTP server's /health endpoint). main calls it once.
func Set(b Info) {
	mu.Lock()
	current, set = b, true
	mu.Unlock()
}

// Current returns what Set recorded, or the resolved defaults when Set was
// never called (tests, library use).
func Current() Info {
	mu.RLock()
	b, ok := current, set
	mu.RUnlock()
	if !ok {
		return Info{}.Resolve()
	}
	return b
}
