package loadtest

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func privateBlockedClient() *http.Client {
	cfg := normalizeConfig(models.TestConfig{TimeoutSeconds: 2}, models.DefaultLimits())
	return newHTTPClient(cfg, models.DefaultLimits(), 1, nil, 0)
}

// The dialer must refuse private addresses even when the URL has a name
// (validation can be skipped by a failed lookup or a rebinding DNS server).
func TestDialerBlocksNamesResolvingToPrivate(t *testing.T) {
	srv := okServer(t)
	byName := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	for _, u := range []string{srv.URL, byName} {
		_, err := privateBlockedClient().Get(u)
		if err == nil || !errors.Is(err, errPrivateAddress) {
			t.Fatalf("%s: err %v, want the private-address block", u, err)
		}
		if got := categorizeError(err); got != "blocked: private address" {
			t.Fatalf("category %q", got)
		}
	}
}

func TestRedirectToPrivateIsRefused(t *testing.T) {
	c := privateBlockedClient()
	for _, target := range []string{"http://127.0.0.1:8080/admin", "http://169.254.169.254/latest/meta-data", "http://localhost/", "http://10.1.2.3/"} {
		u, _ := url.Parse(target)
		if err := c.CheckRedirect(&http.Request{URL: u}, []*http.Request{{}}); !errors.Is(err, errPrivateAddress) {
			t.Fatalf("redirect to %s: %v", target, err)
		}
	}
	u, _ := url.Parse("file:///etc/passwd")
	if err := c.CheckRedirect(&http.Request{URL: u}, []*http.Request{{}}); err == nil {
		t.Fatal("redirect to file:// accepted")
	}
	u, _ = url.Parse("https://example.com/next")
	if err := c.CheckRedirect(&http.Request{URL: u}, []*http.Request{{}}); err != nil {
		t.Fatalf("public redirect refused: %v", err)
	}
}

func TestAssertionsV2Gates(t *testing.T) {
	a := &models.Assertions{MaxP999Ms: 50, MinRPS: 1000}
	snap := models.MetricsSnapshot{TotalRequests: 100, RequestsPerSecond: 500}
	res := EvaluateAssertions(a, snap, models.LatencyStats{P999: 80}, 100)
	if res.Passed || len(res.Failures) != 2 {
		t.Fatalf("got %+v", res)
	}
	snap.RequestsPerSecond = 1500
	if res := EvaluateAssertions(a, snap, models.LatencyStats{P999: 40}, 100); !res.Passed {
		t.Fatalf("got %+v", res)
	}
}
