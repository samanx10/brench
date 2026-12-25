// Command grpctarget is the local gRPC server brench is verified against.
//
//	go run ./scripts/grpctarget                  # 127.0.0.1:18550, plaintext
//
// It serves brench.target.Target/Echo with server reflection:
//
//	{"message": "...", "delayMs": N, "code": C, "stallEveryS": S, "stallForMs": MS}
//
// replies {"message": "..."} after N ms, or with gRPC status C; for MS ms of
// every S seconds (aligned to the server's start) replies are held until the
// stall ends. Streaming methods take the same request:
//
//	Stream  (server streaming)  {"count": K, "delayMs": N, "intervalMs": I}
//	        first message after N ms, then K-1 more, I ms apart
//	Collect (client streaming)  reads every message, then waits the last
//	        message's delayMs and replies with the count
//	Chat    (bidi)              replies to every message after its delayMs
//
// Stalls hold every reply or streamed message. -v1alpha-only serves only the
// older reflection service (to test the fallback); -reflection-token T makes
// reflection require "authorization: Bearer T" metadata. It only listens on
// loopback addresses: it is a test kit.
package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/samanx10/brench/internal/prototarget"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:18550", "listen address (loopback only)")
	v1alpha := flag.Bool("v1alpha-only", false, "serve only grpc.reflection.v1alpha (no v1)")
	token := flag.String("reflection-token", "", "require the metadata \"authorization: Bearer TOKEN\" for server reflection (calls stay open)")
	flag.Parse()
	host, _, err := net.SplitHostPort(*addr)
	if err != nil {
		log.Fatal(err)
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		log.Fatal(fmt.Errorf("refusing to listen on %q: grpctarget only binds loopback addresses", *addr))
	}
	s, err := prototarget.NewGRPCServerWith(time.Now(), prototarget.ServerOptions{NoReflectionV1: *v1alpha, ReflectionToken: *token})
	if err != nil {
		log.Fatal(err)
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("grpctarget listening on %s (plaintext, reflection on), method %s", ln.Addr(), prototarget.GRPCMethod)
	go func() {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
		<-sig
		s.GracefulStop()
	}()
	if err := s.Serve(ln); err != nil {
		log.Fatal(err)
	}
}
