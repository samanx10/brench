package cli

import (
	"github.com/samanx10/brench/internal/buildinfo"
	"github.com/samanx10/brench/internal/loadtest"
)

// BuildInfo identifies the running binary. Version, Commit and Date come from
// -ldflags "-X main.version=… -X main.commit=… -X main.date=…"; Resolve fills
// the gaps from the build info the Go toolchain embeds.
type BuildInfo = buildinfo.Info

// StampBuild records the binary's build info process-wide: /health reports
// it and every run, vs, llm and agent result carries its version.
func StampBuild(b BuildInfo) {
	buildinfo.Set(b)
	stampEngineVersion(b.Version)
}

// stampEngineVersion makes every result the engine, compare and llm packages
// produce carry the binary's version.
func stampEngineVersion(v string) {
	if v != "" && v != "dev" {
		loadtest.Version = v
	}
}
