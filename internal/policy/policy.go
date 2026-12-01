// Package policy compiles routing rules and decides the route of each
// request (design 0002 D4). It performs no I/O: a rule with an address
// condition asks the caller's Lookup for a name's addresses, at most once
// per decision (design 0010 D3).
package policy

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/neutrospec/cuttle/internal/authority"
)

// Kind is the request kind.
type Kind int

const (
	KindConnect Kind = iota
	KindHTTP
	// KindForward is a forward's connection, decided as a CONNECT to its
	// target without a port policy: the operator named the port (design
	// 0013 D2).
	KindForward
	// KindChannel is a channel of the RD Gateway, decided as a CONNECT to
	// its target with rd_gateway.ports as the port policy of remote
	// sessions (design 0013 D10).
	KindChannel
)

func (k Kind) String() string {
	switch k {
	case KindHTTP:
		return "http"
	case KindForward:
		return "forward"
	case KindChannel:
		return "channel"
	}
	return "connect"
}

// SourceClass is the class of the client connection (design 0003 D10).
type SourceClass int

const (
	SourceLocal SourceClass = iota
	SourceRemote
)

func (s SourceClass) String() string {
	if s == SourceRemote {
		return "remote"
	}
	return "local"
}

// Action is what cuttle does with a request.
type Action int

const (
	ActionDirect Action = iota
	ActionBlock
	ActionUpstream
	// ActionRDGateway hands a CONNECT tunnel or a forward's connection to
	// this instance's RD Gateway (design 0013 D3). Only rules take it.
	ActionRDGateway
)

func (a Action) String() string {
	switch a {
	case ActionBlock:
		return "block"
	case ActionUpstream:
		return "upstream"
	case ActionRDGateway:
		return "rd-gateway"
	default:
		return "direct"
	}
}

// Route is an action together with its upstream name.
type Route struct {
	Action   Action
	Upstream string // set when Action is ActionUpstream
}

func (r Route) String() string {
	if r.Action == ActionUpstream {
		return "upstream:" + r.Upstream
	}
	return r.Action.String()
}

// ParseRoute parses "direct", "block", "upstream:<name>", or
// "rd-gateway". It does not check that the upstream exists, nor that the
// route is allowed where it is used: only rules take rd-gateway (design
// 0013 D3, D12).
func ParseRoute(s string) (Route, error) {
	switch {
	case s == "direct":
		return Route{Action: ActionDirect}, nil
	case s == "block":
		return Route{Action: ActionBlock}, nil
	case s == "rd-gateway":
		return Route{Action: ActionRDGateway}, nil
	case strings.HasPrefix(s, "upstream:") && len(s) > len("upstream:"):
		return Route{Action: ActionUpstream, Upstream: s[len("upstream:"):]}, nil
	}
	return Route{}, fmt.Errorf("invalid action %q; use direct, block, upstream:<name>, or rd-gateway", s)
}

// Rule names reserved for decisions that no rule made.
const (
	RuleDefault       = "default"
	RuleRemoteDefault = "remote-default"
	RulePort          = "port"
	RuleRemoteDirect  = "remote-direct"
)

// Rule is one configured rule in file order.
type Rule struct {
	Name    string
	Hosts   []string // normalized names
	Domains []string // normalized names
	CIDRs   []netip.Prefix
	// Resolved is the compiled resolved_cidrs, the address condition:
	// a name whose looked-up addresses fall inside, and an IP literal
	// inside (design 0010 D2); empty when unset.
	Resolved      Ranges
	Ports         []uint16 // empty means any port
	Route         Route
	AllowLoopback bool
	AllowPrivate  bool
	// AllowRemotePrivate lets remote clients whose request this direct
	// rule decided reach private addresses (design 0010 D7).
	AllowRemotePrivate bool
	// Interfaces is the rule's interface list, which replaces the default
	// list on a direct route; nil when the rule has none (design 0008 D6).
	Interfaces []string
	// BindPrivate binds the private addresses of this direct rule that
	// only a default route covers, or no route does, to its interfaces
	// (design 0010 D6).
	BindPrivate bool
	// FailoverPrivate, with BindPrivate, binds a private address whose
	// specific route goes through a listed interface to that interface
	// first, with failover to the rest of the list (design 0012 D3).
	FailoverPrivate bool
}

// Settings is the routing part of a configuration.
type Settings struct {
	Rules             []Rule
	Default           Route
	RemoteDefault     Route
	RemotePorts       []uint16
	RemoteAllowDirect bool
	// Interfaces is proxy.interfaces, the default list of direct routes;
	// empty follows system routing (design 0008 D6).
	Interfaces []string
	// ChannelPorts is rd_gateway.ports, the port policy of remote
	// sessions' channels (design 0013 D10).
	ChannelPorts []uint16
}

// Decision is the route chosen for one request.
type Decision struct {
	Target authority.Authority
	Kind   Kind
	Source SourceClass
	// Rule is the matching rule's name, or one of RuleDefault,
	// RuleRemoteDefault, RulePort, and RuleRemoteDirect.
	Rule string
	// RuleIndex is the 1-based position of the matching rule, or 0 when no
	// rule decided.
	RuleIndex     int
	Action        Action
	Upstream      string
	AllowLoopback bool
	AllowPrivate  bool
	// AllowRemotePrivate is the deciding rule's allow_remote_private, set
	// for a remote client's direct route only (design 0010 D7).
	AllowRemotePrivate bool
	// Interfaces is the list in force for a direct route: the rule's list,
	// else proxy.interfaces; empty follows system routing (design 0008 D6).
	Interfaces []string
	// BindPrivate is the deciding direct rule's bind_private, for local
	// and remote clients alike (design 0010 D6).
	BindPrivate bool
	// FailoverPrivate is the deciding direct rule's failover_private,
	// which comes with BindPrivate (design 0012 D3).
	FailoverPrivate bool
	// Looked reports that the decision called its Lookup; Addrs and
	// LookupErr hold the result, and LookupAt is the 1-based position of
	// the rule at which it was called, or 0 (design 0010 D3).
	Looked    bool
	Addrs     []netip.Addr
	LookupErr error
	LookupAt  int
	// Matched holds the addresses inside the rule's resolved_cidrs, in
	// the resolver's order, when the rule matched by its address
	// condition, and an IP literal that matched it; MatchedPrefix is the
	// prefix of the first. A direct dial uses exactly Matched when it is
	// set (design 0010 D4).
	Matched       []netip.Addr
	MatchedPrefix netip.Prefix
}

// Lookup supplies a name target's addresses. Decide calls it at most
// once, and only when evaluation reaches a rule whose address condition
// needs them (design 0010 D3).
type Lookup func() ([]netip.Addr, error)

// ErrNotResolved is what a nil Lookup reports: the caller did not
// resolve, as config.Explain without addresses (design 0010 Interfaces).
var ErrNotResolved = errors.New("policy: not resolved")

// ErrNoAddress is the lookup error of a decision whose Lookup answered
// with no address and no error (design 0010 D3).
var ErrNoAddress = errors.New("lookup returned no address")

// LookupFailed reports a decision lookup that failed or found no
// address, which makes every address condition false (design 0010 D3).
func (d Decision) LookupFailed() bool { return d.Looked && d.LookupErr != nil }

// Route returns the decision's action and upstream.
func (d Decision) Route() Route { return Route{Action: d.Action, Upstream: d.Upstream} }

// Policy is an immutable compiled rule set.
type Policy struct {
	s Settings
}

// New compiles settings. The rules must already be validated.
func New(s Settings) *Policy {
	return &Policy{s: s}
}

// Decide chooses the route for a normalized target, first match in rule
// order. It performs no I/O itself: for a name target that reaches a rule
// with an address condition, it calls lookup once and keeps the result
// for every later rule and for the dial (design 0010 D3, D5). A nil
// lookup behaves as one that returns ErrNotResolved. For a given lookup
// result the decision is deterministic. proxy.remote.ports applies to
// remote KindConnect and KindHTTP decisions, and rd_gateway.ports to
// remote KindChannel decisions; KindForward has no port policy (design
// 0013 D2, D10), and local sources have none.
func (p *Policy) Decide(t authority.Authority, k Kind, s SourceClass, lookup Lookup) Decision {
	d := Decision{Target: t, Kind: k, Source: s}
	if s == SourceRemote && k != KindForward && !slices.Contains(p.remotePorts(k), t.Port) {
		d.Rule, d.Action = RulePort, ActionBlock
		return d
	}
	if lookup == nil {
		lookup = func() ([]netip.Addr, error) { return nil, ErrNotResolved }
	}
	matched := false
	var list []string
	for i := range p.s.Rules {
		r := &p.s.Rules[i]
		if r.matches(t, &d, i+1, lookup) {
			d.Rule, d.RuleIndex = r.Name, i+1
			d.Action, d.Upstream = r.Route.Action, r.Route.Upstream
			switch {
			case r.Route.Action != ActionDirect:
			case s == SourceLocal:
				d.AllowLoopback, d.AllowPrivate = r.AllowLoopback, r.AllowPrivate
				d.BindPrivate, d.FailoverPrivate = r.BindPrivate, r.BindPrivate && r.FailoverPrivate
			default:
				d.AllowRemotePrivate = r.AllowRemotePrivate
				d.BindPrivate, d.FailoverPrivate = r.BindPrivate, r.BindPrivate && r.FailoverPrivate
			}
			list = r.Interfaces
			matched = true
			break
		}
	}
	if !matched {
		def, name := p.s.Default, RuleDefault
		if s == SourceRemote {
			def, name = p.s.RemoteDefault, RuleRemoteDefault
		}
		d.Rule, d.Action, d.Upstream = name, def.Action, def.Upstream
	}
	if s == SourceRemote && d.Action == ActionDirect && !p.s.RemoteAllowDirect {
		// The decision lookup, if any, stays on record for the log.
		d = Decision{Target: t, Kind: k, Source: s, Rule: RuleRemoteDirect, Action: ActionBlock,
			Looked: d.Looked, Addrs: d.Addrs, LookupErr: d.LookupErr, LookupAt: d.LookupAt}
	}
	if d.Action == ActionDirect {
		if list == nil {
			list = p.s.Interfaces
		}
		if len(list) > 0 {
			d.Interfaces = list
		}
	}
	return d
}

// remotePorts returns the port policy of remote decisions of kind k.
func (p *Policy) remotePorts(k Kind) []uint16 {
	if k == KindChannel {
		return p.s.ChannelPorts
	}
	return p.s.RemotePorts
}

// matches reports whether the rule at 1-based position pos matches t. The
// name conditions are tested before the address condition, so a rule
// that matches by name never needs a lookup; the first address condition
// that a name reaches calls lookup and records the result in d (design
// 0010 D3), and a match by address records the matched addresses.
func (r *Rule) matches(t authority.Authority, d *Decision, pos int, lookup Lookup) bool {
	if len(r.Ports) > 0 && !slices.Contains(r.Ports, t.Port) {
		return false
	}
	if len(r.Hosts) == 0 && len(r.Domains) == 0 && len(r.CIDRs) == 0 && r.Resolved.Len() == 0 {
		return true
	}
	if t.IsIP() {
		for _, c := range r.CIDRs {
			if c.Contains(t.Addr) {
				return true
			}
		}
		// An IP literal is its own resolved address (design 0010 D2).
		if p, ok := r.Resolved.Contains(t.Addr); ok {
			d.Matched, d.MatchedPrefix = []netip.Addr{t.Addr}, p
			return true
		}
		return false
	}
	if slices.Contains(r.Hosts, t.Host) {
		return true
	}
	for _, dom := range r.Domains {
		if t.Host == dom || strings.HasSuffix(t.Host, "."+dom) {
			return true
		}
	}
	if r.Resolved.Len() == 0 {
		return false
	}
	if !d.Looked {
		d.Looked, d.LookupAt = true, pos
		d.Addrs, d.LookupErr = lookup()
		if d.LookupErr == nil && len(d.Addrs) == 0 {
			d.LookupErr = ErrNoAddress
		}
		if d.LookupErr != nil {
			d.Addrs = nil
		}
	}
	if d.LookupErr != nil {
		return false
	}
	var first netip.Prefix
	var in []netip.Addr
	for _, a := range d.Addrs {
		if p, ok := r.Resolved.Contains(a); ok {
			if len(in) == 0 {
				first = p
			}
			in = append(in, a)
		}
	}
	if len(in) == 0 {
		return false
	}
	d.Matched, d.MatchedPrefix = in, first
	return true
}
