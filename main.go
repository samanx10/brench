// Command brench is an honest HTTP benchmarking tool: a CLI for terminals and CI,
// a local web UI (brench serve) and a JSON report format (schema v2).
package main

import (
	"os"

	"github.com/samanx10/brench/internal/cli"
)

// Set at build time, for example:
//
//	go build -ldflags "-X main.version=v0.2.0 -X main.commit=$(git rev-parse --short HEAD) -X main.date=$(date -u +%FT%TZ)"
//
// When unset (go install, go run), brench reads the module version and VCS
// stamp that the Go toolchain embeds in the binary.
var (
	version = ""
	commit  = ""
	date    = ""
)

func main() {
	build := cli.BuildInfo{Version: version, Commit: commit, Date: date}.Resolve()
	cli.StampBuild(build)
	app := cli.New(build, os.Stdout, os.Stderr)
	os.Exit(app.Main(os.Args[1:]))
}
