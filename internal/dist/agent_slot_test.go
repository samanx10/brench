package dist

import (
	"context"
	"net"
	"testing"
	"time"
)

// A TCP agent served one connection at a time from Accept on, so a peer that
// connected and sent nothing held the agent for the whole handshake timeout
// (10 s), and a few such connections locked real controllers out. The slot
// is now taken only after authentication.
func TestUnauthenticatedPeersDoNotHoldTheAgent(t *testing.T) {
	for _, insecure := range []bool{true, false} {
		addr, fp := tlsAgent(t, "127.0.0.1:0", ListenOptions{Insecure: insecure})
		for range 3 { // silent peers: connect, send nothing
			c, err := net.Dial("tcp", addr)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
		}
		time.Sleep(50 * time.Millisecond)
		o := DialOptions{Timeout: 2 * time.Second, Insecure: insecure}
		if fp != "" {
			o.Pins = []string{fp}
		}
		start := time.Now()
		ep, err := DialTCP(context.Background(), addr, o)
		if err != nil {
			t.Fatalf("insecure=%v: controller behind silent peers: %v", insecure, err)
		}
		c := newConn(ep.RW)
		if m, err := c.recv(); err != nil || m.Type != MsgHello {
			t.Fatalf("insecure=%v: hello %+v %v", insecure, m, err)
		}
		if err := c.send(Message{Type: MsgAuth, Token: "s3cret"}); err != nil {
			t.Fatal(err)
		}
		if m, err := c.recv(); err != nil || m.Type != MsgReady {
			t.Fatalf("insecure=%v: ready %+v %v", insecure, m, err)
		}
		if d := time.Since(start); d > time.Second {
			t.Errorf("insecure=%v: ready after %v", insecure, d)
		}
		if closer, ok := ep.RW.(interface{ Close() error }); ok {
			closer.Close()
		}
	}
}

// Two authenticated controllers still get one session at a time: the second
// gets ready only when the first hangs up.
func TestSecondControllerWaitsForTheSession(t *testing.T) {
	addr, _ := tlsAgent(t, "127.0.0.1:0", ListenOptions{Insecure: true})
	open := func() (*conn, net.Conn) {
		nc, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		c := newConn(nc)
		if m, err := c.recv(); err != nil || m.Type != MsgHello {
			t.Fatalf("hello %+v %v", m, err)
		}
		if err := c.send(Message{Type: MsgAuth, Token: "s3cret"}); err != nil {
			t.Fatal(err)
		}
		return c, nc
	}
	c1, nc1 := open()
	if m, err := c1.recv(); err != nil || m.Type != MsgReady {
		t.Fatalf("first ready %+v %v", m, err)
	}
	c2, nc2 := open()
	defer nc2.Close()
	got := make(chan Message, 1)
	go func() { m, _ := c2.recv(); got <- m }()
	select {
	case m := <-got:
		t.Fatalf("second controller got %+v while the first holds the session", m)
	case <-time.After(300 * time.Millisecond):
	}
	nc1.Close()
	select {
	case m := <-got:
		if m.Type != MsgReady {
			t.Fatalf("second controller got %+v, want ready", m)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("second controller never got ready after the first hung up")
	}
}
