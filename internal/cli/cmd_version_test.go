package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func withReleasesAPI(t *testing.T, h http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	old := releasesLatestURL
	releasesLatestURL = srv.URL + "/repos/samanx10/brench/releases/latest"
	t.Cleanup(func() { releasesLatestURL = old })
}

func latestIs(tag string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"tag_name":"` + tag + `","html_url":"https://github.com/samanx10/brench/releases/tag/` + tag + `"}`))
	}
}

func TestVersionCheck(t *testing.T) {
	cases := []struct {
		have, latest, want string
		update             bool
	}{
		{"v0.2.0", "v0.3.0", "A newer release is available: v0.3.0 (you have v0.2.0)", true},
		{"v0.2.0", "v0.2.0", "You have the latest release, v0.2.0.", false},
		{"v0.3.0-rc.1", "v0.3.0", "A newer release is available: v0.3.0", true},
		{"v0.4.0", "v0.3.0", "newer than the latest release, v0.3.0", false},
		{"dev", "v0.3.0", "This is a development build (dev). The latest release is v0.3.0", false},
		{"v0.0.0-20261224120000-abcdef123456", "v0.3.0", "development build", false},
	}
	for _, c := range cases {
		t.Run(c.have, func(t *testing.T) {
			var ua string
			withReleasesAPI(t, func(w http.ResponseWriter, r *http.Request) {
				ua = r.Header.Get("User-Agent")
				latestIs(c.latest)(w, r)
			})
			a, out, errb, _ := testApp(t)
			a.build.Version = c.have
			if code := a.Main([]string{"version", "--check"}); code != ExitOK {
				t.Fatalf("exit %d: %s", code, errb)
			}
			if !strings.Contains(out.String(), c.want) {
				t.Fatalf("output %q, want %q", out, c.want)
			}
			if strings.Contains(out.String(), "brew upgrade") != c.update {
				t.Fatalf("upgrade hint shown=%v, want %v: %s", !c.update, c.update, out)
			}
			if ua != "brench/"+c.have {
				t.Fatalf("User-Agent %q", ua)
			}

			a, out, _, _ = testApp(t)
			a.build.Version = c.have
			if code := a.Main([]string{"version", "--check", "--json"}); code != ExitOK {
				t.Fatalf("json exit %d", code)
			}
			var got struct {
				Version, Latest string
				UpdateAvailable bool
			}
			if err := json.Unmarshal(out.Bytes(), &got); err != nil {
				t.Fatalf("json: %v: %s", err, out)
			}
			if got.Version != c.have || got.Latest != c.latest || got.UpdateAvailable != c.update {
				t.Fatalf("json %+v", got)
			}
		})
	}
}

func TestVersionCheckNoReleaseAndErrors(t *testing.T) {
	withReleasesAPI(t, func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	a, out, _, _ := testApp(t)
	if code := a.Main([]string{"version", "--check"}); code != ExitOK || !strings.Contains(out.String(), "No brench release has been published yet") {
		t.Fatalf("404: exit %d, %s", code, out)
	}

	withReleasesAPI(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) })
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"version", "--check"}); code != ExitRunFailed || !strings.Contains(errb.String(), "rate limit") {
		t.Fatalf("403: exit %d, %s", code, errb)
	}

	old := versionCheckTimeout
	versionCheckTimeout = 50 * time.Millisecond
	t.Cleanup(func() { versionCheckTimeout = old })
	release := make(chan struct{})
	withReleasesAPI(t, func(w http.ResponseWriter, r *http.Request) { <-release })
	defer close(release)
	a, _, errb, _ = testApp(t)
	if code := a.Main([]string{"version", "--check"}); code != ExitRunFailed || !strings.Contains(errb.String(), "did not answer within") {
		t.Fatalf("timeout: exit %d, %s", code, errb)
	}
}

func TestVersionFlags(t *testing.T) {
	a, out, _, _ := testApp(t)
	if code := a.Main([]string{"version", "--json"}); code != ExitOK || !strings.Contains(out.String(), `"version": "v0.0.0-test"`) || !strings.Contains(out.String(), `"os": "testos"`) {
		t.Fatalf("--json: exit %d, %s", code, out)
	}
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"version", "--nope"}); code != ExitUsage || !strings.Contains(errb.String(), "--check") {
		t.Fatalf("--nope: exit %d, %s", code, errb)
	}
	a, out, _, _ = testApp(t)
	if code := a.Main([]string{"help", "version"}); code != ExitOK || !strings.Contains(out.String(), "never checks for updates on its own") {
		t.Fatalf("help version: %s", out)
	}
}

func TestCompareSemver(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"v1.0.0", "v1.0.0", 0}, {"v1.0.1", "v1.0.0", 1}, {"v1.10.0", "v1.9.0", 1},
		{"v1.0.0-rc.1", "v1.0.0", -1}, {"v1.0.0-rc.2", "v1.0.0-rc.10", -1},
		{"v1.0.0-alpha", "v1.0.0-1", 1}, {"v1.0.0-rc", "v1.0.0-rc.1", -1},
		{"dev", "v0.1.0", -1}, {"0.2.0", "v0.2.0", 0}, {"v1.0.0+meta", "v1.0.0", 0},
	} {
		if got := compareSemver(c.a, c.b); got != c.want {
			t.Errorf("compareSemver(%s, %s) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}
