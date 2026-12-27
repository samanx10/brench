package cli

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// The web UI's update check says what brench version --check says.
func TestServeVersionCheck(t *testing.T) {
	cases := []struct {
		have, latest, want string
		update             bool
	}{
		{"v0.2.0", "v0.3.0", "A newer release is available: v0.3.0 (you have v0.2.0).", true},
		{"v0.2.0", "v0.2.0", "You have the latest release, v0.2.0.", false},
		{"v0.4.0", "v0.3.0", "This build (v0.4.0) is newer than the latest release, v0.3.0.", false},
		{"dev", "v0.3.0", "This is a development build (dev). The latest release is v0.3.0.", false},
	}
	for _, c := range cases {
		t.Run(c.have, func(t *testing.T) {
			withReleasesAPI(t, latestIs(c.latest))
			a, _, _, _ := testApp(t)
			a.build.Version = c.have
			res, err := a.serveVersionCheck(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if res.Note != c.want || res.UpdateAvailable != c.update || res.Latest != c.latest || !strings.HasSuffix(res.URL, c.latest) {
				t.Fatalf("got %+v", res)
			}
		})
	}
	t.Run("no release", func(t *testing.T) {
		withReleasesAPI(t, func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
		a, _, _, _ := testApp(t)
		res, err := a.serveVersionCheck(context.Background())
		if err != nil || res.Note != "No brench release has been published yet." {
			t.Fatalf("%+v %v", res, err)
		}
	})
	t.Run("GitHub refuses", func(t *testing.T) {
		withReleasesAPI(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) })
		a, _, _, _ := testApp(t)
		if _, err := a.serveVersionCheck(context.Background()); err == nil || !strings.Contains(err.Error(), "rate limit") {
			t.Fatalf("err %v", err)
		}
	})
}
