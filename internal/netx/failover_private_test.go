package netx

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/authority"
	"github.com/neutrospec/cuttle/internal/iface"
)

// planGroups writes a plan's groups as "name=addr+addr", group 0 as "0".
func planGroups(p iface.Plan) string {
	var out []string
	for _, g := range p.Groups {
		var as []string
		for _, a := range g.Addrs {
			as = append(as, a.Addr().String())
		}
		name := g.Interface
		if name == "" {
			name = "0"
		}
		out = append(out, name+"="+strings.Join(as, "+"))
	}
	return strings.Join(out, " ")
}

// TestDialPlanRouteFirst checks P2 of design 0012 (D3, D4, D10) with the
// rows of testMonitor: eth-a (index 7, IPv4), eth-b (8, both families),
// and wifi (4, IPv4).
func TestDialPlanRouteFirst(t *testing.T) {
	all := []string{"eth-a", "eth-b", "wifi"}
	// rb is a private address whose specific route goes through the
	// interface with index; dr a default-routed one; pub a public one.
	rb := func(a string, index int) iface.PlanAddr {
		return iface.PlanAddr{Addr: netip.MustParseAddrPort(a), Unbound: true, RouteIndex: index}
	}
	dr := func(a string) iface.PlanAddr {
		return iface.PlanAddr{Addr: netip.MustParseAddrPort(a), Unbound: true, DefaultRouted: true}
	}
	pub := func(a string) iface.PlanAddr { return iface.PlanAddr{Addr: netip.MustParseAddrPort(a)} }
	check := func(t *testing.T, p iface.Plan, order, groups string) {
		t.Helper()
		if got := strings.Join(p.Order, ","); got != order {
			t.Errorf("order %q, want %q", got, order)
		}
		if got := planGroups(p); got != groups {
			t.Errorf("groups %q, want %q", got, groups)
		}
	}

	t.Run("route interface first", func(t *testing.T) {
		m := testMonitor(t, nil)
		p := iface.BuildPlan(all, m.PlanState, []iface.PlanAddr{rb("10.20.0.5:443", 8)})
		check(t, p, "eth-b,eth-a,wifi", "eth-b=10.20.0.5 eth-a=10.20.0.5 wifi=10.20.0.5")
		if !p.Public || p.Groups[0].Index != 8 {
			t.Errorf("public %v, first index %d", p.Public, p.Groups[0].Index)
		}
		// Already first: the order is the list.
		p = iface.BuildPlan(all, m.PlanState, []iface.PlanAddr{rb("10.20.0.5:443", 7)})
		check(t, p, "eth-a,eth-b,wifi", "eth-a=10.20.0.5 eth-b=10.20.0.5 wifi=10.20.0.5")
	})

	t.Run("group 0 when no listed interface carries the route", func(t *testing.T) {
		m := testMonitor(t, func(rows []iface.Link) { rows[2].Media = iface.MediaInactive })
		for _, c := range []struct {
			name string
			a    iface.PlanAddr
		}{
			{"unlisted index, as a utun", rb("10.20.0.5:443", 21)},
			{"listed but offline", rb("10.20.0.5:443", 4)},
			{"listed but not online for the family", rb("[fd00::5]:443", 7)},
		} {
			p := iface.BuildPlan(all, m.PlanState, []iface.PlanAddr{c.a})
			if got := planGroups(p); got != "0="+c.a.Addr.Addr().String() || p.Public || strings.Join(p.Order, ",") != "eth-a,eth-b,wifi" {
				t.Errorf("%s: groups %q, public %v, order %q", c.name, got, p.Public, p.Order)
			}
		}
		// An unlisted route interface: the list's own order.
		p := iface.BuildPlan([]string{"eth-a", "wifi"}, m.PlanState, []iface.PlanAddr{rb("10.20.0.5:443", 8)})
		check(t, p, "eth-a,wifi", "0=10.20.0.5")
	})

	t.Run("demoted route interface", func(t *testing.T) {
		m := testMonitor(t, nil)
		m.Report([]iface.Tried{{Interface: "eth-b", Result: iface.ResultTimeout}, {Interface: "eth-a", Result: iface.ResultConnected}}, "eth-a", "")
		p := iface.BuildPlan(all, m.PlanState, []iface.PlanAddr{rb("10.20.0.5:443", 8)})
		check(t, p, "eth-b,eth-a,wifi", "eth-a=10.20.0.5 wifi=10.20.0.5 eth-b=10.20.0.5")
		if !p.Demoted["eth-b"] {
			t.Errorf("demoted %v", p.Demoted)
		}
		// A dial that connects on eth-a lists the demoted route interface.
		if got := p.Skipped([]iface.Tried{{Interface: "eth-a", Result: iface.ResultConnected}}, "eth-a", false); got != "eth-b:demoted" {
			t.Errorf("skipped %q", got)
		}
	})

	t.Run("one order for every bound address", func(t *testing.T) {
		m := testMonitor(t, nil)
		p := iface.BuildPlan(all, m.PlanState, []iface.PlanAddr{pub("203.0.113.10:443"), rb("10.20.0.5:443", 8), pub("127.0.0.1:443")})
		// 127.0.0.1 has no Unbound mark here, so it is treated as bound,
		// as a public address; only the order matters.
		check(t, p, "eth-b,eth-a,wifi",
			"eth-b=203.0.113.10+10.20.0.5+127.0.0.1 eth-a=203.0.113.10+10.20.0.5+127.0.0.1 wifi=203.0.113.10+10.20.0.5+127.0.0.1")
		// Two route-bound addresses through eth-b and eth-a, in that
		// order: the first decides.
		p = iface.BuildPlan(all, m.PlanState, []iface.PlanAddr{rb("10.20.0.5:443", 8), rb("10.20.0.6:443", 7)})
		check(t, p, "eth-b,eth-a,wifi", "eth-b=10.20.0.5+10.20.0.6 eth-a=10.20.0.5+10.20.0.6 wifi=10.20.0.5+10.20.0.6")
		// A route-bound address after one that stays in group 0.
		p = iface.BuildPlan(all, m.PlanState, []iface.PlanAddr{rb("10.20.0.7:443", 21), rb("10.20.0.5:443", 4)})
		check(t, p, "wifi,eth-a,eth-b", "0=10.20.0.7 wifi=10.20.0.5 eth-a=10.20.0.5 eth-b=10.20.0.5")
	})

	t.Run("default-routed and public addresses keep list order", func(t *testing.T) {
		m := testMonitor(t, nil)
		p := iface.BuildPlan([]string{"wifi", "eth-a"}, m.PlanState, []iface.PlanAddr{dr("10.20.0.5:443"), pub("203.0.113.10:443")})
		check(t, p, "wifi,eth-a", "wifi=10.20.0.5+203.0.113.10 eth-a=10.20.0.5+203.0.113.10")
		if !slices.Equal(p.Order, p.List) {
			t.Errorf("order %q differs from list %q", p.Order, p.List)
		}
		// A RouteIndex on a default-routed address changes nothing.
		a := dr("10.20.0.6:443")
		a.RouteIndex = 8
		p = iface.BuildPlan(all, m.PlanState, []iface.PlanAddr{a})
		check(t, p, "eth-a,eth-b,wifi", "eth-a=10.20.0.6 eth-b=10.20.0.6 wifi=10.20.0.6")
	})

	t.Run("skipped follows the dial order", func(t *testing.T) {
		m := testMonitor(t, nil)
		p := iface.BuildPlan([]string{"eth-a", "wifi"}, m.PlanState, []iface.PlanAddr{rb("10.20.0.5:443", 4)})
		check(t, p, "wifi,eth-a", "wifi=10.20.0.5 eth-a=10.20.0.5")
		if got := p.Skipped([]iface.Tried{{Interface: "wifi", Result: iface.ResultConnected}}, "wifi", false); got != "" {
			t.Errorf("connected on the route interface: skipped %q", got)
		}
		if got := p.Skipped([]iface.Tried{{Interface: "wifi", Result: iface.ResultTimeout}, {Interface: "eth-a", Result: iface.ResultConnected}},
			"eth-a", false); got != "wifi:timeout" {
			t.Errorf("failed over to eth-a: skipped %q", got)
		}
		if got := p.Skipped([]iface.Tried{{Interface: "wifi", Result: iface.ResultTimeout}, {Interface: "eth-a", Result: iface.ResultUnreachable}},
			"", true); got != "wifi:timeout,eth-a:unreachable" {
			t.Errorf("failed: skipped %q", got)
		}
		if got := p.Skipped([]iface.Tried{{Interface: "wifi", Result: iface.ResultRefused}}, "", true); got != "wifi:refused" {
			t.Errorf("refused: skipped %q", got)
		}
	})
}

// TestPlaceRoute checks the placement of one route answer (design 0012
// D3 table): bind_private alone keeps 0010 D6, and failover_private adds
// the interface index of a specific route only.
func TestPlaceRoute(t *testing.T) {
	for _, c := range []struct {
		name     string
		r        RouteInfo
		err      error
		failover bool
		def      bool
		index    int
	}{
		{"default", RouteInfo{RouteDefault, 7}, nil, false, true, 0},
		{"default with failover", RouteInfo{RouteDefault, 7}, nil, true, true, 0},
		{"none with failover", RouteInfo{Kind: RouteNone}, nil, true, true, 0},
		{"specific", RouteInfo{RouteSpecific, 7}, nil, false, false, 0},
		{"specific with failover", RouteInfo{RouteSpecific, 7}, nil, true, false, 7},
		{"specific without an index", RouteInfo{RouteSpecific, 0}, nil, true, false, 0},
		{"failed query", RouteInfo{}, errors.New("read failed"), true, false, 0},
		{"unsupported", RouteInfo{}, ErrRoutesUnsupported, true, true, 0},
		{"no answer", RouteInfo{}, nil, true, false, 0},
	} {
		def, index := placeRoute(c.r, c.err, c.failover)
		if def != c.def || index != c.index {
			t.Errorf("%s: %v %d, want %v %d", c.name, def, index, c.def, c.index)
		}
	}
}

// TestDialFailoverPrivate checks both dialers under failover_private
// (design 0012 D2, D3): a direct rule's and an upstream's private address
// with a specific route through a listed interface is dialed there first
// and fails over to the rest of the list; with bind_private alone it
// stays unbound; an upstream's loopback and own addresses are never
// queried; and an upstream without bind_private queries nothing.
func TestDialFailoverPrivate(t *testing.T) {
	self := func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("192.0.2.50")} }
	routes := &fakeRoutes{answers: map[string]RouteInfo{"10.20.0.5": {RouteSpecific, 8}, "10.20.0.6": {RouteSpecific, 21}}}
	n := newBnet()
	n.set("eth-b", "10.20.0.5", PlatformErrno(ErrClassHostUnreachable))

	t.Run("direct", func(t *testing.T) {
		m := testMonitor(t, nil)
		n.reset()
		routes.queries = nil
		dl := &Dialer{Network: n, Timeout: 2 * time.Second, Stagger: 10 * time.Millisecond, AttemptTimeout: 300 * time.Millisecond,
			Interfaces: m, Routes: routes, SelfAddrs: self}
		d := decision(t, "10.20.0.5:443", "eth-a", "eth-b")
		d.AllowPrivate, d.BindPrivate, d.FailoverPrivate = true, true, true
		c, info, err := dl.Dial(context.Background(), d, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		c.Close()
		if got := strings.Join(n.log(), ","); got != "eth-b 10.20.0.5,eth-a 10.20.0.5" || info.Interface != "eth-a" || info.Skipped != "eth-b:unreachable" {
			t.Errorf("dials %q, info %+v", got, info)
		}
		// bind_private alone: unbound, as 0010 D6.
		n.reset()
		d.FailoverPrivate = false
		c, info, err = dl.Dial(context.Background(), d, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		c.Close()
		if got := strings.Join(n.log(), ","); got != " 10.20.0.5" || info.Interface != "" || info.Skipped != "" {
			t.Errorf("bind_private alone: dials %q, info %+v", got, info)
		}
	})

	t.Run("upstream", func(t *testing.T) {
		// Each dial gets a fresh monitor, so that no earlier failover
		// demoted eth-b.
		var m *iface.Monitor
		up := func(addr string, bind, failover bool) *UpstreamDialer {
			return &UpstreamDialer{Network: n, Timeout: 2 * time.Second, Stagger: 10 * time.Millisecond, Interfaces: []string{"eth-a", "eth-b"},
				Monitor: m, SelfAddrs: self, AttemptTimeout: func() time.Duration { return 300 * time.Millisecond },
				BindPrivate: bind, FailoverPrivate: failover, Routes: routes}
		}
		for _, c := range []struct {
			name, addr     string
			bind, failover bool
			dials, iface   string
			queries        string
		}{
			{"both keys", "10.20.0.5", true, true, "eth-b 10.20.0.5,eth-a 10.20.0.5", "eth-a", "10.20.0.5"},
			{"bind_private alone", "10.20.0.5", true, false, " 10.20.0.5", "", "10.20.0.5"},
			{"neither key", "10.20.0.5", false, false, " 10.20.0.5", "", ""},
			{"failover_private without bind_private", "10.20.0.5", false, true, " 10.20.0.5", "", ""},
			{"route through an unlisted interface", "10.20.0.6", true, true, " 10.20.0.6", "", "10.20.0.6"},
			{"loopback", "127.0.0.1", true, true, " 127.0.0.1", "", ""},
			{"own address", "192.0.2.50", true, true, " 192.0.2.50", "", ""},
		} {
			n.reset()
			routes.queries = nil
			m = testMonitor(t, nil)
			a, _ := authority.ParseConnect(c.addr + ":3128")
			conn, info, err := up(c.addr, c.bind, c.failover).Dial(context.Background(), a)
			if err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			conn.Close()
			if got := strings.Join(n.log(), ","); got != c.dials || info.Interface != c.iface {
				t.Errorf("%s: dials %q, interface %q; want %q, %q", c.name, got, info.Interface, c.dials, c.iface)
			}
			if got := strings.Join(routes.queries, ","); got != c.queries {
				t.Errorf("%s: queries %q, want %q", c.name, got, c.queries)
			}
		}
	})
}
