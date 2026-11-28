package main

import (
	"testing"

	"github.com/neutrospec/cuttle/internal/netx"
	"github.com/neutrospec/cuttle/internal/testenv"
)

// TestServeRouteSource checks the production wiring of the route source
// of bind_private (design 0010 Interfaces): cuttle serve passes the
// system's route queries unless a test injected its own, and never nil,
// which proxy.New would refuse for a configuration with bind_private.
func TestServeRouteSource(t *testing.T) {
	var s serveState
	if _, ok := s.routeSource().(netx.SystemRoutes); !ok {
		t.Errorf("default route source %T, want netx.SystemRoutes", s.routeSource())
	}
	fake := testenv.NewRoutes()
	s.routes = fake
	if got := s.routeSource(); got != netx.Routes(fake) {
		t.Errorf("injected route source %T", got)
	}
}
