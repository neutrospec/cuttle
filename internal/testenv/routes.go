package testenv

import (
	"context"
	"net/netip"
	"slices"
	"sync"

	"github.com/neutrospec/cuttle/internal/netx"
)

// Routes is the injected route source of design 0010 D6 for tests
// (design 0007 D3). The test sets a table of routes, each a prefix with
// an interface index, and changes it while the proxy runs. A query
// answers with the longest prefix that holds the address: RouteDefault
// for a /0 route, RouteSpecific for any other, and RouteNone when no
// route holds it, which is how the darwin source classifies the unscoped
// table (OS-9). Fail makes the queries for a prefix's addresses fail.
// Every query is recorded.
type Routes struct {
	mu      sync.Mutex
	table   []route
	fails   []routeFail
	queries []netip.Addr
}

type route struct {
	prefix netip.Prefix
	index  int
}

type routeFail struct {
	prefix netip.Prefix
	err    error
}

// NewRoutes returns a route source with an empty table.
func NewRoutes() *Routes { return &Routes{} }

// Add adds a route for prefix through the interface with index, or
// replaces the route of the same prefix.
func (r *Routes) Add(prefix string, index int) {
	p := netip.MustParsePrefix(prefix).Masked()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.table = slices.DeleteFunc(r.table, func(x route) bool { return x.prefix == p })
	r.table = append(r.table, route{p, index})
}

// Remove withdraws the route of prefix, as when its interface goes down.
func (r *Routes) Remove(prefix string) {
	p := netip.MustParsePrefix(prefix).Masked()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.table = slices.DeleteFunc(r.table, func(x route) bool { return x.prefix == p })
}

// Fail makes every query for an address inside prefix fail with err; a
// nil err makes them answer again.
func (r *Routes) Fail(prefix string, err error) {
	p := netip.MustParsePrefix(prefix).Masked()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fails = slices.DeleteFunc(r.fails, func(x routeFail) bool { return x.prefix == p })
	if err != nil {
		r.fails = append(r.fails, routeFail{p, err})
	}
}

// Queries returns the queried addresses in order.
func (r *Routes) Queries() []netip.Addr {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.queries)
}

// ResetQueries forgets the recorded queries.
func (r *Routes) ResetQueries() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.queries = nil
}

// Route records the query and answers it from the table.
func (r *Routes) Route(_ context.Context, a netip.Addr) (netx.RouteInfo, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.queries = append(r.queries, a)
	for _, f := range r.fails {
		if f.prefix.Contains(a) {
			return netx.RouteInfo{}, f.err
		}
	}
	best := -1
	for i, x := range r.table {
		if x.prefix.Contains(a) && (best < 0 || x.prefix.Bits() > r.table[best].prefix.Bits()) {
			best = i
		}
	}
	switch {
	case best < 0:
		return netx.RouteInfo{Kind: netx.RouteNone}, nil
	case r.table[best].prefix.Bits() == 0:
		return netx.RouteInfo{Kind: netx.RouteDefault, Index: r.table[best].index}, nil
	}
	return netx.RouteInfo{Kind: netx.RouteSpecific, Index: r.table[best].index}, nil
}
