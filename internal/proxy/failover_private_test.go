package proxy

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/config"
	"github.com/neutrospec/cuttle/internal/iface"
	"github.com/neutrospec/cuttle/internal/logx"
	"github.com/neutrospec/cuttle/internal/stats"
	"github.com/neutrospec/cuttle/internal/sysx"
	"github.com/neutrospec/cuttle/internal/testenv"
)

// Keys of design 0012 for the test configurations.
const (
	bindKey  = "bind_private = true\n"
	bothKeys = "bind_private = true\nfailover_private = true\n"
)

// failoverUpstreamConfig is the P3 configuration of design 0012: an
// upstream egress at addr with interfaces = ["eth-a", "eth-b"], a 2 s
// connect timeout, and keys, and a rule that sends the cuttle.test names
// to it, with interface_attempt_timeout = "300ms".
func failoverUpstreamConfig(addr, keys string) string {
	return ifaceConfig("connect_timeout = \"2s\"\ninterface_attempt_timeout = \"300ms\"\n", `
[[upstream]]
name = "egress"
address = "`+addr+`"
disclosure = "none"
connect_timeout = "2s"
interfaces = ["eth-a", "eth-b"]
`+keys+`
[[rule]]
name = "restricted"
domains = ["cuttle.test"]
action = "upstream:egress"
`)
}

// egressRoutes is the route table of P3: the primary interface's default
// route through wifi (index 4), and, unless index is 0, a specific route
// for the egress proxy's prefix 10.20.0.0/16 through the interface with
// that index: 7 for eth-a, 8 for eth-b, and 21, which no row has, for a
// utun.
func egressRoutes(index int) *testenv.Routes {
	r := testenv.NewRoutes()
	r.Add("0.0.0.0/0", 4)
	if index != 0 {
		r.Add("10.20.0.0/16", index)
	}
	return r
}

// requestKind is one kind of request through the upstream route: a
// CONNECT to the HTTPS origin or a plain-HTTP GET to the HTTP origin.
type requestKind struct {
	name, kind, req string
}

var upstreamKinds = []requestKind{
	{"connect", "connect", connectReq("origin.cuttle.test:443")},
	{"http", "http", plainGet("plain.cuttle.test", "/echo")},
}

// ask sends req as a client that the instance sees at peer ("" for a
// local one) and returns the answer. A CONNECT's tunnel is closed as soon
// as its head arrives, so that the decision line is written; a plain-HTTP
// body is read to its end.
func (e *env) ask(peer, req string) *http.Response {
	e.t.Helper()
	c := e.dialFrom(peer)
	defer c.Close()
	if _, err := io.WriteString(c, req); err != nil {
		e.t.Fatal(err)
	}
	var head *http.Request
	if strings.HasPrefix(req, "CONNECT ") {
		head = &http.Request{Method: http.MethodConnect}
	}
	res, err := http.ReadResponse(bufio.NewReader(c), head)
	if err != nil {
		e.t.Fatalf("reading the answer to %q: %v", firstLine(req), err)
	}
	if head == nil {
		io.Copy(io.Discard, res.Body)
	}
	res.Body.Close()
	return res
}

// upState returns the upstream_state gauge of egress in state s.
func upState(e *env, s string) int64 {
	return e.p.Live().Get(stats.UpstreamState, "upstream", "egress", "state", s)
}

// dialGap returns the time between the first two dials.
func dialGap(t *testing.T, n *testenv.Net) time.Duration {
	t.Helper()
	ev := n.DialEvents()
	if len(ev) < 2 {
		t.Fatalf("%d dials, want two", len(ev))
	}
	return ev[1].At.Sub(ev[0].At)
}

// p3Case is one case of P3.
type p3Case struct {
	name string
	// addr is the upstream's address, 10.20.0.10:8080 when empty.
	addr   string
	keys   string
	routes func() *testenv.Routes
	// rows changes the interface rows by device.
	rows map[string]func(*iface.Link)
	// setup gives the interfaces their behaviors.
	setup func(e *env)
	// status is the answer's status, and proxyStatus a part of its
	// Proxy-Status field.
	status      int
	proxyStatus string
	dials       []string
	// queries are the route queries; nil makes none.
	queries []string
	// iface is the decision's interface field, "-" for no check.
	iface   string
	skipped string
	// hold reports that the hold starts.
	hold bool
	// check makes the case's own checks.
	check func(t *testing.T, e *env, elapsed time.Duration)
}

// TestUpstreamFailoverPrivate checks P3 of design 0012 (D2–D5) for
// CONNECT and for plain HTTP: an upstream egress at 10.20.0.10:8080 with
// interfaces = ["eth-a", "eth-b"], bind_private, and failover_private,
// behind the recording upstream, whose route goes through eth-a unless a
// case says otherwise.
func TestUpstreamFailoverPrivate(t *testing.T) {
	const egress = "10.20.0.10:8080"
	unreach := testenv.Errno(syscall.ENETUNREACH)
	cases := []p3Case{
		{name: "a route through eth-a", keys: bothKeys, routes: func() *testenv.Routes { return egressRoutes(7) },
			status: 200, dials: []string{"eth-a " + egress}, queries: []string{"10.20.0.10"}, iface: "eth-a"},
		{name: "b eth-a blackholed", keys: bothKeys, routes: func() *testenv.Routes { return egressRoutes(7) },
			setup:  func(e *env) { e.net.OnInterface("eth-a", "", testenv.Blackhole) },
			status: 200, dials: []string{"eth-a " + egress, "eth-b " + egress}, queries: []string{"10.20.0.10"}, iface: "eth-b",
			skipped: "eth-a:timeout",
			check: func(t *testing.T, e *env, _ time.Duration) {
				if gap := dialGap(t, e.net); gap < 200*time.Millisecond || gap > 400*time.Millisecond {
					t.Errorf("eth-b started %v after eth-a, want 300 ± 100 ms", gap)
				}
				if n := strings.Count(e.logs.String(), `msg="interface demoted"`); n != 1 {
					t.Errorf("%d interface demoted lines, want 1", n)
				}
				if upState(e, StateUp) != 1 {
					t.Error("upstream_state left up")
				}
			}},
		{name: "c eth-a host unreachable", keys: bothKeys, routes: func() *testenv.Routes { return egressRoutes(7) },
			setup:  func(e *env) { e.net.OnInterface("eth-a", "", testenv.Errno(syscall.EHOSTUNREACH)) },
			status: 200, dials: []string{"eth-a " + egress, "eth-b " + egress}, queries: []string{"10.20.0.10"}, iface: "eth-b",
			skipped: "eth-a:unreachable",
			check: func(t *testing.T, e *env, _ time.Duration) {
				if gap := dialGap(t, e.net); gap > 50*time.Millisecond {
					t.Errorf("eth-b started %v after eth-a, want within 50 ms", gap)
				}
			}},
		{name: "d eth-a refusing", keys: bothKeys, routes: func() *testenv.Routes { return egressRoutes(7) },
			setup:  func(e *env) { e.net.OnInterface("eth-a", "", testenv.Refuse) },
			status: 502, proxyStatus: "error=connection_refused", dials: []string{"eth-a " + egress}, queries: []string{"10.20.0.10"},
			iface: "-", skipped: "eth-a:refused", hold: true},
		{name: "e both blackholed", keys: bothKeys, routes: func() *testenv.Routes { return egressRoutes(7) },
			setup: func(e *env) {
				e.net.OnInterface("eth-a", "", testenv.Blackhole)
				e.net.OnInterface("eth-b", "", testenv.Blackhole)
			},
			status: 504, proxyStatus: "error=connection_timeout", dials: []string{"eth-a " + egress, "eth-b " + egress},
			queries: []string{"10.20.0.10"}, iface: "-", skipped: "eth-a:timeout,eth-b:timeout", hold: true,
			check: func(t *testing.T, e *env, elapsed time.Duration) {
				if elapsed < 1800*time.Millisecond || elapsed > 2400*time.Millisecond {
					t.Errorf("answered after %v, want 2 s ± 200 ms", elapsed)
				}
				if n := strings.Count(e.logs.String(), `msg="upstream unreachable"`); n != 1 {
					t.Errorf("%d upstream unreachable lines, want 1", n)
				}
			}},
		{name: "f route through a utun", keys: bothKeys, routes: func() *testenv.Routes { return egressRoutes(21) },
			status: 200, dials: []string{"- " + egress}, queries: []string{"10.20.0.10"}, iface: "-"},
		{name: "g failed route query", keys: bothKeys, routes: func() *testenv.Routes {
			r := egressRoutes(7)
			r.Fail("10.20.0.0/16", errors.New("route query failed"))
			return r
		}, status: 200, dials: []string{"- " + egress}, queries: []string{"10.20.0.10"}, iface: "-"},
		{name: "h default-routed", keys: bothKeys, routes: func() *testenv.Routes { return egressRoutes(0) },
			status: 200, dials: []string{"eth-a " + egress}, queries: []string{"10.20.0.10"}, iface: "eth-a"},
		{name: "h route through eth-b", keys: bothKeys, routes: func() *testenv.Routes { return egressRoutes(8) },
			setup:  func(e *env) { e.net.OnInterface("eth-b", "", unreach) },
			status: 200, dials: []string{"eth-b " + egress, "eth-a " + egress}, queries: []string{"10.20.0.10"}, iface: "eth-a",
			skipped: "eth-b:unreachable"},
		{name: "i neither key", routes: func() *testenv.Routes { return egressRoutes(7) },
			status: 200, dials: []string{"- " + egress}, iface: "-"},
		{name: "j bind_private alone, route through eth-a", keys: bindKey, routes: func() *testenv.Routes { return egressRoutes(7) },
			status: 200, dials: []string{"- " + egress}, queries: []string{"10.20.0.10"}, iface: "-"},
		{name: "j bind_private alone, default-routed", keys: bindKey, routes: func() *testenv.Routes { return egressRoutes(0) },
			setup:  func(e *env) { e.net.OnInterface("eth-a", "", unreach) },
			status: 200, dials: []string{"eth-a " + egress, "eth-b " + egress}, queries: []string{"10.20.0.10"}, iface: "eth-b",
			skipped: "eth-a:unreachable"},
		{name: "k default-routed, both link_down", keys: bothKeys, routes: func() *testenv.Routes { return egressRoutes(0) },
			rows:   map[string]func(*iface.Link){"en7": linkDown, "en8": linkDown},
			status: 503, proxyStatus: `error=destination_unavailable; next-hop="egress"; details="no usable interface (eth-a: link_down, eth-b: link_down)"`,
			queries: []string{"10.20.0.10"}, iface: "-", skipped: "eth-a:link_down,eth-b:link_down",
			check: func(t *testing.T, e *env, _ time.Duration) {
				if upState(e, StateUp) != 1 {
					t.Error("the hold changed")
				}
			}},
		{name: "k route through eth-a, eth-a link_down", keys: bothKeys, routes: func() *testenv.Routes { return egressRoutes(7) },
			rows:   map[string]func(*iface.Link){"en7": linkDown},
			status: 200, dials: []string{"- " + egress}, queries: []string{"10.20.0.10"}, iface: "-"},
		{name: "l loopback upstream", addr: "127.0.0.1:8080", keys: bothKeys, routes: func() *testenv.Routes { return egressRoutes(7) },
			status: 200, dials: []string{"- 127.0.0.1:8080"}, iface: "-"},
	}
	for _, c := range cases {
		for _, k := range upstreamKinds {
			t.Run(c.name+"/"+k.name, func(t *testing.T) {
				addr := c.addr
				if addr == "" {
					addr = egress
				}
				routes := c.routes()
				e, _, _ := newIfaceEnv(t, failoverUpstreamConfig(addr, c.keys), envOptions{routes: routes,
					interfaces: testenv.NewInterfaces(rowsWith(c.rows)...)})
				e.recorder(addr, testenv.UpstreamOptions{})
				if c.setup != nil {
					c.setup(e)
				}
				start := time.Now()
				res := e.ask("", k.req)
				elapsed := time.Since(start)
				if res.StatusCode != c.status || !strings.Contains(res.Header.Get("Proxy-Status"), c.proxyStatus) {
					t.Errorf("answer %d %q, want %d with %q", res.StatusCode, res.Header.Get("Proxy-Status"), c.status, c.proxyStatus)
				}
				d := e.lastDecision(1)
				checkDecision(t, d, map[string]string{"kind": k.kind, "rule": "restricted", "upstream": "egress"})
				if c.iface != "-" {
					checkDecision(t, d, map[string]string{"interface": c.iface})
				} else if strings.HasPrefix(d["interface"], "eth-") {
					t.Errorf("interface %q for an unbound dial", d["interface"])
				}
				checkSkipped(t, d, c.skipped)
				wantDials(t, e.net, c.dials...)
				wantQueries(t, routes, c.queries...)
				if got := upState(e, StateDown); (got == 1) != c.hold {
					t.Errorf("upstream_state down %d, want the hold %v", got, c.hold)
				}
				if c.check != nil {
					c.check(t, e, elapsed)
				}
			})
		}
	}
}

// failoverRuleConfig is the P4 configuration of design 0012: a direct
// rule that matches 10.20.0.0/16 by address, with allow_private,
// allow_remote_private, interfaces = ["eth-a", "wifi"], bind_private, and,
// with failover, failover_private; remote clients from 10.8.0.1 may use
// direct routes.
func failoverRuleConfig(failover bool) string {
	keys := bindKey
	if failover {
		keys = bothKeys
	}
	return `
name = "cuttle-test"

[proxy]
default = "direct"
connect_timeout = "2s"
interface_attempt_timeout = "300ms"

[proxy.remote]
sources = ["10.8.0.1/32"]
allow_direct = true
default = "block"

[admin]
listen = ""
` + ifaceDefs + `
[[rule]]
name = "office"
resolved_cidrs = ["10.20.0.0/16"]
action = "direct"
allow_private = true
allow_remote_private = true
interfaces = ["eth-a", "wifi"]
` + keys
}

// TestRuleFailoverPrivate checks P4 of design 0012 (D3, D4) for a local
// and a remote client: under a direct rule with bind_private and
// failover_private, an address whose specific route goes through eth-a is
// bound to eth-a, and to wifi when eth-a is blackholed; an on-link
// address whose route goes through wifi is bound to wifi first, eth-a is
// never dialed, and eth-a is never demoted; an address behind a utun
// stays unbound. Without failover_private, the same routes keep 0010 R9's
// unbound dials (TestBindPrivate holds R9 itself).
func TestRuleFailoverPrivate(t *testing.T) {
	routes := func() *testenv.Routes {
		r := testenv.NewRoutes()
		r.Add("0.0.0.0/0", 8)     // the primary's default route, through eth-b
		r.Add("10.20.0.0/16", 7)  // the network's prefix, through eth-a
		r.Add("10.20.4.0/24", 4)  // wifi's own subnet, on-link
		r.Add("10.20.9.0/24", 21) // a split-tunnel VPN's route, through a utun
		return r
	}
	start := func(t *testing.T, failover bool) (*env, *testenv.Routes) {
		r := routes()
		e, _, _ := newIfaceEnv(t, failoverRuleConfig(failover), envOptions{routes: r, remote: []string{"10.8.0.1"}})
		e.net.Map("app.office.cuttle.test", "10.20.0.5")
		e.net.Map("wifi.office.cuttle.test", "10.20.4.5")
		e.net.Map("vpn.office.cuttle.test", "10.20.9.5")
		for _, a := range []string{"10.20.0.5:443", "10.20.4.5:443", "10.20.9.5:443"} {
			e.net.Route(a, e.https.Addr)
		}
		return e, r
	}
	demoted := func(e *env, name string) int64 {
		return e.p.Live().Get(stats.InterfaceState, "interface", name, "state", iface.StateDemoted)
	}
	for _, peer := range []string{"", "10.8.0.1"} {
		source := "local"
		if peer != "" {
			source = "remote"
		}
		t.Run(source, func(t *testing.T) {
			// n counts the decisions of the env in use.
			n := 0
			connect := func(e *env, target string) map[string]string {
				t.Helper()
				e.net.Reset()
				res := e.ask(peer, connectReq(target))
				if res.StatusCode != 200 {
					t.Fatalf("CONNECT %s: %d %q", target, res.StatusCode, res.Header.Get("Proxy-Status"))
				}
				n++
				d := e.lastDecision(n)
				checkDecision(t, d, map[string]string{"source": source, "rule": "office", "target": target, "outcome": "ok"})
				return d
			}

			e, r := start(t, true)
			d := connect(e, "app.office.cuttle.test:443")
			checkDecision(t, d, map[string]string{"interface": "eth-a"})
			checkSkipped(t, d, "")
			wantDials(t, e.net, "eth-a 10.20.0.5:443")
			wantQueries(t, r, "10.20.0.5")

			// On-link through wifi: wifi first, no eth-a dial, eth-a never
			// demoted, even while eth-a would time out.
			e.net.OnInterface("eth-a", "", testenv.Blackhole)
			r.ResetQueries()
			d = connect(e, "wifi.office.cuttle.test:443")
			checkDecision(t, d, map[string]string{"interface": "wifi"})
			checkSkipped(t, d, "")
			wantDials(t, e.net, "wifi 10.20.4.5:443")
			if demoted(e, "eth-a") != 0 {
				t.Error("eth-a demoted by a wifi subnet dial")
			}

			// Behind a utun: unbound.
			d = connect(e, "vpn.office.cuttle.test:443")
			checkSkipped(t, d, "")
			wantDials(t, e.net, "- 10.20.9.5:443")

			// eth-a blackholed: the route-bound address fails over to wifi.
			d = connect(e, "app.office.cuttle.test:443")
			checkDecision(t, d, map[string]string{"interface": "wifi"})
			checkSkipped(t, d, "eth-a:timeout")
			wantDials(t, e.net, "eth-a 10.20.0.5:443", "wifi 10.20.0.5:443")
			if demoted(e, "eth-a") != 1 {
				t.Error("eth-a not demoted after the failover")
			}

			// Without failover_private: the 0010 D6 placement.
			e, r = start(t, false)
			n = 0
			e.net.OnInterface("eth-a", "", testenv.Blackhole)
			for _, c := range []struct{ target, dial string }{
				{"app.office.cuttle.test:443", "- 10.20.0.5:443"},
				{"wifi.office.cuttle.test:443", "- 10.20.4.5:443"},
				{"vpn.office.cuttle.test:443", "- 10.20.9.5:443"},
			} {
				d := connect(e, c.target)
				checkSkipped(t, d, "")
				wantDials(t, e.net, c.dial)
			}
			wantQueries(t, r, "10.20.0.5", "10.20.4.5", "10.20.9.5")
			if demoted(e, "eth-a") != 0 {
				t.Error("eth-a demoted without failover_private")
			}
		})
	}
}

// failoverGatewayConfig is the gateway of P5: it serves the edge as remote
// client 10.8.0.1 and sends every request to the egress proxy, an upstream
// at 10.20.0.10:8080 configured as in P3.
const failoverGatewayConfig = `
name = "cuttle-gateway"

[proxy]
default = "upstream:egress"
connect_timeout = "2s"
interface_attempt_timeout = "300ms"

[proxy.remote]
sources = ["10.8.0.1/32"]
default = "upstream:egress"

[admin]
listen = ""
` + ifaceDefs + `
[[upstream]]
name = "egress"
address = "10.20.0.10:8080"
disclosure = "none"
connect_timeout = "2s"
interfaces = ["eth-a", "eth-b"]
` + bothKeys

// TestChainPrivateUpstreamFailover checks P5 of design 0012: edge →
// gateway → a recording egress mock at a private test address whose route
// goes through eth-a, with eth-a blackholed at the gateway. The edge's
// client gets 200 for CONNECT and for a plain-HTTP GET; the gateway's
// first decision fails over with skipped=eth-a:timeout, its second skips
// the demoted eth-a without a dial, and no hold starts on either
// instance.
func TestChainPrivateUpstreamFailover(t *testing.T) {
	edge := newEnvWith(t, fmt.Sprintf(edgeChainConfig, "5s"), envOptions{})
	gw := edge.peer(failoverGatewayConfig, envOptions{remote: []string{"10.8.0.1"}, routes: egressRoutes(7),
		interfaces: testenv.NewInterfaces(ifaceRows()...), timers: &testenv.Timers{}})
	edge.net.Route("10.8.0.6:3128", gw.listenerAddr("10.8.0.1"))
	egress := gw.recorder("10.20.0.10:8080", testenv.UpstreamOptions{})
	gw.net.OnInterface("eth-a", "", testenv.Blackhole)

	if res := edge.ask("", connectReq("origin.cuttle.test:443")); res.StatusCode != 200 {
		t.Fatalf("CONNECT: %d %q", res.StatusCode, res.Header.Get("Proxy-Status"))
	}
	wantDials(t, gw.net, "eth-a 10.20.0.10:8080", "eth-b 10.20.0.10:8080")
	d := gw.lastDecision(1)
	checkDecision(t, d, map[string]string{"source": "remote", "kind": "connect", "upstream": "egress", "interface": "eth-b", "outcome": "ok"})
	checkSkipped(t, d, "eth-a:timeout")

	gw.net.Reset()
	if res := edge.ask("", plainGet("plain.cuttle.test", "/echo")); res.StatusCode != 200 {
		t.Fatalf("plain GET: %d %q", res.StatusCode, res.Header.Get("Proxy-Status"))
	}
	wantDials(t, gw.net, "eth-b 10.20.0.10:8080")
	d = byTarget(t, gw.waitDecisions(2), "http", "plain.cuttle.test:80")
	checkDecision(t, d, map[string]string{"source": "remote", "upstream": "egress", "interface": "eth-b", "outcome": "ok"})
	checkSkipped(t, d, "eth-a:demoted")

	if n := len(egress.Requests()); n != 2 {
		t.Errorf("the egress mock recorded %d requests, want 2", n)
	}
	for _, e := range []*env{edge, gw} {
		if strings.Contains(e.logs.String(), `msg="upstream unreachable"`) {
			t.Errorf("a hold started:\n%s", e.logs)
		}
	}
	if gauge := gw.p.Live().Get(stats.UpstreamState, "upstream", "egress", "state", StateUp); gauge != 1 {
		t.Error("the gateway's egress upstream is not up")
	}
}

// TestReloadUpstreamBindPrivate checks P6 of design 0012 (D5): a reload
// that sets or clears an upstream's bind_private or failover_private
// gives it a new transport and hold state, while an unchanged upstream
// keeps both and its pooled connection; proxy.New fails for an upstream
// with bind_private without Routes, and a reload that adds it to a proxy
// built without Routes is refused while the running configuration stays
// (serve records a refused reload as last_reload_error, 0008 I13); and a
// plain-HTTP connection pooled on eth-b while eth-a is offline closes
// when a notice brings eth-a online, so that the next request dials eth-a.
func TestReloadUpstreamBindPrivate(t *testing.T) {
	cfgWith := func(keys string) string {
		return ifaceConfig("interface_attempt_timeout = \"300ms\"\n", `
[[upstream]]
name = "egress"
address = "10.20.0.10:8080"
disclosure = "none"
interfaces = ["eth-a", "eth-b"]
`+keys+`
[[upstream]]
name = "kept"
address = "10.20.0.11:8080"
disclosure = "none"
interfaces = ["eth-a", "eth-b"]
bind_private = true

[[rule]]
name = "via-egress"
hosts = ["e.cuttle.test"]
action = "upstream:egress"

[[rule]]
name = "via-kept"
hosts = ["k.cuttle.test"]
action = "upstream:kept"
`)
	}

	t.Run("reload", func(t *testing.T) {
		e, _, _ := newIfaceEnv(t, cfgWith(""), envOptions{routes: egressRoutes(7)})
		e.recorder("10.20.0.10:8080", testenv.UpstreamOptions{}, upstreamNames...)
		kept := e.recorder("10.20.0.11:8080", testenv.UpstreamOptions{}, upstreamNames...)
		c, _ := e.goClient()
		pooledGet(t, c, "http://k.cuttle.test/echo")
		// Each step reloads with egress's keys; a step that leaves both
		// keys in force unchanged keeps egress.
		for _, step := range []struct {
			keys    string
			changed bool
		}{
			{bindKey, true}, {bothKeys, true}, {bothKeys, false}, {bindKey, true},
			{bindKey + "failover_private = false\n", false}, {"", true},
		} {
			before := e.p.snap.Load().upstreams
			if err := e.p.Reload(mustParse(t, cfgWith(step.keys))); err != nil {
				t.Fatalf("reload to %q: %v", step.keys, err)
			}
			after := e.p.snap.Load().upstreams
			if (after["egress"] != before["egress"]) != step.changed || after["kept"] != before["kept"] {
				t.Errorf("reload to %q: egress replaced %v, want %v; kept replaced %v", step.keys, after["egress"] != before["egress"],
					step.changed, after["kept"] != before["kept"])
			}
			pooledGet(t, c, "http://e.cuttle.test/echo")
			pooledGet(t, c, "http://k.cuttle.test/echo")
		}
		if n := kept.Connections(); n != 1 {
			t.Errorf("the unchanged upstream opened %d connections, want its pooled one reused", n)
		}
		if u := e.p.Config().Upstreams[0]; u.BindPrivate || u.FailoverPrivate {
			t.Errorf("egress after the last reload: %+v", u)
		}
	})

	t.Run("route source", func(t *testing.T) {
		// Only egress has bind_private here.
		withoutKept := func(s string) string { return strings.Replace(s, "bind_private = true\n\n[[rule]]", "\n[[rule]]", 1) }
		with := withoutKept(cfgWith(bothKeys))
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
		if cfg.Upstreams[1].BindPrivate || !cfg.Upstreams[0].BindPrivate {
			t.Fatalf("upstreams %+v", cfg.Upstreams)
		}
		if p, err := New(cfg, deps); err == nil || !errors.Is(err, ErrNoRoutes) ||
			!strings.Contains(err.Error(), `upstream "egress": bind_private needs a route source`) {
			if p != nil {
				p.Close()
			}
			t.Errorf("New without Routes: %v", err)
		}
		e, _, _ := newIfaceEnv(t, withoutKept(cfgWith("")), envOptions{})
		before := e.p.Config()
		if err := e.p.Reload(mustParse(t, with)); err == nil || !errors.Is(err, ErrNoRoutes) {
			t.Fatalf("reload without Routes: %v", err)
		}
		if e.p.Config() != before {
			t.Error("the refused configuration was applied")
		}
	})

	t.Run("pool on eth-b closes when eth-a comes online", func(t *testing.T) {
		e, src, timers := newIfaceEnv(t, cfgWith(bothKeys), envOptions{routes: egressRoutes(0),
			interfaces: testenv.NewInterfaces(rowsWith(map[string]func(*iface.Link){"en7": linkDown})...)})
		rec := e.recorder("10.20.0.10:8080", testenv.UpstreamOptions{}, upstreamNames...)
		c, _ := e.goClient()
		pooledGet(t, c, "http://e.cuttle.test/echo")
		pooledGet(t, c, "http://e.cuttle.test/echo")
		wantDials(t, e.net, "eth-b 10.20.0.10:8080")
		if rec.Connections() != 1 {
			t.Fatalf("%d connections, want one pooled", rec.Connections())
		}
		src.Set(ifaceRows()...)
		reread(t, src, timers)
		pooledGet(t, c, "http://e.cuttle.test/echo")
		wantDials(t, e.net, "eth-b 10.20.0.10:8080", "eth-a 10.20.0.10:8080")
	})
}
