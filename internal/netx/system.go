package netx

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"time"
)

// System is the operating system's resolver and TCP dialer. Only cmd/cuttle
// uses it; tests pass internal/testenv.Net instead.
type System struct {
	Resolver *net.Resolver
}

// LookupNetIP resolves a host name to its IP addresses.
func (s System) LookupNetIP(ctx context.Context, host string) ([]netip.Addr, error) {
	r := s.Resolver
	if r == nil {
		r = net.DefaultResolver
	}
	return r.LookupNetIP(ctx, "ip", host)
}

// DialContext opens a TCP connection to an address literal. A Binding with
// an index binds the socket to that interface before connect (design 0008
// D7).
func (System) DialContext(ctx context.Context, addr netip.AddrPort, b Binding) (net.Conn, error) {
	var d net.Dialer
	if b.Index != 0 {
		d.Control = BindControl(b.Index)
	}
	return d.DialContext(ctx, "tcp", addr.String())
}

// InterfaceAddrs returns the readers of this host's interface addresses
// (design 0003 D11, 0010 D7): addrs lists them from a cache refreshed at
// most once per interval; fresh reads them again at once, bypassing the
// cache, and reports a failed read; invalidate makes the next addrs call
// read them again (design 0008 D5). The cache holds the last successful
// read: a read that fails or finds no address leaves it as it is, and a
// fresh read that succeeds replaces it. net.InterfaceAddrs is portable;
// whether it lists every own address on each system is OS-8 of design
// 0010.
func InterfaceAddrs(interval time.Duration) (addrs func() []netip.Addr, fresh func() ([]netip.Addr, error), invalidate func()) {
	return ownAddrs(interval, time.Now, net.InterfaceAddrs)
}

// errNoOwnAddress is a read of the interface addresses that found none.
var errNoOwnAddress = errors.New("no interface address")

// ownAddrs is InterfaceAddrs with the clock and the read injected.
func ownAddrs(interval time.Duration, now func() time.Time, read func() ([]net.Addr, error)) (addrs func() []netip.Addr, fresh func() ([]netip.Addr, error), invalidate func()) {
	var (
		mu      sync.Mutex
		list    []netip.Addr
		fetched time.Time
	)
	// readLocked reads the addresses and, on success, replaces the cache.
	readLocked := func() ([]netip.Addr, error) {
		fetched = now()
		ifaddrs, err := read()
		if err != nil {
			return nil, err
		}
		next := make([]netip.Addr, 0, len(ifaddrs))
		for _, a := range ifaddrs {
			if p, err := netip.ParsePrefix(a.String()); err == nil {
				next = append(next, p.Addr().WithZone("").Unmap())
			}
		}
		if len(next) == 0 {
			return nil, errNoOwnAddress
		}
		list = next
		return list, nil
	}
	addrs = func() []netip.Addr {
		mu.Lock()
		defer mu.Unlock()
		if !fetched.IsZero() && now().Sub(fetched) < interval {
			return list
		}
		readLocked()
		return list
	}
	fresh = func() ([]netip.Addr, error) {
		mu.Lock()
		defer mu.Unlock()
		return readLocked()
	}
	invalidate = func() {
		mu.Lock()
		defer mu.Unlock()
		fetched = time.Time{}
	}
	return addrs, fresh, invalidate
}
