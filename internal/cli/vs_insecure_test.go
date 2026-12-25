package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// vs -k on https targets records environment.insecureTls and says so.
func TestVsInsecureIsRecorded(t *testing.T) {
	if testing.Short() {
		t.Skip("real comparison")
	}
	mk := func() *httptest.Server {
		s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		t.Cleanup(s.Close)
		return s
	}
	x, y := mk(), mk()
	jsonPath := filepath.Join(t.TempDir(), "vs.json")
	a, out, errb, _ := testApp(t)
	if code := a.Main([]string{"vs", x.URL, y.URL, "--allow-private", "-k", "-c", "1", "--rounds", "2", "--round", "1s", "--json", jsonPath}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, errb.String())
	}
	raw, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatal(err)
	}
	var c models.Comparison
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	if c.Environment == nil || !c.Environment.InsecureTLS {
		t.Fatalf("environment %+v", c.Environment)
	}
	if !strings.Contains(out.String(), "certificate checks") {
		t.Errorf("report does not say certificate checks were off:\n%s", out.String())
	}
}
