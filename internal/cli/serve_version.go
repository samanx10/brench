package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/samanx10/brench/internal/server"
)

// serveVersionCheck is brench version --check for the web UI's "Check for
// updates" (GET /api/version/check): the same request to GitHub, made only
// when the page asks, with the sentence the CLI would print.
func (a *App) serveVersionCheck(context.Context) (server.VersionCheck, error) {
	cur := a.build.Version
	res := server.VersionCheck{Version: cur}
	rel, err := latestRelease(a.build.UserAgent())
	if errors.Is(err, errNoRelease) {
		res.Note = "No brench release has been published yet."
		return res, nil
	}
	if err != nil {
		return res, err
	}
	res.Latest, res.URL = rel.Tag, rel.URL
	res.UpdateAvailable = isRelease(cur) && compareSemver(rel.Tag, cur) > 0
	switch {
	case !isRelease(cur):
		res.Note = fmt.Sprintf("This is a development build (%s). The latest release is %s.", cur, rel.Tag)
	case res.UpdateAvailable:
		res.Note = fmt.Sprintf("A newer release is available: %s (you have %s).", rel.Tag, cur)
	case compareSemver(cur, rel.Tag) > 0:
		res.Note = fmt.Sprintf("This build (%s) is newer than the latest release, %s.", cur, rel.Tag)
	default:
		res.Note = fmt.Sprintf("You have the latest release, %s.", rel.Tag)
	}
	return res, nil
}
