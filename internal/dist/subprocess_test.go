package dist

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// TestStdioAgentSubprocess builds the real binary and runs two
// `brench agent --stdio` children, exactly as ssh would start them.
func TestStdioAgentSubprocess(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := filepath.Join(t.TempDir(), "brench")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Dir = filepath.Join("..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	srv, hits := target(t)
	var eps []Endpoint
	for _, name := range []string{"child1", "child2"} {
		ep, err := SpawnCommand(name, os.Stderr, bin, "agent", "--stdio", "--allow-private")
		if err != nil {
			t.Fatal(err)
		}
		eps = append(eps, ep)
	}
	cfg := baseConfig(srv.URL)
	res, err := Run(context.Background(), "sub", cfg, eps, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var sum int64
	for _, a := range res.Agents {
		if a.Status != "completed" {
			t.Fatalf("agent %+v", a)
		}
		sum += a.Requests
	}
	if res.Final.Metrics.TotalRequests != sum || sum == 0 || hits.Load() < sum {
		t.Fatalf("merged %d, agents %d, server saw %d", res.Final.Metrics.TotalRequests, sum, hits.Load())
	}
	// Run closed the endpoints, which waits for the children to exit.
	for _, ep := range eps {
		if p := ep.RW.(*procRW); p.cmd.ProcessState == nil || !p.cmd.ProcessState.Exited() {
			t.Fatalf("%s still running", ep.Name)
		}
	}
}
