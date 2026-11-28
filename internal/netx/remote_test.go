package netx

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/authority"
	"github.com/neutrospec/cuttle/internal/policy"
)

// TestAddressPolicyRemotePrivate checks G2 of design 0010: Allowed gives
// the D7 table for remote clients with and without allow_remote_private,
// refuses a private address inside proxy.remote.sources also in its
// IPv4-mapped and NAT64 forms, allows a public address inside the sources
// as before, and leaves local clients unchanged, the sources and the flag
// included.
func TestAddressPolicyRemotePrivate(t *testing.T) {
	sources := []netip.Prefix{netip.MustParsePrefix("10.8.0.0/30"), netip.MustParsePrefix("203.0.113.7/32"),
		netip.MustParsePrefix("fd00:8::/64")}
	self := []netip.Addr{netip.MustParseAddr("192.0.2.50"), netip.MustParseAddr("10.20.0.50")}
	remote := policy.Decision{Source: policy.SourceRemote}
	flagged := policy.Decision{Source: policy.SourceRemote, AllowRemotePrivate: true}
	local := policy.Decision{Source: policy.SourceLocal}
	localPrivate := policy.Decision{Source: policy.SourceLocal, AllowPrivate: true}
	// A local decision never carries the flag; if one did, it would change
	// nothing.
	localFlag := policy.Decision{Source: policy.SourceLocal, AllowRemotePrivate: true}
	for _, c := range []struct {
		addr    string
		literal bool
		d       policy.Decision
		want    bool
	}{
		// The D7 table, without and with the flag, by name and literal.
		{"169.254.1.1", false, flagged, false},
		{"169.254.1.1", true, flagged, false},
		{"127.0.0.1", false, flagged, false},
		{"127.0.0.1", true, flagged, false},
		{"::1", true, flagged, false},
		{"192.0.2.50", false, flagged, false},
		{"192.0.2.50", true, flagged, false},
		{"10.20.0.50", true, flagged, false},
		{"10.20.0.5", false, remote, false},
		{"10.20.0.5", true, remote, false},
		{"10.20.0.5", false, flagged, true},
		{"10.20.0.5", true, flagged, true},
		{"fd00:20::5", false, flagged, true},
		{"64:ff9b::a14:5", false, flagged, true},
		{"::ffff:10.20.0.5", false, flagged, true},
		{"64:ff9b::a14:5", false, remote, false},
		{"::ffff:10.20.0.5", true, remote, false},
		{"203.0.113.10", false, remote, true},
		{"203.0.113.10", true, flagged, true},
		// Private addresses inside the sources, in every form.
		{"10.8.0.1", false, flagged, false},
		{"10.8.0.2", true, flagged, false},
		{"::ffff:10.8.0.1", false, flagged, false},
		{"64:ff9b::a08:1", false, flagged, false},
		{"64:ff9b::a08:1", true, flagged, false},
		{"fd00:8::1", false, flagged, false},
		{"10.8.0.4", false, flagged, true},
		// A public address inside the sources stays reachable.
		{"203.0.113.7", false, remote, true},
		{"203.0.113.7", true, flagged, true},
		// Local clients: the 0003 D11 table, whatever the sources say.
		{"10.8.0.1", true, local, true},
		{"10.8.0.1", false, local, false},
		{"10.8.0.1", false, localPrivate, true},
		{"10.20.0.5", false, localFlag, false},
		{"127.0.0.1", true, localFlag, false},
		{"192.0.2.50", true, local, true},
		{"192.0.2.50", false, local, false},
	} {
		a := netip.MustParseAddr(c.addr)
		if got := Allowed(a, Classify(a, self), c.literal, c.d, sources); got != c.want {
			t.Errorf("Allowed(%s, %s, literal=%v, %+v) = %v, want %v", c.addr, Classify(a, self), c.literal, c.d, got, c.want)
		}
	}
}

// TestDialerFreshSelf checks the dialer's part of G7 of design 0010 at T0:
// a remote client's dial classifies with a fresh read of own addresses
// and never reads the cache while that read succeeds; a failed or empty
// read falls back to the cache; with the cache empty too the dial is
// refused as "own addresses unknown" without a dial, once per call of
// SelfUnknown; and a local client's dial reads only the cache.
func TestDialerFreshSelf(t *testing.T) {
	fn := &fakeNet{
		names: map[string][]netip.Addr{"new.example": {netip.MustParseAddr("10.20.0.9")}},
		dial: map[netip.AddrPort]string{
			netip.MustParseAddrPort("10.20.0.9:443"):    "ok",
			netip.MustParseAddrPort("203.0.113.50:443"): "ok",
		},
	}
	var cached []netip.Addr
	var fresh func() ([]netip.Addr, error)
	cacheReads, unknown := 0, 0
	dl := &Dialer{Network: fn, Timeout: time.Second, Stagger: 50 * time.Millisecond,
		SelfAddrs:      func() []netip.Addr { cacheReads++; return cached },
		SelfAddrsFresh: func() ([]netip.Addr, error) { return fresh() },
		SelfUnknown:    func() { unknown++ }}
	dial := func(target string, src policy.SourceClass) error {
		t.Helper()
		a, err := authority.ParseConnect(target)
		if err != nil {
			t.Fatal(err)
		}
		c, _, err := dl.Dial(context.Background(), policy.Decision{Target: a, Source: src, AllowRemotePrivate: src == policy.SourceRemote}, time.Time{})
		if c != nil {
			c.Close()
		}
		return err
	}
	refused := func(err error, detail string) bool {
		var de *DialError
		return errors.As(err, &de) && de.Type == ErrProhibited && de.Detail == detail
	}
	addrs := func(s ...string) []netip.Addr {
		var out []netip.Addr
		for _, a := range s {
			out = append(out, netip.MustParseAddr(a))
		}
		return out
	}

	// A fresh read that lists the new addresses refuses them as self,
	// although the cache does not list them, and the cache is not read.
	cached = addrs("192.0.2.50")
	fresh = func() ([]netip.Addr, error) { return addrs("192.0.2.50", "10.20.0.9", "203.0.113.50"), nil }
	if err := dial("new.example:443", policy.SourceRemote); !refused(err, "refused address classes: self") {
		t.Errorf("fresh self by name: %v", err)
	}
	if err := dial("203.0.113.50:443", policy.SourceRemote); !refused(err, "refused address classes: self") {
		t.Errorf("fresh self, public literal: %v", err)
	}
	if cacheReads != 0 || len(fn.dials) != 0 {
		t.Errorf("cache reads %d, dials %v", cacheReads, fn.dials)
	}
	// A local client reads the cache only, so the same address is private.
	if err := dial("new.example:443", policy.SourceLocal); !refused(err, "refused address classes: private") || cacheReads != 1 {
		t.Errorf("local client: %v, cache reads %d", err, cacheReads)
	}

	// A failed or empty fresh read falls back to the cache.
	cached = addrs("192.0.2.50", "10.20.0.9")
	for _, f := range []func() ([]netip.Addr, error){
		func() ([]netip.Addr, error) { return nil, errors.New("read failed") },
		func() ([]netip.Addr, error) { return nil, nil },
	} {
		fresh = f
		if err := dial("new.example:443", policy.SourceRemote); !refused(err, "refused address classes: self") {
			t.Errorf("fallback to the cache: %v", err)
		}
	}
	if err := dial("203.0.113.50:443", policy.SourceRemote); err != nil || len(fn.dials) != 1 {
		t.Errorf("fallback, public: %v, dials %v", err, fn.dials)
	}

	// With the cache empty as well, every remote dial is refused without a
	// dial, and a local one is not.
	cached, fn.dials = nil, nil
	for range 2 {
		if err := dial("203.0.113.50:443", policy.SourceRemote); !refused(err, "own addresses unknown") {
			t.Errorf("own addresses unknown: %v", err)
		}
	}
	if unknown != 2 || len(fn.dials) != 0 {
		t.Errorf("SelfUnknown calls %d, dials %v", unknown, fn.dials)
	}
	if err := dial("203.0.113.50:443", policy.SourceLocal); err != nil || unknown != 2 {
		t.Errorf("local client without own addresses: %v", err)
	}
}

// TestOwnAddrs checks the system readers of design 0010 D7: the cache
// holds the last successful read for its interval; a fresh read bypasses
// it, reports a failed or empty read, and replaces the cache only when it
// succeeds; a cached read that fails or finds no address keeps the last
// list; and invalidate makes the next cached call read again.
func TestOwnAddrs(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	reads := 0
	var next []net.Addr
	var readErr error
	ipnet := func(s string) net.Addr {
		p := netip.MustParsePrefix(s)
		return &net.IPNet{IP: p.Addr().AsSlice(), Mask: net.CIDRMask(p.Bits(), p.Addr().BitLen())}
	}
	addrs, fresh, invalidate := ownAddrs(10*time.Second, func() time.Time { return now },
		func() ([]net.Addr, error) { reads++; return next, readErr })
	want := func(what string, got []netip.Addr, list ...string) {
		t.Helper()
		var w []netip.Addr
		for _, a := range list {
			w = append(w, netip.MustParseAddr(a))
		}
		if !slices.Equal(got, w) {
			t.Errorf("%s: %v, want %v", what, got, w)
		}
	}

	next = []net.Addr{ipnet("127.0.0.1/8"), ipnet("192.0.2.50/24")}
	want("first read", addrs(), "127.0.0.1", "192.0.2.50")
	next = []net.Addr{ipnet("127.0.0.1/8"), ipnet("192.0.2.50/24"), ipnet("10.20.0.9/24")}
	want("cached", addrs(), "127.0.0.1", "192.0.2.50")
	got, err := fresh()
	want("fresh", got, "127.0.0.1", "192.0.2.50", "10.20.0.9")
	if err != nil || reads != 2 {
		t.Errorf("fresh: %v, reads %d", err, reads)
	}
	want("cache after a fresh read", addrs(), "127.0.0.1", "192.0.2.50", "10.20.0.9")

	// Failed and empty fresh reads report it and keep the cache.
	readErr = errors.New("read failed")
	if got, err := fresh(); err == nil || got != nil {
		t.Errorf("failed fresh read: %v, %v", got, err)
	}
	readErr, next = nil, nil
	if got, err := fresh(); err == nil || got != nil {
		t.Errorf("empty fresh read: %v, %v", got, err)
	}
	now = now.Add(11 * time.Second)
	want("cache after failed reads", addrs(), "127.0.0.1", "192.0.2.50", "10.20.0.9")
	if reads != 5 {
		t.Errorf("reads %d, want 5", reads)
	}
	next = []net.Addr{ipnet("192.0.2.51/24")}
	want("within the interval", addrs(), "127.0.0.1", "192.0.2.50", "10.20.0.9")
	invalidate()
	want("after invalidate", addrs(), "192.0.2.51")
}
