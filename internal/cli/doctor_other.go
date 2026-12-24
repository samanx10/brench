//go:build !unix

package cli

// fdLimit: Windows has no per-process descriptor limit like ulimit -n.
func fdLimit() (soft, hard uint64, err error) { return 0, 0, errFDNotApplicable }
