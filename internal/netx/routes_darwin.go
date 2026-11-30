//go:build darwin

package netx

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"sync/atomic"
	"syscall"
	"time"
)

// routeQueryTimeout bounds a route query whose context has no earlier
// deadline. The kernel answers RTM_GET at once, without network traffic.
const routeQueryTimeout = time.Second

// routeSeq numbers every RTM_GET message of the process. The kernel
// delivers each reply to every routing socket of its family, those of
// concurrent queries in this process included, so a query takes only the
// reply with this process's pid and its own number; a number restarting
// per query would let concurrent queries take each other's replies.
var routeSeq atomic.Int32

// routeSlots bounds the queries in flight in the process. Every routing
// socket of a family receives every reply of that family, so concurrent
// queries fill each other's receive buffers, and a full buffer drops
// replies without a word. With at most routeSlotCount queries in flight,
// a socket rarely holds more than a handful of replies; a reply lost
// anyway, as when the scheduler holds back a query's goroutine while the
// others go on, is asked for again after routeResend (routeExchange). A
// query waits for a slot only microseconds per query ahead of it.
// Canceling a query's context while it holds a slot does not interrupt
// its exchange: the slot frees when the query returns, at the latest at
// its deadline, routeQueryTimeout (OI-0006 AL-R1).
var routeSlots = make(chan struct{}, routeSlotCount)

const (
	// routeSlotCount is the number of route queries in flight at most.
	routeSlotCount = 8
	// routeResend is how long a query waits for its reply before it asks
	// again; the kernel answers RTM_GET at once, so a longer silence means
	// a lost reply.
	routeResend = 100 * time.Millisecond
)

// SystemRoutes answers route queries with RTM_GET on a routing socket
// (design 0010 D6, OS-9). It only reads the routing table: it sends no
// other message type, so it never adds, changes, or deletes a route, and
// it needs no privileges.
type SystemRoutes struct{}

// Route returns the classified route that an unbound dial to a would
// follow. Each call opens its own routing socket, filtered to a's family,
// and closes it; it is safe for concurrent use.
func (SystemRoutes) Route(ctx context.Context, a netip.Addr) (RouteInfo, error) {
	if err := ctx.Err(); err != nil {
		return RouteInfo{}, err
	}
	a = a.WithZone("").Unmap()
	family := syscall.AF_INET
	if a.Is6() {
		family = syscall.AF_INET6
	}
	deadline := time.Now().Add(routeQueryTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	wait := time.NewTimer(time.Until(deadline))
	defer wait.Stop()
	select {
	case routeSlots <- struct{}{}:
		defer func() { <-routeSlots }()
	case <-ctx.Done():
		return RouteInfo{}, ctx.Err()
	case <-wait.C:
		return RouteInfo{}, fmt.Errorf("route query: %w", os.ErrDeadlineExceeded)
	}
	f, err := openRouteSocket(family)
	if err != nil {
		return RouteInfo{}, err
	}
	defer f.Close()
	if err := f.SetDeadline(deadline); err != nil {
		return RouteInfo{}, err
	}
	pid := int32(os.Getpid())
	buf := make([]byte, 2048)
	next := func() int32 { return routeSeq.Add(1) }
	noRoute := func(err error) bool { return errors.Is(err, syscall.ESRCH) }
	return routeOf(a, func(a netip.Addr, def bool) ([]byte, error) {
		return routeExchange(f, a, def, pid, next, deadline, routeResend, buf, noRoute)
	})
}

// openRouteSocket opens a non-blocking routing socket with close-on-exec
// for one address family, so that reads and writes honor the file's
// deadline.
func openRouteSocket(family int) (*os.File, error) {
	syscall.ForkLock.RLock()
	fd, err := syscall.Socket(syscall.AF_ROUTE, syscall.SOCK_RAW, family)
	if err == nil {
		syscall.CloseOnExec(fd)
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, os.NewSyscallError("socket AF_ROUTE", err)
	}
	if err := syscall.SetNonblock(fd, true); err != nil {
		syscall.Close(fd)
		return nil, os.NewSyscallError("setnonblock", err)
	}
	return os.NewFile(uintptr(fd), fmt.Sprintf("routing socket %d", family)), nil
}
