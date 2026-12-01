package admin

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"github.com/neutrospec/cuttle/internal/config"
	"github.com/neutrospec/cuttle/internal/control"
	"github.com/neutrospec/cuttle/internal/policy"
	"github.com/neutrospec/cuttle/internal/stats"
)

// The Forwards page of design 0013 D14: each [[forward]] with its
// listener's state, the route that the rules give its target for the
// listener's class, its open connections, and its target host's last 24
// hours; the editor, a dialog over the list with the script and a page
// without it, with the route that the draft gets as its live check and
// the advice of D15 under Target; and Delete… through the review.

// Ops of the Forwards page.
const (
	opForwardSave   = "forward.save"
	opForwardDelete = "forward.delete"
)

// forwardFormFields are the fields of the forward editor, one per key of
// [[forward]] (design 0013 D12).
var forwardFormFields = []formField{
	{Name: "name", Key: "name", Label: "Name", Kind: fieldText},
	{Name: "listen", Key: "listen", Label: "Listen", Kind: fieldText},
	{Name: "dest", Key: "target", Label: "Target", Kind: fieldText},
	{Name: "note", Key: "note", Label: "Note", Kind: fieldText},
}

// fwdAdvice is D15's advice on forwards, which the editor, the review of
// a new forward or a changed target, and the list repeat.
const fwdAdvice = "Any web page on a client machine can send to this port. Forward only to a service that uses TLS for its own name or authenticates its clients, such as an RD Gateway."

func forwardValues(f config.DocForward) map[string]string {
	return map[string]string{"name": f.Name, "listen": f.Listen, "dest": f.Target, "note": f.Note.V}
}

func renderForwardForm(d *config.Doc, target string) (map[string]string, bool) {
	f, i := d.Forward(target)
	if i < 0 {
		return nil, false
	}
	return forwardValues(f), true
}

// editForwardForm applies the forward form to f, the forward as the file
// has it (design 0009 D4).
func editForwardForm(f config.DocForward, fm *form) config.DocForward {
	f.Name = strings.TrimSpace(fm.Required("name", f.Name))
	f.Listen = strings.TrimSpace(fm.Required("listen", f.Listen))
	f.Target = strings.TrimSpace(fm.Required("dest", f.Target))
	f.Note = fm.Text("note", f.Note)
	return f
}

// addForwardOps registers the ops of the Forwards page.
func (s *Server) addForwardOps() {
	s.addOp(&formOp{
		Name: opForwardSave, Kind: config.KindForward, Page: "forward", Nav: "forwards", PageTitle: "Forward",
		Block:  "forward-issues",
		Fields: forwardFormFields,
		Render: renderForwardForm,
		Edit: func(d *config.Doc, f *form) error {
			if f.New {
				d.AddForward(editForwardForm(config.DocForward{}, f))
				f.entity = len(d.Forwards)
				return nil
			}
			cur, i := d.Forward(f.Target)
			if i < 0 {
				return fmt.Errorf("forward %q %w", f.Target, config.ErrNotFound)
			}
			f.entity = i + 1
			return d.ReplaceForward(f.Target, editForwardForm(cur, f))
		},
		Title: func(f *form) []seg {
			if !f.New {
				return []seg{{Text: "change forward "}, {Text: f.Target, Code: true}}
			}
			if n := strings.TrimSpace(f.Value("name")); n != "" {
				return []seg{{Text: "add forward "}, {Text: n, Code: true}}
			}
			return plain("add a forward")
		},
		Hint: func(f *form) config.Hint {
			if f.New {
				return config.Hint{}
			}
			return config.Hint{Kind: config.KindForward, From: f.Target, To: strings.TrimSpace(f.Value("name"))}
		},
		Entity: func(f *form) string { return strings.TrimSpace(f.Value("name")) },
		View:   func(d *config.Doc, f *form) any { return s.forwardEditView(d, f, s.draftConfig(d, f)) },
		Notices: func(d *draft) []reviewNotice {
			// The review of a new forward, or of a changed target, repeats
			// the advice of design 0013 D15 (D14).
			if f := d.form; f.New || f.touched("dest") {
				return []reviewNotice{{Kind: "info", Text: plain(fwdAdvice)}}
			}
			return nil
		},
	})
	s.addOp(&formOp{
		Name: opForwardDelete, Kind: config.KindForward, Page: "forward", Nav: "forwards", PageTitle: "Forward", Delete: true,
		Block:  "forward-issues",
		Fields: forwardFormFields,
		Render: renderForwardForm,
		Edit: func(d *config.Doc, f *form) error {
			if f.intent != intentReview {
				return errReviewOnly
			}
			return d.DeleteForward(f.Target)
		},
		Title: func(f *form) []seg { return []seg{{Text: "delete forward "}, {Text: f.Target, Code: true}} },
		View:  func(d *config.Doc, f *form) any { return s.forwardEditView(d, f, nil) },
		Notices: func(d *draft) []reviewNotice {
			text := "Open connections continue. Until the next start its listener stays open and closes each new connection."
			if fw, i := d.file.Doc.Forward(d.form.Target); i >= 0 {
				if st, ok := forwardStatus(s.backend.Status(), fw.Listen); ok && st.Active > 0 {
					verb := " are"
					if st.Active == 1 {
						verb = " is"
					}
					text = "Open connections continue; " + formatNum(st.Active) + verb + " open now. Until the next start its listener stays open and closes each new connection."
				}
			}
			return []reviewNotice{{Kind: "info", Text: plain(text)}}
		},
	})
}

// listenKey normalizes a listener address as status reports it, so that
// a file's "127.0.0.1:443" and the status's form compare equal; a value
// that does not parse is returned as written.
func listenKey(listen string) string {
	if ap, err := netip.ParseAddrPort(strings.TrimSpace(listen)); err == nil {
		return ap.String()
	}
	return strings.TrimSpace(listen)
}

// forwardStatus returns the status's forward listener at listen.
func forwardStatus(st control.Status, listen string) (control.Forward, bool) {
	key := listenKey(listen)
	for _, f := range st.Forwards {
		if listenKey(f.Listen) == key {
			return f, true
		}
	}
	return control.Forward{}, false
}

// listenClass returns the source class of a listener's clients: local for
// a loopback address, remote otherwise (design 0013 D2).
func listenClass(listen string) policy.SourceClass {
	if ap, err := netip.ParseAddrPort(strings.TrimSpace(listen)); err == nil && ap.Addr().Unmap().IsLoopback() {
		return policy.SourceLocal
	}
	return policy.SourceRemote
}

// fwdRoute is the route that the rules give a forward's target for its
// listener's class, as Test a URL and cuttle explain --forward compute
// it (design 0013 D13, D14).
type fwdRoute struct {
	Route routeView
	// Rule names what decided: a rule, with its position and page, or a
	// decision without a rule, such as remote-default.
	Rule     string
	RuleHref string
	Pos      int
	// Class is the listener's client class, local or remote.
	Class string
	// Blocked says that every connection is closed.
	Blocked bool
	// When qualifies a decision that depends on an address the page did
	// not look up.
	When string
}

// forwardRoute explains a forward of cfg; ok is false when cfg has no
// such forward or its target does not parse.
func forwardRoute(cfg *config.Config, name string) (*fwdRoute, bool) {
	if cfg == nil {
		return nil, false
	}
	f, ok := cfg.Forward(name)
	if !ok {
		return nil, false
	}
	e, err := config.ExplainForward(cfg, f, f.Class(), nil)
	if err != nil {
		return nil, false
	}
	r := &fwdRoute{Route: routeOf(e.Route().String()), Rule: e.Rule, Class: f.Class().String(), Blocked: e.Action == policy.ActionBlock}
	switch e.Rule {
	case policy.RuleDefault, policy.RuleRemoteDefault, policy.RuleRemoteDirect, policy.RulePort:
	default:
		r.Pos, r.RuleHref = e.RuleIndex, "/rules/"+url.PathEscape(e.Rule)
	}
	if e.NoMatch {
		r.When = "when no address is in a resolved_cidrs prefix"
	}
	return r, true
}

// forwardsView is the data of the Forwards page.
type forwardsView struct {
	ReadOnly bool
	Rows     []forwardRow
	// Count is the number of forwards in the file and Open the open
	// connections of every listener.
	Count int
	Open  int64
	// Traffic is false without statistics; TrafficLine says so.
	Traffic     bool
	TrafficLine string
}

// forwardRow is one forward, or a listener whose entry a reload removed.
type forwardRow struct {
	Name, Note, Listen, Target string
	// Removed marks a listener of the running instance whose entry is no
	// longer in the file; Running says that it still serves that entry
	// because no reload has removed it yet.
	Removed, Running bool
	// Pending marks an entry that has no listener yet: it starts
	// listening at the next start (design 0013 D12).
	Pending bool
	// State is the listener's state, bound or retrying, with Since and
	// Error.
	State, Since, Error string
	// Remote says that the listener is not a loopback address, so that
	// its clients are the remote clients that proxy.remote.sources
	// allows.
	Remote bool
	Route  *fwdRoute
	// Active, Up, and Down are the open connections and their bytes.
	Active, Up, Down int64
	// TargetReq and TargetBytes are the target host's last 24 hours.
	TargetReq, TargetBytes int64
	Warnings               []string
	TestHref               string
	Delete                 *form
}

func (s *Server) forwardsView(ctx context.Context, st confState) *forwardsView {
	status := s.backend.Status()
	v := &forwardsView{ReadOnly: st.readOnly, Count: len(st.doc.Forwards)}
	warn := st.warnings(config.KindForward)
	delOp := s.ops[opForwardDelete]
	seen := map[string]bool{}
	var hosts []string
	for _, f := range st.doc.Forwards {
		row := forwardRow{Name: f.Name, Note: f.Note.V, Listen: f.Listen, Target: f.Target, Warnings: warn[f.Name],
			Remote: listenClass(f.Listen) == policy.SourceRemote}
		row.Route, _ = forwardRoute(st.cfg, f.Name)
		if fs, ok := forwardStatus(status, f.Listen); ok {
			seen[listenKey(fs.Listen)] = true
			s.fillForwardState(&row, fs, status)
		} else {
			row.Pending = true
		}
		if row.Route != nil {
			row.TestHref = "/rules?" + url.Values{"test": {f.Target}, "source": {row.Route.Class}, "forward": {f.Name}}.Encode()
		}
		if !st.readOnly {
			row.Delete = newFormFrom(delOp, forwardValues(f), f.Name, st.file.Digest, "/forwards")
		}
		if h := targetHost(f.Target); h != "" {
			hosts = append(hosts, h)
		}
		v.Rows = append(v.Rows, row)
	}
	running := map[string]bool{}
	if cfg := s.backend.Config(); cfg != nil {
		for _, f := range cfg.Forwards {
			running[f.Listen.String()] = true
		}
	}
	for _, fs := range status.Forwards {
		if seen[listenKey(fs.Listen)] {
			continue
		}
		row := forwardRow{Name: fs.Name, Listen: fs.Listen, Target: fs.Target, Removed: true,
			Running: fs.State != "removed" && running[listenKey(fs.Listen)], Remote: listenClass(fs.Listen) == policy.SourceRemote}
		s.fillForwardState(&row, fs, status)
		v.Rows = append(v.Rows, row)
	}
	for _, r := range v.Rows {
		v.Open += r.Active
	}
	v.Traffic, v.TrafficLine = false, "Statistics unavailable"
	if sv := s.backend.Stats(); sv != nil {
		if w, err := stats.PresetWindow("24h", s.now()); err == nil {
			qctx, cancel := context.WithTimeout(ctx, queryTimeout)
			totals, err := sv.HostTotals(qctx, stats.Filter{Window: w}, hosts)
			cancel()
			if err != nil {
				s.log.Warn("admin statistics query", "error", err.Error())
				v.TrafficLine = "Statistics unavailable: the query failed"
			} else {
				v.Traffic = true
				for i := range v.Rows {
					if t, ok := totals[targetHost(v.Rows[i].Target)]; ok && !v.Rows[i].Removed {
						v.Rows[i].TargetReq, v.Rows[i].TargetBytes = t.Requests, t.Bytes()
					}
				}
			}
		}
	}
	return v
}

// fillForwardState fills a row's listener state and open connections
// from the status: its state, and the tunnels of kind forward of the name
// that the running instance gives the listener.
func (s *Server) fillForwardState(row *forwardRow, fs control.Forward, status control.Status) {
	row.State, row.Error, row.Active = fs.State, fs.Error, fs.Active
	if !fs.Since.IsZero() {
		row.Since = strings.TrimPrefix(strings.TrimPrefix(s.when(fs.Since, s.now()), "at "), "on ")
	}
	for _, t := range status.Tunnels {
		if t.Kind == "forward" && t.Forward == fs.Name {
			row.Up += t.Up
			row.Down += t.Down
		}
	}
}

// targetHost returns the host of a host:port target as the statistics
// key it: the normalized name or address, without brackets.
func targetHost(target string) string {
	t, _, err := config.ParseTarget(target)
	if err != nil {
		return ""
	}
	return t.Host
}

// getForwards serves the Forwards page.
func (s *Server) getForwards(w http.ResponseWriter, r *http.Request, _ string, v session) {
	st := s.confState()
	s.render(w, http.StatusOK, "forwards", pageData{Title: "Forwards", Token: v.csrf, Page: "forwards",
		Data: &formPage{View: s.forwardsView(r.Context(), st)}})
}

// forwardEditView is the data of the forward editor.
type forwardEditView struct {
	ReadOnly bool
	New      bool
	Missing  string
	// Fragment renders the editor as the content of the list's dialog.
	Fragment bool
	// RouteNow is the route that the draft gets now, the editor's live
	// check (design 0013 D14); nil while the draft has errors or is
	// incomplete.
	RouteNow *fwdRoute
	Advice   string
	Delete   *form
}

// forwardEditView returns the editor's data for a render of f; cfg is
// the configuration of the draft when it validates, or nil, which takes
// the file's configuration for an unchanged form of an existing forward.
func (s *Server) forwardEditView(_ *config.Doc, f *form, cfg *config.Config) *forwardEditView {
	st := s.confState()
	v := &forwardEditView{ReadOnly: st.readOnly, New: f.New, Advice: fwdAdvice}
	name := strings.TrimSpace(f.Value("name"))
	switch {
	case cfg != nil:
		v.RouteNow, _ = forwardRoute(cfg, name)
	case !f.New && !f.Dirty():
		v.RouteNow, _ = forwardRoute(st.cfg, f.Target)
	}
	if !f.New && !st.readOnly {
		if fw, i := st.doc.Forward(f.Target); i >= 0 {
			v.Delete = newFormFrom(s.ops[opForwardDelete], forwardValues(fw), fw.Name, st.file.Digest, "/forwards")
		}
	}
	return v
}

// getForward serves the forward editor, /forwards/new or
// /forwards/{name}: a page, or for a script request the editor block that
// the list's dialog shows.
func (s *Server) getForward(w http.ResponseWriter, r *http.Request, _ string, v session) {
	name := r.PathValue("name")
	op := s.ops[opForwardSave]
	st := s.confState()
	var fm *form
	missing := ""
	switch {
	case name == config.NewPageName:
		fm = newFormFrom(op, map[string]string{}, "", st.file.Digest, "/forwards")
	case !config.ValidName(config.KindForward, name):
		missing = name
	default:
		vals, ok := op.Render(st.doc, name)
		if !ok {
			missing = name
			break
		}
		fm = newFormFrom(op, vals, name, st.file.Digest, "/forwards")
	}
	if missing != "" {
		s.render(w, http.StatusNotFound, "forward", pageData{Title: "Forward not found", Token: v.csrf, Page: "forwards",
			Data: &formPage{View: &forwardEditView{Missing: missing}}})
		return
	}
	view := s.forwardEditView(st.doc, fm, nil)
	title := "Add forward"
	if !fm.New {
		title = "Forward " + name
	}
	page := pageData{Title: title, Token: v.csrf, Page: "forwards", Data: &formPage{Form: fm, View: view}}
	if wantsFragment(r) {
		view.Fragment = true
		s.renderFragment(w, http.StatusOK, "forward", "forward-editor", page)
		return
	}
	s.render(w, http.StatusOK, "forward", page)
}

// draftConfig returns the configuration that d encodes for a posted form
// without form errors, so that the editor shows the route that the draft
// gets; nil for a GET or when d does not validate.
func (s *Server) draftConfig(d *config.Doc, f *form) *config.Config {
	if f.intent == "" || f.parseErrs > 0 || d == nil {
		return nil
	}
	cfg, _ := config.ParseFor(d.Encode(), s.backend.ConfigPath(), s.platform)
	return cfg
}
