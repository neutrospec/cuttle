package netx

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
)

// RouteKind classifies the route that an unbound dial to one address
// would follow (design 0010 D6, OS-9). The zero RouteKind is no answer,
// which leaves the address unbound.
type RouteKind int

const (
	// RouteDefault is the family's unscoped default route, or a gateway
	// route, such as a clone of the default route, whose next hop is the
	// default route's own gateway and interface.
	RouteDefault RouteKind = iota + 1
	// RouteSpecific is any other route: a more specific route of any
	// interface, an on-link subnet, an on-link clone, or a host route.
	RouteSpecific
	// RouteNone is no route at all.
	RouteNone
)

func (k RouteKind) String() string {
	switch k {
	case RouteDefault:
		return "default"
	case RouteSpecific:
		return "specific"
	case RouteNone:
		return "none"
	}
	return "unknown"
}

// RouteInfo is the classified route to one address.
type RouteInfo struct {
	Kind  RouteKind
	Index int // the route's interface index, for logs and tests
}

// Routes answers per-address route queries (design 0010 D6). cmd/cuttle
// passes SystemRoutes, the system implementation (OS-9); tests pass a
// fake. A query only reads the routing table.
type Routes interface {
	Route(ctx context.Context, a netip.Addr) (RouteInfo, error)
}

// ErrRoutesUnsupported is the error of the route query on a platform
// without one (design 0011 D2). Unlike every other failed query, it
// places the address in the bound groups: such a platform cannot bind
// either, so the dial fails there instead of dialing unbound.
var ErrRoutesUnsupported = errors.New("route queries are not available on this platform")

// unsupportedRoute is Routes.Route on a platform without route queries.
func unsupportedRoute(a netip.Addr) (RouteInfo, error) {
	return RouteInfo{}, fmt.Errorf("route to %s: %w", a, ErrRoutesUnsupported)
}

// bindsPrivate reports whether a private address of a rule with
// bind_private joins the bound groups of the dial plan (design 0010 D6):
// when its route is default-routed, RouteDefault or RouteNone, and when
// the platform has no route query (ErrRoutesUnsupported), so that it is
// never dialed unbound there. Every other answer, and every other failed
// query, leaves it unbound in group 0, as without the key.
func bindsPrivate(r RouteInfo, err error) bool {
	if err != nil {
		return errors.Is(err, ErrRoutesUnsupported)
	}
	return r.Kind == RouteDefault || r.Kind == RouteNone
}
