package cli

import (
	"errors"
	"os"
	"testing"
)

// TestMain keeps every test away from the real run history: with no user
// config dir, runs are not saved unless a test sets STORE_PATH or
// userConfigDir itself, and --open never starts a browser.
func TestMain(m *testing.M) {
	userConfigDir = func() (string, error) { return "", errors.New("no user config dir in tests") }
	openBrowser = func(string) error { return errors.New("no browser in tests") }
	os.Exit(m.Run())
}
