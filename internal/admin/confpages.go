package admin

import (
	"context"
	"errors"
	"html/template"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/neutrospec/cuttle/internal/authority"
	"github.com/neutrospec/cuttle/internal/config"
	"github.com/neutrospec/cuttle/internal/control"
	"github.com/neutrospec/cuttle/internal/policy"
	"github.com/neutrospec/cuttle/internal/stats"
)

// Shared parts of the configuration pages of design 0009 task C: the
// model a page shows, routes and upstream states as the pages draw them,
// the 24-hour traffic hints of D9, and Test a URL of D8.

// addConfigPages parses the templates of the rules and upstreams pages,
// registers their form ops, and adds their routes.
func (s *Server) addConfigPages(handle func(string, http.HandlerFunc)) {
	for _, name := range []string{"rules", "rule", "upstreams", "upstream", "route"} {
		s.pages[name] = template.Must(template.Must(s.base.Clone()).ParseFS(assets, "templates/"+name+".html", "templates/testurl.html"))
	}
	s.addRuleOps()
	s.addUpstreamOps()
	s.addRouteOp()
	handle("GET /rules", s.authed(0, s.getRules))
	handle("POST /rules/lookup", s.authed(maxFormBytes, s.getRules))
	handle("GET /rules/{name}", s.authed(0, s.getRule))
	handle("GET /upstreams", s.authed(0, s.getUpstreams))
	handle("GET /upstreams/{name}", s.authed(0, s.getUpstream))
}

// pagePath returns the path of a navigation entry, or "" for a page that
// a later stage builds, so that a page links only to pages that exist.
func pagePath(id string) string {
	for _, p := range navPages {
		if p.id == id {
			return p.path
		}
	}
	return ""
}

// routeView is a route as the route template draws it.
type routeView struct{ Action, Upstream string }

// routeOf reads an action or default: direct, block, or upstream:<name>.
func routeOf(action string) routeView {
	if name, ok := strings.CutPrefix(action, "upstream:"); ok {
		return routeView{Action: "upstream", Upstream: name}
	}
	return routeView{Action: action}
}

// confState is the configuration that a configuration page shows: the
// file's model while the file is valid, otherwise a model of the running
// configuration, which the page shows read-only (design 0009 D3.13).
type confState struct {
	file     *fileState
	doc      *config.Doc
	cfg      *config.Config
	readOnly bool
}

func (s *Server) confState() confState {
	f := s.readFile()
	if f.Valid() {
		return confState{file: f, doc: f.Doc, cfg: f.Cfg}
	}
	st := confState{file: f, readOnly: true, cfg: s.backend.Config()}
	if st.cfg != nil {
		st.doc = runningDoc(st.cfg)
	} else {
		st.doc, st.cfg = &config.Doc{}, &config.Config{}
	}
	return st
}

// warnings returns the file's validator warnings of the entities of kind
// by entity name, each with its key and entry. A page that shows another
// model, such as a reorder that renders again, finds them by name.
func (c confState) warnings(kind string) map[string][]string {
	out := map[string][]string{}
	if c.readOnly || c.file.Report == nil || c.file.Doc == nil {
		return out
	}
	for _, is := range c.file.Report.Warnings {
		if ref, ok := parseIssueKey(is.Key); ok && ref.Entity == kind && ref.Index > 0 {
			if name := entityName(ref, c.file.Doc); name != "" {
				out[name] = append(out[name], issueText(ref, is.Msg))
			}
		}
	}
	return out
}

// upState is an upstream's live state as the pages show it (design 0009
// D3.5): up, down for some time with the requests that failed fast, or
// probing, and the last error.
type upState struct {
	State, Text, LastError string
	Down                   bool
}

// Lower is the state's text as it reads inside a sentence.
func (u upState) Lower() string {
	if u.Text == "" {
		return ""
	}
	return strings.ToLower(u.Text[:1]) + u.Text[1:]
}

// upstreamStates returns the live state of each upstream of the running
// instance by name.
func (s *Server) upstreamStates(st control.Status) map[string]upState {
	out := map[string]upState{}
	for _, u := range st.Upstreams {
		v := upState{State: u.State, LastError: u.LastError}
		switch u.State {
		case "up":
			v.Text = "Up"
			if !u.Since.IsZero() {
				v.Text = "Up since " + strings.TrimPrefix(strings.TrimPrefix(s.when(u.Since, s.now()), "at "), "on ")
			}
		case "down":
			v.Down = true
			v.Text = "Down for " + humanSeconds(u.DownS)
			if u.FailedFast > 0 {
				v.Text += ", " + formatNum(u.FailedFast) + " failed fast"
			}
		case "probing":
			v.Text = "Probing after " + humanSeconds(u.DownS) + " down"
		default:
			v.Text = u.State
		}
		out[u.Name] = v
	}
	return out
}

// humanSeconds formats a duration in seconds as "42 s", "3 min", or
// "2 h 5 min".
func humanSeconds(sec float64) string {
	d := time.Duration(sec) * time.Second
	switch {
	case d < time.Minute:
		return strconv.Itoa(int(d/time.Second)) + " s"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + " min"
	}
	h, m := int(d/time.Hour), int(d%time.Hour/time.Minute)
	if m == 0 {
		return strconv.Itoa(h) + " h"
	}
	return strconv.Itoa(h) + " h " + strconv.Itoa(m) + " min"
}

// traffic is the traffic of design 0009 D9: totals by rule and by route
// over the last 24 hours, or by forward over the window of the Forwards
// page (design 0013 D14). ok is false without statistics or after a
// failed query; the pages then leave the traffic out and say why in one
// muted line.
type traffic struct {
	ok       bool
	reason   string
	rules    map[string]stats.Total
	routes   map[string]stats.Total
	forwards map[string]stats.Total
}

// line is the muted line about the traffic columns.
func (t traffic) line() string {
	if t.ok {
		return "Traffic: last 24 hours"
	}
	return "Statistics unavailable" + t.reason
}

func (s *Server) dayTraffic(ctx context.Context) traffic {
	sv := s.backend.Stats()
	if sv == nil {
		return traffic{}
	}
	t := traffic{ok: true, rules: map[string]stats.Total{}, routes: map[string]stats.Total{}}
	w, err := stats.PresetWindow("24h", s.now())
	if err != nil {
		return traffic{}
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	rules, err := sv.RuleTotals(ctx, stats.Filter{Window: w})
	if err == nil {
		var routes []stats.Total
		if routes, err = sv.RouteTotals(ctx, stats.Filter{Window: w}); err == nil {
			for _, r := range rules {
				t.rules[r.Rule] = r
			}
			for _, r := range routes {
				t.routes[r.Route()] = r
			}
			return t
		}
	}
	s.log.Warn("admin statistics query", "error", err.Error())
	return traffic{reason: ": the query failed"}
}

// domainsHref links to the domains page filtered by key and value over
// the last 24 hours.
func domainsHref(key, value string) string {
	return "/domains?" + url.Values{key: {value}, "window": {"24h"}}.Encode()
}

// testView is the result of Test a URL (design 0009 D3.3, D3.4, D8), as
// the rules page and the rule editor show it.
type testView struct {
	Input  string
	Remote bool
	// Channel says that the input was explained as a channel of the RD
	// Gateway (design 0013 D14).
	Channel bool
	// Addrs is the "Resolves to" input: addresses the operator gives, or
	// that "Look up" found, so that a later test uses them without a
	// lookup (design 0010 D9).
	Addrs string
	// Lookup is the lookup line: where a lookup is needed and that it was
	// not made, the addresses given or looked up, or the lookup's
	// failure. Resolved lists the addresses with the one that matched
	// the deciding rule's address condition marked, and LookedUp reports
	// that "Look up" made the lookup.
	Lookup   string
	Resolved []resolvedAddr
	LookedUp bool
	// in is what the explanation decided with, for the editor's own
	// test of the draft rule.
	in testQuery
	// Err says why the target was refused, Fix that the draft has errors,
	// and Note how a bare host was read.
	Err  string
	Fix  bool
	Note string
	// Head names what decided: "Rule 2, `restricted`", or the decision
	// that no rule made with its reason.
	Head  []seg
	Route routeView
	// Target is the normalized target, and Kind its kind and client.
	Target, Kind string
	// Upstream is the upstream of an upstream route with its live state.
	Upstream *testUpstream
	// Direct lists the direct flags, Answer the block answer, Interfaces
	// the list in force, and Address the address verdict.
	Direct, Answer, Interfaces, Address string
	Refused                             bool
	// InterfacesHint says how bind_private and failover_private place
	// private addresses under the list in force; "" without them (design
	// 0012 D10).
	InterfacesHint string
	// The chain's marks: the rule that matched by position and name, or
	// the default row, or none when the port check refused the target.
	MatchPos  int
	MatchName string
	Default   bool
	Port      bool
	// Editor: whether the draft rule matches the target, and the rule
	// that matches first when an earlier one shadows it.
	Editor bool
	Self   bool
	Shadow []seg
}

type testUpstream struct {
	Address, Disclosure string
	State               upState
}

// resolvedAddr is one address of the target with its mark.
type resolvedAddr struct {
	Addr    string
	Matched bool
}

// testQuery is the operator's input of Test a URL beside the target: the
// client class, the "Resolves to" addresses, and whether "Look up" asked
// for one lookup through the running instance's Network. A GET never
// sets lookup (design 0010 D9).
type testQuery struct {
	remote bool
	addrs  string
	lookup bool
	// channel explains the input as a channel of the RD Gateway, and
	// forward as the target of the named forward while the input is that
	// target (design 0013 D14).
	channel bool
	forward string
	// ctx bounds the lookup; it is the request's context.
	ctx context.Context
	// looked, found, and failure hold the lookup's result once made, so
	// that the editor's own test reuses it.
	looked  bool
	found   []netip.Addr
	failure error
}

// postedTest reads the test fields of a posted form: the client class,
// the "Resolves to" addresses, and whether "Look up" asked for a lookup,
// with ?lookup=1 on the post (design 0010 D9).
func postedTest(r *http.Request) testQuery {
	return testQuery{remote: r.PostForm.Get("source") == "remote", addrs: r.PostForm.Get("addrs"),
		lookup: r.Method == http.MethodPost && r.URL.Query().Get("lookup") == "1", ctx: r.Context(),
		channel: r.PostForm.Get("channel") == "1", forward: r.PostForm.Get("forward")}
}

// maxResolvesTo bounds the addresses of "Resolves to".
const maxResolvesTo = 64

// parseResolvesTo reads the "Resolves to" input: IP addresses separated by
// spaces, commas, or new lines.
func parseResolvesTo(text string) ([]netip.Addr, error) {
	var out []netip.Addr
	for _, f := range splitList(text) {
		a, err := netip.ParseAddr(strings.Trim(f, "[]"))
		if err != nil {
			return nil, errors.New("Resolves to: " + strconv.Quote(f) + " is not an IP address")
		}
		out = append(out, a)
	}
	if len(out) > maxResolvesTo {
		return nil, errors.New("Resolves to: give at most " + strconv.Itoa(maxResolvesTo) + " addresses")
	}
	return out, nil
}

// lookupHint says how to give a test its addresses.
const lookupHint = "; give addresses in Resolves to, or press Look up"

// explain explains target for the page with the query's addresses: the
// "Resolves to" addresses, or one lookup through the instance's Network
// bounded by proxy.connect_timeout (design 0010 D9).
func (s *Server) explain(cfg *config.Config, target string, src policy.SourceClass, q *testQuery) (config.Explanation, error) {
	return s.explainWith(cfg, q, func(addrs []netip.Addr) (config.Explanation, error) {
		return config.Explain(cfg, target, src, addrs)
	}, func(ctx context.Context, look func(context.Context, string) ([]netip.Addr, error)) (config.Explanation, error) {
		return config.ExplainLookup(ctx, cfg, target, src, look)
	})
}

// explainWith explains with the query's addresses as explain does,
// through given, which takes the "Resolves to" addresses, and looked,
// which makes the one lookup; a forward and a channel explain through
// their own functions (design 0013 D13, D14).
func (s *Server) explainWith(cfg *config.Config, q *testQuery, given func([]netip.Addr) (config.Explanation, error),
	looked func(context.Context, func(context.Context, string) ([]netip.Addr, error)) (config.Explanation, error)) (config.Explanation, error) {
	if q.lookup {
		ctx := q.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		ctx, cancel := context.WithTimeout(ctx, cfg.Proxy.ConnectTimeout)
		defer cancel()
		e, err := looked(ctx, func(ctx context.Context, host string) ([]netip.Addr, error) {
			addrs, err := s.backend.Lookup(ctx, host)
			q.looked, q.found, q.failure = true, addrs, err
			return addrs, err
		})
		q.lookup = false // one lookup per request, also for the editor's own test
		return e, err
	}
	if q.looked {
		return looked(context.Background(), func(context.Context, string) ([]netip.Addr, error) {
			return q.found, q.failure
		})
	}
	addrs, err := parseResolvesTo(q.addrs)
	if err != nil {
		return config.Explanation{}, err
	}
	return given(addrs)
}

// channelPort is the port a channel's bare host means, the Remote
// Desktop port (design 0013 D14).
const channelPort = 3389

// msgChannelURL refuses a URL as a channel.
const msgChannelURL = "A channel names a host and a port, such as pc1.internal.example:3389, not a URL."

// channelInput reads the operator's input of Test a URL as a channel: a
// host:port as a channel create names it, or a bare host, which is read
// as port 3389 with a note that says so; a URL is refused.
func channelInput(in string) (target, note string, err error) {
	in = strings.TrimSpace(in)
	if strings.Contains(in, "://") {
		return "", "", errors.New(msgChannelURL)
	}
	if _, perr := authority.ParseConnect(in); perr == nil {
		return in, "", nil
	}
	host := in
	if a, aerr := netip.ParseAddr(strings.Trim(in, "[]")); aerr == nil && a.Is6() {
		host = "[" + a.String() + "]"
	}
	t := host + ":" + strconv.Itoa(channelPort)
	if _, perr := authority.ParseConnect(t); perr == nil {
		return t, "Read as " + t + ", the Remote Desktop port.", nil
	}
	_, perr := authority.ParseConnect(in)
	return "", "", perr
}

// testInput reads the operator's input of Test a URL: what `cuttle
// explain` accepts, and a bare host or IP address, which is read as
// https://<host> with a note that says so (design 0009 D8).
func testInput(in string) (target, note string) {
	in = strings.TrimSpace(in)
	if strings.Contains(in, "://") {
		return in, ""
	}
	if _, _, err := config.ParseTarget(in); err == nil {
		return in, ""
	}
	host := in
	if a, err := netip.ParseAddr(strings.Trim(in, "[]")); err == nil && a.Is6() && a.Zone() == "" {
		host = "[" + a.String() + "]"
	}
	if t := "https://" + host; host != "" {
		if _, _, err := config.ParseTarget(t); err == nil {
			return t, "Read as " + t + "."
		}
	}
	return in, ""
}

// explainView explains input against cfg for the page, with the
// addresses of q.
func (s *Server) explainView(cfg *config.Config, input string, q testQuery, st control.Status) *testView {
	tv := &testView{Input: input, Remote: q.remote, Addrs: q.addrs, Channel: q.channel && cfg.RDGateway != nil}
	target, note := testInput(input)
	src := policy.SourceLocal
	if q.remote {
		src = policy.SourceRemote
	}
	var e config.Explanation
	var err error
	fwd, isFwd := cfg.Forward(q.forward)
	switch {
	case tv.Channel:
		target, note, err = channelInput(input)
		if err == nil {
			e, err = s.explainWith(cfg, &q, func(addrs []netip.Addr) (config.Explanation, error) {
				return config.ExplainChannel(cfg, target, src, addrs)
			}, func(ctx context.Context, look func(context.Context, string) ([]netip.Addr, error)) (config.Explanation, error) {
				return config.ExplainChannelLookup(ctx, cfg, target, src, look)
			})
		}
	case q.forward != "" && isFwd && sameTarget(input, fwd.Target):
		// "Test the target" of the Forwards page: the forward's own
		// decision, with kind forward and no port policy (design 0013
		// D2).
		note = ""
		e, err = s.explainWith(cfg, &q, func(addrs []netip.Addr) (config.Explanation, error) {
			return config.ExplainForward(cfg, fwd, src, addrs)
		}, func(ctx context.Context, look func(context.Context, string) ([]netip.Addr, error)) (config.Explanation, error) {
			return config.ExplainForwardLookup(ctx, cfg, fwd, src, look)
		})
	default:
		e, err = s.explain(cfg, target, src, &q)
	}
	tv.in = q
	if err != nil {
		tv.Err = err.Error()
		return tv
	}
	tv.Note = note
	tv.LookedUp = e.LookedUp
	if tv.Lookup = e.LookupText(); e.NoMatch {
		tv.Lookup += lookupHint
	}
	for _, a := range e.Addresses {
		tv.Resolved = append(tv.Resolved, resolvedAddr{Addr: a.String(), Matched: slices.Contains(e.Decision.Matched, a)})
	}
	if e.LookedUp && e.LookupFailure == nil {
		// The next test uses these addresses without a lookup.
		tv.Addrs = joinAddrList(e.Addresses)
	}
	kind := "tunnel"
	switch e.Kind {
	case policy.KindHTTP:
		kind = "plain HTTP"
	case policy.KindForward:
		kind = "forward " + e.Forward
	case policy.KindChannel:
		kind = "channel"
	}
	tv.Target, tv.Kind = e.Target.String(), kind+", "+e.Source.String()+" client"
	tv.Route = routeOf(e.Route().String())
	tv.MatchPos = e.Matched
	if e.Matched > 0 {
		tv.MatchName = cfg.Rules[e.Matched-1].Name
	}
	switch e.Rule {
	case policy.RuleDefault:
		tv.Default, tv.Head = true, rich("`default`: no rule matched; `proxy.default` applies")
	case policy.RuleRemoteDefault:
		tv.Default, tv.Head = true, rich("`remote-default`: no rule matched; `proxy.remote.default` applies")
	case policy.RulePort:
		tv.Port = true
		tv.Head = append(rich("`port`: "), plain("port "+strconv.Itoa(int(e.Target.Port))+" is not in ")...)
		if e.Kind == policy.KindChannel {
			tv.Head = append(tv.Head, rich("`rd_gateway.ports`, so no rule is tried")...)
		} else {
			tv.Head = append(tv.Head, rich("`proxy.remote.ports`, so no rule is tried")...)
		}
	case policy.RuleRemoteDirect:
		tv.Default = e.Matched == 0
		if e.Matched > 0 {
			tv.Head = []seg{{Text: "Rule " + strconv.Itoa(e.Matched) + ", "}, {Text: tv.MatchName, Code: true}, {Text: ", routes direct, which remote clients may not use: "}}
		} else {
			tv.Head = rich("`proxy.remote.default` is direct, which remote clients may not use: ")
		}
		tv.Head = append(tv.Head, rich("`remote-direct` blocks it without `proxy.remote.allow_direct`")...)
	default:
		tv.Head = []seg{{Text: "Rule " + strconv.Itoa(e.RuleIndex) + ", "}, {Text: e.Rule, Code: true}}
		if e.MatchedAddr.IsValid() {
			tv.Head = append(tv.Head, seg{Text: ", by address: "}, seg{Text: e.MatchedAddr.String(), Code: true},
				seg{Text: " in "}, seg{Text: e.MatchedPrefix.String(), Code: true})
		}
	}
	if e.NoMatch {
		tv.Head = append(tv.Head, seg{Text: ", when no address is in a "}, seg{Text: "resolved_cidrs", Code: true}, seg{Text: " prefix"})
	}
	switch e.Action {
	case policy.ActionUpstream:
		if e.Upstream != nil {
			tv.Upstream = &testUpstream{Address: e.Upstream.Address, Disclosure: e.Upstream.Disclosure}
			if u, ok := s.upstreamStates(st)[e.Upstream.Name]; ok {
				tv.Upstream.State = u
			}
		}
		tv.Interfaces = e.InterfacesText()
		tv.InterfacesHint = privateHint(e)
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
		tv.Direct = strings.Join(flags, ", ")
		tv.Interfaces = e.InterfacesText()
		tv.InterfacesHint = privateHint(e)
		tv.Address = e.AddressText()
		tv.Refused = e.Address.Refused()
	case policy.ActionBlock:
		tv.Answer = "403, no lookup and no connection"
		if e.LookupAt > 0 {
			// A name reaches an address rule before the block (design
			// 0010 D2).
			tv.Answer = "403 after one lookup, and no connection"
		}
	case policy.ActionRDGateway:
		// What the action does with this kind of request (design 0013
		// D3).
		switch e.Kind {
		case policy.KindHTTP:
			tv.Answer = "400: the RD Gateway takes only CONNECT tunnels"
		case policy.KindForward:
			tv.Answer = "handed to this instance's RD Gateway; nothing is dialed"
		default:
			tv.Answer = "200, then this instance's RD Gateway takes the tunnel; nothing is dialed"
		}
		if e.Kind != policy.KindHTTP {
			switch st.RDGateway.State {
			case control.RDGatewayUnavailable:
				tv.Answer += "; now 503, because the RD Gateway is unavailable"
			case control.RDGatewayOff:
				tv.Answer += "; the running configuration has no RD Gateway yet"
			}
		}
	}
	if e.Kind == policy.KindChannel {
		tv.Answer = channelAnswer(e, tv)
	}
	return tv
}

// sameTarget reports whether the input of Test a URL is the forward's
// target, a host:port.
func sameTarget(input, target string) bool {
	a, err := authority.ParseConnect(strings.TrimSpace(input))
	if err != nil {
		return false
	}
	return a.String() == target
}

// channelAnswer is the answer line of a channel: the HRESULT that the
// client gets in the channel response (design 0013 D11, D14).
func channelAnswer(e config.Explanation, tv *testView) string {
	switch {
	case e.Action == policy.ActionRDGateway:
		return "refused with 0x800759DA: a channel would loop into this RD Gateway"
	case e.Action == policy.ActionBlock:
		return "refused with 0x800759DA (access denied); nothing is dialed"
	case tv.Refused && e.Address != nil && e.Address.LookupFailed:
		return "0x800759DD (connect failed): the lookup failed"
	case tv.Refused:
		return "refused with 0x800759DA (access denied): the address policy refuses every address"
	case e.Action == policy.ActionUpstream:
		return "S_OK once the upstream's CONNECT succeeds; a failure answers 0x800759DD"
	}
	return "S_OK once the dial connects; a failed dial answers 0x800759DD"
}

// privateHint is the hint of Test a URL's interfaces line under
// bind_private, one sentence for each placement (design 0012 D10); "" when
// neither key is in force for the list.
func privateHint(e config.Explanation) string {
	bind, failover := e.PrivatePlacement()
	switch {
	case failover:
		return "A private address that only a default route covers, or no route does, uses this list. " +
			"One whose route goes through a listed interface uses that interface first and the rest after it. " +
			"Any other private address uses system routing."
	case bind:
		return "A private address that only a default route covers, or no route does, uses this list. " +
			"Any other private address uses system routing."
	}
	return ""
}

// ruleTestView is the editor's test (design 0009 D3.4): the chain's
// decision on the candidate and whether the draft rule, the rule at
// index entity of the candidate, matches the target by itself, with the
// same addresses (design 0010 D9).
func (s *Server) ruleTestView(d *draft, input string, q testQuery) *testView {
	if strings.TrimSpace(input) == "" {
		return nil
	}
	if d.candCfg == nil || d.entity < 1 || d.entity > len(d.candCfg.Rules) {
		return &testView{Input: input, Remote: q.remote, Addrs: q.addrs, Fix: true, Editor: true}
	}
	tv := s.explainView(d.candCfg, input, q, s.backend.Status())
	tv.Editor = true
	if tv.Err != "" {
		return tv
	}
	target, _ := testInput(input)
	t, kind, _ := config.ParseTarget(target)
	draft := d.candCfg.Rules[d.entity-1]
	var lookup policy.Lookup
	switch in := tv.in; {
	case in.looked:
		lookup = func() ([]netip.Addr, error) { return in.found, in.failure }
	case strings.TrimSpace(in.addrs) != "":
		addrs, _ := parseResolvesTo(in.addrs)
		lookup = func() ([]netip.Addr, error) { return addrs, nil }
	}
	alone := policy.New(policy.Settings{Rules: []policy.Rule{draft}}).Decide(t, kind, policy.SourceLocal, lookup)
	tv.Self = alone.RuleIndex == 1
	if tv.Self && tv.MatchPos > 0 && tv.MatchPos < d.entity {
		tv.Shadow = []seg{{Text: "Rule " + strconv.Itoa(tv.MatchPos) + ", "}, {Text: tv.MatchName, Code: true}, {Text: ", matches first."}}
	}
	return tv
}

// ifListChoice returns the interface list editor of design 0009 D3.8 for
// a list field and the choice that controls it, whose first option leaves
// the key unset and whose option only uses the list (task D's
// form.IfList). The list's own issues show in the editor's slots, which
// the script also fills, so the list editor's message block stays empty.
func (s *Server) ifListChoice(f *form, d *config.Doc, unset, unsetLabel, empty string) *ifListView {
	v := f.IfList("ifaces_list", "ifaces", "only", s.ifStates(d), empty)
	v.Label = "Interfaces"
	chosen := f.Value("ifaces")
	v.Choice.Options = []optionView{
		{Value: unset, Label: unsetLabel, Checked: chosen != "only"},
		{Value: "only", Label: "Only these interfaces, in this order", Checked: chosen == "only"},
	}
	v.Errors, v.Warnings = nil, nil
	return v
}

// joinAddrList writes addresses as the "Resolves to" input takes them.
func joinAddrList(list []netip.Addr) string {
	out := make([]string, len(list))
	for i, a := range list {
		out[i] = a.String()
	}
	return strings.Join(out, " ")
}
