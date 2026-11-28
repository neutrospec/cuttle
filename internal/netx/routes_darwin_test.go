package netx

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sync"
	"syscall"
	"testing"
	"time"
)

// TestRouteConstantsDarwin checks the routing constants of the portable
// reply decoder against syscall's darwin values (design 0011 D2).
func TestRouteConstantsDarwin(t *testing.T) {
	for _, c := range []struct {
		name      string
		got, want int
	}{
		{"RTM_VERSION", rtmVersion, syscall.RTM_VERSION},
		{"RTM_GET", rtmGet, syscall.RTM_GET},
		{"RTF_GATEWAY", rtfGateway, syscall.RTF_GATEWAY},
		{"RTF_HOST", rtfHost, syscall.RTF_HOST},
		{"RTF_LLINFO", rtfLLInfo, syscall.RTF_LLINFO},
		{"RTF_WASCLONED", rtfWasCloned, syscall.RTF_WASCLONED},
		{"RTF_IFSCOPE", rtfIfscope, syscall.RTF_IFSCOPE},
		{"RTA_DST", rtaDst, syscall.RTA_DST},
		{"RTA_GATEWAY", rtaGateway, syscall.RTA_GATEWAY},
		{"RTA_NETMASK", rtaNetmask, syscall.RTA_NETMASK},
		{"RTAX_MAX", rtaxMax, syscall.RTAX_MAX},
		{"AF_INET", afInet, syscall.AF_INET},
		{"AF_INET6", afInet6, syscall.AF_INET6},
		{"ESRCH", esrch, int(syscall.ESRCH)},
		{"sizeof(rt_msghdr)", rtMsghdrSize, syscall.SizeofRtMsghdr},
		{"sizeof(sockaddr_in)", sockaddrInSize, syscall.SizeofSockaddrInet4},
		{"sizeof(sockaddr_in6)", sockaddrIn6Size, syscall.SizeofSockaddrInet6},
	} {
		if c.got != c.want {
			t.Errorf("%s = %#x, syscall has %#x", c.name, c.got, c.want)
		}
	}
}

// TestRoutesSystem makes real, read-only RTM_GET queries (design 0010
// R15): the loopback addresses have host routes on lo0, so they are
// RouteSpecific with lo0's index. A query sends no packet; it only reads
// the routing table.
func TestRoutesSystem(t *testing.T) {
	if testing.Short() {
		t.Skip("uses a routing socket; skipped with -short")
	}
	lo, err := net.InterfaceByName("lo0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, a := range []string{"127.0.0.1", "::1", "::ffff:127.0.0.1"} {
		got, err := SystemRoutes{}.Route(ctx, netip.MustParseAddr(a))
		if err != nil || got != (RouteInfo{RouteSpecific, lo.Index}) {
			t.Errorf("%s: %+v, %v; want specific on lo0 (%d)", a, got, err, lo.Index)
		}
	}
	// Private test addresses: whatever this host's table holds, a query
	// answers without an error, ESRCH from the write included, which a
	// host without a route for the family returns as RouteNone.
	for _, a := range []string{"10.21.0.5", "fd00::5"} {
		got, err := SystemRoutes{}.Route(ctx, netip.MustParseAddr(a))
		if err != nil || got.Kind == 0 || (got.Kind == RouteNone) != (got.Index == 0) {
			t.Errorf("%s: %+v, %v", a, got, err)
		}
	}
	done, stop := context.WithCancel(context.Background())
	stop()
	if _, err := (SystemRoutes{}).Route(done, netip.MustParseAddr("127.0.0.1")); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled context: %v", err)
	}
}

// TestRoutesSystemConcurrent checks that concurrent route queries each get
// the answer to their own question (OI-0006 review of TASK-0034, F1). The
// kernel delivers every RTM_GET reply to every routing socket of the
// family, so a query must take only the reply with its own pid and a
// sequence number that no other query of the process uses. Goroutines
// ask, all at once and read-only, for loopback, whose host route is on
// lo0, and for documentation addresses, which only the default route
// covers, or no route on a host without one; every answer must equal the
// same address's answer to a query made alone.
func TestRoutesSystemConcurrent(t *testing.T) {
	if testing.Short() {
		t.Skip("uses routing sockets; skipped with -short")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	addrs := []netip.Addr{
		netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("192.0.2.1"),
		netip.MustParseAddr("::1"), netip.MustParseAddr("2001:db8::1"),
	}
	alone := map[netip.Addr]RouteInfo{}
	for _, a := range addrs {
		r, err := SystemRoutes{}.Route(ctx, a)
		if err != nil {
			t.Fatalf("%s alone: %v", a, err)
		}
		alone[a] = r
	}
	// The test proves something only when the answers of one family
	// differ, which loopback's host route on lo0 ensures.
	if alone[addrs[0]] == alone[addrs[1]] || alone[addrs[2]] == alone[addrs[3]] {
		t.Fatalf("answers alone do not differ: %v", alone)
	}
	const workers, rounds = 32, 40
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		wrong = map[string]int{}
		total int
	)
	start := make(chan struct{})
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := range rounds {
				a := addrs[(w+i)%len(addrs)]
				r, err := SystemRoutes{}.Route(ctx, a)
				mu.Lock()
				total++
				if err != nil || r != alone[a] {
					wrong[fmt.Sprintf("%s: %+v, %v", a, r, err)]++
				}
				mu.Unlock()
			}
		}()
	}
	close(start)
	wg.Wait()
	if len(wrong) > 0 {
		n := 0
		for _, c := range wrong {
			n += c
		}
		t.Errorf("%d of %d concurrent answers differ from the answers alone %v:", n, total, alone)
		for k, c := range wrong {
			t.Errorf("  %d× %s", c, k)
		}
	}
}
