package config

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/neutrospec/cuttle/internal/authority"
	"github.com/neutrospec/cuttle/internal/netx"
	"github.com/neutrospec/cuttle/internal/policy"
)

// Explanation is how a configuration routes one target, the decision that
// `cuttle explain` prints and the admin's Test a URL shows (design 0009
// D8, 0010 D9). It reads only the configuration and the addresses it is
// given: Explain never resolves a name and never connects.
type Explanation struct {
	// Decision is the policy's decision for the target.
	policy.Decision
	// Matched is the 1-based position of the rule that matched the target,
	// also when the decision is remote-direct, which blocks what a rule or
	// the remote default routed direct; 0 when no rule matched or the port
	// check refused the target first.
	Matched int
	// Upstream is the upstream of an upstream route.
	Upstream *Upstream
	// InterfacesFrom names the source of the interface list in force:
	// "rule <name>", "proxy.interfaces", or "upstream <name>"; "" for
	// system routing.
	Interfaces     []string
	InterfacesFrom string
	// Address is the address verdict of a direct route (design 0003 D11);
	// nil for an upstream or a block.
	Address *AddressVerdict
	// Addresses are the target's addresses, given by the operator or
	// looked up for the explanation; nil when the target was not resolved
	// (design 0010 D9). Given and LookedUp say which, and LookupFailure
	// holds the error of a lookup that failed or found no address.
	Addresses     []netip.Addr
	Given         bool
	LookedUp      bool
	LookupFailure error
	// NoMatch reports a name whose evaluation reaches a rule with an
	// address condition while no addresses were given: the decision is
	// the one that applies when no address matches, which is also the
	// decision after a failed lookup. LookupAt is that rule's position
	// and LookupRule its name.
	NoMatch    bool
	LookupRule string
	// MatchedAddr is the first address that matched the deciding rule's
	// address condition, inside MatchedPrefix; invalid otherwise.
	MatchedAddr netip.Addr
	// Forward is the name of the forward whose target is explained, or ""
	// (design 0013 D13).
	Forward string
}

// AddressVerdict is the destination address check of a direct route. For
// an IP literal it is the check the dial would make; for a name it says
// which address classes the dial allows after resolution. It does not know
// this host's own addresses (class self), since it reads only the file.
type AddressVerdict struct {
	// Literal reports an IP-literal target, Class its address class, and
	// Allowed whether the dial may connect to it.
	Literal bool
	Class   string
	Allowed bool
	// Classes lists the classes a name may resolve to, for a name
	// without addresses.
	Classes []string
	// Dial is the dial set of a name with addresses: the addresses that
	// matched the rule's address condition, or else every address, each
	// with its class and verdict (design 0010 D4, D9).
	Dial []DialAddr
	// LookupFailed reports a name whose lookup failed or found no
	// address, which the dial answers with 502 dns_error.
	LookupFailed bool
}

// Refused reports a verdict that refuses the dial: an IP literal whose
// class is refused, a dial set whose every address is refused, or a
// failed lookup.
func (v *AddressVerdict) Refused() bool {
	switch {
	case v == nil:
		return false
	case v.Literal:
		return !v.Allowed
	case v.LookupFailed:
		return true
	}
	return len(v.Dial) > 0 && !slices.ContainsFunc(v.Dial, func(a DialAddr) bool { return a.Allowed })
}

// DialAddr is one address of a dial set with its class and verdict.
type DialAddr struct {
	Addr    netip.Addr
	Class   string
	Allowed bool
}

// ParseTarget reads a target as `cuttle explain` takes it (design 0006
// D3): host:port is a tunnel, an http:// URL a plain-HTTP request, and an
// https:// URL a tunnel to its port, 443 by default.
func ParseTarget(s string) (authority.Authority, policy.Kind, error) {
	lower := strings.ToLower(s)
	switch {
	case strings.HasPrefix(lower, "http://"):
		t, err := authority.ParseHTTP(s)
		if err != nil {
			return authority.Authority{}, 0, err
		}
		return t.Authority, policy.KindHTTP, nil
	case strings.HasPrefix(lower, "https://"):
		rest := s[len("https://"):]
		if i := strings.IndexAny(rest, "/?#"); i >= 0 {
			rest = rest[:i]
		}
		hasPort := strings.Contains(rest, ":")
		if strings.HasPrefix(rest, "[") {
			hasPort = strings.Contains(rest, "]:")
		}
		if !hasPort {
			rest += ":443"
		}
		a, err := authority.ParseConnect(rest)
		return a, policy.KindConnect, err
	case strings.Contains(s, "://"):
		return authority.Authority{}, 0, errors.New("TARGET must be host:port, an http:// URL, or an https:// URL")
	}
	a, err := authority.ParseConnect(s)
	return a, policy.KindConnect, err
}

// Explain decides how cfg routes target for a client of class source, as
// the proxy would, and adds what the decision implies: the upstream's
// address and disclosure, the interface list in force with its source, and
// the address verdict of a direct route (design 0009 D8). addrs are the
// target's addresses as the operator gives them; nil means not resolved,
// and Explain then gives the decision that applies when no address
// matches (design 0010 D9). Explain never resolves a name. A target that
// ParseTarget refuses is an error.
func Explain(cfg *Config, target string, source policy.SourceClass, addrs []netip.Addr) (Explanation, error) {
	t, kind, err := ParseTarget(target)
	if err != nil {
		return Explanation{}, err
	}
	in := explainInput{}
	if len(addrs) > 0 && !t.IsIP() {
		in = explainInput{addrs: addrs, given: true}
	}
	return explain(cfg, t, kind, source, in), nil
}

// ExplainLookup is Explain with the addresses of one lookup of a name
// target through lookup, as `cuttle explain --resolve` and the admin's
// "Look up" make it (design 0010 D9). An IP-literal target is not looked
// up. The lookup is the caller's; ctx bounds it.
func ExplainLookup(ctx context.Context, cfg *Config, target string, source policy.SourceClass,
	lookup func(ctx context.Context, host string) ([]netip.Addr, error)) (Explanation, error) {
	t, kind, err := ParseTarget(target)
	if err != nil {
		return Explanation{}, err
	}
	return explain(cfg, t, kind, source, lookupInput(ctx, t, lookup)), nil
}

// ExplainForward explains forward f's target as the proxy decides a
// connection to its listener from a client of class source: a CONNECT to
// the target with kind forward, which has no port policy (design 0013
// D2, D13). addrs are as for Explain.
func ExplainForward(cfg *Config, f Forward, source policy.SourceClass, addrs []netip.Addr) (Explanation, error) {
	t, err := authority.ParseConnect(f.Target)
	if err != nil {
		return Explanation{}, err
	}
	in := explainInput{}
	if len(addrs) > 0 && !t.IsIP() {
		in = explainInput{addrs: addrs, given: true}
	}
	e := explain(cfg, t, policy.KindForward, source, in)
	e.Forward = f.Name
	return e, nil
}

// ExplainForwardLookup is ExplainForward with the addresses of one lookup
// of a name target through lookup, as ExplainLookup.
func ExplainForwardLookup(ctx context.Context, cfg *Config, f Forward, source policy.SourceClass,
	lookup func(ctx context.Context, host string) ([]netip.Addr, error)) (Explanation, error) {
	t, err := authority.ParseConnect(f.Target)
	if err != nil {
		return Explanation{}, err
	}
	e := explain(cfg, t, policy.KindForward, source, lookupInput(ctx, t, lookup))
	e.Forward = f.Name
	return e, nil
}

// ExplainChannel explains target, a host:port, as a channel of the RD
// Gateway for a session of class source: a CONNECT to it with kind
// channel, whose port policy for remote sessions is rd_gateway.ports
// (design 0013 D10, D13). addrs are as for Explain.
func ExplainChannel(cfg *Config, target string, source policy.SourceClass, addrs []netip.Addr) (Explanation, error) {
	t, err := authority.ParseConnect(target)
	if err != nil {
		return Explanation{}, err
	}
	in := explainInput{}
	if len(addrs) > 0 && !t.IsIP() {
		in = explainInput{addrs: addrs, given: true}
	}
	return explain(cfg, t, policy.KindChannel, source, in), nil
}

// ExplainChannelLookup is ExplainChannel with the addresses of one lookup
// of a name target through lookup, as ExplainLookup.
func ExplainChannelLookup(ctx context.Context, cfg *Config, target string, source policy.SourceClass,
	lookup func(ctx context.Context, host string) ([]netip.Addr, error)) (Explanation, error) {
	t, err := authority.ParseConnect(target)
	if err != nil {
		return Explanation{}, err
	}
	return explain(cfg, t, policy.KindChannel, source, lookupInput(ctx, t, lookup)), nil
}

// lookupInput looks a name target up once through lookup; an IP literal
// is not looked up.
func lookupInput(ctx context.Context, t authority.Authority, lookup func(ctx context.Context, host string) ([]netip.Addr, error)) explainInput {
	in := explainInput{}
	if !t.IsIP() {
		in.lookedUp = true
		in.addrs, in.err = lookup(ctx, t.Host)
		if in.err == nil && len(in.addrs) == 0 {
			in.err = policy.ErrNoAddress
		}
		if in.err != nil {
			in.addrs = nil
		}
	}
	return in
}

// explainInput holds the addresses an explanation decides with.
type explainInput struct {
	addrs           []netip.Addr
	err             error
	given, lookedUp bool
}

func explain(cfg *Config, t authority.Authority, kind policy.Kind, source policy.SourceClass, in explainInput) Explanation {
	var lookup policy.Lookup
	if in.given || in.lookedUp {
		lookup = func() ([]netip.Addr, error) { return in.addrs, in.err }
	}
	p := policy.New(cfg.PolicySettings())
	e := Explanation{Decision: p.Decide(t, kind, source, lookup), Addresses: in.addrs, Given: in.given, LookedUp: in.lookedUp,
		LookupFailure: in.err}
	e.Matched = e.RuleIndex
	if e.Rule == policy.RuleRemoteDirect {
		// The rule that routed the target direct before remote-direct
		// blocked it: the chain decides the same for a local client.
		e.Matched = p.Decide(t, kind, policy.SourceLocal, lookup).RuleIndex
	}
	e.NoMatch = e.LookupAt > 0 && lookup == nil
	if e.LookupAt > 0 {
		e.LookupRule = cfg.Rules[e.LookupAt-1].Name
	}
	if m := e.Decision.Matched; len(m) > 0 {
		e.MatchedAddr = m[0]
	}
	switch e.Action {
	case policy.ActionUpstream:
		if u, ok := cfg.Upstream(e.Decision.Upstream); ok {
			e.Upstream = &u
			if len(u.Interfaces) > 0 {
				e.Interfaces, e.InterfacesFrom = u.Interfaces, "upstream "+u.Name
			}
		}
	case policy.ActionDirect:
		if len(e.Decision.Interfaces) > 0 {
			e.Interfaces, e.InterfacesFrom = e.Decision.Interfaces, "proxy.interfaces"
			if e.RuleIndex > 0 && len(cfg.Rules[e.RuleIndex-1].Interfaces) > 0 {
				e.InterfacesFrom = "rule " + e.Rule
			}
		}
		e.Address = addressVerdict(e.Decision, in, cfg.Proxy.Remote.Sources)
	}
	return e
}

// addressVerdict applies the destination address table of design 0003 D11,
// with the remote column of design 0010 D7 and proxy.remote.sources, to a
// direct decision without resolving anything: to an IP literal, to the
// dial set of a name with addresses, or to the classes a name may resolve
// to.
func addressVerdict(d policy.Decision, in explainInput, sources []netip.Prefix) *AddressVerdict {
	t := d.Target
	if t.IsIP() {
		c := netx.Classify(t.Addr, nil)
		return &AddressVerdict{Literal: true, Class: c.String(), Allowed: netx.Allowed(t.Addr, c, true, d, sources)}
	}
	v := &AddressVerdict{}
	if in.err != nil {
		v.LookupFailed = true
		return v
	}
	if dial := d.Matched; len(dial) > 0 || len(in.addrs) > 0 {
		if len(dial) == 0 {
			dial = in.addrs
		}
		for _, a := range dial {
			c := netx.Classify(a, nil)
			v.Dial = append(v.Dial, DialAddr{Addr: a, Class: c.String(), Allowed: netx.Allowed(a, c, false, d, sources)})
		}
		return v
	}
	for _, c := range []netx.Class{netx.ClassPublic, netx.ClassPrivate, netx.ClassSelf, netx.ClassLoopback} {
		if netx.ClassAllowed(c, false, d) {
			v.Classes = append(v.Classes, c.String())
		}
	}
	return v
}

// RuleText is the rule line of `cuttle explain`: the matching rule with
// its position, or the decision that no rule made with its reason.
func (e Explanation) RuleText() string {
	switch e.Rule {
	case policy.RuleDefault:
		return e.Rule + " (proxy.default)" + e.matchText()
	case policy.RuleRemoteDefault:
		return e.Rule + " (proxy.remote.default)" + e.matchText()
	case policy.RulePort:
		if e.Kind == policy.KindChannel {
			return e.Rule + fmt.Sprintf(" (port %d is not in rd_gateway.ports)", e.Target.Port)
		}
		return e.Rule + fmt.Sprintf(" (port %d is not in proxy.remote.ports)", e.Target.Port)
	case policy.RuleRemoteDirect:
		return e.Rule + " (direct needs proxy.remote.allow_direct)" + e.matchText()
	}
	return e.Rule + fmt.Sprintf(" (#%d)", e.RuleIndex) + e.matchText()
}

// matchText says how the decision depends on addresses: which address
// matched the rule's address condition, or that the decision applies when
// no address matches.
func (e Explanation) matchText() string {
	switch {
	case e.MatchedAddr.IsValid():
		return ", " + e.MatchedAddr.String() + " in " + e.MatchedPrefix.String()
	case e.NoMatch:
		return ", when no address is in a resolved_cidrs prefix"
	}
	return ""
}

// LookupText is the lookup line of design 0010 D9: where a lookup is
// needed and that it was not performed, the addresses given or looked
// up, or the lookup's failure; "" when the target needed no lookup and
// none was given.
func (e Explanation) LookupText() string {
	switch {
	case e.NoMatch:
		return fmt.Sprintf("needed at rule %s (#%d); not performed", e.LookupRule, e.LookupAt)
	case e.Given:
		return "given: " + joinAddrs(e.Addresses)
	case e.LookedUp && errors.Is(e.LookupFailure, policy.ErrNoAddress):
		return "looked up: no address"
	case e.LookedUp && e.LookupFailure != nil:
		return "looked up: failed, " + netx.LookupReason(e.LookupFailure)
	case e.LookedUp:
		return "looked up: " + joinAddrs(e.Addresses)
	}
	return ""
}

func joinAddrs(list []netip.Addr) string {
	out := make([]string, len(list))
	for i, a := range list {
		out[i] = a.String()
	}
	return strings.Join(out, ", ")
}

// ActionText is the action line: the route, with the upstream's address
// and disclosure, the direct flags, the block status, or what the
// rd-gateway action does with a request of this kind (design 0013 D3,
// D10, D13).
func (e Explanation) ActionText() string {
	action := e.Route().String()
	switch e.Action {
	case policy.ActionUpstream:
		if e.Upstream != nil {
			action += fmt.Sprintf(" -> %s (disclosure %s)", e.Upstream.Address, e.Upstream.Disclosure)
		}
	case policy.ActionDirect:
		var flags []string
		if e.AllowLoopback {
			flags = append(flags, "allow_loopback")
		}
		if e.AllowPrivate {
			flags = append(flags, "allow_private")
		}
		if e.AllowRemotePrivate {
			flags = append(flags, "allow_remote_private")
		}
		if e.BindPrivate {
			flags = append(flags, "bind_private")
		}
		if e.FailoverPrivate {
			flags = append(flags, "failover_private")
		}
		if len(flags) > 0 {
			action += " (" + strings.Join(flags, ", ") + ")"
		}
	case policy.ActionBlock:
		action += " (403)"
	case policy.ActionRDGateway:
		switch e.Kind {
		case policy.KindHTTP:
			action += " (400: the RD Gateway takes only CONNECT tunnels)"
		case policy.KindChannel:
			action += " (refused with 0x800759DA: a channel would loop into this RD Gateway)"
		default:
			action += " (this instance's RD Gateway; nothing is dialed)"
		}
	}
	return action
}

// Dials reports whether the route dials anything, so that an interfaces
// line applies: every route but rd-gateway, which hands the connection
// to this instance's RD Gateway or refuses it (design 0013 D3, D13).
func (e Explanation) Dials() bool { return e.Action != policy.ActionRDGateway }

// InterfacesText is the interfaces line: the list in force and its source,
// or system routing (design 0008 D15). Under a rule or an upstream with
// bind_private the list also takes the private addresses that only a
// default route covers, or no route does, and with failover_private
// those whose route goes through a listed interface, that interface
// first; the route is known only at dial time, so the line says so and
// nothing queries it (design 0010 D9, 0012 D10). The line names no key:
// the action line names a rule's keys, and an upstream's are in its
// table (OI-0006 AV-R3).
func (e Explanation) InterfacesText() string {
	if e.InterfacesFrom == "" {
		return "system routing"
	}
	bind, failover := e.PrivatePlacement()
	scope := "public addresses only"
	switch {
	case failover:
		scope = "public addresses, and private ones that only a default route or no route covers or whose route goes through a listed interface, that interface first"
	case bind:
		scope = "public addresses, and private ones that only a default route or no route covers"
	}
	return strings.Join(e.Interfaces, ", ") + " (" + e.InterfacesFrom + "); " + scope
}

// PrivatePlacement reports the bind_private and failover_private in
// force for the list of the interfaces line: the deciding direct rule's,
// or the upstream's of an upstream route (design 0012 D2, D3).
func (e Explanation) PrivatePlacement() (bind, failover bool) {
	switch {
	case e.InterfacesFrom == "":
		return false, false
	case e.Action == policy.ActionUpstream && e.Upstream != nil:
		return e.Upstream.BindPrivate, e.Upstream.BindPrivate && e.Upstream.FailoverPrivate
	case e.Action == policy.ActionDirect:
		return e.BindPrivate, e.BindPrivate && e.FailoverPrivate
	}
	return false, false
}

// AddressText is the address line of a direct route (design 0009 D8): for
// an IP literal, "allowed: <class> address" or "refused: <class> address,
// 502 destination_ip_prohibited"; for a name, the classes its addresses
// may have, checked after resolution. It is "" for other routes.
func (e Explanation) AddressText() string {
	v := e.Address
	switch {
	case v == nil:
		return ""
	case v.Literal && v.Allowed:
		return "allowed: " + v.Class + " address"
	case v.Literal:
		return "refused: " + v.Class + " address, 502 " + netx.ErrProhibited
	case v.LookupFailed:
		return "lookup failed, 502 " + netx.ErrDNS
	case len(v.Dial) > 0:
		parts := make([]string, len(v.Dial))
		allowed := false
		for i, a := range v.Dial {
			verdict := "refused"
			if a.Allowed {
				verdict, allowed = "allowed", true
			}
			parts[i] = a.Addr.String() + ": " + verdict + ", " + a.Class + " address"
		}
		text := "dial " + strings.Join(parts, "; ")
		if !allowed {
			text += "; 502 " + netx.ErrProhibited
		}
		return text
	}
	return "checked after resolution; allows " + joinAnd(v.Classes) + " addresses"
}

// TargetText is the target line: the normalized target, its kind, with
// the forward's name for a forward (design 0013 D13), and the client
// class.
func (e Explanation) TargetText() string {
	kind := e.Kind.String()
	if e.Forward != "" {
		kind += " " + e.Forward
	}
	return fmt.Sprintf("%s (%s, %s client)", e.Target, kind, e.Source)
}
