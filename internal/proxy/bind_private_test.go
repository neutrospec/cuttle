package proxy

import (
	"errors"
	"log/slog"
	"net"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/neutrospec/cuttle/internal/config"
	"github.com/neutrospec/cuttle/internal/iface"
	"github.com/neutrospec/cuttle/internal/logx"
	"github.com/neutrospec/cuttle/internal/netx"
	"github.com/neutrospec/cuttle/internal/stats"
	"github.com/neutrospec/cuttle/internal/sysx"
	"github.com/neutrospec/cuttle/internal/testenv"
)

// bindConfig is the R9 configuration of design 0010: a direct rule that
// matches 10.20.0.0/16 by address and the own address 192.0.2.50 as a
// literal, with allow_private, allow_loopback, the interface list, and,
// when bind is set, bind_private.
func bindConfig(list string, bind bool) string {
	rule := `
[[rule]]
name = "office"
cidrs = ["192.0.2.50/32"]
resolved_cidrs = ["10.20.0.0/16"]
action = "direct"
allow_private = true
allow_loopback = true
interfaces = ` + list + "\n"
	if bind {
		rule += "bind_private = true\n"
	}
	return ifaceConfig("connect_timeout = \"2s\"\ninterface_attempt_timeout = \"300ms\"\n", rule)
}

// newBindEnv starts an R9 instance with the fake interface source and the
// route table routes. The name app.office.cuttle.test resolves to
// 10.20.0.5, and both it and the own address 192.0.2.50 reach the HTTPS
// origin.
func newBindEnv(t *testing.T, cfg string, routes *testenv.Routes) (*env, *testenv.Interfaces, *testenv.Timers) {
	t.Helper()
	e, src, timers := newIfaceEnv(t, cfg, envOptions{routes: routes})
	e.net.Map("app.office.cuttle.test", "10.20.0.5")
	e.net.Route("10.20.0.5:443", e.https.Addr)
	e.net.Route("192.0.2.50:443", e.https.Addr)
	return e, src, timers
}

// wantQueries compares the recorded route queries.
func wantQueries(t *testing.T, r *testenv.Routes, want ...string) {
	t.Helper()
	var got []string
	for _, a := range r.Queries() {
		got = append(got, a.String())
	}
	if !slices.Equal(got, want) {
		t.Errorf("route queries %q, want %q", got, want)
	}
}

// checkSelfUnbound checks that the own address stays unbound in group 0
// with no route query, whatever the routes say (R9, last sentence).
func checkSelfUnbound(t *testing.T, e *env, r *testenv.Routes, n int) {
	t.Helper()
	e.net.Reset()
	r.ResetQueries()
	e.connectClose("192.0.2.50:443")
	d := e.lastDecision(n)
	checkDecision(t, d, map[string]string{"rule": "office", "interface": "", "outcome": "ok"})
	checkSkipped(t, d, "")
	wantDials(t, e.net, "- 192.0.2.50:443")
	wantQueries(t, r)
}

// TestBindPrivate checks R9 of design 0010 (D6) with the fake route
// source, for CONNECT and, in case b, plain HTTP, including the RouteNone
// case of OI-0006 AF-R8 and the route source of a platform without route
// queries (design 0011 D2).
func TestBindPrivate(t *testing.T) {
	const target = "app.office.cuttle.test:443"
	pair := `["eth-a", "eth-b"]`

	t.Run("a without bind_private", func(t *testing.T) {
		routes := testenv.NewRoutes()
		routes.Add("0.0.0.0/0", 7)
		e, _, _ := newBindEnv(t, bindConfig(pair, false), routes)
		e.connectClose(target)
		d := e.lastDecision(1)
		checkDecision(t, d, map[string]string{"rule": "office", "lookup": "ok", "resolved": "10.20.0.5", "outcome": "ok"})
		checkSkipped(t, d, "")
		wantDials(t, e.net, "- 10.20.0.5:443")
		wantQueries(t, routes)
		checkSelfUnbound(t, e, routes, 2)
	})

	t.Run("b default route: bound, fails over", func(t *testing.T) {
		routes := testenv.NewRoutes()
		routes.Add("0.0.0.0/0", 7)
		e, _, _ := newBindEnv(t, bindConfig(pair, true), routes)
		e.net.OnInterface("eth-a", "", testenv.Errno(syscall.ENETUNREACH))
		e.connectClose(target)
		d := e.lastDecision(1)
		checkDecision(t, d, map[string]string{"rule": "office", "interface": "eth-b", "resolved": "10.20.0.5", "outcome": "ok"})
		checkSkipped(t, d, "eth-a:unreachable")
		wantDials(t, e.net, "eth-a 10.20.0.5:443", "eth-b 10.20.0.5:443")
		wantQueries(t, routes, "10.20.0.5")

		checkSelfUnbound(t, e, routes, 2)

		// Plain HTTP takes the same plan, in an instance where eth-a is
		// not yet demoted.
		routes = testenv.NewRoutes()
		routes.Add("0.0.0.0/0", 7)
		e, _, _ = newBindEnv(t, bindConfig(pair, true), routes)
		e.net.Route("10.20.0.5:80", e.http.Addr)
		e.net.OnInterface("eth-a", "", testenv.Errno(syscall.ENETUNREACH))
		if res, _ := e.raw(plainGet("app.office.cuttle.test", "/echo")); res.StatusCode != 200 {
			t.Fatalf("plain GET: status %d", res.StatusCode)
		}
		d = e.lastDecision(1)
		checkDecision(t, d, map[string]string{"kind": "http", "interface": "eth-b", "outcome": "ok"})
		checkSkipped(t, d, "eth-a:unreachable")
		wantDials(t, e.net, "eth-a 10.20.0.5:80", "eth-b 10.20.0.5:80")
		wantQueries(t, routes, "10.20.0.5")
	})

	t.Run("c specific route through an unlisted interface", func(t *testing.T) {
		routes := testenv.NewRoutes()
		routes.Add("0.0.0.0/0", 7)
		routes.Add("10.20.0.0/16", 21) // a VPN's split-tunnel route, as through a utun
		e, _, _ := newBindEnv(t, bindConfig(pair, true), routes)
		e.connectClose(target)
		d := e.lastDecision(1)
		checkDecision(t, d, map[string]string{"rule": "office", "outcome": "ok"})
		checkSkipped(t, d, "")
		wantDials(t, e.net, "- 10.20.0.5:443")
		wantQueries(t, routes, "10.20.0.5")
		checkSelfUnbound(t, e, routes, 2)
	})

	t.Run("d failed route query", func(t *testing.T) {
		routes := testenv.NewRoutes()
		routes.Add("0.0.0.0/0", 7)
		routes.Fail("10.20.0.0/16", errors.New("route query failed"))
		e, _, _ := newBindEnv(t, bindConfig(pair, true), routes)
		e.connectClose(target)
		d := e.lastDecision(1)
		checkDecision(t, d, map[string]string{"rule": "office", "outcome": "ok"})
		checkSkipped(t, d, "")
		wantDials(t, e.net, "- 10.20.0.5:443")
		wantQueries(t, routes, "10.20.0.5")
		checkSelfUnbound(t, e, routes, 2)
	})

	t.Run("e eth-a down and its route withdrawn", func(t *testing.T) {
		routes := testenv.NewRoutes()
		routes.Add("0.0.0.0/0", 9)
		routes.Add("10.20.0.0/16", 7) // eth-a's specific route while it is up
		e, src, timers := newBindEnv(t, bindConfig(pair, true), routes)
		e.connectClose(target)
		checkDecision(t, e.lastDecision(1), map[string]string{"outcome": "ok"})
		wantDials(t, e.net, "- 10.20.0.5:443")

		// eth-a goes down: its route leaves the table, and the query
		// returns the default route.
		src.Update("en7", linkDown)
		reread(t, src, timers)
		routes.Remove("10.20.0.0/16")
		e.net.Reset()
		routes.ResetQueries()
		e.connectClose(target)
		d := e.lastDecision(2)
		checkDecision(t, d, map[string]string{"interface": "eth-b", "outcome": "ok"})
		checkSkipped(t, d, "eth-a:link_down")
		wantDials(t, e.net, "eth-b 10.20.0.5:443")
		wantQueries(t, routes, "10.20.0.5")

		// With neither online: 503 no_interface and no dial, never an
		// unbound one.
		src.Update("en8", linkDown)
		reread(t, src, timers)
		e.net.Reset()
		res, _ := e.raw(connectReq(target))
		generatedHeaders(t, res, 503, `cuttle-test; error=destination_unavailable; details="no usable interface (eth-a: link_down, eth-b: link_down)"`)
		d = e.lastDecision(3)
		checkDecision(t, d, map[string]string{"outcome": "no_interface"})
		wantDials(t, e.net)
		checkSelfUnbound(t, e, routes, 4)
	})

	t.Run("f on-link through wifi", func(t *testing.T) {
		routes := testenv.NewRoutes()
		routes.Add("0.0.0.0/0", 7)
		routes.Add("10.20.0.0/24", 4) // wifi's own subnet
		e, _, _ := newBindEnv(t, bindConfig(`["eth-a", "wifi"]`, true), routes)
		// Were eth-a tried first, it would time out and be demoted.
		e.net.OnInterface("eth-a", "", testenv.Blackhole)
		e.connectClose(target)
		d := e.lastDecision(1)
		checkDecision(t, d, map[string]string{"rule": "office", "outcome": "ok"})
		checkSkipped(t, d, "")
		wantDials(t, e.net, "- 10.20.0.5:443")
		if got := e.p.Live().Get(stats.InterfaceState, "interface", "eth-a", "state", iface.StateDemoted); got != 0 {
			t.Errorf(`interface_state{interface="eth-a",state="demoted"} = %d, want 0`, got)
		}
		checkSelfUnbound(t, e, routes, 2)
	})

	t.Run("g no route at all", func(t *testing.T) {
		routes := testenv.NewRoutes() // empty: no default route either
		e, _, _ := newBindEnv(t, bindConfig(pair, true), routes)
		e.connectClose(target)
		d := e.lastDecision(1)
		checkDecision(t, d, map[string]string{"rule": "office", "interface": "eth-a", "outcome": "ok"})
		checkSkipped(t, d, "")
		wantDials(t, e.net, "eth-a 10.20.0.5:443")
		wantQueries(t, routes, "10.20.0.5")
		checkSelfUnbound(t, e, routes, 2)
	})

	t.Run("h platform without route queries", func(t *testing.T) {
		routes := testenv.NewRoutes()
		routes.Fail("0.0.0.0/0", netx.ErrRoutesUnsupported)
		e, src, timers := newBindEnv(t, bindConfig(pair, true), routes)
		e.connectClose(target)
		d := e.lastDecision(1)
		checkDecision(t, d, map[string]string{"interface": "eth-a", "outcome": "ok"})
		wantDials(t, e.net, "eth-a 10.20.0.5:443")
		// As on Windows, where no listed interface is ever online: the
		// address fails closed instead of dialing unbound.
		src.Update("en7", linkDown)
		src.Update("en8", linkDown)
		reread(t, src, timers)
		e.net.Reset()
		res, _ := e.raw(connectReq(target))
		if res.StatusCode != 503 {
			t.Errorf("status %d, want 503", res.StatusCode)
		}
		checkDecision(t, e.lastDecision(2), map[string]string{"outcome": "no_interface"})
		wantDials(t, e.net)
	})
}

// TestReloadBindPrivate checks R16 of design 0010: proxy.New fails for a
// configuration with bind_private when Deps.Routes is nil, and a reload
// that adds bind_private to a proxy built without Routes is refused while
// the running configuration stays; serve records the refusal as
// last_reload_error, as for every refused reload (0008 I13).
func TestReloadBindPrivate(t *testing.T) {
	with := bindConfig(`["eth-a", "eth-b"]`, true)
	without := bindConfig(`["eth-a", "eth-b"]`, false)
	cfg, r := config.ParseFor([]byte(with), "test.toml", sysx.Darwin)
	if cfg == nil {
		t.Fatalf("config: %v", r.Err())
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	deps := Deps{Network: testenv.NewNet(), SelfAddrs: testenv.SelfAddrs, SelfAddrsFresh: testenv.SelfAddrsFresh,
		Listeners: []net.Listener{ln}, Interfaces: testenv.NewInterfaces(ifaceRows()...),
		Logger: logx.NewLogger(&logBuffer{}, slog.LevelDebug)}
	if p, err := New(cfg, deps); err == nil || !errors.Is(err, ErrNoRoutes) || !strings.Contains(err.Error(), `rule "office": bind_private needs a route source`) {
		if p != nil {
			p.Close()
		}
		t.Errorf("New without Routes: %v", err)
	}
	deps.Routes = testenv.NewRoutes()
	p, err := New(cfg, deps)
	if err != nil {
		t.Fatalf("New with Routes: %v", err)
	}
	p.Close()

	// A proxy built without Routes refuses a reload that adds the key.
	e, _, _ := newIfaceEnv(t, without, envOptions{})
	err = e.p.Reload(mustParse(t, with))
	if err == nil || !errors.Is(err, ErrNoRoutes) {
		t.Fatalf("reload without Routes: %v", err)
	}
	if e.p.Config().Rules[1].BindPrivate {
		t.Error("refused configuration applied")
	}
	// One built with Routes takes it.
	f, _, _ := newIfaceEnv(t, without, envOptions{routes: testenv.NewRoutes()})
	if err := f.p.Reload(mustParse(t, with)); err != nil || !f.p.Config().Rules[1].BindPrivate {
		t.Errorf("reload with Routes: %v", err)
	}
}
