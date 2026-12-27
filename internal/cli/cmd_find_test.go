package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/find"
)

func TestFindUsage(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private"}, "--slo is required"},
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private", "--slo", "p99<1s", "--rate", "100"}, "--rate is a brench run flag find does not use"},
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private", "--slo", "p99<1s", "-d", "5s"}, "--duration is a brench run flag find does not use"},
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private", "--slo", "p99<1s", "--stages", "1s:10"}, "--stages is a brench run flag"},
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private", "--slo", "rps>10"}, "find sets the rate"},
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private", "--slo", "p99<1s", "--start", "0"}, "invalid value \"0\" for --start"},
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private", "--slo", "p99<1s", "--max", "20000"}, "over the rate limit of 10000"},
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private", "--slo", "p99<1s", "--start", "500", "--max", "100"}, "--max 100 is below --start 500"},
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private", "--slo", "p99<1s", "--precision", "90%"}, "--precision must be between"},
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private", "--slo", "p99<1s", "-o", "html"}, "-o \"html\": give a format (json, md, text)"},
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private", "--slo", "p99<1s", "--step-duration"}, "flag --step-duration needs a value"},
		{[]string{"find", "http://127.0.0.1:1/", "--allow-private", "--slo", "p99<1s", "--stpe-duration", "5s"}, "step-duration"},
		{[]string{"find", "http://127.0.0.1:1/", "--slo", "p99<1s"}, "allow-private"},
	}
	for _, tc := range cases {
		a, out, errb := gateApp()
		if code := a.Main(tc.args); code != ExitUsage {
			t.Errorf("%v: exit %d, want 2\n%s%s", tc.args, code, out, errb)
			continue
		}
		if !strings.Contains(errb.String(), tc.want) {
			t.Errorf("%v: stderr %q missing %q", tc.args, errb.String(), tc.want)
		}
	}
	a, out, _ := gateApp()
	if code := a.Main([]string{"find", "--help"}); code != ExitOK || !strings.Contains(out.String(), "Usage: brench find URL --slo LIST") {
		t.Errorf("find --help: exit %d\n%s", code, out)
	}
	a, out, _ = gateApp()
	if code := a.Main([]string{"help", "find"}); code != ExitOK || !strings.Contains(out.String(), "--step-duration D") {
		t.Errorf("help find: exit %d\n%s", code, out)
	}
}

// A target that answers at once below 120 req/s and in 300 ms above it: the
// search must bracket 120 and exit 0 with the steps in JSON.
func TestFindAgainstServer(t *testing.T) {
	if testing.Short() {
		t.Skip("runs several 1 s steps")
	}
	// The server counts the requests of the last second: over 120 it is slow.
	var mu sync.Mutex
	var seen []time.Time
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		now := time.Now()
		seen = append(seen, now)
		for len(seen) > 0 && now.Sub(seen[0]) > time.Second {
			seen = seen[1:]
		}
		slow := len(seen) > 120
		mu.Unlock()
		if slow {
			time.Sleep(300 * time.Millisecond)
		}
		w.Write([]byte("ok"))
	}))
	defer srv.Close()
	a, out, errb := gateApp()
	code := a.Main([]string{"find", srv.URL, "--allow-private", "--slo", "p99<150ms", "--start", "40", "--max", "400",
		"--step-duration", "1s", "--warmup", "1s", "--precision", "20%", "-o", "json"})
	if code != ExitOK {
		t.Fatalf("exit %d\n%s", code, errb)
	}
	var r find.Result
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if r.Status != find.StatusFound || r.Sustains < 20 || r.Sustains > 160 || r.StepSeconds != 1 || r.WarmupSec != 1 {
		t.Fatalf("status %s sustains %d steps %+v", r.Status, r.Sustains, r.Steps)
	}
	if !strings.Contains(errb.String(), "brench find: "+srv.URL) || !strings.Contains(errb.String(), "Verdict: Sustains") {
		t.Errorf("stderr:\n%s", errb)
	}
}
