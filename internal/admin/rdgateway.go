package admin

import (
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/x509"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/neutrospec/cuttle/internal/config"
	"github.com/neutrospec/cuttle/internal/control"
	"github.com/neutrospec/cuttle/internal/policy"
	"github.com/neutrospec/cuttle/internal/rdgw"
	"github.com/neutrospec/cuttle/internal/stats"
)

// The RD Gateway page of design 0013 D14: the status with what reaches
// the gateway and its counters; the open sessions, grouped from the
// status's tunnels; the certificate with its fingerprint, validity,
// warnings, download, and renewal; the client setup for Windows App on
// macOS and mstsc on Windows; and the settings of [rd_gateway], or, while
// it is off, what turning it on does. It never shows a user, domain,
// workstation, or machine name, which the status does not hold (D15).

// opRDGatewaySave is the op of the settings form.
const opRDGatewaySave = "rdgateway.save"

// certFileName is the name the download is saved as, the name the trust
// commands use (design 0013 D7).
const certFileName = "cuttle-rd-gateway.crt"

// rdFormFields are the fields of the settings: whether the table is
// present, which no key holds, and one field per key of [rd_gateway],
// with the target ports as the three choices of design 0009 D3.7.
var rdFormFields = []formField{
	{Name: "on", Key: "", Label: "Turn on the RD Gateway", Kind: fieldCheck},
	{Name: "names", Key: "rd_gateway.names", Label: "Names", Kind: fieldList},
	{Name: "listen", Key: "rd_gateway.listen", Label: "Listener", Kind: fieldText},
	{Name: "ports", Key: "rd_gateway.ports", Label: "Target ports for remote sessions", Kind: fieldChoice,
		Options: []choiceOption{{Value: portsDefault}, {Value: portsThese, Fields: []string{"ports_list"}}, {Value: portsNone}}},
	{Name: "ports_list", Key: "rd_gateway.ports", Label: "Ports", Kind: fieldPorts, Under: "ports"},
	{Name: "keepalive", Key: "rd_gateway.keepalive", Label: "Keepalive", Kind: fieldText},
}

// msgRDPortsEmpty is the form error of "These ports" without a port.
const msgRDPortsEmpty = "List at least one port, or choose No ports"

func init() {
	for k, v := range map[string]fieldInfo{
		"rdgateway.save/names": {Hint: "The DNS names clients type as their gateway. A hosts entry on each client maps the name to this machine or to the edge that forwards to it.",
			Placeholder: "rdg.internal.example", Mono: true},
		"rdgateway.save/listen":     {Hint: "An IP:port of its own, for clients that reach this Mac directly.", Placeholder: "None: reached through rules only", Restart: true, Mono: true},
		"rdgateway.save/ports_list": {Hint: "Target ports, one per line.", Mono: true},
		"rdgateway.save/keepalive":  {Hint: "Sent on an idle session so that every hop keeps its connections open. Keep each hop's proxy.idle_timeout longer. 0s turns it off.", Placeholder: "1m, the default", Mono: true},
	} {
		fieldInfos[k] = v
	}
}

func renderRDGateway(d *config.Doc, _ string) (map[string]string, bool) {
	g := d.RDGateway
	on := "false"
	if g.Set {
		on = "true"
	}
	return map[string]string{"on": on, "names": lines(g.V.Names.V), "listen": g.V.Listen.V, "ports": portsChoice(g.V.Ports),
		"ports_list": optIntsText(g.V.Ports), "keepalive": g.V.Keepalive.V}, true
}

// editRDGateway applies the settings form (design 0009 D4): turning the
// RD Gateway off removes the table, turning it on writes the table with
// the fields as they are, and otherwise each changed field sets its key.
// "Default (3389)" removes ports and "No ports" writes ports = [] (D14).
func editRDGateway(d *config.Doc, f *form) error {
	if !f.Checked("on") {
		if f.touched("on") {
			d.RDGateway = config.Opt[config.DocRDGateway]{}
		}
		return nil
	}
	g := d.RDGateway.V
	g.Names = f.List("names", g.Names)
	if f.touched("listen") {
		g.Listen = config.Opt[string]{}
		if v := strings.TrimSpace(f.Value("listen")); v != "" {
			g.Listen = config.Some(v)
		}
	}
	if opt, changed := f.Choice("ports"); changed {
		switch opt {
		case portsDefault:
			g.Ports = config.Opt[[]int64]{}
		case portsNone:
			g.Ports = config.Some([]int64{})
		case portsThese:
			before := f.parseErrs
			g.Ports = f.PortsValue("ports_list")
			if !g.Ports.Set && f.parseErrs == before {
				f.Error("ports", 0, msgRDPortsEmpty)
			}
		}
	}
	g.Keepalive = trimOpt(f.Text("keepalive", g.Keepalive))
	d.RDGateway = config.Some(g)
	return nil
}

// addRDGatewayPages registers the Forwards and RD Gateway pages of design
// 0013 D14, their ops, and their routes.
func (s *Server) addRDGatewayPages(handle func(string, http.HandlerFunc)) {
	for _, name := range []string{"forwards", "forward", "rdgateway", "renew"} {
		s.pages[name] = template.Must(template.Must(s.base.Clone()).ParseFS(assets, "templates/"+name+".html"))
	}
	s.addForwardOps()
	s.addOp(&formOp{
		Name: opRDGatewaySave, Page: "rdgateway", Nav: "rd-gateway", PageTitle: "RD Gateway", Fields: rdFormFields,
		Render: renderRDGateway, Edit: editRDGateway,
		Title: func(*form) []seg { return plain("change the RD Gateway") },
		View:  func(d *config.Doc, f *form) any { return s.rdView(d, f, false) },
		Notices: func(d *draft) []reviewNotice {
			var n []reviewNotice
			old, cur := d.file.Doc.RDGateway, d.doc.RDGateway
			switch {
			case !old.Set && cur.Set:
				n = append(n, reviewNotice{Kind: "info", Text: plain("cuttle creates the certificate for these names when it reloads; download it from this page afterwards.")})
			case old.Set && cur.Set && !slices.Equal(old.V.Names.V, cur.V.Names.V):
				n = append(n, reviewNotice{Kind: "warn", Text: plain("The certificate keeps its names until you renew it; clients that use a new name refuse the gateway until then. Renewing means installing the new certificate on every client.")})
			}
			return n
		},
	})
	handle("GET /forwards", s.authed(0, s.getForwards))
	handle("GET /forwards/{name}", s.authed(0, s.getForward))
	handle("GET /rd-gateway", s.authed(0, s.getRDGateway))
	handle("GET /rd-gateway/certificate.pem", s.authed(0, s.getCertificate))
	handle("GET /rd-gateway/renew", s.authed(0, s.getRenew))
	handle("POST /rd-gateway/renew", s.authed(maxFormBytes, s.postRenew))
}

// rdView is the data of the RD Gateway page.
type rdView struct {
	ReadOnly bool
	// On says that the file has [rd_gateway]; Show, that the settings
	// form shows while it is off, as "Turn on the RD Gateway" asks.
	On, Show bool
	// State is the running RD Gateway's state, serving, unavailable, or
	// off, with Error.
	State, Error string
	// Unreachable is the D12 warning: no listener and no rule hands
	// tunnels to it; NewRuleHref adds a rule for FirstName.
	Unreachable bool
	FirstName   string
	NewRuleHref string
	Reach       []rdReach
	Listener    rdListener
	// Ports and Keepalive are the channel ports and the keepalive in
	// force, in words.
	Ports, Keepalive string
	Sources          []string
	// The D13 counters.
	SessionsOpen, AuthOK, AuthFailed, SessionErrors int64
	Sessions                                        []rdSession
	Cert                                            *rdCert
	// Renewed shows the notice after a renewal.
	Renewed bool
	// Differs says that the file differs from the running configuration,
	// so that a renewal's reload applies that change too.
	Differs bool
	// Windows lists the Windows install command first and opens the
	// client setup on mstsc (design 0013 D14).
	Windows bool
	// HostsEdge and HostsAddr give the hosts entry of the client setup:
	// through an edge's forward, or this instance's own listener.
	HostsEdge bool
	HostsAddr string
	RDPLines  string
	// Renew is the renewal's confirmation for the page's dialog.
	Renew *renewView
}

// rdReach is one way that tunnels reach the RD Gateway: a rule with the
// action, or the listener.
type rdReach struct {
	// Listener is the listener's address, for the listener's line.
	Listener   string
	Rule, Href string
	Pos        int
	Patterns   []string
	Ports      string
}

// rdListener is the listener in words: none, bound, retrying, or a
// Restart badge while it differs from the running one.
type rdListener struct {
	Address, State, Text string
	Pending              bool
}

// rdSession is one open gateway session, grouped from the status's
// tunnels by their session: the channel's target, route, rule, and
// bytes, or none yet (design 0013 D14).
type rdSession struct {
	ID, Source     string
	Target         string
	Route          routeView
	Rule, RuleHref string
	Age            string
	Up, Down       int64
}

// rdCert is the certificate in use.
type rdCert struct {
	Names, Uncovered    []string
	NotBefore, NotAfter string
	Days                int
	Expired, Soon       bool
	// FP holds the SHA-256 fingerprint in four lines of eight byte
	// pairs, and FPCopy the whole one for Copy.
	FP     []string
	FPCopy string
	// Mismatch says that the file on disk holds another certificate than
	// the one in use, so that the download differs.
	Mismatch bool
	// KeyText describes the key, such as "RSA 2048", from the file when it
	// holds the certificate in use; "" otherwise.
	KeyText string
}

// renewArgs is the argument of the renew-confirm block: the session's
// CSRF token, the confirmation's data, and whether it is a page.
type renewArgs struct {
	Token string
	R     *renewView
	Page  bool
}

// rdInstall is a trust command of design 0013 D7.
type rdInstall struct{ OS, Who, Command string }

// InstallCommands returns the trust commands in the platform's order.
func (v *rdView) InstallCommands() []rdInstall {
	win := rdInstall{OS: "Windows", Who: "as the user who runs mstsc; Windows asks to confirm", Command: "certutil -user -addstore Root " + certFileName}
	mac := rdInstall{OS: "macOS", Who: "as the user who runs Windows App; macOS asks to confirm",
		Command: "security add-trusted-cert -r trustRoot -p ssl -k ~/Library/Keychains/login.keychain-db " + certFileName}
	if v.Windows {
		return []rdInstall{win, mac}
	}
	return []rdInstall{mac, win}
}

// rdView fills the page's data from d, the model the settings show, and
// f, the settings form.
func (s *Server) rdView(d *config.Doc, f *form, readOnly bool) *rdView {
	st := s.backend.Status()
	g := st.RDGateway
	v := &rdView{ReadOnly: readOnly, On: d.RDGateway.Set, State: g.State, Error: g.Error, Windows: s.platform.GOOS == "windows"}
	if v.State == "" {
		v.State = control.RDGatewayOff
	}
	if f != nil {
		// A posted form shows the settings as posted, also while the
		// table is off.
		v.Show = f.Checked("on") || f.intent != ""
	}
	v.SessionsOpen = st.Counters[stats.RDGatewaySessionsActive]
	v.AuthOK = st.Counters[stats.Key(stats.RDGatewayAuthTotal, "result", "ok")]
	v.AuthFailed = st.Counters[stats.Key(stats.RDGatewayAuthTotal, "result", "failed")]
	for _, r := range []string{"pairing", "protocol", "setup_timeout"} {
		v.SessionErrors += st.Counters[stats.Key(stats.RDGatewaySessionErrorsTotal, "reason", r)]
	}
	if running := s.backend.Config(); running != nil && s.readFile().Digest != running.SHA256 {
		v.Differs = true
	}
	if !v.On {
		return v
	}
	rd := d.RDGateway.V
	if len(rd.Names.V) > 0 {
		v.FirstName = rd.Names.V[0]
		v.NewRuleHref = "/rules/new?" + url.Values{"action": {"rd-gateway"}}.Encode()
	}
	for i, r := range d.Rules {
		if r.Action != "rd-gateway" {
			continue
		}
		rr := rdReach{Rule: r.Name, Href: "/rules/" + url.PathEscape(r.Name), Pos: i + 1}
		rr.Patterns = append(append(append(rr.Patterns, r.Hosts.V...), r.Domains.V...), r.CIDRs.V...)
		if r.Ports.Set {
			rr.Ports = optIntsText(r.Ports)
			rr.Ports = strings.ReplaceAll(rr.Ports, "\n", ", ")
		}
		v.Reach = append(v.Reach, rr)
	}
	// The listener: the file's, against the one the instance started
	// with.
	want := strings.TrimSpace(rd.Listen.V)
	have := ""
	if g.Listener.State != "" && g.Listener.State != "none" {
		have = g.Listener.Address
	}
	switch {
	case want == "" && have == "":
		v.Listener = rdListener{Text: "Reached only through rules with the RD Gateway action."}
	case listenKey(want) != listenKey(have):
		v.Listener = rdListener{Address: want, Pending: true, Text: "Starts at the next start."}
		if want == "" {
			v.Listener.Address = have
			v.Listener.Text = "Removed from the file; it closes at the next start."
		}
	case g.Listener.State == "retrying":
		v.Listener = rdListener{Address: have, State: "retrying", Text: "Retrying every 30 s"}
		if g.Listener.Error != "" {
			v.Listener.Text += ": " + g.Listener.Error
		}
	default:
		v.Listener = rdListener{Address: have, State: "bound", Text: "Bound"}
		if !g.Listener.Since.IsZero() {
			v.Listener.Text = "Bound since " + strings.TrimPrefix(strings.TrimPrefix(s.when(g.Listener.Since, s.now()), "at "), "on ")
		}
	}
	v.Unreachable = len(v.Reach) == 0 && want == ""
	if v.Listener.Address != "" && !v.Listener.Pending {
		v.Reach = append(v.Reach, rdReach{Listener: v.Listener.Address})
	}
	switch {
	case !rd.Ports.Set:
		v.Ports = "3389"
	case len(rd.Ports.V) == 0:
		v.Ports = "none"
	default:
		v.Ports = strings.ReplaceAll(optIntsText(rd.Ports), "\n", ", ")
	}
	v.Keepalive = "1m"
	if k := strings.TrimSpace(rd.Keepalive.V); k != "" {
		v.Keepalive = k
	}
	v.Sources = d.Remote.Sources.V
	v.Sessions = s.rdSessions(st)
	v.Cert = s.rdCert(st)
	v.HostsEdge = want == ""
	if !v.HostsEdge {
		if host, err := listenHost(want); err == nil {
			v.HostsAddr = host
		}
	}
	v.Renew = s.renewView()
	v.RDPLines = "gatewayhostname:s:" + v.FirstName + "\ngatewayusagemethod:i:1\ngatewaycredentialssource:i:0\ngatewayprofileusagemethod:i:1\npromptcredentialonce:i:1"
	return v
}

// listenHost returns the address of an IP:port, without the port and the
// brackets of an IPv6 address.
func listenHost(listen string) (string, error) {
	i := strings.LastIndexByte(listen, ':')
	if i < 0 {
		return "", errors.New("no port")
	}
	return strings.Trim(listen[:i], "[]"), nil
}

// rdSessions groups the status's tunnels by gateway session: each
// session's channel, or "No channel yet" while it has only its
// handed-over tunnels, with the session's class and age. The status
// holds no client address for a tunnel, so the row shows the class
// only. A session without a tunnel, such as one on the listener before
// its first channel, shows only in the counters (design 0013 D14).
func (s *Server) rdSessions(st control.Status) []rdSession {
	var out []rdSession
	var ages []int64
	index := map[string]int{}
	cfg := s.backend.Config()
	for _, t := range st.Tunnels {
		if t.Session == "" {
			continue
		}
		i, ok := index[t.Session]
		if !ok {
			i = len(out)
			index[t.Session] = i
			out = append(out, rdSession{ID: t.Session, Source: t.Source})
			ages = append(ages, 0)
		}
		// The session is as old as its oldest tunnel.
		ages[i] = max(ages[i], t.AgeS)
		r := &out[i]
		if t.Kind == "channel" {
			r.Target, r.Route, r.Up, r.Down, r.Source = t.Target, routeOf(stats.RouteOf(t.Action, t.Upstream)), t.Up, t.Down, t.Source
			r.Rule = channelRule(cfg, t.Target, t.Source)
			if r.Rule != "" && !isDecisionName(r.Rule) {
				r.RuleHref = "/rules/" + url.PathEscape(r.Rule)
			}
		}
	}
	for i := range out {
		out[i].Age = humanAge(ages[i])
	}
	return out
}

// channelRule returns the rule that decides a channel to target for a
// session of class source in the running configuration, as cuttle
// explain --channel does; "" when it cannot be explained.
func channelRule(cfg *config.Config, target, source string) string {
	if cfg == nil || cfg.RDGateway == nil {
		return ""
	}
	src := policy.SourceLocal
	if source == "remote" {
		src = policy.SourceRemote
	}
	e, err := config.ExplainChannel(cfg, target, src, nil)
	if err != nil {
		return ""
	}
	return e.Rule
}

// isDecisionName reports a decision that no rule made.
func isDecisionName(rule string) bool {
	switch rule {
	case policy.RuleDefault, policy.RuleRemoteDefault, policy.RuleRemoteDirect, policy.RulePort:
		return true
	}
	return false
}

// humanAge formats a tunnel's age: "3s", "14m 5s", or "1h 2m".
func humanAge(sec int64) string {
	d := time.Duration(sec) * time.Second
	switch {
	case d < time.Minute:
		return strconv.FormatInt(sec, 10) + "s"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + "m " + strconv.Itoa(int(d%time.Minute/time.Second)) + "s"
	}
	return strconv.Itoa(int(d/time.Hour)) + "h " + strconv.Itoa(int(d%time.Hour/time.Minute)) + "m"
}

// rdCert returns the certificate in use from the status, with its
// warnings; nil while none is loaded.
func (s *Server) rdCert(st control.Status) *rdCert {
	c := st.RDGateway.Certificate
	if c == nil {
		return nil
	}
	now := s.now()
	v := &rdCert{Names: c.Names, Uncovered: c.Uncovered, NotBefore: c.NotBefore.In(s.loc).Format("2006-01-02"),
		NotAfter: c.NotAfter.In(s.loc).Format("2006-01-02"), Days: int(c.NotAfter.Sub(now).Hours() / 24)}
	switch rdgw.ExpiryState(c.NotAfter, now) {
	case "expired":
		v.Expired = true
	case "expires soon":
		v.Soon = true
	}
	hex := strings.ToUpper(c.SHA256)
	var pairs []string
	for i := 0; i+2 <= len(hex); i += 2 {
		pairs = append(pairs, hex[i:i+2])
	}
	for i := 0; i < len(pairs); i += 8 {
		v.FP = append(v.FP, strings.Join(pairs[i:min(i+8, len(pairs))], " "))
	}
	v.FPCopy = strings.Join(pairs, " ")
	if leaf, err := rdgw.ReadLeaf(st.Paths.RDGateway.Path); err == nil {
		if rdgw.Describe(leaf, nil).SHA256 != c.SHA256 {
			v.Mismatch = true
		} else {
			v.KeyText = keyText(leaf)
		}
	}
	return v
}

// getRDGateway serves the RD Gateway page: the settings as the file has
// them, or, while the file cannot be read or has errors, the running
// configuration, read-only.
func (s *Server) getRDGateway(w http.ResponseWriter, r *http.Request, _ string, v session) {
	op := s.ops[opRDGatewaySave]
	file, d, ro := s.pageDoc()
	vals, _ := op.Render(d, "")
	turnOn := r.URL.Query().Get("turn") == "on" && !ro && !d.RDGateway.Set
	if turnOn {
		// "Turn on the RD Gateway": the settings with the box checked;
		// its rendered value stays off, so that a save turns it on.
		vals["on"] = "true"
	}
	fm := newFormFrom(op, vals, "", file.Digest, "/rd-gateway")
	if turnOn {
		fm.rendered["on"] = "false"
	}
	view := s.rdView(d, fm, ro)
	view.Show = view.On || turnOn
	view.Renewed = r.URL.Query().Get("renewed") == "1" && view.Cert != nil
	page := pageData{Title: "RD Gateway", Token: v.csrf, Page: "rd-gateway", Data: &formPage{Form: fm, View: view}}
	if wantsFragment(r) {
		// The script updates the sessions every 5 s.
		s.renderFragment(w, http.StatusOK, "rdgateway", "rd-sessions", page)
		return
	}
	s.render(w, http.StatusOK, "rdgateway", page)
}

// getCertificate serves GET /rd-gateway/certificate.pem: the certificate
// as cuttle rd-gateway export writes it, to a signed-in session, saved
// as cuttle-rd-gateway.crt (design 0013 D14).
func (s *Server) getCertificate(w http.ResponseWriter, r *http.Request, _ string, _ session) {
	leaf, err := rdgw.ReadLeaf(s.backend.Status().Paths.RDGateway.Path)
	if err != nil {
		http.Error(w, "404 Not Found: "+err.Error(), http.StatusNotFound)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/x-pem-file")
	h.Set("Content-Disposition", `attachment; filename="`+certFileName+`"`)
	w.Write(rdgw.ExportPEM(leaf))
}

// renewView is the data of the renewal's confirmation, in the page's
// dialog with the script and as a page without it.
type renewView struct {
	Names   []string
	Differs bool
	// Refused says why the certificate cannot be renewed now.
	Refused string
}

func (s *Server) renewView() *renewView {
	v := &renewView{}
	file := s.readFile()
	switch {
	case file.ReadErr != nil:
		v.Refused = "The configuration file cannot be read, so the certificate cannot be renewed: " + file.ReadErr.Error()
	case !file.Valid():
		v.Refused = "The configuration file has errors. Renewing reloads the file, which would be refused, so fix it first."
	case file.Cfg.RDGateway == nil:
		v.Refused = "The configuration file has no [rd_gateway], so there is no certificate to renew."
	default:
		v.Names = file.Cfg.RDGateway.Names
	}
	if running := s.backend.Config(); running != nil && file.ReadErr == nil && file.Digest != running.SHA256 {
		v.Differs = true
	}
	return v
}

// getRenew serves the renewal's confirmation as a page, for a browser
// without the script.
func (s *Server) getRenew(w http.ResponseWriter, r *http.Request, _ string, v session) {
	s.render(w, http.StatusOK, "renew", pageData{Title: "Renew the certificate", Token: v.csrf, Page: "rd-gateway", Data: s.renewView()})
}

// postRenew serves POST /rd-gateway/renew (design 0013 D7, D14): with the
// session's CSRF token and the confirmation, it creates a new key and
// certificate for the names of the file on disk and reloads, as cuttle
// rd-gateway renew does, then returns to the certificate with a toast
// and the new fingerprint.
func (s *Server) postRenew(w http.ResponseWriter, r *http.Request, _ string, v session) {
	if r.PostForm.Get("confirm") != "renew" {
		http.Error(w, "400 Bad Request: renewing needs its confirmation", http.StatusBadRequest)
		return
	}
	rv := s.renewView()
	if rv.Refused != "" {
		s.sessions.setFlash(v.csrf, toast{Kind: "error", Title: "The certificate was not renewed.", Lines: [][]seg{plain(rv.Refused)}})
		http.Redirect(w, r, "/rd-gateway", http.StatusSeeOther)
		return
	}
	dir := s.backend.Status().Paths.RDGateway.Path
	s.settingsMu.Lock()
	err := (&rdgw.CertStore{Dir: dir}).Create(rv.Names, s.now(), nil)
	var res control.ReloadResult
	var reloaded bool
	if err == nil {
		res, reloaded = s.backend.Reload()
	}
	s.settingsMu.Unlock()
	if err != nil {
		s.log.Error("admin rd gateway renew failed", "error", err.Error())
		s.sessions.setFlash(v.csrf, toast{Kind: "error", Title: "The certificate was not renewed.", Lines: [][]seg{plain(err.Error())}})
		http.Redirect(w, r, "/rd-gateway", http.StatusSeeOther)
		return
	}
	fp := ""
	if leaf, err := rdgw.ReadLeaf(dir); err == nil {
		sum := strings.ToUpper(rdgw.Describe(leaf, nil).SHA256)
		var pairs []string
		for i := 0; i+2 <= len(sum) && len(pairs) < 4; i += 2 {
			pairs = append(pairs, sum[i:i+2])
		}
		fp = strings.Join(pairs, " ") + " …"
		s.log.Info("admin rd gateway certificate renewed", "sha256", strings.ToLower(sum))
	}
	t := toast{Kind: "warn", Title: "Certificate renewed and reloaded.",
		Lines: [][]seg{{{Text: "New SHA-256 "}, {Text: fp, Code: true}, {Text: ". Install it on every client."}}}}
	if !reloaded {
		t = toast{Kind: "error", Title: "Certificate renewed, but the reload refused the file; the RD Gateway keeps the previous certificate until the next successful reload."}
		for i, e := range res.Errors {
			if i == 5 {
				break
			}
			t.Lines = append(t.Lines, plain(e))
		}
		s.sessions.setFlash(v.csrf, t)
		http.Redirect(w, r, "/rd-gateway", http.StatusSeeOther)
		return
	}
	if keys := res.RestartRequired; len(keys) > 0 {
		t.Lines = append(t.Lines, append(append(restartTitle(keys), seg{Text: " "}), s.restartLine()...))
	}
	s.sessions.setFlash(v.csrf, t)
	http.Redirect(w, r, "/rd-gateway?renewed=1#certificate", http.StatusSeeOther)
}

// keyText describes the public key of a certificate: "RSA 2048", "ECDSA
// P-256", or its algorithm.
func keyText(leaf *x509.Certificate) string {
	switch k := leaf.PublicKey.(type) {
	case *rsa.PublicKey:
		return "RSA " + strconv.Itoa(k.N.BitLen())
	case *ecdsa.PublicKey:
		return "ECDSA " + k.Curve.Params().Name
	}
	return leaf.PublicKeyAlgorithm.String()
}
