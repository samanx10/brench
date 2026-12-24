// Separate module so the pseudo-console harness's golang.org/x/sys dependency
// never reaches the brench binary.
module github.com/samanx10/brench/scripts/ttycheck

go 1.27.5

require golang.org/x/sys v0.51.0
