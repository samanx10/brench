package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const versionHelp = `Usage:
  brench version [--check] [--json]

Prints the brench version, commit, build date, Go version and platform.

Flags:
      --check   ask GitHub whether a newer release exists (one HTTPS request
                to api.github.com, 3 s timeout). Only when you pass it: brench
                never checks for updates on its own and sends no telemetry.
      --json    print the same fields as JSON (with --check: the latest
                release and whether it is newer)

Examples:
  brench version
  brench version --check
  brench version --json
`

// releasesLatestURL is the GitHub API endpoint brench version --check reads.
// Tests point it at a local server.
var releasesLatestURL = "https://api.github.com/repos/samanx10/brench/releases/latest"

// versionCheckTimeout bounds the whole --check request.
var versionCheckTimeout = 3 * time.Second

const upgradeHint = `Upgrade the way you installed brench:
  install script   rerun it (docs/install.md)
  Homebrew         brew upgrade brench
  Scoop            scoop update brench
  go install       go install github.com/samanx10/brench@latest
  Docker           docker pull ghcr.io/samanx10/brench:latest
`

func (a *App) version(args []string) int {
	check, asJSON := false, false
	for _, arg := range args {
		switch arg {
		case "--check", "-check":
			check = true
		case "--json", "-json":
			asJSON = true
		case "-h", "--help", "-help", "help":
			a.showHelp(versionHelp)
			return ExitOK
		default:
			fmt.Fprintf(a.stderr, "brench version: unknown flag %q\n\n%s", arg, versionHelp)
			return ExitUsage
		}
	}
	if !check {
		if asJSON {
			return a.writeJSON(a.build)
		}
		fmt.Fprintln(a.stdout, a.build.Line())
		return ExitOK
	}

	rel, err := latestRelease(a.build.UserAgent())
	if err != nil && !errors.Is(err, errNoRelease) {
		fmt.Fprintf(a.stderr, "brench version --check: %v\n", err)
		return ExitRunFailed
	}
	res := versionCheck{BuildInfo: a.build}
	if rel != nil {
		res.Latest, res.URL = rel.Tag, rel.URL
		res.UpdateAvailable = isRelease(a.build.Version) && compareSemver(rel.Tag, a.build.Version) > 0
	}
	if asJSON {
		return a.writeJSON(res)
	}
	fmt.Fprintln(a.stdout, a.build.Line())
	cur := a.build.Version
	switch {
	case rel == nil:
		fmt.Fprintln(a.stdout, "No brench release has been published yet.")
	case !isRelease(cur):
		fmt.Fprintf(a.stdout, "This is a development build (%s). The latest release is %s: %s\n", cur, rel.Tag, rel.URL)
	case res.UpdateAvailable:
		fmt.Fprintf(a.stdout, "A newer release is available: %s (you have %s)\n  %s\n\n%s", rel.Tag, cur, rel.URL, upgradeHint)
	case compareSemver(cur, rel.Tag) > 0:
		fmt.Fprintf(a.stdout, "This build (%s) is newer than the latest release, %s.\n", cur, rel.Tag)
	default:
		fmt.Fprintf(a.stdout, "You have the latest release, %s.\n", rel.Tag)
	}
	return ExitOK
}

type versionCheck struct {
	BuildInfo
	Latest          string `json:"latest,omitempty"`
	URL             string `json:"latestUrl,omitempty"`
	UpdateAvailable bool   `json:"updateAvailable"`
}

func (a *App) writeJSON(v any) int {
	enc := json.NewEncoder(a.stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		fmt.Fprintf(a.stderr, "brench version: %v\n", err)
		return ExitRunFailed
	}
	return ExitOK
}

type release struct {
	Tag string `json:"tag_name"`
	URL string `json:"html_url"`
}

var errNoRelease = errors.New("no release published")

// latestRelease asks the GitHub API for the newest published release. It is
// only ever called from brench version --check.
func latestRelease(userAgent string) (*release, error) {
	ctx, cancel := context.WithTimeout(context.Background(), versionCheckTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releasesLatestURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("GitHub did not answer within %s; check your connection or proxy (HTTPS_PROXY)", versionCheckTimeout)
		}
		return nil, fmt.Errorf("could not reach GitHub: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("reading the GitHub answer: %v", err)
	}
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, errNoRelease
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
		return nil, fmt.Errorf("GitHub refused the request (HTTP %d, probably its rate limit for your IP); try again later", resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("GitHub answered HTTP %d", resp.StatusCode)
	}
	var rel release
	if err := json.Unmarshal(body, &rel); err != nil || rel.Tag == "" {
		return nil, fmt.Errorf("unexpected answer from GitHub (no tag_name)")
	}
	if rel.URL == "" {
		rel.URL = "https://github.com/samanx10/brench/releases/tag/" + rel.Tag
	}
	return &rel, nil
}

// isRelease reports whether v looks like a tagged release (v1.2.3 or
// v1.2.3-rc.1) rather than "dev" or a pseudo-version from go install of a
// commit.
func isRelease(v string) bool {
	_, pre, ok := splitSemver(v)
	// Pseudo-versions end in a 14-digit time and a 12-hex commit:
	// v0.0.0-20261224120000-abcdef123456, v0.2.1-0.20261224120000-abcdef123456.
	return ok && !pseudoVersionRE.MatchString(pre)
}

var pseudoVersionRE = regexp.MustCompile(`(^|\.)\d{14}-[0-9a-f]{12}$`)

// splitSemver splits "v1.2.3-rc.1+meta" into [1 2 3] and "rc.1".
func splitSemver(v string) ([3]int, string, bool) {
	var core [3]int
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexByte(v, '+'); i >= 0 {
		v = v[:i]
	}
	pre := ""
	if i := strings.IndexByte(v, '-'); i >= 0 {
		v, pre = v[:i], v[i+1:]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return core, "", false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || !isDigits(p) {
			return core, "", false
		}
		core[i] = n
	}
	return core, pre, true
}

// compareSemver orders two versions by semantic-versioning precedence;
// anything unparsable sorts lowest.
func compareSemver(a, b string) int {
	ca, pa, oka := splitSemver(a)
	cb, pb, okb := splitSemver(b)
	switch {
	case !oka && !okb:
		return 0
	case !oka:
		return -1
	case !okb:
		return 1
	}
	for i := range ca {
		if ca[i] != cb[i] {
			if ca[i] < cb[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case pa == pb:
		return 0
	case pa == "":
		return 1 // a release beats its pre-releases
	case pb == "":
		return -1
	}
	xa, xb := strings.Split(pa, "."), strings.Split(pb, ".")
	for i := 0; i < len(xa) && i < len(xb); i++ {
		if xa[i] == xb[i] {
			continue
		}
		na, ea := strconv.Atoi(xa[i])
		nb, eb := strconv.Atoi(xb[i])
		switch {
		case ea == nil && eb == nil:
			if na < nb {
				return -1
			}
			return 1
		case ea == nil:
			return -1 // numeric identifiers sort before alphanumeric ones
		case eb == nil:
			return 1
		case xa[i] < xb[i]:
			return -1
		default:
			return 1
		}
	}
	switch {
	case len(xa) < len(xb):
		return -1
	case len(xa) > len(xb):
		return 1
	}
	return 0
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
