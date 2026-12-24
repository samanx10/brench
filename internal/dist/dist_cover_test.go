package dist

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

func TestSplitConfigConservesTotals(t *testing.T) {
	// For every split the per-agent shares add up exactly to the requested
	// totals, differ by at most one, and never exceed a cap.
	for n := 1; n <= 7; n++ {
		for _, total := range []int{0, n, n + 1, 2*n - 1, 100, 1001} {
			cfg := models.TestConfig{RequestsPerSecond: total, Workers: total, MaxInFlight: total}
			parts, err := SplitConfig(cfg, n)
			if err != nil {
				t.Fatalf("n=%d total=%d: %v", n, total, err)
			}
			var rate, workers, mif, lo, hi int
			lo = 1 << 30
			for _, p := range parts {
				rate += p.RequestsPerSecond
				workers += p.Workers
				mif += p.MaxInFlight
				lo, hi = min(lo, p.RequestsPerSecond), max(hi, p.RequestsPerSecond)
			}
			if rate != total || workers != total || mif != total || hi-lo > 1 {
				t.Fatalf("n=%d total=%d: rate %d workers %d mif %d spread %d", n, total, rate, workers, mif, hi-lo)
			}
		}
	}
	if _, err := SplitConfig(models.TestConfig{}, 0); err == nil {
		t.Fatal("zero agents must fail")
	}
	if _, err := SplitConfig(models.TestConfig{Workers: 2}, 3); err == nil {
		t.Fatal("2 workers across 3 agents must fail")
	}
	// A max-in-flight cap below the agent count would be exceeded (each
	// agent gets at least 1), so it is refused with a hint.
	if _, err := SplitConfig(models.TestConfig{RequestsPerSecond: 300, MaxInFlight: 2}, 3); err == nil || !strings.Contains(err.Error(), "raise it to 3 or more") {
		t.Fatalf("max in flight 2 across 3 agents: %v", err)
	}
}

func TestAgentSpecString(t *testing.T) {
	s, err := ParseAgents("ssh://ops@box:22,ssh://box2,10.0.0.1:9000,[::1]:9001")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"ssh://ops@box", "ssh://box2", "10.0.0.1:9000", "[::1]:9001"}
	for i, sp := range s {
		if sp.String() != want[i] {
			t.Errorf("spec %d = %q, want %q", i, sp.String(), want[i])
		}
	}
	if _, err := ParseAgents(" , ,"); err == nil {
		t.Fatal("only separators must fail")
	}
}

func TestCheckListenAddr(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1:1": true, "localhost:1": true, "[::1]:1": true, "127.0.0.2:1": true,
		"0.0.0.0:1": false, ":1": false, "10.0.0.5:1": false, "[::]:1": false, "example.com:1": false,
	} {
		got, err := CheckListenAddr(addr)
		if err != nil || got != want {
			t.Errorf("%s: loopback=%v err=%v, want %v", addr, got, err, want)
		}
	}
	if _, err := CheckListenAddr("no-port"); err == nil {
		t.Fatal("an address without a port must fail")
	}
	if err := ListenAndServe(context.Background(), ListenOptions{Addr: "0.0.0.0:0", AgentOptions: AgentOptions{Token: "t"}}); !errors.Is(err, ErrPublicListen) {
		t.Fatalf("public listen without opt-in: %v", err)
	}
}

type closer struct{ closed chan struct{} }

func (c closer) Close() error { close(c.closed); return nil }

func TestWithContextUnblocksOnCancel(t *testing.T) {
	c := closer{closed: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// fn blocks until the closer runs, like a read on a connection.
	err := withContext(ctx, c, func() error { <-c.closed; return io.EOF })
	if err == nil || !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err %v", err)
	}
	// A finished fn returns its own error, nothing is closed.
	c2 := closer{closed: make(chan struct{})}
	if err := withContext(context.Background(), c2, func() error { return io.ErrUnexpectedEOF }); err != io.ErrUnexpectedEOF {
		t.Fatalf("err %v", err)
	}
	select {
	case <-c2.closed:
		t.Fatal("closed a healthy connection")
	default:
	}
	if abs(-time.Second) != time.Second || abs(time.Second) != time.Second {
		t.Fatal("abs")
	}
}

func TestUnreachableEndpointFailsCleanly(t *testing.T) {
	boom := errors.New("connection refused")
	ep := UnreachableEndpoint("agent 1", boom)
	if _, err := ep.RW.Write([]byte("x")); err != boom {
		t.Fatal(err)
	}
	if _, err := ep.RW.Read(make([]byte, 1)); err != boom {
		t.Fatal(err)
	}
	if ep.RW.Close() != nil || ep.Name != "agent 1" {
		t.Fatal("close/name")
	}
}
