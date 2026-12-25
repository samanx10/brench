package cli

import (
	"fmt"
	"testing"

	"golang.org/x/time/rate"
)

// The share server's upload and admin limiters were per exact address and
// reset to empty past 10,000 addresses: an IPv6 client rotating addresses in
// its /64, or anyone filling the table, got fresh buckets.
func TestShareLimiterKeysIPv6By64AndNeverResets(t *testing.T) {
	l := newIPLimiter(rate.Limit(0.001), 2)
	if !l.allow("2001:db8::1") || !l.allow("2001:db8::2") {
		t.Fatal("first two uploads refused")
	}
	if l.allow("2001:db8::ffff:3") {
		t.Fatal("a third address in the same /64 got a fresh bucket")
	}
	if !l.allow("2001:db8:0:1::1") {
		t.Fatal("another /64 refused")
	}
	// Fill the table with busy buckets: the spent bucket of 192.0.2.1 must
	// survive, and new addresses are refused while every bucket is in use.
	l2 := newIPLimiter(rate.Limit(0.001), 1)
	l2.allow("192.0.2.1")
	for i := range maxLimiterKeys + 50 {
		l2.allow(fmt.Sprintf("10.%d.%d.%d", i>>16&255, i>>8&255, i&255))
	}
	if l2.allow("192.0.2.1") {
		t.Fatal("a spent bucket was reset when the table filled")
	}
	if len(l2.m) > maxLimiterKeys {
		t.Fatalf("%d buckets, cap %d", len(l2.m), maxLimiterKeys)
	}
	// Refilled buckets are dropped to make room.
	l3 := newIPLimiter(rate.Inf, 1)
	for i := range maxLimiterKeys + 5 {
		if !l3.allow(fmt.Sprintf("10.0.%d.%d", i>>8&255, i&255)) && i < 256*256 {
			t.Fatalf("address %d refused although every bucket refills at once", i)
		}
	}
}
