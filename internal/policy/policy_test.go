package policy

import (
	"net/netip"
	"strings"
	"testing"

	"github.com/neutrospec/cuttle/internal/authority"
)

func mustConnect(t *testing.T, s string) authority.Authority {
	t.Helper()
	a, err := authority.ParseConnect(s)
	if err != nil {
		t.Fatalf("ParseConnect(%q): %v", s, err)
	}
	return a
}

// TestPolicyTable checks rule order, hosts, domains label boundaries, cidrs,
// ports, and both defaults (C8), plus the remote steps of D4 that the policy
// decides.
func TestPolicyTable(t *testing.T) {
	gw := Route{Action: ActionUpstream, Upstream: "gateway"}
	p := New(Settings{
		Rules: []Rule{
			{Name: "loopback", Hosts: []string{"localhost"},
				CIDRs:         []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")},
				Route:         Route{Action: ActionDirect},
				AllowLoopback: true},
			{Name: "ads", Domains: []string{"ads.example.net"}, Route: Route{Action: ActionBlock}},
			{Name: "restricted", Domains: []string{"internal.example"}, Route: gw},
			// Shadowed by "restricted" for every port: first match wins.
			{Name: "never", Hosts: []string{"wiki.internal.example"}, Route: Route{Action: ActionBlock}},
			{Name: "exact", Hosts: []string{"exact.example"}, Route: Route{Action: ActionBlock}},
			{Name: "ssh-only", Domains: []string{"ports.example"}, Ports: []uint16{22}, Route: Route{Action: ActionBlock}},
			{Name: "lan", Domains: []string{"lan"}, Route: Route{Action: ActionDirect}, AllowPrivate: true},
			{Name: "net10", CIDRs: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}, Route: gw},
			{Name: "v6doc", CIDRs: []netip.Prefix{netip.MustParsePrefix("2001:db8::/32")}, Route: Route{Action: ActionBlock}},
			{Name: "port-8081", Ports: []uint16{8081}, Route: Route{Action: ActionBlock}},
			{Name: "public-direct", Hosts: []string{"public.example"}, Route: Route{Action: ActionDirect}},
			// The gateway name of design 0013 D3: an rd-gateway rule takes
			// no direct flags, and remote-direct leaves it alone.
			{Name: "rdg", Hosts: []string{"rdg.example"}, Ports: []uint16{443}, Route: Route{Action: ActionRDGateway}},
		},
		Default:       Route{Action: ActionDirect},
		RemoteDefault: Route{Action: ActionBlock},
		RemotePorts:   []uint16{80, 443},
	})
	cases := []struct {
		target   string
		src      SourceClass
		rule     string
		index    int
		route    string
		loopback bool
		private  bool
	}{
		{"localhost:3000", SourceLocal, "loopback", 1, "direct", true, false},
		{"127.0.0.1:8443", SourceLocal, "loopback", 1, "direct", true, false},
		{"[::1]:22", SourceLocal, "loopback", 1, "direct", true, false},
		// Names never match cidrs; IP literals never match hosts or domains.
		{"127.0.0.1.nip.example:80", SourceLocal, "default", 0, "direct", false, false},
		{"ads.example.net:443", SourceLocal, "ads", 2, "block", false, false},
		{"x.ads.example.net:443", SourceLocal, "ads", 2, "block", false, false},
		{"badads.example.net:443", SourceLocal, "default", 0, "direct", false, false},
		{"example.net:443", SourceLocal, "default", 0, "direct", false, false},
		{"internal.example:443", SourceLocal, "restricted", 3, "upstream:gateway", false, false},
		{"wiki.internal.example:443", SourceLocal, "restricted", 3, "upstream:gateway", false, false},
		{"a.b.internal.example:8080", SourceLocal, "restricted", 3, "upstream:gateway", false, false},
		{"badinternal.example:443", SourceLocal, "default", 0, "direct", false, false},
		{"exact.example:443", SourceLocal, "exact", 5, "block", false, false},
		{"sub.exact.example:443", SourceLocal, "default", 0, "direct", false, false},
		{"ports.example:22", SourceLocal, "ssh-only", 6, "block", false, false},
		{"ports.example:443", SourceLocal, "default", 0, "direct", false, false},
		{"nas.lan:443", SourceLocal, "lan", 7, "direct", false, true},
		{"10.1.2.3:443", SourceLocal, "net10", 8, "upstream:gateway", false, false},
		{"11.1.2.3:443", SourceLocal, "default", 0, "direct", false, false},
		{"[2001:db8::1]:443", SourceLocal, "v6doc", 9, "block", false, false},
		{"anything.example:8081", SourceLocal, "port-8081", 10, "block", false, false},
		{"192.0.2.1:8081", SourceLocal, "port-8081", 10, "block", false, false},
		{"rdg.example:443", SourceLocal, "rdg", 12, "rd-gateway", false, false},
		{"rdg.example:8443", SourceLocal, "default", 0, "direct", false, false},

		// Remote clients: port policy first, then rules, then the remote
		// default; direct needs allow_direct; flags never apply.
		{"wiki.internal.example:22", SourceRemote, "port", 0, "block", false, false},
		{"wiki.internal.example:443", SourceRemote, "restricted", 3, "upstream:gateway", false, false},
		{"unmatched.example:443", SourceRemote, "remote-default", 0, "block", false, false},
		{"public.example:443", SourceRemote, "remote-direct", 0, "block", false, false},
		{"localhost:80", SourceRemote, "remote-direct", 0, "block", false, false},
		{"ads.example.net:80", SourceRemote, "ads", 2, "block", false, false},
		// The port policy and the rest of the evaluation apply to the
		// action as to any CONNECT (design 0013 D3).
		{"rdg.example:443", SourceRemote, "rdg", 12, "rd-gateway", false, false},
		{"rdg.example:22", SourceRemote, "port", 0, "block", false, false},
	}
	for _, c := range cases {
		d := p.Decide(mustConnect(t, c.target), KindConnect, c.src, nil)
		if d.Rule != c.rule || d.RuleIndex != c.index || d.Route().String() != c.route ||
			d.AllowLoopback != c.loopback || d.AllowPrivate != c.private {
			t.Errorf("%s %s: got rule %q #%d %s loopback=%v private=%v; want %q #%d %s loopback=%v private=%v",
				c.src, c.target, d.Rule, d.RuleIndex, d.Route(), d.AllowLoopback, d.AllowPrivate,
				c.rule, c.index, c.route, c.loopback, c.private)
		}
		if d.Source != c.src || d.Kind != KindConnect || d.Target.String() != mustConnect(t, c.target).String() {
			t.Errorf("%s: decision does not carry its inputs: %+v", c.target, d)
		}
	}

	// The block default for local clients, and remote direct allowed.
	p2 := New(Settings{
		Rules: []Rule{
			{Name: "lan", Domains: []string{"lan"}, Route: Route{Action: ActionDirect}, AllowPrivate: true, AllowLoopback: true},
		},
		Default:           Route{Action: ActionBlock},
		RemoteDefault:     Route{Action: ActionDirect},
		RemotePorts:       []uint16{443},
		RemoteAllowDirect: true,
	})
	for _, c := range []struct {
		target string
		src    SourceClass
		rule   string
		route  string
		flags  bool
	}{
		{"example.com:443", SourceLocal, "default", "block", false},
		{"nas.lan:443", SourceLocal, "lan", "direct", true},
		{"example.com:443", SourceRemote, "remote-default", "direct", false},
		{"nas.lan:443", SourceRemote, "lan", "direct", false},
		{"nas.lan:80", SourceRemote, "port", "block", false},
	} {
		d := p2.Decide(mustConnect(t, c.target), KindHTTP, c.src, nil)
		if d.Rule != c.rule || d.Route().String() != c.route || d.AllowPrivate != c.flags || d.AllowLoopback != c.flags {
			t.Errorf("p2 %s %s: got %q %s flags=%v/%v", c.src, c.target, d.Rule, d.Route(), d.AllowLoopback, d.AllowPrivate)
		}
		if d.Kind != KindHTTP {
			t.Errorf("kind not carried")
		}
	}

	// A forward's connection has no port policy, for remote clients too;
	// the rest of the evaluation is a CONNECT's (design 0013 D2).
	for _, c := range []struct {
		target string
		src    SourceClass
		rule   string
		route  string
	}{
		{"wiki.internal.example:22", SourceRemote, "restricted", "upstream:gateway"},
		{"unmatched.example:3389", SourceRemote, "remote-default", "block"},
		{"public.example:8443", SourceRemote, "remote-direct", "block"},
		{"ports.example:22", SourceLocal, "ssh-only", "block"},
		{"example.net:22", SourceLocal, "default", "direct"},
	} {
		d := p.Decide(mustConnect(t, c.target), KindForward, c.src, nil)
		if d.Rule != c.rule || d.Route().String() != c.route || d.Kind != KindForward {
			t.Errorf("forward %s %s: got %q %s kind %s", c.src, c.target, d.Rule, d.Route(), d.Kind)
		}
	}
	if KindForward.String() != "forward" || KindConnect.String() != "connect" || KindHTTP.String() != "http" ||
		KindChannel.String() != "channel" {
		t.Errorf("kind names %s %s %s %s", KindForward, KindConnect, KindHTTP, KindChannel)
	}

	// A channel of a remote session has rd_gateway.ports as its port
	// policy instead of proxy.remote.ports; a local session's has none
	// (design 0013 D10).
	pc := New(Settings{
		Rules:         []Rule{{Name: "pcs", Hosts: []string{"pc.example"}, Route: Route{Action: ActionDirect}}},
		Default:       Route{Action: ActionDirect},
		RemoteDefault: Route{Action: ActionBlock},
		RemotePorts:   []uint16{80, 443},
		ChannelPorts:  []uint16{3389},
		// Remote direct allowed, so that the port step decides alone.
		RemoteAllowDirect: true,
	})
	for _, c := range []struct {
		target string
		kind   Kind
		src    SourceClass
		rule   string
	}{
		{"pc.example:3389", KindChannel, SourceRemote, "pcs"},
		{"pc.example:443", KindChannel, SourceRemote, "port"},
		{"pc.example:3390", KindChannel, SourceLocal, "pcs"},
		{"pc.example:3389", KindConnect, SourceRemote, "port"},
		{"pc.example:443", KindConnect, SourceRemote, "pcs"},
	} {
		d := pc.Decide(mustConnect(t, c.target), c.kind, c.src, nil)
		if d.Rule != c.rule || d.Kind != c.kind {
			t.Errorf("%s %s %s: rule %q kind %s", c.kind, c.src, c.target, d.Rule, d.Kind)
		}
	}
	if d := New(Settings{RemoteAllowDirect: true}).Decide(mustConnect(t, "pc.example:3389"), KindChannel, SourceRemote, nil); d.Rule != RulePort {
		t.Errorf("no rd_gateway.ports: rule %q, want port", d.Rule)
	}
}

func TestParseRoute(t *testing.T) {
	for _, c := range []struct {
		in, want string
		ok       bool
	}{
		{"direct", "direct", true},
		{"block", "block", true},
		{"upstream:gateway", "upstream:gateway", true},
		{"rd-gateway", "rd-gateway", true},
		{"rd_gateway", "", false},
		{"upstream:", "", false},
		{"Direct", "", false},
		{"deny", "", false},
		{"", "", false},
	} {
		r, err := ParseRoute(c.in)
		if (err == nil) != c.ok || (err == nil && r.String() != c.want) {
			t.Errorf("ParseRoute(%q) = %v, %v", c.in, r, err)
		}
	}
}

// TestDecideRemotePrivate checks the decision part of design 0010 D7: a
// remote client's direct route through a rule with allow_remote_private
// carries the flag, by name and as a literal, and without the local
// flags; a local client's never does; a rule without it, the remote
// default, and a remote direct route without allow_direct carry none.
func TestDecideRemotePrivate(t *testing.T) {
	settings := Settings{
		Rules: []Rule{
			{Name: "office", Domains: []string{"internal.example"}, CIDRs: []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")},
				Route: Route{Action: ActionDirect}, AllowPrivate: true, AllowRemotePrivate: true},
			{Name: "lan", Domains: []string{"lan"}, Route: Route{Action: ActionDirect}, AllowPrivate: true},
		},
		Default: Route{Action: ActionDirect}, RemoteDefault: Route{Action: ActionDirect},
		RemotePorts: []uint16{443}, RemoteAllowDirect: true,
	}
	p := New(settings)
	for _, c := range []struct {
		target string
		src    SourceClass
		rule   string
		flag   bool
	}{
		{"app.internal.example:443", SourceRemote, "office", true},
		{"10.20.0.5:443", SourceRemote, "office", true},
		{"app.internal.example:443", SourceLocal, "office", false},
		{"nas.lan:443", SourceRemote, "lan", false},
		{"other.example:443", SourceRemote, RuleRemoteDefault, false},
	} {
		d := p.Decide(mustConnect(t, c.target), KindConnect, c.src, nil)
		if d.Rule != c.rule || d.AllowRemotePrivate != c.flag {
			t.Errorf("%s (%s): rule %s, allow_remote_private %v; want %s, %v", c.target, c.src, d.Rule, d.AllowRemotePrivate, c.rule, c.flag)
		}
		if c.src == SourceRemote && (d.AllowPrivate || d.AllowLoopback) {
			t.Errorf("%s: a remote decision carries a local flag: %+v", c.target, d)
		}
	}
	settings.RemoteAllowDirect, settings.RemoteDefault = false, Route{Action: ActionBlock}
	if d := New(settings).Decide(mustConnect(t, "app.internal.example:443"), KindConnect, SourceRemote, nil); d.Rule != RuleRemoteDirect ||
		d.AllowRemotePrivate {
		t.Errorf("without allow_direct: %+v", d)
	}
}

// TestDecideBindPrivate checks that a direct rule's bind_private and
// failover_private reach the decision for local and remote clients alike,
// and that no other route carries them (design 0010 D6: remote clients
// with D7 get the same plan; design 0012 D3).
func TestDecideBindPrivate(t *testing.T) {
	settings := Settings{
		Rules: []Rule{
			{Name: "office", Domains: []string{"internal.example"}, Route: Route{Action: ActionDirect}, AllowPrivate: true,
				AllowRemotePrivate: true, Interfaces: []string{"eth-a"}, BindPrivate: true},
			{Name: "lan", Domains: []string{"lan"}, Route: Route{Action: ActionDirect}, AllowPrivate: true, Interfaces: []string{"eth-a"}},
			{Name: "fail", Domains: []string{"fail.example"}, Route: Route{Action: ActionDirect}, AllowPrivate: true,
				AllowRemotePrivate: true, Interfaces: []string{"eth-a"}, BindPrivate: true, FailoverPrivate: true},
			{Name: "up", Domains: []string{"partner.example"}, Route: Route{Action: ActionUpstream, Upstream: "gateway"}},
		},
		Default: Route{Action: ActionDirect}, RemoteDefault: Route{Action: ActionDirect},
		RemotePorts: []uint16{443}, RemoteAllowDirect: true, Interfaces: []string{"eth-b"},
	}
	p := New(settings)
	for _, c := range []struct {
		target string
		src    SourceClass
		rule   string
		flag   bool
		list   string
		fail   bool
	}{
		{"app.internal.example:443", SourceLocal, "office", true, "eth-a", false},
		{"app.internal.example:443", SourceRemote, "office", true, "eth-a", false},
		{"a.fail.example:443", SourceLocal, "fail", true, "eth-a", true},
		{"a.fail.example:443", SourceRemote, "fail", true, "eth-a", true},
		{"nas.lan:443", SourceLocal, "lan", false, "eth-a", false},
		{"files.partner.example:443", SourceLocal, "up", false, "", false},
		{"other.example:443", SourceLocal, RuleDefault, false, "eth-b", false},
	} {
		d := p.Decide(mustConnect(t, c.target), KindConnect, c.src, nil)
		if d.Rule != c.rule || d.BindPrivate != c.flag || strings.Join(d.Interfaces, ",") != c.list || d.FailoverPrivate != c.fail {
			t.Errorf("%s (%s): rule %s, bind_private %v, list %q, failover_private %v; want %s, %v, %q, %v", c.target, c.src, d.Rule,
				d.BindPrivate, d.Interfaces, d.FailoverPrivate, c.rule, c.flag, c.list, c.fail)
		}
	}
	settings.RemoteAllowDirect, settings.RemoteDefault = false, Route{Action: ActionBlock}
	if d := New(settings).Decide(mustConnect(t, "app.internal.example:443"), KindConnect, SourceRemote, nil); d.Rule != RuleRemoteDirect ||
		d.BindPrivate {
		t.Errorf("without allow_direct: %+v", d)
	}
}
