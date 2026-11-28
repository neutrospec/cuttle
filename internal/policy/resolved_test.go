package policy

import (
	"errors"
	"math/rand/v2"
	"net"
	"net/netip"
	"slices"
	"testing"
)

func prefixes(t *testing.T, list ...string) Ranges {
	t.Helper()
	ps := make([]netip.Prefix, len(list))
	for i, s := range list {
		ps[i] = netip.MustParsePrefix(s)
	}
	return CompileRanges(ps)
}

// counting returns a Lookup that answers addrs or err and counts its
// calls.
func counting(calls *int, err error, addrs ...string) Lookup {
	return func() ([]netip.Addr, error) {
		*calls++
		if err != nil {
			return nil, err
		}
		out := make([]netip.Addr, 0, len(addrs))
		for _, a := range addrs {
			out = append(out, netip.MustParseAddr(a))
		}
		return out, nil
	}
}

// TestPolicyResolved checks R2 of design 0010: the decision lookup is
// lazy, made once, and only for a name that reaches an address condition
// whose port condition holds and whose name conditions did not match; an
// IP literal matches without one; matching reads any address and the
// IPv4 address embedded in IPv4-mapped and NAT64 answers; Matched holds
// only the addresses inside the prefixes, in the resolver's order; and a
// failed or empty lookup makes the address conditions false while
// evaluation continues.
func TestPolicyResolved(t *testing.T) {
	direct := Route{Action: ActionDirect}
	gw := Route{Action: ActionUpstream, Upstream: "gateway"}
	p := New(Settings{
		Rules: []Rule{
			{Name: "ssh", Resolved: prefixes(t, "10.20.0.0/16"), Ports: []uint16{22}, Route: Route{Action: ActionBlock}},
			{Name: "named", Hosts: []string{"app.example.com"}, Resolved: prefixes(t, "10.30.0.0/16"), Route: direct, AllowPrivate: true},
			{Name: "first", Resolved: prefixes(t, "10.40.0.0/16"), Route: Route{Action: ActionBlock}},
			{Name: "second", Resolved: prefixes(t, "10.50.0.0/16"), Route: gw},
			{Name: "office", Domains: []string{"internal.example"}, Resolved: prefixes(t, "10.20.0.0/16", "2001:db8::/32", "203.0.113.0/24"),
				Route: direct, AllowPrivate: true},
			{Name: "after", Hosts: []string{"late.example"}, Route: gw},
		},
		Default:           direct,
		RemoteDefault:     Route{Action: ActionBlock},
		RemotePorts:       []uint16{80, 443},
		RemoteAllowDirect: true,
	})
	notFound := &net.DNSError{Err: "no such host", Name: "x", IsNotFound: true}
	for _, c := range []struct {
		name    string
		target  string
		src     SourceClass
		err     error
		answer  []string
		rule    string
		calls   int
		at      int
		matched []string
		prefix  string
		lookErr error
	}{
		{name: "a name rule never looks up", target: "app.example.com:443", answer: []string{"10.30.0.5"}, rule: "named", calls: 0},
		{name: "an earlier address rule looks up before a domain matches", target: "wiki.internal.example:443", answer: []string{"10.20.0.5"}, rule: "office", calls: 1, at: 2},
		{name: "three address rules, one lookup", target: "other.example:443", answer: []string{"198.18.0.9", "10.20.0.5"}, rule: "office",
			calls: 1, at: 2, matched: []string{"10.20.0.5"}, prefix: "10.20.0.0/16"},
		{name: "ports that hold: the first address rule looks up", target: "x.example:22", answer: []string{"10.20.0.5"}, rule: "ssh",
			calls: 1, at: 1, matched: []string{"10.20.0.5"}, prefix: "10.20.0.0/16"},
		// Rule 1's ports exclude port 443, so rule 2 makes the lookup.
		{name: "ports that exclude the target: no lookup there", target: "y.example:443", answer: []string{"10.20.0.5"}, rule: "office",
			calls: 1, at: 2, matched: []string{"10.20.0.5"}, prefix: "10.20.0.0/16"},
		{name: "a remote request on a closed port", target: "x.example:22", src: SourceRemote, answer: []string{"10.20.0.5"}, rule: RulePort, calls: 0},
		{name: "an IP literal", target: "10.20.0.5:443", rule: "office", calls: 0, matched: []string{"10.20.0.5"}, prefix: "10.20.0.0/16"},
		{name: "an IPv6 literal", target: "[2001:db8::7]:443", rule: "office", calls: 0, matched: []string{"2001:db8::7"}, prefix: "2001:db8::/32"},
		{name: "only the AAAA matches", target: "dual.example:443", answer: []string{"198.18.0.9", "2001:db8::5"}, rule: "office",
			calls: 1, at: 2, matched: []string{"2001:db8::5"}, prefix: "2001:db8::/32"},
		{name: "every matching address in order", target: "many.example:443", answer: []string{"10.20.0.6", "198.18.0.9", "203.0.113.9"},
			rule: "office", calls: 1, at: 2, matched: []string{"10.20.0.6", "203.0.113.9"}, prefix: "10.20.0.0/16"},
		{name: "IPv4-mapped answer", target: "mapped.example:443", answer: []string{"::ffff:10.40.1.2"}, rule: "first",
			calls: 1, at: 2, matched: []string{"::ffff:10.40.1.2"}, prefix: "10.40.0.0/16"},
		{name: "NAT64 answer", target: "nat64.example:443", answer: []string{"64:ff9b::a32:102"}, rule: "second",
			calls: 1, at: 2, matched: []string{"64:ff9b::a32:102"}, prefix: "10.50.0.0/16"},
		{name: "no address in range", target: "public.example:443", answer: []string{"198.18.0.9"}, rule: RuleDefault, calls: 1, at: 2},
		{name: "a failed lookup continues", target: "late.example:443", err: notFound, rule: "after", calls: 1, at: 2, lookErr: notFound},
		{name: "a failed lookup reaches the default", target: "gone.example:443", err: notFound, rule: RuleDefault, calls: 1, at: 2, lookErr: notFound},
		{name: "an empty lookup continues", target: "late.example:443", answer: []string{}, rule: "after", calls: 1, at: 2, lookErr: ErrNoAddress},
		{name: "remote, address rule", target: "x.example:443", src: SourceRemote, answer: []string{"10.20.0.5"}, rule: "office",
			calls: 1, at: 2, matched: []string{"10.20.0.5"}, prefix: "10.20.0.0/16"},
	} {
		calls := 0
		d := p.Decide(mustConnect(t, c.target), KindConnect, c.src, counting(&calls, c.err, c.answer...))
		var matched []string
		for _, a := range d.Matched {
			matched = append(matched, a.String())
		}
		prefix := ""
		if d.MatchedPrefix.IsValid() {
			prefix = d.MatchedPrefix.String()
		}
		if d.Rule != c.rule || calls != c.calls || d.LookupAt != c.at || !slices.Equal(matched, c.matched) || prefix != c.prefix ||
			d.Looked != (c.calls > 0) || !errors.Is(d.LookupErr, c.lookErr) || (c.lookErr == nil && d.LookupErr != nil) {
			t.Errorf("%s: rule %s, %d calls, at %d, matched %v in %q, looked %v, error %v; want %s, %d, %d, %v in %q, error %v",
				c.name, d.Rule, calls, d.LookupAt, matched, prefix, d.Looked, d.LookupErr, c.rule, c.calls, c.at, c.matched, c.prefix, c.lookErr)
		}
		if d.Looked && d.LookupErr == nil && len(d.Addrs) != len(c.answer) {
			t.Errorf("%s: Addrs %v, want the whole answer %v", c.name, d.Addrs, c.answer)
		}
		if !d.LookupFailed() != (c.lookErr == nil) {
			t.Errorf("%s: LookupFailed %v", c.name, d.LookupFailed())
		}
	}

	// A nil Lookup behaves as one that returns ErrNotResolved: no
	// network, and the decision that applies when no address matches.
	d := p.Decide(mustConnect(t, "late.example:443"), KindConnect, SourceLocal, nil)
	if d.Rule != "after" || !d.Looked || !errors.Is(d.LookupErr, ErrNotResolved) || d.LookupAt != 2 {
		t.Errorf("nil lookup: %+v", d)
	}
	// remote-direct keeps the lookup on record and drops the match.
	pr := New(Settings{Rules: []Rule{{Name: "office", Resolved: prefixes(t, "10.20.0.0/16"), Route: direct}},
		Default: direct, RemoteDefault: Route{Action: ActionBlock}, RemotePorts: []uint16{443}})
	calls := 0
	d = pr.Decide(mustConnect(t, "x.example:443"), KindConnect, SourceRemote, counting(&calls, nil, "10.20.0.5"))
	if d.Rule != RuleRemoteDirect || d.Action != ActionBlock || !d.Looked || calls != 1 || len(d.Matched) != 0 || d.LookupAt != 1 {
		t.Errorf("remote-direct: %+v, %d calls", d, calls)
	}
}

// TestRanges checks R3 of design 0010: Contains agrees with a linear
// Prefix.Contains over random sets of nested, overlapping, and adjacent
// prefixes of both families, /0 to /32 and /128, and returns a prefix
// of the set that holds the address; IPv4-mapped and NAT64 addresses
// match by the IPv4 address they embed.
func TestRanges(t *testing.T) {
	rng := rand.New(rand.NewPCG(10, 2026))
	base4 := [4]byte{10, 20, 0, 0}
	base6 := netip.MustParseAddr("2001:db8::").As16()
	addr4 := func() netip.Addr {
		b := base4
		// Mostly near the base, so prefixes nest and touch; sometimes far.
		if rng.IntN(8) == 0 {
			b = [4]byte{byte(rng.IntN(256)), byte(rng.IntN(256)), 0, 0}
		}
		b[2], b[3] = byte(rng.IntN(4)), byte(rng.IntN(256))
		return netip.AddrFrom4(b)
	}
	addr6 := func() netip.Addr {
		b := base6
		if rng.IntN(8) == 0 {
			b[0], b[1] = byte(rng.IntN(256)), byte(rng.IntN(256))
		}
		b[14], b[15] = byte(rng.IntN(4)), byte(rng.IntN(256))
		return netip.AddrFrom16(b)
	}
	for round := range 300 {
		var ps []netip.Prefix
		for range 1 + rng.IntN(12) {
			if rng.IntN(2) == 0 {
				bits := 16 + rng.IntN(17)
				if rng.IntN(20) == 0 {
					bits = rng.IntN(17) // /0 to /16 now and then
				}
				ps = append(ps, netip.PrefixFrom(addr4(), bits).Masked())
			} else {
				bits := 112 + rng.IntN(17)
				if rng.IntN(20) == 0 {
					bits = rng.IntN(112)
				}
				ps = append(ps, netip.PrefixFrom(addr6(), bits).Masked())
			}
		}
		if round%10 == 0 && len(ps) > 0 {
			// Adjacent: the next prefix of the same size.
			p := ps[0]
			if p.Bits() > 0 {
				next := netip.PrefixFrom(p.Addr(), p.Bits())
				b := next.Addr().AsSlice()
				carry := byte(1) << ((8 - p.Bits()%8) % 8)
				i := (p.Bits() - 1) / 8
				for ; i >= 0; i-- {
					s := b[i] + carry
					overflow := s < b[i]
					b[i], carry = s, 1
					if !overflow {
						break
					}
				}
				if a, ok := netip.AddrFromSlice(b); ok {
					ps = append(ps, netip.PrefixFrom(a, p.Bits()).Masked())
				}
			}
		}
		r := CompileRanges(ps)
		if r.Len() != len(ps) || !slices.Equal(r.Prefixes(), ps) {
			t.Fatalf("Prefixes %v, want %v", r.Prefixes(), ps)
		}
		for range 200 {
			a := addr4()
			if rng.IntN(2) == 0 {
				a = addr6()
			}
			want := slices.ContainsFunc(ps, func(p netip.Prefix) bool { return p.Contains(a) })
			got, ok := r.Contains(a)
			if ok != want {
				t.Fatalf("round %d: Contains(%s) = %v, linear %v, prefixes %v", round, a, ok, want, ps)
			}
			if ok && (!got.Contains(a) || !slices.Contains(ps, got)) {
				t.Fatalf("round %d: Contains(%s) returned %s, not a prefix of the set that holds it", round, a, got)
			}
		}
	}
	// Nested prefixes report the outermost, and the embedded IPv4 address
	// of mapped and NAT64 forms matches an IPv4 prefix.
	r := CompileRanges([]netip.Prefix{netip.MustParsePrefix("10.20.3.0/24"), netip.MustParsePrefix("10.20.0.0/16"),
		netip.MustParsePrefix("0.0.0.0/0"), netip.MustParsePrefix("2001:db8::/32")})
	for _, c := range []struct{ addr, want string }{
		{"10.20.3.4", "0.0.0.0/0"},
		{"::ffff:10.20.3.4", "0.0.0.0/0"},
		{"64:ff9b::a14:304", "0.0.0.0/0"},
		{"2001:db8::1", "2001:db8::/32"},
		{"fe80::1%en0", ""},
	} {
		got, ok := r.Contains(netip.MustParseAddr(c.addr))
		if (c.want == "") == ok || (ok && got.String() != c.want) {
			t.Errorf("Contains(%s) = %s %v, want %q", c.addr, got, ok, c.want)
		}
	}
	nested := CompileRanges([]netip.Prefix{netip.MustParsePrefix("10.20.3.0/24"), netip.MustParsePrefix("10.20.0.0/16")})
	if got, _ := nested.Contains(netip.MustParseAddr("10.20.3.4")); got.String() != "10.20.0.0/16" {
		t.Errorf("nested: %s, want the outermost 10.20.0.0/16", got)
	}
	var empty Ranges
	if _, ok := empty.Contains(netip.MustParseAddr("10.0.0.1")); ok || empty.Len() != 0 {
		t.Error("the zero Ranges matches")
	}
}
