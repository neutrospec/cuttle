package netx

import (
	"context"
	"net/netip"
)

// SystemRoutes is the route source on Windows, where route queries and
// interface binding are not available (design 0011 D2, D9): Route fails
// with ErrRoutesUnsupported, which places a private address of a rule
// with bind_private in the bound groups, where BindControl fails the dial,
// so such an address is never dialed unbound. Design 0011 D16 says how a
// later stage answers the query with GetBestRoute2 (0010 OS-9).
type SystemRoutes struct{}

// Route fails with ErrRoutesUnsupported.
func (SystemRoutes) Route(_ context.Context, a netip.Addr) (RouteInfo, error) {
	return unsupportedRoute(a)
}
