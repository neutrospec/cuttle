package config

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"testing"

	"github.com/neutrospec/cuttle/internal/policy"
	"github.com/neutrospec/cuttle/internal/sysx"
)

// explainResolvedConfig is the gateway of design 0010 D13 in small: a
// name rule for an upstream, the network's own names and prefixes routed
// direct with allow_private, a block over an address range, and the
// uplink as the default list.
const explainResolvedConfig = `name = "cuttle-gateway"

[proxy]
default = "direct"
interfaces = ["uplink"]

[[interface]]
name = "office-eth"
mac = "00:00:5e:00:53:0a"

[[interface]]
name = "uplink"
mac = "00:00:5e:00:53:1a"

[[upstream]]
name = "egress"
address = "192.0.2.30:8080"
disclosure = "none"

[[rule]]
name = "pac-proxy"
domains = ["partner.example"]
action = "upstream:egress"

[[rule]]
name = "pac-direct"
hosts = ["app.example.com"]
resolved_cidrs = ["10.20.0.0/16", "203.0.113.0/24"]
action = "direct"
allow_private = true
interfaces = ["office-eth"]

[[rule]]
name = "ads"
resolved_cidrs = ["198.51.100.0/24"]
action = "block"
`

// TestExplainResolved checks the explanation part of R10 of design 0010:
// without addresses, a name that reaches an address rule names the first
// rule that needs a lookup and the decision when no address matches;
// with addresses, the matched address and prefix, the dial set, and each
// address's verdict; a target that reaches no address rule, an IP
// literal, and a name matched by name explain as before; and
// ExplainLookup makes one lookup and reports its failure.
func TestExplainResolved(t *testing.T) {
	cfg, r := ParseFor([]byte(explainResolvedConfig), "x.toml", sysx.Darwin)
	if cfg == nil {
		t.Fatalf("invalid sample: %v", r.Errors)
	}
	addrs := func(list ...string) []netip.Addr {
		var out []netip.Addr
		for _, s := range list {
			out = append(out, netip.MustParseAddr(s))
		}
		return out
	}
	type lines struct{ lookup, rule, action, address string }
	for _, c := range []struct {
		name   string
		target string
		addrs  []netip.Addr
		want   lines
	}{
		{"not resolved", "https://other.example/", nil, lines{"needed at rule pac-direct (#2); not performed",
			"default (proxy.default), when no address is in a resolved_cidrs prefix", "direct",
			"checked after resolution; allows public addresses"}},
		{"matched by address", "https://other.example/", addrs("198.18.0.9", "10.20.0.5", "2001:db8::5"), lines{"given: 198.18.0.9, 10.20.0.5, 2001:db8::5",
			"pac-direct (#2), 10.20.0.5 in 10.20.0.0/16", "direct (allow_private)", "dial 10.20.0.5: allowed, private address"}},
		{"several matched", "https://other.example/", addrs("10.20.0.5", "203.0.113.9"), lines{"given: 10.20.0.5, 203.0.113.9",
			"pac-direct (#2), 10.20.0.5 in 10.20.0.0/16", "direct (allow_private)",
			"dial 10.20.0.5: allowed, private address; 203.0.113.9: allowed, public address"}},
		{"no address in range", "https://other.example/", addrs("198.18.0.9", "127.0.0.1"), lines{"given: 198.18.0.9, 127.0.0.1",
			"default (proxy.default)", "direct", "dial 198.18.0.9: allowed, public address; 127.0.0.1: refused, loopback address"}},
		{"every address refused", "https://other.example/", addrs("10.21.0.5"), lines{"given: 10.21.0.5", "default (proxy.default)", "direct",
			"dial 10.21.0.5: refused, private address; 502 destination_ip_prohibited"}},
		{"a later block", "https://other.example/", addrs("198.51.100.4"), lines{"given: 198.51.100.4", "ads (#3), 198.51.100.4 in 198.51.100.0/24",
			"block (403)", ""}},
		{"matched by name, no lookup", "https://app.example.com/", nil, lines{"", "pac-direct (#2)", "direct (allow_private)",
			"checked after resolution; allows public and private addresses"}},
		{"before any address rule", "https://www.partner.example/", nil, lines{"", "pac-proxy (#1)",
			"upstream:egress -> 192.0.2.30:8080 (disclosure none)", ""}},
		{"an IP literal", "https://10.20.7.7/", nil, lines{"", "pac-direct (#2), 10.20.7.7 in 10.20.0.0/16", "direct (allow_private)",
			"allowed: private address"}},
		{"addresses with an IP literal", "https://198.18.0.1/", addrs("10.20.0.5"), lines{"", "default (proxy.default)", "direct",
			"allowed: public address"}},
	} {
		e, err := Explain(cfg, c.target, policy.SourceLocal, c.addrs)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got := lines{e.LookupText(), e.RuleText(), e.ActionText(), e.AddressText()}
		if got != c.want {
			t.Errorf("%s:\n got %+v\nwant %+v", c.name, got, c.want)
		}
	}
	e, _ := Explain(cfg, "https://other.example/", policy.SourceLocal, nil)
	if !e.NoMatch || e.LookupAt != 2 || e.LookupRule != "pac-direct" || e.MatchedAddr.IsValid() {
		t.Errorf("not resolved: NoMatch %v, LookupAt %d %q, MatchedAddr %v", e.NoMatch, e.LookupAt, e.LookupRule, e.MatchedAddr)
	}
	if e.InterfacesText() != "uplink (proxy.interfaces); public addresses only" {
		t.Errorf("interfaces %q", e.InterfacesText())
	}
	e, _ = Explain(cfg, "https://other.example/", policy.SourceLocal, addrs("10.20.0.5"))
	if e.NoMatch || e.MatchedAddr != netip.MustParseAddr("10.20.0.5") || e.MatchedPrefix.String() != "10.20.0.0/16" ||
		e.InterfacesText() != "office-eth (rule pac-direct); public addresses only" {
		t.Errorf("with addresses: %+v", e)
	}

	// ExplainLookup makes one lookup for a name, none for a literal, and
	// says how it failed.
	calls := 0
	lookup := func(answer []string, err error) func(context.Context, string) ([]netip.Addr, error) {
		return func(_ context.Context, host string) ([]netip.Addr, error) {
			calls++
			if host != "other.example" {
				t.Errorf("looked up %q", host)
			}
			return addrs(answer...), err
		}
	}
	for _, c := range []struct {
		answer []string
		err    error
		want   lines
	}{
		{[]string{"198.18.0.9", "10.20.0.5"}, nil, lines{"looked up: 198.18.0.9, 10.20.0.5", "pac-direct (#2), 10.20.0.5 in 10.20.0.0/16",
			"direct (allow_private)", "dial 10.20.0.5: allowed, private address"}},
		{nil, &net.DNSError{Err: "no such host", Name: "other.example", IsNotFound: true}, lines{"looked up: failed, no such host",
			"default (proxy.default)", "direct", "lookup failed, 502 dns_error"}},
		{[]string{}, nil, lines{"looked up: no address", "default (proxy.default)", "direct", "lookup failed, 502 dns_error"}},
	} {
		calls = 0
		e, err := ExplainLookup(context.Background(), cfg, "https://other.example/", policy.SourceLocal, lookup(c.answer, c.err))
		if err != nil {
			t.Fatal(err)
		}
		got := lines{e.LookupText(), e.RuleText(), e.ActionText(), e.AddressText()}
		if calls != 1 || got != c.want || !e.LookedUp {
			t.Errorf("lookup %v %v: %d calls\n got %+v\nwant %+v", c.answer, c.err, calls, got, c.want)
		}
	}
	calls = 0
	if e, _ := ExplainLookup(context.Background(), cfg, "10.20.0.5:443", policy.SourceLocal, lookup(nil, nil)); calls != 0 || e.LookedUp {
		t.Errorf("literal: %d calls", calls)
	}
	// A remote client: the lookup is the same; the verdicts are remote's.
	e, _ = Explain(cfg, "https://other.example/", policy.SourceRemote, addrs("10.20.0.5"))
	if !strings.HasPrefix(e.RuleText(), "remote-direct") || e.Matched != 2 {
		t.Errorf("remote: %s, matched %d", e.RuleText(), e.Matched)
	}
}
