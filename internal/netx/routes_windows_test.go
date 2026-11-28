package netx

import (
	"context"
	"errors"
	"net/netip"
	"testing"
)

// TestRoutesWindows checks the Windows route stub (design 0011 D2): every
// query fails with ErrRoutesUnsupported, which binds, so a bind_private
// address is never dialed unbound.
func TestRoutesWindows(t *testing.T) {
	r, err := SystemRoutes{}.Route(context.Background(), netip.MustParseAddr("10.20.0.5"))
	if !errors.Is(err, ErrRoutesUnsupported) || !bindsPrivate(r, err) {
		t.Errorf("Route = %+v, %v", r, err)
	}
}
