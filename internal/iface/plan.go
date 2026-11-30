package iface

import (
	"net/netip"
	"slices"
	"strings"
)

// PlanState is what a plan needs to know about one listed interface.
type PlanState struct {
	Online   bool
	Reason   string // offline reason
	Families Families
	Index    int
	Demoted  bool
	// Due reports a demoted interface that is online and due for a
	// recheck (design 0012 D8).
	Due bool
}

// PlanAddr is one allowed destination address. Unbound marks the classes
// that are dialed through system routing: loopback, self, and private
// (design 0008 D7), and for upstreams also every other non-public class.
// DefaultRouted is the route query's result for a private address of a
// rule or upstream with bind_private: only the default route covers it,
// or no route does, so it joins the bound groups like a public address
// and is never dialed unbound (design 0010 D6, 0012 D2).
type PlanAddr struct {
	Addr          netip.AddrPort
	Unbound       bool
	DefaultRouted bool
	// RouteIndex is the interface index of the specific route that an
	// unbound dial to this private address would follow, from the route
	// query of a rule or upstream with failover_private; 0 for none or
	// without the key. BuildPlan makes the address route-bound when a
	// listed interface online for its family has this index (design 0012
	// D3).
	RouteIndex int
}

// Group is one step of a dial plan. Group 0 has no interface and is
// dialed unbound; every other group is bound to one interface.
type Group struct {
	Interface string // configured name; "" for group 0
	Index     int    // system interface index of a bound group
	Addrs     []netip.AddrPort
}

// Plan is the dial plan of one request under a list in force (design 0008
// D7).
type Plan struct {
	List []string
	// Order is the dial order before demotion: List, or the route
	// interface of the first route-bound address followed by the rest of
	// List (design 0012 D4). The bound groups follow it, demoted
	// interfaces last, and Skipped lists in it. Rechecks of demoted
	// interfaces compare positions in it (design 0012 D8).
	Order  []string
	Groups []Group
	// Passed maps each listed interface that the plan passed over to its
	// reason: an offline reason, or no_family.
	Passed map[string]string
	// Demoted lists the demoted interfaces, which come last, and Due
	// those of them that were due for a recheck when the plan was built
	// (design 0012 D8).
	Demoted map[string]bool
	Due     map[string]bool
	// Public reports that the plan held an address for the bound groups,
	// a public one or a default-routed or route-bound private one, so its
	// listed interfaces were considered.
	Public bool
}

// BuildPlan builds the plan for addrs, in the resolver's order, under
// list (design 0008 D7). Group 0 holds the unbound addresses. A private
// address with a RouteIndex is route-bound when a listed interface that
// is online for its family has that index, and stays in group 0
// otherwise (design 0012 D3). The dial order is the list, or, when the
// addresses hold a route-bound one, the route interface of the first
// such address followed by the rest of the list (D4). Each online
// interface gets a group with the public, default-routed, and
// route-bound addresses of its families (design 0010 D6), in the dial
// order, demoted interfaces last in their relative order. A plan without
// a group answers D10.
func BuildPlan(list []string, state func(string) PlanState, addrs []PlanAddr) Plan {
	p := Plan{List: list, Order: list, Passed: map[string]string{}, Demoted: map[string]bool{}, Due: map[string]bool{}}
	// Each interface's state is read once, so that one plan sees one
	// table.
	states := make(map[string]PlanState, len(list))
	stateOf := func(name string) PlanState {
		st, ok := states[name]
		if !ok {
			st = state(name)
			states[name] = st
		}
		return st
	}
	var g0 Group
	// bound holds the addresses of the bound groups, in the resolver's
	// order; route names the route interface of the first route-bound
	// one.
	var bound []netip.AddrPort
	route := ""
	for _, a := range addrs {
		r := ""
		if a.Unbound && !a.DefaultRouted && a.RouteIndex != 0 {
			r = routeInterface(list, stateOf, a)
		}
		if a.Unbound && !a.DefaultRouted && r == "" {
			g0.Addrs = append(g0.Addrs, a.Addr)
			continue
		}
		bound = append(bound, a.Addr)
		if route == "" {
			route = r
		}
	}
	if len(g0.Addrs) > 0 {
		p.Groups = append(p.Groups, g0)
	}
	if len(bound) == 0 {
		return p
	}
	p.Public = true
	if route != "" && route != list[0] {
		p.Order = append([]string{route}, slices.DeleteFunc(slices.Clone(list), func(n string) bool { return n == route })...)
	}
	var later []Group
	for _, name := range p.Order {
		st := stateOf(name)
		if !st.Online {
			p.Passed[name] = st.Reason
			continue
		}
		g := Group{Interface: name, Index: st.Index}
		for _, a := range bound {
			if st.Families.Has(FamilyOf(a.Addr())) {
				g.Addrs = append(g.Addrs, a)
			}
		}
		if len(g.Addrs) == 0 {
			p.Passed[name] = ReasonNoFamily
			continue
		}
		if st.Demoted {
			p.Demoted[name] = true
			if st.Due {
				p.Due[name] = true
			}
			later = append(later, g)
			continue
		}
		p.Groups = append(p.Groups, g)
	}
	p.Groups = append(p.Groups, later...)
	return p
}

// routeInterface returns the first interface of list that is online for
// a's family and whose index is a's RouteIndex, or "" when none is: the
// route goes through an unlisted interface, such as a utun, or through a
// listed one that is offline or not online for the family, and the
// address stays in group 0 (design 0012 D3).
func routeInterface(list []string, state func(string) PlanState, a PlanAddr) string {
	fam := FamilyOf(a.Addr.Addr())
	for _, name := range list {
		if st := state(name); st.Online && st.Index == a.RouteIndex && st.Families.Has(fam) {
			return name
		}
	}
	return ""
}

// Rechecks returns the interfaces that a dial of this plan starts a
// recheck of after the bound group of carried connected through addr
// (design 0012 D8): each was demoted and due when the plan was built,
// comes before carried in the order before demotion, Order, so the dial
// would have tried it first, has a group that holds addr, so the plan
// would have bound addr to it, and did not run in the dial, since a group
// that ran made a real attempt. A dial that failed or that group 0
// carried rechecks nothing. BeginRecheck still decides whether each
// recheck runs.
func (p Plan) Rechecks(tried []Tried, carried string, addr netip.AddrPort) []string {
	if carried == "" || len(p.Due) == 0 {
		return nil
	}
	order := p.Order
	if order == nil {
		order = p.List
	}
	end := slices.Index(order, carried)
	if end < 0 {
		return nil
	}
	var out []string
	for _, name := range order[:end] {
		if !p.Due[name] || slices.ContainsFunc(tried, func(t Tried) bool { return t.Interface == name }) {
			continue
		}
		if slices.ContainsFunc(p.Groups, func(g Group) bool { return g.Interface == name && slices.Contains(g.Addrs, addr) }) {
			out = append(out, name)
		}
	}
	return out
}

// Results of a bound group in one dial (design 0008 D15 skipped reasons).
const (
	ResultConnected   = "connected"
	ResultUnreachable = "unreachable" // every attempt ended with a failover error
	ResultTimeout     = "timeout"     // the group's deadline ended it
	ResultRefused     = "refused"     // ECONNREFUSED or ECONNRESET ended the dial
	ResultError       = "error"       // another error ended the dial
)

// Tried is the result of one bound group, in the order the groups ran.
type Tried struct {
	Interface string
	Result    string
}

// Skipped returns the decision log's skipped field (design 0008 D15) for
// a dial of this plan: name:reason pairs in the dial order, Order,
// separated by commas (design 0012 D10). tried lists the bound groups
// that ran. carried names the interface that carried the connection, ""
// when the dial failed or group 0 carried it; failed reports a failed
// dial.
//
// A successful dial lists the interfaces before the carrying one in the
// dial order, and a failed dial those up to the one whose error ended it,
// or every interface when it ran out. Interfaces that were tried are
// listed wherever they are, since demotion can move them after the
// carrying one in the dial order. The field is empty when the plan held
// no address for the bound groups or group 0 carried the connection.
func (p Plan) Skipped(tried []Tried, carried string, failed bool) string {
	if !p.Public || (!failed && carried == "") {
		return ""
	}
	result := map[string]string{}
	ended := ""
	for _, t := range tried {
		result[t.Interface] = t.Result
		if t.Result == ResultRefused || t.Result == ResultError {
			ended = t.Interface
		}
	}
	order := p.Order
	if order == nil {
		order = p.List
	}
	bound := len(order)
	switch {
	case carried != "":
		bound = slices.Index(order, carried)
	case ended != "":
		bound = slices.Index(order, ended) + 1
	}
	var out []string
	for i, name := range order {
		if name == carried {
			continue
		}
		r, ok := result[name]
		switch {
		case ok:
		case i >= bound:
			continue
		case p.Passed[name] != "":
			r = p.Passed[name]
		case p.Demoted[name]:
			r = "demoted"
		default:
			// Never started: the budget ended before its group.
			r = ResultTimeout
		}
		if r == ResultConnected {
			continue
		}
		out = append(out, name+":"+r)
	}
	return strings.Join(out, ",")
}

// Unusable lists every interface of the list with its reason, for the
// details of a D10 answer and its skipped field.
func (p Plan) Unusable() []string {
	out := make([]string, 0, len(p.List))
	for _, name := range p.List {
		out = append(out, name+":"+p.Passed[name])
	}
	return out
}
