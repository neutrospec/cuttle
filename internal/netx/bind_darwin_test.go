package netx

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestBoundDial checks that a real socket gets the binding option (design
// 0008 D7, I5). Only loopback is used, and the documentation destinations
// fail before any packet leaves the host.
func TestBoundDial(t *testing.T) {
	if testing.Short() {
		t.Skip("uses sockets; skipped with -short")
	}
	lo, err := net.InterfaceByName("lo0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sys := System{}
	b := Binding{Name: "lo", Index: lo.Index}
	for _, c := range []struct {
		listen, dead string
		want         []syscall.Errno
	}{
		{"127.0.0.1:0", "192.0.2.1:9", []syscall.Errno{syscall.ENETUNREACH}},
		{"[::1]:0", "[2001:db8::1]:9", []syscall.Errno{syscall.ENETUNREACH, syscall.EHOSTUNREACH}},
	} {
		ln, err := net.Listen("tcp", c.listen)
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				c.Close()
			}
		}()
		conn, err := sys.DialContext(ctx, ln.Addr().(*net.TCPAddr).AddrPort(), b)
		if err != nil {
			t.Fatalf("bound dial to %s: %v", ln.Addr(), err)
		}
		// Where getsockopt supports the option, it returns the index.
		rc, _ := conn.(*net.TCPConn).SyscallConn()
		level, opt := syscall.IPPROTO_IP, syscall.IP_BOUND_IF
		if strings.HasPrefix(c.listen, "[") {
			level, opt = syscall.IPPROTO_IPV6, syscall.IPV6_BOUND_IF
		}
		var got int
		var gerr error
		rc.Control(func(fd uintptr) { got, gerr = syscall.GetsockoptInt(int(fd), level, opt) })
		if gerr == nil && got != lo.Index {
			t.Errorf("%s: getsockopt returned index %d, want %d", c.listen, got, lo.Index)
		}
		conn.Close()

		start := time.Now()
		_, err = sys.DialContext(ctx, netip.MustParseAddrPort(c.dead), b)
		if el := time.Since(start); el > 100*time.Millisecond {
			t.Errorf("%s: failed after %v", c.dead, el)
		}
		if !slices.ContainsFunc(c.want, func(e syscall.Errno) bool { return errors.Is(err, e) }) {
			t.Errorf("%s: %v, want one of %v", c.dead, err, c.want)
		}
		if !IsFailover(err) {
			t.Errorf("%s: %v is not a failover error", c.dead, err)
		}
		var errno syscall.Errno
		errors.As(err, &errno)
		t.Logf("%s bound to lo0: %s (errno %d); getsockopt of the option: %v", c.dead, errno.Error(), int(errno), gerr)
	}
	// An index that names no interface fails with ENXIO.
	ifs, _ := net.Interfaces()
	max := 0
	for _, i := range ifs {
		max = maxInt(max, i.Index)
	}
	_, err = sys.DialContext(ctx, netip.MustParseAddrPort("127.0.0.1:9"), Binding{Name: "gone", Index: max + 1000})
	if !errors.Is(err, syscall.ENXIO) || !IsFailover(err) || !isStale(err) {
		t.Errorf("unknown index: %v", err)
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
