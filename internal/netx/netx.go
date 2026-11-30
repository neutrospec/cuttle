// Package netx holds the Network seam, the destination address classes, the
// direct dialer that applies the destination address policy (design 0003
// D11), and the upstream dialer, to which that policy does not apply (D1).
// Internal packages have no default Network: cmd/cuttle wires System, and
// tests pass internal/testenv.Net, so a test cannot reach real DNS by
// accident (design 0007 D3).
package netx

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/neutrospec/cuttle/internal/authority"
	"github.com/neutrospec/cuttle/internal/iface"
	"github.com/neutrospec/cuttle/internal/policy"
)

// Binding names the interface a dial must use. The zero value is an
// unbound dial that follows system routing (design 0008 D7).
type Binding struct {
	Name  string // configured interface name, for logs and counters
	Index int    // system interface index for IP_BOUND_IF and IPV6_BOUND_IF
}

// Network is the only path from the proxy to name resolution and sockets.
type Network interface {
	LookupNetIP(ctx context.Context, host string) ([]netip.Addr, error)
	// DialContext dials an address literal; b binds the dial to one
	// interface, and the zero Binding follows system routing.
	DialContext(ctx context.Context, addr netip.AddrPort, b Binding) (net.Conn, error)
}

// Class is a destination address class. Classes are tried in the order
// declared here; the first that matches wins.
type Class int

const (
	ClassUnusable Class = iota
	ClassLoopback
	ClassSelf
	ClassPrivate
	ClassPublic
)

func (c Class) String() string {
	switch c {
	case ClassUnusable:
		return "unusable"
	case ClassLoopback:
		return "loopback"
	case ClassSelf:
		return "self"
	case ClassPrivate:
		return "private"
	default:
		return "public"
	}
}

var (
	unusable = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("::/128"),
		netip.MustParsePrefix("169.254.0.0/16"),
		netip.MustParsePrefix("fe80::/10"),
		netip.MustParsePrefix("224.0.0.0/4"),
		netip.MustParsePrefix("ff00::/8"),
		netip.MustParsePrefix("240.0.0.0/4"),
	}
	loopback = []netip.Prefix{
		netip.MustParsePrefix("127.0.0.0/8"),
		netip.MustParsePrefix("::1/128"),
	}
	private = []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.168.0.0/16"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("fc00::/7"),
	}
)

// NonPublic reports whether every address of the prefix is of class
// loopback, private, or unusable, so that interface lists never apply to
// it (design 0008 D6 warnings).
func NonPublic(p netip.Prefix) bool {
	p = p.Masked()
	for _, list := range [][]netip.Prefix{unusable, loopback, private} {
		for _, q := range list {
			if q.Bits() <= p.Bits() && q.Contains(p.Addr()) {
				return true
			}
		}
	}
	return false
}

// Embedded returns the address to classify: IPv4-mapped addresses are
// unmapped, and an address in the NAT64 prefix 64:ff9b::/96 yields its
// embedded IPv4 address. Address conditions read the same form (design
// 0010 D4).
func Embedded(a netip.Addr) netip.Addr { return policy.Embedded(a) }

// EmbeddedPrefix returns the prefix as address conditions read it: a
// prefix inside the NAT64 prefix 64:ff9b::/96 yields the IPv4 prefix it
// embeds, and every other prefix is returned masked (design 0010 D4, D7).
func EmbeddedPrefix(p netip.Prefix) netip.Prefix {
	p = p.Masked()
	if a := p.Addr(); a.Is6() && p.Bits() >= 96 && policy.Embedded(a) != a.WithZone("") {
		return netip.PrefixFrom(policy.Embedded(a), p.Bits()-96).Masked()
	}
	return p
}

// PrefixClass returns the class that every address of the prefix has,
// read as classification reads it, and true; false when the prefix spans
// classes or is public. A prefix inside the NAT64 prefix is judged by the
// IPv4 prefix it embeds. Class self is never returned, because it depends
// on this host's addresses (design 0010 D11).
func PrefixClass(p netip.Prefix) (Class, bool) {
	p = EmbeddedPrefix(p)
	for _, c := range []struct {
		class Class
		list  []netip.Prefix
	}{{ClassUnusable, unusable}, {ClassLoopback, loopback}, {ClassPrivate, private}} {
		for _, q := range c.list {
			if q.Bits() <= p.Bits() && q.Contains(p.Addr()) {
				return c.class, true
			}
		}
	}
	return ClassPublic, false
}

// Classify returns the class of an address. self lists this host's own
// addresses.
func Classify(a netip.Addr, self []netip.Addr) Class {
	a = Embedded(a.WithZone(""))
	switch {
	case containsAny(unusable, a):
		return ClassUnusable
	case containsAny(loopback, a):
		return ClassLoopback
	case slices.ContainsFunc(self, func(s netip.Addr) bool { return s.Unmap() == a }):
		return ClassSelf
	case containsAny(private, a):
		return ClassPrivate
	}
	return ClassPublic
}

func containsAny(ps []netip.Prefix, a netip.Addr) bool {
	for _, p := range ps {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// Allowed reports whether the direct route of decision d may reach address
// a of class c (design 0003 D11 table, 0010 D7). literal is true when the
// client named the address as an IP literal rather than a name. sources
// is proxy.remote.sources: a remote client never reaches a private
// address inside it, read as classification reads it, so its IPv4-mapped
// and NAT64 forms are refused as well.
func Allowed(a netip.Addr, c Class, literal bool, d policy.Decision, sources []netip.Prefix) bool {
	if !ClassAllowed(c, literal, d) {
		return false
	}
	if d.Source == policy.SourceRemote && c == ClassPrivate {
		return !containsAny(sources, Embedded(a.WithZone("")))
	}
	return true
}

// ClassAllowed is the class table of Allowed, without the check of
// proxy.remote.sources, which needs the address: a remote client reaches
// public addresses, and private ones through a rule with
// allow_remote_private; a local client reaches what the 0003 D11 table
// says.
func ClassAllowed(c Class, literal bool, d policy.Decision) bool {
	if d.Source == policy.SourceRemote {
		return c == ClassPublic || (c == ClassPrivate && d.AllowRemotePrivate)
	}
	switch c {
	case ClassUnusable:
		return false
	case ClassLoopback:
		return d.AllowLoopback
	case ClassSelf:
		return literal || d.AllowLoopback
	case ClassPrivate:
		return literal || d.AllowPrivate
	default:
		return true
	}
}

// Error types reported in Proxy-Status (design 0002 D6).
const (
	ErrDNS        = "dns_error"
	ErrProhibited = "destination_ip_prohibited"
	ErrRefused    = "connection_refused"
	ErrTimeout    = "connection_timeout"
	// ErrLoop marks an upstream whose resolved address is one of this
	// instance's own listeners (design 0003 D1).
	ErrLoop = "proxy_loop_detected"
	// ErrUnavailable marks a plan without a group: no interface of the
	// list in force is usable (design 0008 D10).
	ErrUnavailable = "destination_unavailable"
)

// DialError is a direct-route or upstream dial failure with its
// Proxy-Status error type.
type DialError struct {
	Type   string // one of the Err constants
	Detail string // safe to log: addresses and classes, never request content
	Err    error
	// ClientGone reports that the dial was abandoned because the request's
	// context was canceled.
	ClientGone bool
	// Skipped is the decision log's skipped field (design 0008 D15).
	Skipped string
	// Unusable lists each interface of the list in force with its reason,
	// as "name: reason", when Type is ErrUnavailable.
	Unusable []string
}

func (e *DialError) Error() string { return e.Type + ": " + e.Detail }
func (e *DialError) Unwrap() error { return e.Err }

// Info describes the outbound connection of a successful dial for the
// decision log (design 0008 D15).
type Info struct {
	// Interface names the interface of a bound dial; "" for an unbound
	// dial, whose interface is attributed by local address.
	Interface string
	// Local marks a destination of class loopback or self, whose traffic
	// never leaves the host, so the decision names no interface.
	Local bool
	// Skipped is the decision log's skipped field.
	Skipped string
}

// Dialer resolves and dials direct routes.
type Dialer struct {
	Network Network
	// SelfAddrs returns this host's interface addresses from a cache that
	// holds the last successful read (design 0003 D11).
	SelfAddrs func() []netip.Addr
	// SelfAddrsFresh reads this host's interface addresses again,
	// bypassing the cache, and reports a failed read. Every direct dial of
	// a remote client classifies with it; a failed or empty read falls
	// back to SelfAddrs, and an empty cache refuses the dial (design 0010
	// D7).
	SelfAddrsFresh func() ([]netip.Addr, error)
	// SelfUnknown is called when a remote client's dial is refused because
	// no read of this host's addresses has succeeded; nil does nothing.
	SelfUnknown func()
	// Sources is proxy.remote.sources, whose private addresses remote
	// clients never reach (design 0010 D7).
	Sources []netip.Prefix
	// Timeout bounds the lookup and all connection attempts together.
	Timeout time.Duration
	// Stagger is the delay before the next address is tried (RFC 8305).
	Stagger time.Duration
	// AttemptTimeout is the time each group of a plan but the last gets
	// (proxy.interface_attempt_timeout, design 0008 D8).
	AttemptTimeout time.Duration
	// Interfaces is the interface monitor; it is needed only for decisions
	// with a list in force.
	Interfaces *iface.Monitor
	// Routes answers the route queries of a rule with bind_private, one
	// per allowed private address (design 0010 D6). proxy.New refuses a
	// configuration with bind_private without it; a nil Routes leaves
	// every private address unbound, as a failed query does.
	Routes Routes
}

// Dial dials the decision's target: the addresses that matched its rule's
// address condition when there are some, else every address of the
// decision lookup when the decision made one, else the addresses of a
// lookup of its own (design 0010 D4, D5). A failed decision lookup answers
// dns_error at once, without a second lookup. It drops addresses the
// address policy refuses, and dials the rest: in the resolver's order
// without a list in force, and by the dial plan of design 0008 D7 with
// one. The budget, Timeout, ends at started plus Timeout, where started
// is the start of the decision lookup or of the dial (design 0010 D3); a
// zero started is now.
func (dl *Dialer) Dial(ctx context.Context, d policy.Decision, started time.Time) (net.Conn, Info, error) {
	parent := ctx
	if started.IsZero() {
		started = time.Now()
	}
	ctx, cancel := context.WithDeadline(ctx, started.Add(dl.Timeout))
	defer cancel()
	gone := func() bool { return parent.Err() != nil && !errors.Is(parent.Err(), context.DeadlineExceeded) }

	t := d.Target
	var addrs []netip.Addr
	literal := t.IsIP()
	switch {
	case len(d.Matched) > 0:
		addrs = d.Matched
	case literal:
		addrs = []netip.Addr{t.Addr}
	case d.LookupFailed():
		if errors.Is(d.LookupErr, policy.ErrNoAddress) {
			return nil, Info{}, &DialError{Type: ErrDNS, Detail: "lookup returned no address"}
		}
		return nil, Info{}, &DialError{Type: ErrDNS, Detail: "lookup failed: " + lookupReason(d.LookupErr), Err: d.LookupErr, ClientGone: gone()}
	case d.Looked:
		addrs = d.Addrs
	default:
		var err error
		addrs, err = dl.Network.LookupNetIP(ctx, t.Host)
		if err != nil {
			return nil, Info{}, &DialError{Type: ErrDNS, Detail: "lookup failed: " + lookupReason(err), Err: err, ClientGone: gone()}
		}
		if len(addrs) == 0 {
			return nil, Info{}, &DialError{Type: ErrDNS, Detail: "lookup returned no address"}
		}
	}
	self, known := dl.ownAddrs(d.Source)
	if !known {
		if dl.SelfUnknown != nil {
			dl.SelfUnknown()
		}
		return nil, Info{}, &DialError{Type: ErrProhibited, Detail: "own addresses unknown"}
	}
	var allowed []classified
	var refused []string
	for _, a := range addrs {
		c := Classify(a, self)
		if !Allowed(a, c, literal, d, dl.Sources) {
			if !slices.Contains(refused, c.String()) {
				refused = append(refused, c.String())
			}
			continue
		}
		// A NAT64 address is classified by its embedded IPv4 address but
		// dialed as is, through the NAT64 gateway, to the same destination.
		allowed = append(allowed, classified{netip.AddrPortFrom(a.WithZone("").Unmap(), t.Port), c})
	}
	if len(allowed) == 0 {
		return nil, Info{}, &DialError{Type: ErrProhibited, Detail: "refused address classes: " + strings.Join(refused, ",")}
	}
	if len(d.Interfaces) == 0 || dl.Interfaces == nil {
		targets := make([]netip.AddrPort, len(allowed))
		for i, a := range allowed {
			targets[i] = a.addr
		}
		conn, addr, gr := dialGroup(ctx, dl.Network, dl.Stagger, targets, Binding{})
		if conn == nil {
			return nil, Info{}, connectError(gr.err(ctx), dl.Timeout, gone())
		}
		return conn, Info{Local: localClass(allowed, addr)}, nil
	}
	pas := planAddrs(allowed, func(c Class) bool { return c != ClassPublic })
	if d.BindPrivate {
		placePrivate(ctx, dl.Routes, d.FailoverPrivate, pas, allowed)
	}
	return dialList(ctx, dl.Network, dl.Interfaces, d.Interfaces, dl.Stagger, dl.AttemptTimeout, dl.Timeout, allowed, pas, gone)
}

// decisionKey is the context key of the decision id.
type decisionKey struct{}

// WithDecisionID returns ctx carrying the id of the decision whose
// request dials, for the recheck log lines (design 0012 D10). The proxy
// sets it before every dial.
func WithDecisionID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, decisionKey{}, id)
}

// DecisionID returns the id that WithDecisionID stored, or "".
func DecisionID(ctx context.Context) string {
	id, _ := ctx.Value(decisionKey{}).(string)
	return id
}

// planAddrs returns the plan addresses of allowed, each unbound when
// unbound reports true for its class (design 0008 D7, D11).
func planAddrs(allowed []classified, unbound func(Class) bool) []iface.PlanAddr {
	pas := make([]iface.PlanAddr, len(allowed))
	for i, a := range allowed {
		pas[i] = iface.PlanAddr{Addr: a.addr, Unbound: unbound(a.class)}
	}
	return pas
}

// placePrivate asks routes for the route of each private address of a
// rule or upstream with bind_private and places it (design 0010 D6, 0012
// D2, D3): a default-routed one joins the bound groups, and under
// failover a specific one carries its route's interface index, which
// BuildPlan binds when that interface is listed and online. Loopback,
// self, and unusable addresses are never queried and stay unbound, and
// so does a private address whose route is specific without failover, or
// whose query failed. A nil routes queries nothing.
//
// The queries run one after another: a dial set rarely holds more than a
// few private addresses, an upstream's usually one, and each query is a
// local round trip (OI-0006 AL-R3).
func placePrivate(ctx context.Context, routes Routes, failover bool, pas []iface.PlanAddr, allowed []classified) {
	if routes == nil {
		return
	}
	for i, a := range allowed {
		if a.class != ClassPrivate {
			continue
		}
		r, err := routes.Route(ctx, a.addr.Addr())
		pas[i].DefaultRouted, pas[i].RouteIndex = placeRoute(r, err, failover)
	}
}

// ownAddrs returns this host's own addresses for classifying a dial. A
// local client's dial reads the cache. A remote client's dial reads them
// fresh, so an address the host has just gained is self at once; a read
// that fails or finds no address falls back to the cache, which holds the
// last successful read, and known is false when that is empty too, so a
// remote client is never classified without own addresses (design 0010
// D7).
func (dl *Dialer) ownAddrs(src policy.SourceClass) (self []netip.Addr, known bool) {
	if src == policy.SourceRemote && dl.SelfAddrsFresh != nil {
		if list, err := dl.SelfAddrsFresh(); err == nil && len(list) > 0 {
			return list, true
		}
	}
	if dl.SelfAddrs != nil {
		self = dl.SelfAddrs()
	}
	return self, src != policy.SourceRemote || len(self) > 0
}

// classified is an allowed address with its class.
type classified struct {
	addr  netip.AddrPort
	class Class
}

// localClass reports whether the address that connected is of class
// loopback or self.
func localClass(list []classified, addr netip.AddrPort) bool {
	for _, a := range list {
		if a.addr == addr {
			return a.class == ClassLoopback || a.class == ClassSelf
		}
	}
	return false
}

// dialList dials by the plan for list over pas, the plan addresses of
// allowed: group 0 with the unbound ones, then one bound group per usable
// interface (design 0008 D7, D8, D11, 0010 D6). It reports the dial to
// the monitor, which demotes and restores interfaces and re-reads a stale
// table (D5, D9). After a bound group connected, it starts the rechecks
// of the demoted interfaces that the dial qualifies for (design 0012
// D8).
func dialList(ctx context.Context, n Network, mon *iface.Monitor, list []string, stagger, attempt, timeout time.Duration,
	allowed []classified, pas []iface.PlanAddr, gone func() bool) (net.Conn, Info, error) {
	plan := iface.BuildPlan(list, mon.PlanState, pas)
	if len(plan.Groups) == 0 {
		un := plan.Unusable()
		detail := make([]string, len(un))
		for i, u := range un {
			name, reason, _ := strings.Cut(u, ":")
			detail[i] = name + ": " + reason
		}
		return nil, Info{}, &DialError{Type: ErrUnavailable, Detail: "no usable interface (" + strings.Join(detail, ", ") + ")",
			Skipped: strings.Join(un, ","), Unusable: detail}
	}
	conn, res, err := runPlan(ctx, n, stagger, attempt, plan.Groups)
	mon.Report(res.tried, res.carried, DecisionID(ctx))
	if res.stale {
		mon.StaleTable()
	}
	if err == nil {
		// Only after the request's own dial has connected, so a recheck
		// never competes with it (design 0012 D8).
		for _, name := range plan.Rechecks(res.tried, res.carried, res.addr) {
			recheck(ctx, n, mon, name, res.addr, attempt)
		}
	}
	skipped := plan.Skipped(res.tried, res.carried, err != nil)
	if err != nil {
		de := connectError(err, timeout, gone())
		de.Skipped = skipped
		return nil, Info{}, de
	}
	return conn, Info{Interface: res.carried, Local: localClass(allowed, res.addr), Skipped: skipped}, nil
}

// recheck starts the recheck of the demoted interface name to addr, the
// address and port that the request has just connected to through a later
// interface, unless BeginRecheck refuses it (design 0012 D8). It runs in
// the background under the monitor's run, detached from the request,
// with the deadline that the interface would get as a group of a plan,
// attempt. A connection is closed at once with a normal close and no
// byte written, and is never handed to the request. ctx gives only the
// decision id for the log.
func recheck(ctx context.Context, n Network, mon *iface.Monitor, name string, addr netip.AddrPort, attempt time.Duration) {
	tok, index, ok := mon.BeginRecheck(name)
	if !ok {
		return
	}
	id := DecisionID(ctx)
	run := mon.Context()
	go func() {
		rctx, cancel := context.WithTimeout(run, attempt)
		defer cancel()
		c, err := n.DialContext(rctx, addr, Binding{Name: name, Index: index})
		if err == nil {
			c.Close()
			mon.EndRecheck(tok, iface.RecheckConnected, "", id)
			return
		}
		if isStale(err) {
			mon.StaleTable()
		}
		result, reason := recheckResult(run, rctx, err)
		mon.EndRecheck(tok, result, reason, id)
	}()
}

// recheckResult classifies a recheck that did not connect (design 0012
// D8): canceled with the monitor's run, which records nothing (OI-0006
// AV-R2); failed on its deadline (reason timeout) or a failover error
// (unreachable); inconclusive on a refusal or reset (refused) and on any
// other error (error).
func recheckResult(run, ctx context.Context, err error) (result, reason string) {
	switch {
	case run.Err() != nil || errors.Is(err, context.Canceled):
		return iface.RecheckCanceled, ""
	case ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) || isTimeout(err):
		return iface.RecheckFailed, iface.ResultTimeout
	case IsFailover(err):
		return iface.RecheckFailed, iface.ResultUnreachable
	case refusedClass(ErrorClass(err)):
		return iface.RecheckInconclusive, iface.ResultRefused
	}
	return iface.RecheckInconclusive, iface.ResultError
}

// planResult is what runPlan reports about a dial.
type planResult struct {
	tried   []iface.Tried
	carried string         // interface of the bound group that connected
	addr    netip.AddrPort // the address that connected
	// stale reports a bound attempt that failed with ENXIO,
	// EADDRNOTAVAIL, or ENETDOWN, which shows a stale table (design 0008
	// D5).
	stale bool
}

// runPlan runs the groups one after another (design 0008 D8). Every group
// but the last gets attempt, or the rest of ctx's budget when that is
// shorter; the last gets the rest. A group that connected ends the dial. A
// bound group whose attempts all ended with failover errors or were
// pending at its deadline passes to the next group; one with another error
// ends the dial with that error. Group 0 passes to the next group on any
// error. When the plan is exhausted, the last group that ran decides the
// error: a deadline, or its failover error.
func runPlan(ctx context.Context, n Network, stagger, attempt time.Duration, groups []iface.Group) (net.Conn, planResult, error) {
	var res planResult
	var last error
	for i, g := range groups {
		if ctx.Err() != nil {
			break
		}
		gctx, cancel := ctx, context.CancelFunc(func() {})
		if i < len(groups)-1 {
			gctx, cancel = context.WithTimeout(ctx, attempt)
		}
		b := Binding{Name: g.Interface, Index: g.Index}
		conn, addr, gr := dialGroup(gctx, n, stagger, g.Addrs, b)
		cancel()
		if b.Index != 0 && slices.ContainsFunc(gr.errs, isStale) {
			res.stale = true
		}
		if conn != nil {
			res.addr = addr
			if g.Interface != "" {
				res.tried = append(res.tried, iface.Tried{Interface: g.Interface, Result: iface.ResultConnected})
				res.carried = g.Interface
			}
			return conn, res, nil
		}
		if g.Interface == "" {
			last = gr.err(gctx)
			continue
		}
		switch {
		case gr.other != nil:
			result := iface.ResultError
			if refusedClass(ErrorClass(gr.other)) {
				result = iface.ResultRefused
			}
			res.tried = append(res.tried, iface.Tried{Interface: g.Interface, Result: result})
			return nil, res, gr.other
		case gr.pending:
			res.tried = append(res.tried, iface.Tried{Interface: g.Interface, Result: iface.ResultTimeout})
			last = context.DeadlineExceeded
		default:
			res.tried = append(res.tried, iface.Tried{Interface: g.Interface, Result: iface.ResultUnreachable})
			last = gr.failover
		}
	}
	if last == nil {
		last = context.DeadlineExceeded
	}
	return nil, res, last
}

// IsFailover reports whether a connect error moves a plan to its next
// group (design 0008 D8): an error of class net_unreachable,
// host_unreachable, net_down, host_down, addr_not_avail, or no_interface
// (design 0011 D3). Every other error, refusals, local policy, and errors
// cuttle does not recognize, ends the dial.
func IsFailover(err error) bool { return failoverClass(ErrorClass(err)) }

// isStale reports the bound-dial errors that show a stale interface table
// (design 0008 D5): classes no_interface, addr_not_avail, and net_down.
func isStale(err error) bool { return staleClass(ErrorClass(err)) }

// connectError maps a failed connection attempt to its error type.
func connectError(err error, timeout time.Duration, clientGone bool) *DialError {
	de := &DialError{Type: ErrRefused, Err: err, ClientGone: clientGone}
	if errors.Is(err, context.DeadlineExceeded) || isTimeout(err) {
		de.Type = ErrTimeout
		de.Detail = fmt.Sprintf("connect timed out after %s", timeout)
	} else {
		de.Detail = "connect failed: " + errReason(err)
	}
	return de
}

// UpstreamDialer resolves and dials an upstream proxy's own address
// (design 0003 D1). The destination address policy does not apply, because
// upstreams are often on loopback or private addresses. An address equal to
// one of this instance's listeners is refused as a loop.
type UpstreamDialer struct {
	Network Network
	// Timeout bounds the lookup and all connection attempts together.
	Timeout time.Duration
	// Stagger is the delay before the next address is tried (RFC 8305).
	Stagger time.Duration
	// Self reports whether an address is one of this instance's bound
	// listeners.
	Self func(netip.AddrPort) bool
	// SelfAddrs returns this host's interface addresses, to group the
	// upstream's addresses and to leave a loopback or own address without
	// an interface (design 0008 D11, D15).
	SelfAddrs func() []netip.Addr
	// Interfaces is the upstream's own list; empty follows system routing
	// (design 0008 D11).
	Interfaces []string
	// AttemptTimeout returns proxy.interface_attempt_timeout of the
	// configuration in effect.
	AttemptTimeout func() time.Duration
	// Monitor is the interface monitor, needed when Interfaces is set.
	Monitor *iface.Monitor
	// BindPrivate places the upstream's private addresses by their route,
	// as a rule's bind_private does, and FailoverPrivate binds those
	// whose specific route goes through a listed interface to that
	// interface first (design 0012 D2, D3). Both need Interfaces.
	BindPrivate     bool
	FailoverPrivate bool
	// Routes answers the route queries of BindPrivate. proxy.New refuses
	// an upstream with bind_private without it; a nil Routes leaves every
	// private address unbound, as a failed query does.
	Routes Routes
}

// Dial resolves the upstream address and dials it. A failure is a
// *DialError of type ErrDNS, ErrRefused, ErrTimeout, ErrLoop, or
// ErrUnavailable.
func (dl *UpstreamDialer) Dial(ctx context.Context, t authority.Authority) (net.Conn, Info, error) {
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, dl.Timeout)
	defer cancel()
	gone := func() bool { return parent.Err() != nil && !errors.Is(parent.Err(), context.DeadlineExceeded) }

	var addrs []netip.Addr
	if t.IsIP() {
		addrs = []netip.Addr{t.Addr}
	} else {
		var err error
		addrs, err = dl.Network.LookupNetIP(ctx, t.Host)
		if err != nil {
			return nil, Info{}, &DialError{Type: ErrDNS, Detail: "upstream lookup failed: " + lookupReason(err), Err: err, ClientGone: gone()}
		}
		if len(addrs) == 0 {
			return nil, Info{}, &DialError{Type: ErrDNS, Detail: "upstream lookup returned no address"}
		}
	}
	var self []netip.Addr
	if dl.SelfAddrs != nil {
		self = dl.SelfAddrs()
	}
	targets := make([]classified, 0, len(addrs))
	for _, a := range addrs {
		ap := netip.AddrPortFrom(a.WithZone("").Unmap(), t.Port)
		if dl.Self != nil && dl.Self(ap) {
			return nil, Info{}, &DialError{Type: ErrLoop, Detail: "upstream address " + ap.String() + " is this instance's own listener"}
		}
		targets = append(targets, classified{ap, Classify(a, self)})
	}
	if len(dl.Interfaces) == 0 || dl.Monitor == nil {
		list := make([]netip.AddrPort, len(targets))
		for i, a := range targets {
			list[i] = a.addr
		}
		conn, addr, gr := dialGroup(ctx, dl.Network, dl.Stagger, list, Binding{})
		if conn == nil {
			return nil, Info{}, connectError(gr.err(ctx), dl.Timeout, gone())
		}
		return conn, Info{Local: localClass(targets, addr)}, nil
	}
	// Every non-public address, whatever its class, is dialed unbound
	// (design 0008 D11), except the private ones that bind_private
	// places by their route (design 0012 D2, D3).
	attempt := 3 * time.Second
	if dl.AttemptTimeout != nil {
		attempt = dl.AttemptTimeout()
	}
	pas := planAddrs(targets, func(c Class) bool { return c != ClassPublic })
	if dl.BindPrivate {
		placePrivate(ctx, dl.Routes, dl.FailoverPrivate, pas, targets)
	}
	return dialList(ctx, dl.Network, dl.Monitor, dl.Interfaces, dl.Stagger, attempt, dl.Timeout, targets, pas, gone)
}

// groupResult collects the failed attempts of one group.
type groupResult struct {
	errs     []error
	first    error // the first error of any kind
	pending  bool  // an attempt was still pending at the group's deadline
	failover error // the first failover error
	other    error // the first error that is not a failover error
}

func (g *groupResult) add(ctx context.Context, err error) {
	g.errs = append(g.errs, err)
	if g.first == nil {
		g.first = err
	}
	switch {
	case ctx.Err() != nil && (isTimeout(err) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)):
		g.pending = true
	case IsFailover(err):
		if g.failover == nil {
			g.failover = err
		}
	default:
		if g.other == nil {
			g.other = err
		}
	}
}

// err is the error of a group that did not connect, as M1.4 reported it:
// a deadline when ctx's deadline passed, else the first error.
func (g *groupResult) err(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || g.first == nil {
		return context.DeadlineExceeded
	}
	return g.first
}

// dialGroup starts the next address stagger after the previous one unless
// it has connected, and at once when it fails, and returns the first
// connection that succeeds with its address. No attempt starts after ctx
// ends.
func dialGroup(ctx context.Context, network Network, stagger time.Duration, addrs []netip.AddrPort, b Binding) (net.Conn, netip.AddrPort, groupResult) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		i   int
		c   net.Conn
		err error
	}
	results := make(chan result, len(addrs))
	started, finished := 0, 0
	var gr groupResult
	start := func() {
		i := started
		started++
		go func() {
			c, err := network.DialContext(ctx, addrs[i], b)
			results <- result{i, c, err}
		}()
	}
	start()
	if stagger <= 0 {
		stagger = 300 * time.Millisecond
	}
	timer := time.NewTimer(stagger)
	defer timer.Stop()
	for {
		select {
		case r := <-results:
			finished++
			if r.err == nil {
				cancel()
				// Close any later winners.
				go func(pending int) {
					for range pending {
						if late := <-results; late.c != nil {
							late.c.Close()
						}
					}
				}(started - finished)
				return r.c, addrs[r.i], gr
			}
			gr.add(ctx, r.err)
			if started < len(addrs) && ctx.Err() == nil {
				start()
				timer.Reset(stagger)
			} else if finished == started {
				return nil, netip.AddrPort{}, gr
			}
		case <-timer.C:
			if started < len(addrs) && ctx.Err() == nil {
				start()
				timer.Reset(stagger)
			}
		}
	}
}

func isTimeout(err error) bool { return IsTimeout(err) }

// Values of the decision log's lookup field and the result label of
// decision_lookups_total (design 0010 D10).
const (
	LookupOK        = "ok"
	LookupNotFound  = "not_found"
	LookupNoAddress = "no_address"
	LookupTimeout   = "timeout"
	LookupError     = "error"
	LookupCanceled  = "canceled"
)

// LookupResult classifies the result of a decision lookup for the log and
// the counter. clientGone reports that the client left before the lookup
// ended. Failures are told apart only by the flags of *net.DNSError and
// the context errors (design 0010 OS-3).
func LookupResult(err error, clientGone bool) string {
	var de *net.DNSError
	switch {
	case err == nil:
		return LookupOK
	case clientGone || errors.Is(err, context.Canceled):
		return LookupCanceled
	case errors.Is(err, policy.ErrNoAddress):
		return LookupNoAddress
	case errors.As(err, &de) && de.IsNotFound:
		return LookupNotFound
	case errors.As(err, &de) && de.IsTimeout, errors.Is(err, context.DeadlineExceeded), isTimeout(err):
		return LookupTimeout
	}
	return LookupError
}

// LookupReason says why a lookup failed, as dns_error details say it:
// "no such host", "timeout", "server failure", "canceled", or "error".
func LookupReason(err error) string { return lookupReason(err) }

func lookupReason(err error) string {
	var de *net.DNSError
	if errors.As(err, &de) {
		switch {
		case de.IsNotFound:
			return "no such host"
		case de.IsTimeout:
			return "timeout"
		}
		return "server failure"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	return "error"
}

// errReason is the reason of a connect error, read from its class (design
// 0011 D3).
func errReason(err error) string { return reasonClass(err, ErrorClass(err)) }
