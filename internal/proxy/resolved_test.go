package proxy

import (
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/stats"
	"github.com/neutrospec/cuttle/internal/testenv"
)

// resolvedConfig has a direct rule with the address condition of design
// 0010 over the in-range test prefix 10.20.0.0/16 and an upstream rule
// over 203.0.113.0/24 behind it, then name rules for the routes that
// follow a failed lookup. %s is the address rule's flags and %s the
// connect timeout.
const resolvedConfig = `
name = "cuttle-test"

[proxy]
default = "direct"
connect_timeout = "%s"

[admin]
listen = ""

[[upstream]]
name = "gateway"
address = "10.8.0.6:3128"
disclosure = "via"

[[rule]]
name = "loopback"
hosts = ["localhost"]
cidrs = ["127.0.0.0/8", "::1/128"]
action = "direct"
allow_loopback = true

[[rule]]
name = "named"
hosts = ["named.cuttle.test"]
action = "upstream:gateway"

[[rule]]
name = "office"
resolved_cidrs = ["10.20.0.0/16"]
action = "direct"
%s

[[rule]]
name = "partner"
resolved_cidrs = ["203.0.113.0/24"]
action = "upstream:gateway"

[[rule]]
name = "later-upstream"
domains = ["up.cuttle.test"]
action = "upstream:gateway"

[[rule]]
name = "later-block"
domains = ["block.cuttle.test"]
action = "block"
`

func resolvedEnv(t *testing.T, flags, timeout string) *env {
	t.Helper()
	e := newEnv(t, fmt.Sprintf(resolvedConfig, timeout, flags))
	for _, port := range []string{"80", "443"} {
		origin := e.http.Addr
		if port == "443" {
			origin = e.https.Addr
		}
		for _, a := range []string{"10.20.0.5", "198.18.0.9"} {
			e.net.Route(a+":"+port, origin)
		}
	}
	return e
}

// dialsOf returns the dials of a test network as strings.
func dialsOf(n *testenv.Net) []string {
	var out []string
	for _, d := range n.Dials() {
		out = append(out, d.String())
	}
	return out
}

// TestResolvedDirect checks R4 of design 0010: a direct CONNECT and a
// plain-HTTP GET for a name with a public and an in-range private answer
// make one lookup and one dial, to the matched address only, and log
// lookup=ok resolved=<address>; without allow_private the rule still
// decides and answers 502 destination_ip_prohibited without a dial;
// an answer that rebinds the name on the next lookup never reaches the
// dial; a name outside the prefixes takes the default with one lookup.
func TestResolvedDirect(t *testing.T) {
	e := resolvedEnv(t, "allow_private = true", "10s")
	n := e.net
	n.Map("office.cuttle.test", "198.18.0.9", "10.20.0.5")
	c := e.connectRaw("office.cuttle.test:443")
	if res, _ := tlsGet(t, c, e, "office.cuttle.test", "/echo"); res.StatusCode != 200 {
		t.Fatalf("CONNECT: %d", res.StatusCode)
	}
	c.Close()
	if res, _ := e.raw("GET http://office.cuttle.test/echo HTTP/1.1\r\nHost: office.cuttle.test\r\nConnection: close\r\n\r\n"); res.StatusCode != 200 {
		t.Fatalf("GET: %d", res.StatusCode)
	}
	if l, d := n.Lookups(), dialsOf(n); !slices.Equal(l, []string{"office.cuttle.test", "office.cuttle.test"}) ||
		!slices.Equal(d, []string{"10.20.0.5:443", "10.20.0.5:80"}) {
		t.Errorf("lookups %v dials %v, want one lookup and one dial to 10.20.0.5 per request", l, d)
	}
	ds := e.waitDecisions(2)
	for _, kind := range []string{"connect", "http"} {
		target := "office.cuttle.test:443"
		if kind == "http" {
			target = "office.cuttle.test:80"
		}
		checkDecision(t, byTarget(t, ds, kind, target), map[string]string{"rule": "office", "action": "direct", "lookup": "ok",
			"resolved": "10.20.0.5", "outcome": "ok"})
	}

	// Each request's one lookup decides and dials; the next answer, a
	// rebinding to loopback, is never asked for.
	for i, req := range []string{"CONNECT rebind.cuttle.test:443 HTTP/1.1\r\nHost: rebind.cuttle.test:443\r\n\r\n",
		"GET http://rebind.cuttle.test/echo HTTP/1.1\r\nHost: rebind.cuttle.test\r\nConnection: close\r\n\r\n"} {
		n.Reset()
		n.MapSequence("rebind.cuttle.test", []string{"10.20.0.5"}, []string{"127.0.0.1"})
		n.Route("127.0.0.1:443", e.https.Addr)
		n.Route("127.0.0.1:80", e.http.Addr)
		if i == 0 {
			c := e.connectRaw("rebind.cuttle.test:443")
			c.Close()
		} else if res, _ := e.raw(req); res.StatusCode != 200 {
			t.Fatalf("rebind GET: %d", res.StatusCode)
		}
		if l, d := n.Lookups(), dialsOf(n); len(l) != 1 || len(d) != 1 || !strings.HasPrefix(d[0], "10.20.0.5:") {
			t.Errorf("rebind %d: lookups %v dials %v, want one lookup and the first answer dialed", i, l, d)
		}
	}

	// Outside every prefix: the default, one lookup in total.
	n.Reset()
	n.Map("public.cuttle.test", "198.18.0.9")
	c = e.connectRaw("public.cuttle.test:443")
	c.Close()
	if l, d := n.Lookups(), dialsOf(n); len(l) != 1 || !slices.Equal(d, []string{"198.18.0.9:443"}) {
		t.Errorf("default: lookups %v dials %v", l, d)
	}
	checkDecision(t, e.lastDecision(5), map[string]string{"rule": "default", "lookup": "ok", "resolved": ""})

	// Without allow_private the rule still decides: 502, no dial, no
	// fall-through to the default, whose dial would reach 198.18.0.9.
	f := resolvedEnv(t, "", "10s")
	f.net.Map("office.cuttle.test", "198.18.0.9", "10.20.0.5")
	res, _ := f.raw("CONNECT office.cuttle.test:443 HTTP/1.1\r\nHost: office.cuttle.test:443\r\n\r\n")
	generatedHeaders(t, res, http.StatusBadGateway, `cuttle-test; error=destination_ip_prohibited; details="refused address classes: private"`)
	res, _ = f.raw("GET http://office.cuttle.test/echo HTTP/1.1\r\nHost: office.cuttle.test\r\n\r\n")
	if res.StatusCode != http.StatusBadGateway || !strings.Contains(res.Header.Get("Proxy-Status"), "destination_ip_prohibited") {
		t.Errorf("GET without allow_private: %d %q", res.StatusCode, res.Header.Get("Proxy-Status"))
	}
	if d := f.net.Dials(); len(d) != 0 || len(f.net.Lookups()) != 2 {
		t.Errorf("without allow_private: dials %v, lookups %v", d, f.net.Lookups())
	}
	for _, d := range f.waitDecisions(2) {
		checkDecision(t, d, map[string]string{"rule": "office", "outcome": "prohibited", "lookup": "ok", "resolved": "10.20.0.5"})
	}
}

// TestResolvedLookupFailure checks R5 of design 0010: a decision lookup
// that fails with NXDOMAIN, finds no address, or runs past
// proxy.connect_timeout makes the address conditions false; a later
// upstream rule then forwards to the recording upstream with no direct
// dial, a later direct default answers 502 dns_error without a second
// lookup, and a later block answers 403. The decision lines log the
// lookup's result, and decision_lookups_total counts each.
func TestResolvedLookupFailure(t *testing.T) {
	e := resolvedEnv(t, "allow_private = true", "300ms")
	n := e.net
	recNet := e.originNet()
	rec := testenv.NewRecordingUpstream(t, testenv.UpstreamOptions{Net: recNet})
	n.Route("10.8.0.6:3128", rec.Addr)
	failures := []struct {
		kind, result string
		set          func(name string)
	}{
		{"nx", "not_found", func(string) {}},
		{"empty", "no_address", n.MapEmpty},
		{"slow", "timeout", func(name string) { n.Map(name, "10.20.0.5"); n.Delay(name, 2*time.Second) }},
	}
	type outcome struct {
		status int
		took   time.Duration
	}
	got := map[string]outcome{}
	for _, f := range failures {
		for _, route := range []string{"up", "default", "block"} {
			name := f.kind + "." + route + ".cuttle.test"
			if route == "default" {
				name = f.kind + ".other.example"
			}
			f.set(name)
			recNet.Map(name, "203.0.113.10")
			start := time.Now()
			if route == "up" {
				// The upstream's tunnel: the exact 200, then close.
				c := e.connectRaw(name + ":443")
				got[name] = outcome{http.StatusOK, time.Since(start)}
				c.Close()
				continue
			}
			res, _ := e.raw("CONNECT " + name + ":443 HTTP/1.1\r\nHost: " + name + ":443\r\n\r\n")
			got[name] = outcome{res.StatusCode, time.Since(start)}
		}
	}
	for _, f := range failures {
		up, def, block := f.kind+".up.cuttle.test", f.kind+".other.example", f.kind+".block.cuttle.test"
		if got[up].status != 200 || got[def].status != 502 || got[block].status != 403 {
			t.Errorf("%s: upstream %d, default %d, block %d; want 200, 502, 403", f.kind, got[up].status, got[def].status, got[block].status)
		}
		if f.kind == "slow" {
			for _, name := range []string{up, def, block} {
				if d := got[name].took; d < 200*time.Millisecond || d > 400*time.Millisecond {
					t.Errorf("%s answered after %v, want 300 ± 100 ms", name, d)
				}
			}
		}
		var seen bool
		for _, r := range rec.Requests() {
			seen = seen || r.Target == up+":443"
		}
		if !seen {
			t.Errorf("%s did not reach the upstream: %v", up, rec.Requests())
		}
	}
	// One lookup per request; the only dials are to the upstream.
	if l := n.Lookups(); len(l) != 9 {
		t.Errorf("lookups %v, want one per request", l)
	}
	for _, d := range dialsOf(n) {
		if d != "10.8.0.6:3128" {
			t.Errorf("direct dial %s", d)
		}
	}
	// A client that leaves during the lookup: client_closed, and no
	// answer, even from the later block that the name reaches.
	n.Map("leave.block.cuttle.test", "10.20.0.5")
	n.Delay("leave.block.cuttle.test", 2*time.Second)
	c := e.dialFrom("")
	io.WriteString(c, "CONNECT leave.block.cuttle.test:443 HTTP/1.1\r\nHost: leave.block.cuttle.test:443\r\n\r\n")
	time.Sleep(100 * time.Millisecond)
	c.Close()
	var left map[string]string
	for deadline := time.Now().Add(5 * time.Second); left == nil && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		for _, d := range e.logs.decisions() {
			if d["target"] == "leave.block.cuttle.test:443" {
				left = d
			}
		}
	}
	if left == nil {
		t.Fatal("no decision line for the client that left")
	}
	checkDecision(t, left, map[string]string{"lookup": "canceled", "outcome": "client_closed", "status": "0"})
	if got := e.p.Live().Get(stats.DecisionLookupsTotal, "result", "canceled"); got != 1 {
		t.Errorf("decision_lookups_total{result=canceled} = %d", got)
	}

	ds := e.logs.decisions()
	for _, f := range failures {
		def := byTarget(t, ds, "connect", f.kind+".other.example:443")
		checkDecision(t, def, map[string]string{"rule": "default", "lookup": f.result, "outcome": "dns_error", "error": "dns_error"})
		checkDecision(t, byTarget(t, ds, "connect", f.kind+".block.cuttle.test:443"), map[string]string{"rule": "later-block", "lookup": f.result})
		if got := e.p.Live().Get(stats.DecisionLookupsTotal, "result", f.result); got != 3 {
			t.Errorf("decision_lookups_total{result=%q} = %d, want 3", f.result, got)
		}
	}
}

// TestResolvedBudget checks R6 of design 0010: proxy.connect_timeout
// covers the decision lookup and the connect that follows, so a lookup
// delayed 200 ms and a blackholed matched address answer 504 after the
// 500 ms budget, not 700 ms.
func TestResolvedBudget(t *testing.T) {
	e := resolvedEnv(t, "allow_private = true", "500ms")
	e.net.Map("budget.cuttle.test", "10.20.0.9")
	e.net.Delay("budget.cuttle.test", 200*time.Millisecond)
	e.net.Blackhole("10.20.0.9")
	start := time.Now()
	res, _ := e.raw("CONNECT budget.cuttle.test:443 HTTP/1.1\r\nHost: budget.cuttle.test:443\r\n\r\n")
	took := time.Since(start)
	if res.StatusCode != http.StatusGatewayTimeout || !strings.Contains(res.Header.Get("Proxy-Status"), "error=connection_timeout") {
		t.Errorf("%d %q", res.StatusCode, res.Header.Get("Proxy-Status"))
	}
	if took < 400*time.Millisecond || took > 600*time.Millisecond {
		t.Errorf("answered after %v, want 500 ± 100 ms", took)
	}
	start = time.Now()
	res, _ = e.raw("GET http://budget.cuttle.test/ HTTP/1.1\r\nHost: budget.cuttle.test\r\n\r\n")
	if took := time.Since(start); res.StatusCode != http.StatusGatewayTimeout || took < 400*time.Millisecond || took > 600*time.Millisecond {
		t.Errorf("plain HTTP: %d after %v, want 504 after 500 ± 100 ms", res.StatusCode, took)
	}
}

// TestResolvedUpstreamRoute checks R7 of design 0010: an upstream rule
// with resolved_cidrs sends a name in range to the recording upstream with
// the client's own target, after one local lookup and with no direct
// dial; a name that an earlier name rule matches is never looked up.
func TestResolvedUpstreamRoute(t *testing.T) {
	e := resolvedEnv(t, "allow_private = true", "10s")
	n := e.net
	recNet := e.originNet()
	recNet.Map("partner.cuttle.test", "203.0.113.10")
	recNet.Map("named.cuttle.test", "203.0.113.10")
	rec := testenv.NewRecordingUpstream(t, testenv.UpstreamOptions{Net: recNet})
	n.Route("10.8.0.6:3128", rec.Addr)
	n.Map("partner.cuttle.test", "203.0.113.77")
	c := e.connectRaw("partner.cuttle.test:443")
	c.Close()
	if res, _ := e.raw("GET http://partner.cuttle.test/echo?x=1 HTTP/1.1\r\nHost: partner.cuttle.test\r\nConnection: close\r\n\r\n"); res.StatusCode != 200 {
		t.Fatalf("GET: %d", res.StatusCode)
	}
	n.Map("named.cuttle.test", "10.20.0.5")
	c = e.connectRaw("named.cuttle.test:443")
	c.Close()
	var targets []string
	for _, r := range rec.Requests() {
		targets = append(targets, r.Method+" "+r.Target)
	}
	if want := []string{"CONNECT partner.cuttle.test:443", "GET http://partner.cuttle.test/echo?x=1", "CONNECT named.cuttle.test:443"}; !slices.Equal(targets, want) {
		t.Errorf("upstream received %q, want %q", targets, want)
	}
	if l := n.Lookups(); !slices.Equal(l, []string{"partner.cuttle.test", "partner.cuttle.test"}) {
		t.Errorf("lookups %v, want one per partner request and none for the named rule", l)
	}
	for _, d := range n.Dials() {
		if d != netip.MustParseAddrPort("10.8.0.6:3128") {
			t.Errorf("direct dial %s", d)
		}
	}
	ds := e.waitDecisions(3)
	checkDecision(t, byTarget(t, ds, "connect", "partner.cuttle.test:443"), map[string]string{"rule": "partner", "action": "upstream",
		"upstream": "gateway", "lookup": "ok", "resolved": "203.0.113.77"})
	checkDecision(t, byTarget(t, ds, "connect", "named.cuttle.test:443"), map[string]string{"rule": "named", "lookup": "", "resolved": ""})
}

// TestResolvedPools checks R8 of design 0010: a plain-HTTP connection
// pooled under an address rule with allow_private is not reused by a
// request to the same host and port that, after the name's answer
// changed, the default decides under the same interface list; the
// default's request dials its own connection.
func TestResolvedPools(t *testing.T) {
	e := resolvedEnv(t, "allow_private = true", "10s")
	n := e.net
	n.MapSequence("pool.cuttle.test", []string{"10.20.0.5"}, []string{"10.20.0.5"}, []string{"198.18.0.9"})
	client, _ := e.goClient()
	get := func() {
		t.Helper()
		res, err := client.Get("http://pool.cuttle.test/echo")
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		if res.StatusCode != 200 {
			t.Fatalf("status %d", res.StatusCode)
		}
	}
	// Two requests under the rule share one pooled connection; the third,
	// after the answer changed, is the default's and dials anew.
	get()
	get()
	get()
	if d := dialsOf(n); !slices.Equal(d, []string{"10.20.0.5:80", "198.18.0.9:80"}) {
		t.Errorf("dials %v, want the rule's connection reused once and the default's own dial", d)
	}
	var conns []int
	for _, r := range e.http.Requests() {
		conns = append(conns, r.Conn)
	}
	if !slices.Equal(conns, []int{1, 1, 2}) {
		t.Errorf("origin connections per request %v, want [1 1 2]", conns)
	}
	ds := e.waitDecisions(3)
	checkDecision(t, ds[1], map[string]string{"rule": "office", "resolved": "10.20.0.5"})
	checkDecision(t, ds[2], map[string]string{"rule": "default", "lookup": "ok", "resolved": ""})
}

// Chain configurations for TestChainResolved: the edge sends names that
// resolve into 203.0.113.0/24 to the gateway, which dials names that
// resolve there for its remote client and blocks the rest.
const (
	edgeResolvedConfig = `
name = "cuttle-edge"

[proxy]
default = "direct"

[admin]
listen = ""

[[upstream]]
name = "gateway"
address = "10.8.0.6:3128"
disclosure = "via"

[[rule]]
name = "office"
resolved_cidrs = ["203.0.113.0/24"]
action = "upstream:gateway"
`
	gatewayResolvedConfig = `
name = "cuttle-gateway"

[proxy]
default = "direct"

[proxy.remote]
sources = ["10.8.0.1/32"]
allow_direct = true

[admin]
listen = ""

[[rule]]
name = "pac-direct"
resolved_cidrs = ["203.0.113.0/24"]
action = "direct"
`
)

// TestChainResolved checks R13 of design 0010: edge (upstream rule with
// resolved_cidrs) to gateway (direct rule with resolved_cidrs). A name
// that both resolve into the prefix reaches the origin with one lookup at
// each instance; when the gateway's answer is outside, the gateway's
// remote default answers 403 and the client gets 502 with
// received-status=403.
func TestChainResolved(t *testing.T) {
	edge := newEnv(t, edgeResolvedConfig)
	gw := edge.peer(gatewayResolvedConfig, envOptions{remote: []string{"10.8.0.1"}})
	edge.net.Route("10.8.0.6:3128", gw.listenerAddr("10.8.0.1"))
	for _, name := range []string{"both.cuttle.test", "split.cuttle.test"} {
		edge.net.Map(name, "203.0.113.9")
	}
	gw.net.Map("both.cuttle.test", "203.0.113.9")
	gw.net.Map("split.cuttle.test", "198.18.0.9")
	gw.net.Route("203.0.113.9:443", gw.https.Addr)

	c := edge.connectRaw("both.cuttle.test:443")
	if res, _ := tlsGet(t, c, edge, "both.cuttle.test", "/echo"); res.StatusCode != 200 {
		t.Fatalf("through the chain: %d", res.StatusCode)
	}
	c.Close()
	res, _ := edge.raw("CONNECT split.cuttle.test:443 HTTP/1.1\r\nHost: split.cuttle.test:443\r\n\r\n")
	generatedHeaders(t, res, http.StatusBadGateway, `cuttle-gateway; error=http_request_denied; details="blocked by rule remote-default", `+
		`cuttle-edge; received-status=403; next-hop="gateway"`)
	for _, n := range []*testenv.Net{edge.net, gw.net} {
		if l := n.Lookups(); !slices.Equal(l, []string{"both.cuttle.test", "split.cuttle.test"}) {
			t.Errorf("lookups %v, want one per request at each instance", l)
		}
	}
	gd := gw.waitDecisions(2)
	checkDecision(t, byTarget(t, gd, "connect", "both.cuttle.test:443"), map[string]string{"source": "remote", "rule": "pac-direct",
		"lookup": "ok", "resolved": "203.0.113.9", "outcome": "ok"})
	checkDecision(t, byTarget(t, gd, "connect", "split.cuttle.test:443"), map[string]string{"rule": "remote-default", "lookup": "ok",
		"outcome": "blocked", "status": "403"})
	checkDecision(t, byTarget(t, edge.waitDecisions(2), "connect", "split.cuttle.test:443"), map[string]string{"rule": "office",
		"lookup": "ok", "resolved": "203.0.113.9", "status": "502"})
}
