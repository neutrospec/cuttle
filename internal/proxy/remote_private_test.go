package proxy

import (
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/config"
	"github.com/neutrospec/cuttle/internal/sysx"
	"github.com/neutrospec/cuttle/internal/testenv"
)

// remotePrivateConfig serves remote clients from 10.8.0.1 with direct
// routes and a direct remote default, through three rules with
// allow_remote_private, by literal, by domain, and by resolved address,
// and one address rule with allow_private only (design 0010 D7). The
// sources also hold a public address.
const remotePrivateConfig = baseConfig + `
[[rule]]
name = "office-literals"
cidrs = ["10.20.0.0/16", "10.8.0.0/24"]
action = "direct"
allow_private = true
allow_remote_private = true

[[rule]]
name = "office-names"
domains = ["office.cuttle.test"]
action = "direct"
allow_private = true
allow_remote_private = true

[[rule]]
name = "office-range"
resolved_cidrs = ["10.20.0.0/16"]
action = "direct"
allow_private = true
allow_remote_private = true

[[rule]]
name = "private-only"
resolved_cidrs = ["10.30.0.0/16"]
action = "direct"
allow_private = true

[proxy.remote]
sources = ["10.8.0.1/32", "203.0.113.77/32"]
allow_direct = %s
default = "%s"
`

// freshSelf is an injected fresh read of own addresses that a test
// changes; the cached read keeps testenv.SelfAddrs.
type freshSelf struct {
	mu   sync.Mutex
	list []netip.Addr
	err  error
}

func (f *freshSelf) read() ([]netip.Addr, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.list), f.err
}

func (f *freshSelf) set(list []netip.Addr, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.list, f.err = list, err
}

func addrList(s ...string) []netip.Addr {
	var out []netip.Addr
	for _, a := range s {
		out = append(out, netip.MustParseAddr(a))
	}
	return out
}

// routeAll routes each test address on ports 80 and 443 to the env's
// origins, so that only the address policy can stop a dial.
func (e *env) routeAll(addrs ...string) {
	for _, a := range addrs {
		host := a
		if strings.Contains(a, ":") {
			host = "[" + a + "]"
		}
		e.net.Route(host+":80", e.http.Addr)
		e.net.Route(host+":443", e.https.Addr)
	}
}

// TestRemotePrivateReach checks G3 of design 0010 and the AH-R1 item of
// OI-0006. A remote client with allow_direct reaches 10.20.0.5 through a
// flagged rule by a domain, by resolved_cidrs (dialing only the matched
// address), and as a literal in cidrs; a name under the flagged domain
// also reaches a private address outside every prefix, and a public
// address inside proxy.remote.sources stays reachable. It gets 502
// destination_ip_prohibited with zero dials for a private literal outside
// the rules, for names resolving to loopback, self, and unusable
// addresses, for 10.8.0.1 of the sources in plain, IPv4-mapped, and
// NAT64 form and as a literal, through the direct remote default, and
// through a resolved_cidrs rule with allow_private only, with plain,
// NAT64, and IPv4-mapped answers. A local client's results follow 0003
// N4. When the fresh read of own addresses starts listing 10.20.0.5 and
// 203.0.113.50 while the cached read keeps its stale list, the next
// remote requests for them are refused as self, while a local client
// still reaches 10.20.0.5. A reload that turns allow_direct off and keeps
// the flagged rules succeeds with the D7 warning, and the next remote
// request gets 403 with rule remote-direct.
func TestRemotePrivateReach(t *testing.T) {
	fresh := &freshSelf{list: testenv.SelfAddrs()}
	e := newEnvWith(t, fmt.Sprintf(remotePrivateConfig, "true", "direct"), envOptions{remote: []string{"10.8.0.1"}, selfFresh: fresh.read})
	n := e.net
	for name, addrs := range map[string][]string{
		"app.office.cuttle.test":         {"10.20.0.5"},
		"far.office.cuttle.test":         {"10.21.0.7"},
		"range.cuttle.test":              {"198.18.0.9", "10.20.0.5"},
		"lo.office.cuttle.test":          {"127.0.0.1"},
		"self.office.cuttle.test":        {"192.0.2.50"},
		"ll.office.cuttle.test":          {"169.254.1.1"},
		"edge.office.cuttle.test":        {"10.8.0.1"},
		"edge-mapped.office.cuttle.test": {"::ffff:10.8.0.1"},
		"edge-nat64.office.cuttle.test":  {"64:ff9b::a08:1"},
		"pub.office.cuttle.test":         {"203.0.113.77"},
		"other.cuttle.test":              {"10.21.0.9"},
		"p-plain.cuttle.test":            {"10.30.0.5"},
		"p-nat64.cuttle.test":            {"64:ff9b::a1e:5"},
		"p-mapped.cuttle.test":           {"::ffff:10.30.0.5"},
	} {
		n.Map(name, addrs...)
	}
	e.routeAll("10.20.0.5", "10.21.0.5", "10.21.0.7", "10.21.0.9", "198.18.0.9", "127.0.0.1", "192.0.2.50", "169.254.1.1", "10.8.0.1",
		"64:ff9b::a08:1", "203.0.113.77", "203.0.113.50", "10.30.0.5", "64:ff9b::a1e:5")
	const peer = "10.8.0.1"
	decisions := 0
	reached := func(src, target, rule string) {
		t.Helper()
		c := e.connectRawFrom(src, target)
		if res, _ := tlsGet(t, c, e, "origin.cuttle.test", "/echo"); res.StatusCode != http.StatusOK {
			t.Errorf("%s %s: %d", src, target, res.StatusCode)
		}
		c.Close()
		decisions++
		checkDecision(t, e.waitDecisions(decisions)[decisions-1], map[string]string{"target": target, "rule": rule, "action": "direct", "outcome": "ok"})
	}
	refused := func(src, target, rule, classes string) {
		t.Helper()
		res, _ := e.rawFrom(src, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n")
		if res.StatusCode != http.StatusBadGateway {
			t.Fatalf("%s %s through %s: %d, want 502 destination_ip_prohibited", src, target, rule, res.StatusCode)
		}
		generatedHeaders(t, res, http.StatusBadGateway, `cuttle-test; error=destination_ip_prohibited; details="refused address classes: `+classes+`"`)
		decisions++
		checkDecision(t, e.waitDecisions(decisions)[decisions-1], map[string]string{"target": target, "rule": rule, "action": "direct",
			"outcome": "prohibited", "status": "502"})
	}

	// Reached through the flagged rules.
	reached(peer, "app.office.cuttle.test:443", "office-names")
	if res, _ := e.rawFrom(peer, "GET http://app.office.cuttle.test/echo HTTP/1.1\r\nHost: app.office.cuttle.test\r\nConnection: close\r\n\r\n"); res.StatusCode != 200 {
		t.Errorf("remote plain HTTP: %d", res.StatusCode)
	}
	decisions++
	checkDecision(t, e.waitDecisions(decisions)[decisions-1], map[string]string{"kind": "http", "rule": "office-names", "outcome": "ok"})
	reached(peer, "far.office.cuttle.test:443", "office-names")
	reached(peer, "range.cuttle.test:443", "office-range")
	reached(peer, "10.20.0.5:443", "office-literals")
	reached(peer, "pub.office.cuttle.test:443", "office-names")
	want := []string{"10.20.0.5:443", "10.20.0.5:80", "10.21.0.7:443", "10.20.0.5:443", "10.20.0.5:443", "203.0.113.77:443"}
	if d := dialsOf(n); !slices.Equal(d, want) {
		t.Errorf("remote dials %v, want %v", d, want)
	}
	checkDecision(t, byTarget(t, e.waitDecisions(decisions), "connect", "range.cuttle.test:443"), map[string]string{"source": "remote",
		"lookup": "ok", "resolved": "10.20.0.5"})

	// Refused, with zero dials.
	n.Reset()
	for _, c := range []struct{ target, rule, classes string }{
		{"10.21.0.5:443", "remote-default", "private"},
		{"lo.office.cuttle.test:443", "office-names", "loopback"},
		{"self.office.cuttle.test:443", "office-names", "self"},
		{"ll.office.cuttle.test:443", "office-names", "unusable"},
		{"edge.office.cuttle.test:443", "office-names", "private"},
		{"edge-mapped.office.cuttle.test:443", "office-names", "private"},
		{"edge-nat64.office.cuttle.test:443", "office-names", "private"},
		{"10.8.0.1:443", "office-literals", "private"},
		{"other.cuttle.test:443", "remote-default", "private"},
		{"p-plain.cuttle.test:443", "private-only", "private"},
		{"p-nat64.cuttle.test:443", "private-only", "private"},
		{"p-mapped.cuttle.test:443", "private-only", "private"},
		{"10.30.0.5:443", "private-only", "private"},
	} {
		refused(peer, c.target, c.rule, c.classes)
	}
	if d := n.Dials(); len(d) != 0 {
		t.Errorf("refused remote requests dialed %v", d)
	}

	// A local client: the 0003 N4 results, unchanged by the remote flag
	// and the sources.
	n.Reset()
	refused("", "lo.office.cuttle.test:443", "office-names", "loopback")
	refused("", "self.office.cuttle.test:443", "office-names", "self")
	refused("", "ll.office.cuttle.test:443", "office-names", "unusable")
	refused("", "other.cuttle.test:443", "default", "private")
	reached("", "app.office.cuttle.test:443", "office-names")
	reached("", "p-mapped.cuttle.test:443", "private-only")
	reached("", "10.21.0.5:443", "default")
	reached("", "192.0.2.50:443", "default")
	reached("", "10.8.0.1:443", "office-literals")
	want = []string{"10.20.0.5:443", "10.30.0.5:443", "10.21.0.5:443", "192.0.2.50:443", "10.8.0.1:443"}
	if d := dialsOf(n); !slices.Equal(d, want) {
		t.Errorf("local dials %v, want %v", d, want)
	}

	// Own addresses gained since the cached read are refused as self at
	// once, for remote clients; a local client reads the cache.
	n.Reset()
	fresh.set(addrList("192.0.2.50", "10.20.0.5", "203.0.113.50"), nil)
	refused(peer, "10.20.0.5:443", "office-literals", "self")
	refused(peer, "app.office.cuttle.test:443", "office-names", "self")
	refused(peer, "203.0.113.50:443", "remote-default", "self")
	if d := n.Dials(); len(d) != 0 {
		t.Errorf("own addresses dialed %v", d)
	}
	reached("", "10.20.0.5:443", "office-literals")

	// Turning allow_direct off always validates and revokes the flagged
	// rules at once.
	cfg, r := config.ParseFor([]byte(fmt.Sprintf(remotePrivateConfig, "false", "block")), "test.toml", sysx.Darwin)
	if cfg == nil {
		t.Fatalf("allow_direct = false: %v", r.Err())
	}
	var noEffect int
	for _, w := range r.Warnings {
		if strings.HasSuffix(w.Key, ".allow_remote_private") && w.Msg == "no effect while proxy.remote.allow_direct is false" {
			noEffect++
		}
	}
	if noEffect != 3 {
		t.Errorf("%d no-effect warnings, want 3: %v", noEffect, r.Warnings)
	}
	if err := e.p.Reload(cfg); err != nil {
		t.Fatalf("reload: %v", err)
	}
	n.Reset()
	res, _ := e.rawFrom(peer, "CONNECT app.office.cuttle.test:443 HTTP/1.1\r\nHost: app.office.cuttle.test:443\r\n\r\n")
	decisions++
	generatedHeaders(t, res, http.StatusForbidden, `cuttle-test; error=http_request_denied; details="blocked by rule remote-direct"`)
	checkDecision(t, e.waitDecisions(decisions)[decisions-1], map[string]string{"target": "app.office.cuttle.test:443", "source": "remote",
		"rule": "remote-direct", "action": "block", "outcome": "blocked", "status": "403"})
	if ev := n.Events(); len(ev) != 0 {
		t.Errorf("remote-direct refusal made network events %v", ev)
	}
}

// Chain configurations for TestChainRemotePrivate, after design 0010 D13:
// the edge sends the network's names and the names that resolve into its
// prefix to the gateway; the gateway dials third-party names without
// private reach and the network's own names and prefixes with
// allow_remote_private.
const (
	edgeRemotePrivateConfig = `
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
domains = ["internal.cuttle.test", "saas.cuttle.test"]
resolved_cidrs = ["10.20.0.0/16"]
action = "upstream:gateway"
`
	gatewayRemotePrivateConfig = `
name = "cuttle-gateway"

[proxy]
default = "direct"

[proxy.remote]
sources = ["10.8.0.1/32"]
allow_direct = true

[admin]
listen = ""

[[rule]]
name = "loopback"
hosts = ["localhost"]
cidrs = ["127.0.0.0/8", "::1/128"]
action = "direct"
allow_loopback = true

[[rule]]
name = "pac-direct-saas"
domains = ["saas.cuttle.test"]
action = "direct"

[[rule]]
name = "pac-direct"
domains = ["internal.cuttle.test"]
resolved_cidrs = ["10.20.0.0/16"]
action = "direct"
allow_private = true
allow_remote_private = true
`
)

// TestChainRemotePrivate checks G4 of design 0010: edge to gateway with
// the D13 rules. A name that resolves to 10.20.0.5 at both reaches the
// origin behind that private address; the gateway logs source=remote,
// rule=pac-direct, and resolved=10.20.0.5, and the edge decided by its own
// lookup. A third-party name that the gateway resolves to a private
// address takes the rule without the flag there and is refused, so the
// client gets 502.
func TestChainRemotePrivate(t *testing.T) {
	edge := newEnv(t, edgeRemotePrivateConfig)
	gw := edge.peer(gatewayRemotePrivateConfig, envOptions{remote: []string{"10.8.0.1"}})
	edge.net.Route("10.8.0.6:3128", gw.listenerAddr("10.8.0.1"))
	edge.net.Map("app.cuttle.test", "10.20.0.5")
	gw.net.Map("app.cuttle.test", "10.20.0.5")
	gw.net.Map("tenant.saas.cuttle.test", "10.20.0.9")
	gw.routeAll("10.20.0.5", "10.20.0.9")

	c := edge.connectRaw("app.cuttle.test:443")
	if res, _ := tlsGet(t, c, edge, "origin.cuttle.test", "/echo"); res.StatusCode != http.StatusOK {
		t.Fatalf("through the chain: %d", res.StatusCode)
	}
	c.Close()
	res, _ := edge.raw("CONNECT tenant.saas.cuttle.test:443 HTTP/1.1\r\nHost: tenant.saas.cuttle.test:443\r\n\r\n")
	if res.StatusCode != http.StatusBadGateway {
		t.Errorf("third-party name: %d %q", res.StatusCode, res.Header.Get("Proxy-Status"))
	}
	gd := gw.waitDecisions(2)
	checkDecision(t, byTarget(t, gd, "connect", "app.cuttle.test:443"), map[string]string{"source": "remote", "rule": "pac-direct",
		"action": "direct", "lookup": "ok", "resolved": "10.20.0.5", "outcome": "ok"})
	checkDecision(t, byTarget(t, gd, "connect", "tenant.saas.cuttle.test:443"), map[string]string{"source": "remote", "rule": "pac-direct-saas",
		"outcome": "prohibited", "error": "destination_ip_prohibited"})
	ed := edge.waitDecisions(2)
	checkDecision(t, byTarget(t, ed, "connect", "app.cuttle.test:443"), map[string]string{"rule": "office", "lookup": "ok", "resolved": "10.20.0.5",
		"outcome": "ok"})
	checkDecision(t, byTarget(t, ed, "connect", "tenant.saas.cuttle.test:443"), map[string]string{"rule": "office", "lookup": ""})
	if d := gw.net.Dials(); !slices.Equal(d, []netip.AddrPort{netip.MustParseAddrPort("10.20.0.5:443")}) {
		t.Errorf("gateway dials %v", d)
	}
}

// remoteSelfConfig lets remote clients reach private literals in
// 10.20.0.0/16 and public names through direct rules.
const remoteSelfConfig = baseConfig + `
[[rule]]
name = "office"
cidrs = ["10.20.0.0/16"]
action = "direct"
allow_private = true
allow_remote_private = true

[[rule]]
name = "open"
hosts = ["origin.cuttle.test"]
action = "direct"

[proxy.remote]
sources = ["10.8.0.1/32"]
allow_direct = true
`

// TestRemoteSelfReadFailure checks G7 of design 0010: with a fresh read of
// own addresses that fails or finds no address, a remote request for an
// address that only the cached read lists is still refused as self, and
// other private addresses of the flagged rule are reached; with the cache
// empty as well, every remote direct request gets 502
// destination_ip_prohibited with "own addresses unknown" and zero dials,
// and the warning is logged once per minute of the instance's clock,
// while local clients are unaffected.
func TestRemoteSelfReadFailure(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
	}{{"failed read", errors.New("read failed")}, {"empty read", nil}} {
		t.Run(c.name, func(t *testing.T) {
			fresh := &freshSelf{err: c.err}
			e := newEnvWith(t, remoteSelfConfig, envOptions{remote: []string{"10.8.0.1"}, selfFresh: fresh.read,
				selfAddrs: func() []netip.Addr { return addrList("192.0.2.50", "10.20.0.9") }})
			e.routeAll("10.20.0.9", "10.20.0.5")
			res, _ := e.rawFrom("10.8.0.1", "CONNECT 10.20.0.9:443 HTTP/1.1\r\nHost: 10.20.0.9:443\r\n\r\n")
			generatedHeaders(t, res, http.StatusBadGateway, `cuttle-test; error=destination_ip_prohibited; details="refused address classes: self"`)
			c := e.connectRawFrom("10.8.0.1", "10.20.0.5:443")
			c.Close()
			if d := dialsOf(e.net); !slices.Equal(d, []string{"10.20.0.5:443"}) {
				t.Errorf("dials %v", d)
			}
		})
	}

	t.Run("no read succeeded", func(t *testing.T) {
		var mu sync.Mutex
		now := time.Unix(1_800_000_000, 0)
		clock := func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		}
		fresh := &freshSelf{err: errors.New("read failed")}
		e := newEnvWith(t, remoteSelfConfig, envOptions{remote: []string{"10.8.0.1"}, selfFresh: fresh.read, clock: clock,
			selfAddrs: func() []netip.Addr { return nil }})
		e.routeAll("10.20.0.5")
		warnings := func() int { return strings.Count(e.logs.String(), `msg="own addresses unknown"`) }
		for i, target := range []string{"origin.cuttle.test:443", "10.20.0.5:443", "origin.cuttle.test:443"} {
			res, _ := e.rawFrom("10.8.0.1", "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n")
			generatedHeaders(t, res, http.StatusBadGateway, `cuttle-test; error=destination_ip_prohibited; details="own addresses unknown"`)
			checkDecision(t, e.waitDecisions(i + 1)[i], map[string]string{"target": target, "source": "remote", "outcome": "prohibited"})
		}
		if got := warnings(); got != 1 {
			t.Errorf("%d warnings within a minute, want 1:\n%s", got, e.logs.String())
		}
		if !strings.Contains(e.logs.String(), `level=WARN msg="own addresses unknown"`) {
			t.Errorf("warning line:\n%s", e.logs.String())
		}
		mu.Lock()
		now = now.Add(61 * time.Second)
		mu.Unlock()
		res, _ := e.rawFrom("10.8.0.1", "CONNECT origin.cuttle.test:443 HTTP/1.1\r\nHost: origin.cuttle.test:443\r\n\r\n")
		if res.StatusCode != http.StatusBadGateway || warnings() != 2 {
			t.Errorf("a minute later: %d, %d warnings", res.StatusCode, warnings())
		}
		if d := e.net.Dials(); len(d) != 0 {
			t.Errorf("remote dials without own addresses: %v", d)
		}
		// Local clients are unaffected.
		for _, target := range []string{"origin.cuttle.test:443", "10.20.0.5:443"} {
			c := e.connectRaw(target)
			c.Close()
		}
		if d := dialsOf(e.net); !slices.Equal(d, []string{"203.0.113.10:443", "10.20.0.5:443"}) || warnings() != 2 {
			t.Errorf("local dials %v, %d warnings", d, warnings())
		}
	})
}
