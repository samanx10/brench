package loadtest

import (
	"context"
	"testing"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/prototarget"
)

// A server with only the v1alpha reflection service (older grpc-java and
// grpc-go) is still listed, through the same fallback the runs use.
func TestDiscoverGRPCFallsBackToV1Alpha(t *testing.T) {
	limits := models.DefaultLimits()
	limits.AllowPrivate = true
	for _, o := range []prototarget.ServerOptions{{}, {NoReflectionV1: true}} {
		addr := grpcServerWith(t, o)
		methods, err := DiscoverGRPC(context.Background(), limits, GRPCDiscoverOptions{Target: addr, Plaintext: true})
		if err != nil {
			t.Fatalf("%+v: %v", o, err)
		}
		found := false
		for _, m := range methods {
			if m.Name == "brench.target.Target/Echo" {
				found = true
			}
		}
		if !found {
			t.Fatalf("%+v: Echo not listed: %+v", o, methods)
		}
	}
	addr := grpcServerWith(t, prototarget.ServerOptions{NoReflectionV1: true, NoReflectionV1Alpha: true})
	_, err := DiscoverGRPC(context.Background(), limits, GRPCDiscoverOptions{Target: addr, Plaintext: true})
	if err == nil {
		t.Fatal("no reflection: want an error")
	}
	if de, ok := err.(*DiscoverError); !ok || de.Kind != "reflection" {
		t.Fatalf("no reflection: got %T %v", err, err)
	}
}
