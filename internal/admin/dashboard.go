package admin

import (
	"cmp"
	"context"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/neutrospec/cuttle/internal/control"
	"github.com/neutrospec/cuttle/internal/policy"
	"github.com/neutrospec/cuttle/internal/stats"
)

// Dashboard limits (design 0005 D9).
const (
	// queryTimeout bounds the statistics queries of one page.
	queryTimeout = 10 * time.Second
	// topHosts is the number of hosts the overview lists per route.
	topHosts = 10
	// liveRefresh is the reload interval of /live in seconds.
	liveRefresh = 5
	// defaultRetentionDays applies when no running configuration is known.
	defaultRetentionDays = 30
)

// liveCounters are the live counters the overview and /live show, in
// display order (design 0002 D7).
var liveCounters = []string{
	stats.TunnelsActive, stats.ConnectionsActive, stats.HTTPRequestsActive,
	stats.ConnectionsTotal, stats.ConnectionsRejectedTotal,
	stats.StatsWriteErrorsTotal, stats.StatsFoldedTotal,
}

// funcs are the template helpers.
func (s *Server) funcs() template.FuncMap {
	return template.FuncMap{
		"bytes": formatBytes,
		"num":   formatNum,
		"unix": func(sec int64) string {
			return time.Unix(sec, 0).In(s.loc).Format("2006-01-02 15:04")
		},
		"time": func(t time.Time) string {
			if t.IsZero() {
				return "-"
			}
			return t.In(s.loc).Format("2006-01-02 15:04:05 MST")
		},
		"bar":  barClass,
		"secs": func(n int64) string { return (time.Duration(n) * time.Second).String() },
		"dash": func(v string) string {
			if v == "" {
				return "-"
			}
			return v
		},
		"join": strings.Join,
		"int":  func(n int64) int { return int(n) },
		"renewArgs": func(token string, r *renewView, page bool) renewArgs {
			return renewArgs{Token: token, R: r, Page: page}
		},
		"bannerIcon": bannerIcon,
		"plural":     plural,
		"rowIndex": func(first, i int) int64 {
			return int64(first + i)
		},
		"routeHref": routeHref,
		"hostOf":    hostOfTarget,
		"longList":  longList,
		// hostNoun names the machine, "this Mac" or "this PC", and host
		// gives a text such as a field's hint the platform's wording;
		// interfaceSelection reports whether the interface pages, lists,
		// filter, and Live column show; reviewKey and passwordRule are
		// the platform's review shortcut and password file rule (design
		// 0011 D9).
		"hostNoun":           func() string { return s.platform.HostNoun },
		"host":               s.hostText,
		"interfaceSelection": func() bool { return s.platform.InterfaceSelection },
		"reviewKey":          func() string { return s.words.reviewKey },
		"passwordRule":       func() string { return s.words.passwordRule },
	}
}

// longListAt is the number of entries above which a list input shows its
// count and first entries and edits as its text area, without chips
// (design 0010 D12).
const longListAt = 50

// longList returns the count line of a list input with more than
// longListAt entries, such as "600 entries: 10.20.0.0/16, 172.16.4.0/24,
// 198.51.100.0/24, …", and "" for a shorter list.
func longList(value string) string {
	l := splitList(value)
	if len(l) <= longListAt {
		return ""
	}
	return formatNum(int64(len(l))) + " entries: " + strings.Join(l[:3], ", ") + ", …"
}

// formatBytes prints a byte count in binary units with one decimal.
func formatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return strconv.FormatInt(n, 10) + " B"
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit && exp < 4; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTP"[exp])
}

// formatNum prints an integer with thousands separators.
func formatNum(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

// barClass returns the stylesheet class of a bar for v out of max, in
// steps of 5 %. The pages use classes because the Content-Security-Policy
// of design 0005 D5 refuses inline styles.
func barClass(v, max int64) string {
	if max <= 0 || v <= 0 {
		return "w0"
	}
	step := (v*20 + max - 1) / max
	return "w" + strconv.FormatInt(min(step, 20), 10)
}

// windowView describes the chosen window to a page.
type windowView struct {
	stats.Window
	// Label is the preset or the date range as chosen.
	Label string
	// Range is the exact range of whole hours the window covers.
	Range string
	// Query carries the window to links on other pages.
	Query   url.Values
	Presets []link
}

// link is a navigation link; Current marks the page or choice in force.
type link struct {
	Label, Href string
	Current     bool
}

// retentionDays returns stats.retention_days of the running configuration.
func (s *Server) retentionDays() int {
	if cfg := s.backend.Config(); cfg != nil && cfg.Stats.RetentionDays > 0 {
		return cfg.Stats.RetentionDays
	}
	return defaultRetentionDays
}

// window reads the window of a request: from and to as local dates, or
// window as a preset (design 0005 D9). The view holds the preset links
// even when the request's window is invalid.
func (s *Server) window(r *http.Request, path string, keep url.Values) (windowView, error) {
	q := r.URL.Query()
	from, to := q.Get("from"), q.Get("to")
	if from == "" && to == "" {
		return s.presetWindow(q.Get("window"), path, keep)
	}
	if from == "" || to == "" {
		return s.windowView(stats.Window{}, fmt.Errorf("a date range needs both from and to"), path, keep)
	}
	w, err := stats.DateWindow(from, to, s.now(), s.loc, s.retentionDays())
	return s.windowView(w, err, path, keep)
}

// presetWindow is window for a preset alone, 24h when it is empty; the
// Forwards page takes no date range (design 0013 D14).
func (s *Server) presetWindow(preset, path string, keep url.Values) (windowView, error) {
	if preset == "" {
		preset = stats.DefaultPreset
	}
	w, err := stats.PresetWindow(preset, s.now())
	return s.windowView(w, err, path, keep)
}

// windowView describes w, or the refused window that err is about, with
// the presets as links to path that keep the values keep.
func (s *Server) windowView(w stats.Window, err error, path string, keep url.Values) (windowView, error) {
	v := windowView{Query: url.Values{}}
	for _, p := range stats.Presets {
		lq := url.Values{}
		for k, vs := range keep {
			lq[k] = vs
		}
		lq.Set("window", p)
		v.Presets = append(v.Presets, link{Label: p, Href: path + "?" + lq.Encode(), Current: err == nil && p == w.Preset})
	}
	if err != nil {
		return v, err
	}
	v.Window = w
	if w.Preset != "" {
		v.Label = w.Preset
		v.Query.Set("window", w.Preset)
	} else {
		v.Label = w.FromDate + " to " + w.ToDate
		v.Query.Set("from", w.FromDate)
		v.Query.Set("to", w.ToDate)
	}
	v.Range = w.Start().In(s.loc).Format("2006-01-02 15:04") + " to " + w.End().In(s.loc).Format("2006-01-02 15:04 MST")
	return v, nil
}

// statsState is the statistics part of a page: enabled, or unavailable
// with the reason, and the last failed write (OI-0006 Q-R5).
type statsState struct {
	OK           bool
	Reason       string
	WriteError   string
	WriteErrorAt time.Time
	// QueryError is a failed dashboard query.
	QueryError string
}

func (s *Server) statsState(st control.Status) statsState {
	v := statsState{OK: s.backend.Stats() != nil, Reason: st.StatsErr, WriteError: st.StatsWriteError}
	if st.StatsWriteErrorAt != nil {
		v.WriteErrorAt = *st.StatsWriteErrorAt
	}
	return v
}

// counter is one live counter.
type counter struct {
	Name  string
	Value int64
}

func pickCounters(st control.Status) []counter {
	all := st.Counters
	out := make([]counter, 0, len(liveCounters)+5)
	for _, k := range liveCounters {
		out = append(out, counter{Name: k, Value: all[k]})
	}
	// The counters of design 0013 D13, where the instance has forwards or
	// an RD Gateway.
	if len(st.Forwards) > 0 {
		out = append(out, counter{Name: stats.ForwardsActive, Value: all[stats.ForwardsActive]})
	}
	if st.RDGateway.State != "" && st.RDGateway.State != control.RDGatewayOff {
		for _, k := range []string{stats.RDGatewaySessionsActive, stats.Key(stats.RDGatewayAuthTotal, "result", "ok"),
			stats.Key(stats.RDGatewayAuthTotal, "result", "failed")} {
			out = append(out, counter{Name: k, Value: all[k]})
		}
		var errs int64
		for _, r := range []string{"pairing", "protocol", "setup_timeout"} {
			errs += all[stats.Key(stats.RDGatewaySessionErrorsTotal, "reason", r)]
		}
		out = append(out, counter{Name: stats.RDGatewaySessionErrorsTotal, Value: errs})
	}
	return out
}

// routeBlock is one route of the overview: its total and its top hosts.
// Bars show bytes, or requests on the block route, which moves none.
type routeBlock struct {
	stats.Total
	Top        []stats.HostRow
	ByRequests bool
	MaxTop     int64
	AllHref    string
}

// overview is the data of GET / (design 0005 D9, 0009 D3.1).
type overview struct {
	Status        control.Status
	Uptime        string
	Window        windowView
	Stats         statsState
	Routes        []routeBlock
	MaxRouteBytes int64
	Interfaces    []stats.Total
	MaxIfBytes    int64
	// Forwards are the totals per forward, after the interfaces (design
	// 0005 D9); nil without forwards in the window or the running
	// configuration.
	Forwards    []fwdTotal
	MaxFwdBytes int64
	Counters    []counter
	// Hero is the route sentence and bar; nil without traffic.
	Hero *routeHero
	// UpRows and IfRows are the compact states, Conf the configuration
	// summary, and Ret the page that Route… returns to.
	UpRows, IfRows []stateRow
	Conf           confSummary
	// RD is the RD Gateway's panel and status lines, nil while it is off
	// (design 0013 D14).
	RD  *rdSummary
	Ret string
}

// fwdTotal is one row of the overview's Forwards table: a forward's
// totals over the window, its target in the running configuration, ""
// for a name that it no longer has, and its link to the domain table.
type fwdTotal struct {
	stats.Total
	Target, Href string
}

// getOverview answers the operator's questions directly: the domains sent
// to each upstream, sent direct, and blocked, with totals per route, per
// interface, and per forward, live counters, upstream and interface states, and the
// configuration and statistics status (design 0005 D9).
func (s *Server) getOverview(w http.ResponseWriter, r *http.Request, _ string, v session) {
	st := s.backend.Status()
	d := overview{Status: st, Stats: s.statsState(st), Counters: pickCounters(st), Ret: trafficRet(r)}
	d.Uptime = s.now().Sub(st.StartedAt).Round(time.Second).String()
	s.fillStates(&d, st)
	win, err := s.window(r, "/", nil)
	d.Window = win
	if err != nil {
		s.render(w, http.StatusBadRequest, "overview", pageData{Title: "Overview", Token: v.csrf, Page: "overview", Message: err.Error(), Data: d, status: &st})
		return
	}
	if sv := s.backend.Stats(); sv != nil {
		ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
		defer cancel()
		if err := s.fillOverview(ctx, sv, &d); err != nil {
			d.Stats.QueryError = err.Error()
			s.log.Warn("admin statistics query", "error", err.Error())
		}
	}
	s.render(w, http.StatusOK, "overview", pageData{Title: "Overview", Token: v.csrf, Page: "overview", Data: d, status: &st})
}

func (s *Server) fillOverview(ctx context.Context, sv *stats.Stats, d *overview) error {
	f := stats.Filter{Window: d.Window.Window}
	routes, err := sv.RouteTotals(ctx, f)
	if err != nil {
		return err
	}
	for _, t := range routes {
		b := routeBlock{Total: t, ByRequests: t.Action == "block"}
		rf := f
		rf.Route = t.Route()
		if b.Top, err = sv.Domains(ctx, rf, topHosts, 0); err != nil {
			return err
		}
		for _, h := range b.Top {
			if b.ByRequests {
				b.MaxTop = max(b.MaxTop, h.Requests)
			} else {
				b.MaxTop = max(b.MaxTop, h.Bytes())
			}
		}
		q := url.Values{"route": {t.Route()}}
		for k, vs := range d.Window.Query {
			q[k] = vs
		}
		b.AllHref = "/domains?" + q.Encode()
		d.MaxRouteBytes = max(d.MaxRouteBytes, t.Bytes())
		d.Routes = append(d.Routes, b)
	}
	d.Hero = newRouteHero(d.Window, routes)
	if d.Interfaces, err = sv.InterfaceTotals(ctx, f); err != nil {
		return err
	}
	// Without interface definitions every row has an empty interface, and
	// the table would repeat the route totals.
	if len(d.Interfaces) == 1 && d.Interfaces[0].Interface == "" && len(d.Status.Interfaces) == 0 {
		d.Interfaces = nil
	}
	for _, t := range d.Interfaces {
		d.MaxIfBytes = max(d.MaxIfBytes, t.Bytes())
	}
	return s.fillForwards(ctx, sv, d)
}

// fillForwards fills the overview's Forwards table (design 0005 D9):
// every forward with rows in the window and every forward of the running
// configuration, the latter with zeros when it has none, by bytes, then
// connections, then name. A name that the configuration no longer has
// keeps its rows, as a renamed rule does.
func (s *Server) fillForwards(ctx context.Context, sv *stats.Stats, d *overview) error {
	totals, err := sv.ForwardTotals(ctx, stats.Filter{Window: d.Window.Window})
	if err != nil {
		return err
	}
	targets := map[string]string{}
	if cfg := s.backend.Config(); cfg != nil {
		for _, f := range cfg.Forwards {
			targets[f.Name] = f.Target
			if !slices.ContainsFunc(totals, func(t stats.Total) bool { return t.Forward == f.Name }) {
				totals = append(totals, stats.Total{Forward: f.Name})
			}
		}
	}
	slices.SortStableFunc(totals, func(a, b stats.Total) int {
		switch {
		case a.Bytes() != b.Bytes():
			return cmp.Compare(b.Bytes(), a.Bytes())
		case a.Requests != b.Requests:
			return cmp.Compare(b.Requests, a.Requests)
		}
		return strings.Compare(a.Forward, b.Forward)
	})
	for _, t := range totals {
		q := url.Values{"forward": {t.Forward}}
		for k, vs := range d.Window.Query {
			q[k] = vs
		}
		d.Forwards = append(d.Forwards, fwdTotal{Total: t, Target: targets[t.Forward], Href: "/domains?" + q.Encode()})
		d.MaxFwdBytes = max(d.MaxFwdBytes, t.Bytes())
	}
	return nil
}

// option is one choice of a filter select.
type option struct {
	Value, Label string
	Selected     bool
}

// domainsPage is the data of GET /domains (design 0005 D9).
type domainsPage struct {
	Window     windowView
	Stats      statsState
	Route      []option
	Source     []option
	Interface  []option
	Rows       []stats.HostRow
	MaxBytes   int64
	First      int // 1-based index of the first row
	Prev, Next string
	// Rule is the rule filter, and AllRules the page without it; Rules
	// are the choices of its select (design 0009 D3.2).
	Rule, AllRules string
	Rules          []option
	// RuleLinks links each rule name of the running configuration, and
	// the decisions without a rule, to the page that configures it.
	RuleLinks map[string]string
	// Forward is the forward filter, and AllForwards the page without
	// it; Forwards are the choices of its select, nil while it does not
	// show (design 0005 D9).
	Forward, AllForwards string
	Forwards             []option
	// Ret is the page that Route… returns to.
	Ret string
}

// getDomains shows the host table filtered by route, rule, source,
// interface, forward, and window, 500 rows a page (design 0005 D9).
func (s *Server) getDomains(w http.ResponseWriter, r *http.Request, _ string, v session) {
	q := r.URL.Query()
	f := stats.Filter{Route: q.Get("route"), Source: q.Get("source"), Interface: q.Get("interface")}
	for _, p := range []*string{&f.Route, &f.Source, &f.Interface} {
		if *p == "" {
			*p = "all"
		}
	}
	keep := url.Values{"route": {f.Route}, "source": {f.Source}, "interface": {f.Interface}}
	st := s.backend.Status()
	d := domainsPage{Stats: s.statsState(st), Ret: trafficRet(r)}
	if rule := q.Get("rule"); rule != "" && rule != "all" {
		f.Rule, d.Rule, d.AllRules = rule, rule, "/domains?"+without(r.URL.Query(), "rule", "offset").Encode()
		keep.Set("rule", rule)
	}
	// A forward has no "all", since a forward may be named all; empty
	// selects every row.
	if fw := q.Get("forward"); fw != "" {
		f.Forward, d.Forward, d.AllForwards = fw, fw, "/domains?"+without(r.URL.Query(), "forward", "offset").Encode()
		keep.Set("forward", fw)
	}
	d.Rules, d.RuleLinks = s.ruleOptions(f.Rule)
	win, err := s.window(r, "/domains", keep)
	d.Route, d.Source, d.Interface = s.filterOptions(f, s.rdRows(r.Context(), win, err))
	d.Forwards = s.forwardOptions(r.Context(), win, err, f.Forward)
	offset := 0
	if o := q.Get("offset"); err == nil && o != "" {
		if offset, err = strconv.Atoi(o); err != nil || offset < 0 || offset%stats.MaxDomainRows != 0 {
			err = fmt.Errorf("offset must be a multiple of %d", stats.MaxDomainRows)
		}
	}
	if err == nil {
		f.Window = win.Window
		err = f.Check()
	}
	d.Window = win
	page := pageData{Title: "Domains", Token: v.csrf, Page: "domains", Data: &d, status: &st}
	if err != nil {
		page.Message = err.Error()
		s.render(w, http.StatusBadRequest, "domains", page)
		return
	}
	if sv := s.backend.Stats(); sv != nil {
		ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
		defer cancel()
		rows, err := sv.Domains(ctx, f, stats.MaxDomainRows+1, offset)
		if err != nil {
			d.Stats.QueryError = err.Error()
			s.log.Warn("admin statistics query", "error", err.Error())
		}
		more := len(rows) > stats.MaxDomainRows
		if more {
			rows = rows[:stats.MaxDomainRows]
		}
		d.Rows, d.First = rows, offset+1
		for _, h := range rows {
			d.MaxBytes = max(d.MaxBytes, h.Bytes())
		}
		pq := url.Values{}
		for k, vs := range keep {
			pq[k] = vs
		}
		for k, vs := range win.Query {
			pq[k] = vs
		}
		if offset > 0 {
			pq.Set("offset", strconv.Itoa(offset-stats.MaxDomainRows))
			d.Prev = "/domains?" + pq.Encode()
		}
		if more {
			pq.Set("offset", strconv.Itoa(offset+stats.MaxDomainRows))
			d.Next = "/domains?" + pq.Encode()
		}
	}
	s.render(w, http.StatusOK, "domains", page)
}

// without returns q without the keys drop.
func without(q url.Values, drop ...string) url.Values {
	out := url.Values{}
	for k, vs := range q {
		if !slices.Contains(drop, k) {
			out[k] = vs
		}
	}
	return out
}

// forwardOptions lists the choices of the domains page's forward filter
// (design 0005 D9): "all traffic", the running configuration's forwards
// in file order, the names that only the window's rows have, by name,
// and a chosen name that neither has, as the rule select keeps a renamed
// rule. It returns nil, so that the select does not show, when none of
// them has a name.
func (s *Server) forwardOptions(ctx context.Context, win windowView, werr error, chosen string) []option {
	var names []string
	if cfg := s.backend.Config(); cfg != nil {
		for _, f := range cfg.Forwards {
			names = append(names, f.Name)
		}
	}
	if sv := s.backend.Stats(); sv != nil && werr == nil {
		ctx, cancel := context.WithTimeout(ctx, queryTimeout)
		totals, err := sv.ForwardTotals(ctx, stats.Filter{Window: win.Window})
		cancel()
		if err != nil {
			s.log.Warn("admin statistics query", "error", err.Error())
		}
		var only []string
		for _, t := range totals {
			if !slices.Contains(names, t.Forward) {
				only = append(only, t.Forward)
			}
		}
		slices.Sort(only)
		names = append(names, only...)
	}
	if chosen != "" && !slices.Contains(names, chosen) {
		names = append(names, chosen)
	}
	if len(names) == 0 {
		return nil
	}
	opts := []option{{Value: "", Label: "all traffic", Selected: chosen == ""}}
	for _, n := range names {
		opts = append(opts, option{Value: n, Label: n, Selected: n == chosen})
	}
	return opts
}

// rdRows reports whether the domains page offers the route rd-gateway:
// while the running configuration has [rd_gateway], or when the window
// has rows of that route (design 0013 D14, OI-0006 BD-R4).
func (s *Server) rdRows(ctx context.Context, win windowView, werr error) bool {
	if cfg := s.backend.Config(); cfg != nil && cfg.RDGateway != nil {
		return true
	}
	sv := s.backend.Stats()
	if sv == nil || werr != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	totals, err := sv.RouteTotals(ctx, stats.Filter{Window: win.Window, Route: "rd-gateway"})
	return err == nil && len(totals) > 0
}

// filterOptions lists the choices of the domain filters: the routes and
// interfaces of the running configuration, rd-gateway when rd says so,
// and a chosen value that it no longer names, such as an upstream that a
// reload removed.
func (s *Server) filterOptions(f stats.Filter, rd bool) (routes, sources, ifaces []option) {
	rv := []string{"all", "direct", "upstream"}
	iv := []string{"all", "none", "other"}
	if cfg := s.backend.Config(); cfg != nil {
		for _, u := range cfg.Upstreams {
			rv = append(rv, "upstream:"+u.Name)
		}
		for _, i := range cfg.Interfaces {
			iv = append(iv, i.Name)
		}
	}
	if rd {
		rv = append(rv, "rd-gateway")
	}
	rv = append(rv, "block")
	if !slices.Contains(rv, f.Route) {
		rv = append(rv, f.Route)
	}
	if !slices.Contains(iv, f.Interface) {
		iv = append(iv, f.Interface)
	}
	opts := func(values []string, chosen string, labels map[string]string) []option {
		out := make([]option, len(values))
		for i, v := range values {
			l := labels[v]
			if l == "" {
				l = v
			}
			out[i] = option{Value: v, Label: l, Selected: v == chosen}
		}
		return out
	}
	return opts(rv, f.Route, map[string]string{"all": "all routes", "upstream": "all upstreams"}),
		opts([]string{"all", "local", "remote"}, f.Source, map[string]string{"all": "all sources"}),
		opts(iv, f.Interface, map[string]string{"all": "all interfaces", "none": "no interface"})
}

// ruleOptions lists the choices of the domains page's rule filter: every
// rule of the running configuration, the decisions that no rule made,
// and a chosen value that the configuration no longer names, such as a
// renamed rule (design 0009 D3.2). links maps each of them but the last
// to the page that configures it.
func (s *Server) ruleOptions(chosen string) (opts []option, links map[string]string) {
	if chosen == "" {
		chosen = "all"
	}
	links = map[string]string{policy.RuleDefault: "/proxy", policy.RuleRemoteDefault: "/remote",
		policy.RuleRemoteDirect: "/remote", policy.RulePort: "/remote"}
	opts = []option{{Value: "all", Label: "all rules"}}
	if cfg := s.backend.Config(); cfg != nil {
		for _, r := range cfg.Rules {
			opts = append(opts, option{Value: r.Name, Label: r.Name})
			links[r.Name] = "/rules/" + r.Name
		}
	}
	for _, p := range []struct{ v, l string }{
		{policy.RuleDefault, "default: no rule matched"},
		{policy.RuleRemoteDefault, "remote-default: no rule matched a remote client"},
		{policy.RuleRemoteDirect, "remote-direct: direct refused to a remote client"},
		{policy.RulePort, "port: a port that remote clients may not use"},
	} {
		opts = append(opts, option{Value: p.v, Label: p.l})
	}
	if !slices.ContainsFunc(opts, func(o option) bool { return o.Value == chosen }) {
		opts = append(opts, option{Value: chosen, Label: chosen})
	}
	for i := range opts {
		opts[i].Selected = opts[i].Value == chosen
	}
	return opts, links
}

// livePage is the data of GET /live.
type livePage struct {
	Status   control.Status
	Counters []counter
	// Gateway says that the RD Gateway is on, so that the page explains
	// the two tunnels of a gateway session (design 0013 D14).
	Gateway bool
	// Ret is the page that Route… returns to.
	Ret string
}

// getLive lists the active tunnels and reloads every 5 s (design 0005 D9).
func (s *Server) getLive(w http.ResponseWriter, r *http.Request, _ string, v session) {
	st := s.backend.Status()
	s.render(w, http.StatusOK, "live", pageData{Title: "Live", Token: v.csrf, Page: "live", Refresh: liveRefresh,
		Data: livePage{Status: st, Counters: pickCounters(st), Gateway: st.RDGateway.State != "" && st.RDGateway.State != control.RDGatewayOff,
			Ret: trafficRet(r)}, status: &st})
}
