package admin

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/config"
	"github.com/neutrospec/cuttle/internal/control"
	"github.com/neutrospec/cuttle/internal/rdgw"
	"github.com/neutrospec/cuttle/internal/stats"
	"github.com/neutrospec/cuttle/internal/sysx"
)

// gatewayConfig is a gateway instance with the RD Gateway reached through
// an rd-gateway rule and a direct rule for the target PCs (design 0013
// Configuration examples), with reserved names and addresses.
const gatewayConfig = `name = "cuttle-gateway"

[proxy]
listen = ["127.0.0.1:41728", "192.0.2.6:3128"]
default = "direct"

[proxy.remote]
sources = ["192.0.2.2/32"]
default = "block"
allow_direct = true

[admin]
listen = "127.0.0.1:41729"

[rd_gateway]
names = ["rdg.internal.example"]

[[rule]]
name = "rdg"
hosts = ["rdg.internal.example"]
ports = [443]
action = "rd-gateway"

[[rule]]
name = "work-pcs"
hosts = ["pc1.internal.example", "pc2.internal.example"]
cidrs = ["10.20.0.0/16"]
ports = [3389]
action = "direct"
allow_private = true
allow_remote_private = true
`

// gateway is the RD Gateway part of a fixture: its certificate directory.
type gateway struct {
	t   *testing.T
	dir string
}

// withGateway writes text, creates a certificate pair for certNames that
// was created at created, and gives the backend the state of a gateway
// instance that started with text and serves that pair: two sessions, one
// with a channel to pc1 and one without a channel yet. A reload loads
// the pair again, as cuttle serve does.
func (f *fixture) withGateway(text string, certNames []string, created time.Time) *gateway {
	f.t.Helper()
	if err := os.WriteFile(f.be.path, []byte(text), 0o600); err != nil {
		f.t.Fatal(err)
	}
	cfg, _, err := config.LoadFor(f.be.path, sysx.Darwin)
	if err != nil {
		f.t.Fatal(err)
	}
	g := &gateway{t: f.t, dir: filepath.Join(f.t.TempDir(), "rd-gateway")}
	if err := (&rdgw.CertStore{Dir: g.dir}).Create(certNames, created, nil); err != nil {
		f.t.Fatal(err)
	}
	f.be.mu.Lock()
	defer f.be.mu.Unlock()
	f.be.cfg, f.be.start = cfg, cfg
	f.be.status.Name = "cuttle-gateway"
	f.be.status.Paths.RDGateway.Path = g.dir
	f.be.status.Forwards = nil
	f.be.status.Tunnels = []control.Tunnel{
		{Target: "rdg.internal.example:443", Kind: "connect", Session: "c41f9a02", Action: "rd-gateway", Source: "remote", AgeS: 3725, Up: 2 << 10, Down: 900 << 10},
		{Target: "rdg.internal.example:443", Kind: "connect", Session: "c41f9a02", Action: "rd-gateway", Source: "remote", AgeS: 3724, Up: 13 << 20, Down: 3 << 10},
		{Target: "pc1.internal.example:3389", Kind: "channel", Session: "c41f9a02", Action: "direct", Source: "remote", AgeS: 3720, Up: 12 << 20, Down: 388 << 20},
		{Target: "rdg.internal.example:443", Kind: "connect", Session: "5e7710aa", Action: "rd-gateway", Source: "remote", AgeS: 3, Up: 1 << 10, Down: 2 << 10},
		{Target: "wiki.internal.example:443", Kind: "connect", Action: "direct", Source: "remote", AgeS: 252, Up: 80 << 10, Down: 2 << 20},
	}
	f.be.status.Counters[stats.RDGatewaySessionsActive] = 2
	f.be.status.Counters[stats.Key(stats.RDGatewayAuthTotal, "result", "ok")] = 14
	f.be.status.Counters[stats.Key(stats.RDGatewayAuthTotal, "result", "failed")] = 1
	f.be.status.Counters[stats.Key(stats.RDGatewaySessionErrorsTotal, "reason", "setup_timeout")] = 1
	g.load(f.be)
	f.be.onReload = g.load
	return g
}

// load sets the status's RD Gateway from the running configuration and
// the pair in the directory, as the gateway does at start and reload.
func (g *gateway) load(b *fakeBackend) {
	st := &b.status.RDGateway
	if b.cfg.RDGateway == nil {
		*st = control.RDGateway{State: control.RDGatewayOff, Names: []string{}, Listener: control.RDGatewayListener{State: "none"}}
		return
	}
	*st = control.RDGateway{State: control.RDGatewayServing, Names: b.cfg.RDGateway.Names, Listener: control.RDGatewayListener{State: "none"},
		SessionsActive: int(b.status.Counters[stats.RDGatewaySessionsActive])}
	// The listener is the one the instance started with (design 0013
	// D12).
	if b.start.RDGateway != nil && b.start.RDGateway.Listen.IsValid() {
		st.Listener = control.RDGatewayListener{Address: b.start.RDGateway.Listen.String(), State: "bound", Since: time.Date(2026, 11, 25, 9, 12, 0, 0, time.UTC)}
	}
	leaf, err := rdgw.ReadLeaf(g.dir)
	if err != nil {
		st.State, st.Error = control.RDGatewayUnavailable, "Cannot load the certificate pair: "+err.Error()
		return
	}
	info := rdgw.Describe(leaf, b.cfg.RDGateway.Names)
	st.Certificate = &control.RDGatewayCertificate{SHA256: info.SHA256, Names: info.Names, NotBefore: info.NotBefore, NotAfter: info.NotAfter,
		CoversNames: info.CoversNames, Uncovered: info.Uncovered}
}

// fingerprint returns the pair's SHA-256 in the page's groups of byte
// pairs.
func (g *gateway) fingerprint() string {
	g.t.Helper()
	leaf, err := rdgw.ReadLeaf(g.dir)
	if err != nil {
		g.t.Fatal(err)
	}
	hex := strings.ToUpper(rdgw.Describe(leaf, nil).SHA256)
	var pairs []string
	for i := 0; i < len(hex); i += 2 {
		pairs = append(pairs, hex[i:i+2])
	}
	return strings.Join(pairs, " ")
}

// statsKey is the statistics key of a remote client's decisions.
func statsKey(host, action, rule string) stats.RowKey {
	return stats.RowKey{Host: host, Action: action, Rule: rule, Source: "remote"}
}

// rdForm loads the RD Gateway page at path and returns its settings form.
func (p *pipeline) rdForm(path string) url.Values {
	p.t.Helper()
	return formByID(p.t, p.get(path), "rd-form")
}

// TestAdminRDGateway checks RU2 of design 0013 (D14): the RD Gateway page
// shows the status with what reaches the gateway, the listener, the
// channel ports, the keepalive, the sources, and the counters; the
// sessions grouped from the status's tunnels, with the channel's target,
// route, and rule, or no channel yet; the certificate with its names,
// validity, fingerprint in four lines of eight pairs, key, badges, and
// the install commands; the download requires a session and serves the
// PEM as cuttle-rd-gateway.crt; Renew requires the CSRF token and the
// confirmation, then shows the new fingerprint; the settings round-trip
// through review and apply, "No ports" writes ports = [] and "Default
// (3389)" removes the key; a change of names warns that the certificate
// keeps its names; turning it off while a rule has the action shows the
// validator's error; and the validator shows the certificate's warnings
// (OI-0006 BB-R5).
func TestAdminRDGateway(t *testing.T) {
	p := newPipeline(t)
	g := p.f.withGateway(gatewayConfig, []string{"rdg.internal.example"}, p.f.clock.Now().Add(-24*time.Hour))
	body := p.get("/rd-gateway")
	checkMarkup(t, "rd-gateway", body, true, "/rd-gateway")
	fp := g.fingerprint()
	pairs := strings.Fields(fp)
	for _, want := range []string{
		`<span class="rd-state ok">Serving</span><span class="badge ok">`, "Reachable</span>",
		`Rule <a class="name-code" href="/rules/rdg">rdg</a> (#1) hands tunnels for <code>rdg.internal.example</code> on port 443`,
		`None <span class="hint">Reached only through rules with the RD Gateway action.</span>`,
		"Remote sessions may open port 3389; the", "Every 1m on an idle session",
		`Accepts any credentials; the source allowlist decides who can connect. <a href="/remote">Remote clients</a> allows <code>192.0.2.2/32</code>.`,
		`<div><dt>Open sessions</dt><dd>2</dd></div><div><dt>Sign-ins, ok</dt><dd>14</dd></div><div><dt>Sign-ins, failed</dt><dd>1</dd></div><div><dt>Session errors</dt><dd>1</dd></div>`,
		// Sessions, grouped by session id.
		`<td class="host lead-cell">pc1.internal.example:3389</td><td data-label="Session"><span class="mono">c41f9a02</span></td><td data-label="Client">remote</td><td class="route"><span class="badge direct"><span class="sw"></span>direct</span> <a class="flag" href="/rules/work-pcs">work-pcs</a></td><td class="n" data-label="Age">1h 2m</td><td class="n" data-label="Up">12.0 MiB</td><td class="n" data-label="Down">388.0 MiB</td>`,
		`<td class="host lead-cell"><span class="muted">No channel yet</span></td><td data-label="Session"><span class="mono">5e7710aa</span></td>`,
		"cuttle never records the user, domain, or computer name that a client sends.",
		// The certificate.
		`<span class="badge ok">`, "Covers every name", `<span class="chip ok">`, "rdg.internal.example</span>",
		"<span>" + strings.Join(pairs[0:8], " ") + "</span><span>" + strings.Join(pairs[8:16], " ") + "</span><span>" +
			strings.Join(pairs[16:24], " ") + "</span><span>" + strings.Join(pairs[24:32], " ") + "</span>",
		`data-copy="` + fp + `"`, "<dt>Key</dt><dd>RSA 2048</dd>", "<b class=\"num\">823 days</b> left",
		`<a class="btn primary" href="/rd-gateway/certificate.pem" download="cuttle-rd-gateway.crt">`,
		`<a class="btn" href="/rd-gateway/renew" data-dialog="renew-dialog">`,
		"security add-trusted-cert -r trustRoot -p ssl -k ~/Library/Keychains/login.keychain-db cuttle-rd-gateway.crt",
		"certutil -user -addstore Root cuttle-rd-gateway.crt",
		// The client setup and the settings.
		`<input type="radio" name="guide-client" value="mac" checked><span>Windows App on macOS</span>`,
		"127.0.0.1 rdg.internal.example", "gatewayhostname:s:rdg.internal.example\ngatewayusagemethod:i:1",
		`<input type="checkbox" id="f-on" name="on" value="true" checked`, `<input type="radio" name="ports" value="default" checked>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("RD Gateway page lacks %q", want)
		}
	}
	// macOS lists its command first; the wiki tunnel is no session.
	if mac, win := strings.Index(body, "security add-trusted-cert"), strings.Index(body, "certutil -user"); mac < 0 || win < 0 || mac > win ||
		strings.Contains(body, "wiki.internal.example") {
		t.Error("install order or a tunnel without a session among the sessions")
	}
	// The sessions block alone, for the script's update.
	res := p.b.doWith(p.h, req{method: http.MethodGet, path: "/rd-gateway", header: http.Header{"Cuttle-Fragment": {"1"}}})
	if frag := bodyOf(t, res); !strings.HasPrefix(frag, `<section class="section" data-block="rd-sessions"`) || !strings.Contains(frag, "c41f9a02") {
		t.Errorf("sessions fragment:\n%s", frag)
	}

	// The download: a session, the PEM, and the file name.
	res = p.b.doWith(p.h, req{method: http.MethodGet, path: "/rd-gateway/certificate.pem"})
	leaf, _ := rdgw.ReadLeaf(g.dir)
	if pem := bodyOf(t, res); res.StatusCode != http.StatusOK || pem != string(rdgw.ExportPEM(leaf)) ||
		res.Header.Get("Content-Disposition") != `attachment; filename="cuttle-rd-gateway.crt"` ||
		res.Header.Get("Content-Type") != "application/x-pem-file" {
		t.Errorf("download: %d %v\n%s", res.StatusCode, res.Header, pem)
	}
	res = p.b.doWith(p.h, req{method: http.MethodGet, path: "/rd-gateway/certificate.pem", noCookies: true})
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/login" {
		t.Errorf("download without a session: %d %q", res.StatusCode, res.Header.Get("Location"))
	}

	// Renew: the confirmation, the CSRF token, and then the new pair.
	conf := p.get("/rd-gateway/renew")
	for _, want := range []string{"Renew the certificate?", "Every client must install the new certificate.",
		"The reload applies <code>config.toml</code> as it is on disk", "the current certificate stays in use",
		"Open sessions continue with the current certificate.", `<input type="hidden" name="confirm" value="renew">`, "Renew and reload"} {
		if !strings.Contains(conf, want) {
			t.Errorf("renew confirmation lacks %q", want)
		}
	}
	if strings.Contains(conf, "this reload applies that change too") {
		t.Error("the confirmation says the file differs")
	}
	if !strings.Contains(body, `<dialog id="renew-dialog" class="confirm" aria-labelledby="renew-h">`) {
		t.Error("the page has no renew dialog")
	}
	if res := p.b.doWith(p.h, req{method: http.MethodPost, path: "/rd-gateway/renew", form: url.Values{"confirm": {"renew"}}}); res.StatusCode != http.StatusForbidden {
		t.Errorf("renew without CSRF: %d", res.StatusCode)
	}
	if res, _ := p.post("/rd-gateway/renew", url.Values{"csrf": {p.csrf}}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("renew without the confirmation: %d", res.StatusCode)
	}
	if g.fingerprint() != fp || p.f.be.reloadCount() != 0 {
		t.Fatal("a refused renew changed the pair or reloaded")
	}
	res, _ = p.post("/rd-gateway/renew", url.Values{"csrf": {p.csrf}, "confirm": {"renew"}})
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/rd-gateway?renewed=1#certificate" || p.f.be.reloadCount() != 1 {
		t.Fatalf("renew: %d %q, %d reloads", res.StatusCode, res.Header.Get("Location"), p.f.be.reloadCount())
	}
	fp2 := g.fingerprint()
	if fp2 == fp {
		t.Fatal("renew kept the pair")
	}
	body = p.get("/rd-gateway?renewed=1")
	if !strings.Contains(body, `data-copy="`+fp2+`"`) || strings.Contains(body, fp) ||
		!strings.Contains(body, "Renewed. Clients that installed the previous certificate refuse the gateway until they install this one.") ||
		!strings.Contains(textOf(body), "Certificate renewed and reloaded.") ||
		!strings.Contains(textOf(body), "New SHA-256 "+strings.Join(strings.Fields(fp2)[:4], " ")+" …. Install it on every client.") {
		t.Errorf("after renew:\n%s", mainText(body))
	}

	// Settings: names, listener, ports, and keepalive round-trip; a new
	// name keeps the certificate's names, which the validator warns of.
	form := with(p.rdForm("/rd-gateway"), "names", "rdg.internal.example\nrdg.office.example", "listen", "127.0.0.1:18443",
		"ports", "none", "keepalive", "30s")
	review := p.review(form, http.StatusOK)
	text := textOf(review)
	for _, want := range []string{"Review: change the RD Gateway", "rd_gateway.names: rdg.internal.example → rdg.internal.example, rdg.office.example",
		"rd_gateway.listen: default → 127.0.0.1:18443", "rd_gateway.ports: default → []", "rd_gateway.keepalive: default → 30s",
		"The certificate keeps its names until you renew it", "rd_gateway.listen changes apply at the next start.",
		"rd_gateway.names: the RD Gateway certificate does not cover rdg.office.example; run cuttle rd-gateway renew, then install the new certificate on every client"} {
		if !strings.Contains(text, want) {
			t.Errorf("settings review lacks %q:\n%s", want, mainText(review))
		}
	}
	want := p.docEdit(func(d *config.Doc) {
		d.RDGateway.V.Names = config.Some([]string{"rdg.internal.example", "rdg.office.example"})
		d.RDGateway.V.Listen = config.Some("127.0.0.1:18443")
		d.RDGateway.V.Ports = config.Some([]int64{})
		d.RDGateway.V.Keepalive = config.Some("30s")
	})
	if got := applyForm(t, review).Get("text"); got != want || !strings.Contains(got, "ports = []\n") {
		t.Fatalf("settings candidate:\n%s\nwant\n%s", got, want)
	}
	p.apply(review)
	if p.file() != want {
		t.Fatalf("file after apply:\n%s", p.file())
	}
	body = p.get("/rd-gateway")
	for _, want := range []string{`<input type="radio" name="ports" value="none" checked>`, "Remote sessions may open no port",
		`<code>127.0.0.1:18443</code> <span class="badge restart">Restart</span> <span class="hint">Starts at the next start.</span>`,
		"Every 30s on an idle session", "Does not cover rdg.office.example", `<span class="chip miss">`} {
		if !strings.Contains(body, want) {
			t.Errorf("RD Gateway page after the save lacks %q", want)
		}
	}
	// The check shows the certificate's warning under Names.
	res, frag := p.fragment("/config/draft", with(p.rdForm("/rd-gateway"), "intent", "check"))
	if res.StatusCode != http.StatusOK || !strings.Contains(frag, `data-issues-for="f-names"`) ||
		!strings.Contains(frag, "the RD Gateway certificate does not cover rdg.office.example") {
		t.Errorf("check: %d\n%s", res.StatusCode, frag)
	}
	// So does the Advanced page's validation.
	if body := p.get("/settings"); !strings.Contains(body, "the RD Gateway certificate does not cover rdg.office.example") {
		t.Errorf("Advanced lacks the certificate warning:\n%s", mainText(body))
	}
	// "These ports" with a list, then "Default (3389)" removes the key.
	review = p.review(with(p.rdForm("/rd-gateway"), "ports", "these", "ports_list", "3389\n3390"), http.StatusOK)
	if !strings.Contains(applyForm(t, review).Get("text"), "ports = [3389, 3390]\n") {
		t.Errorf("these ports:\n%s", applyForm(t, review).Get("text"))
	}
	p.apply(review)
	review = p.review(with(p.rdForm("/rd-gateway"), "ports", "default"), http.StatusOK)
	if got := applyForm(t, review).Get("text"); strings.Contains(got, "ports = [3389, 3390]") || !strings.Contains(textOf(review), "rd_gateway.ports: 3389, 3390 → default") {
		t.Errorf("default ports:\n%s", got)
	}
	p.apply(review)
	if strings.Contains(p.file(), "ports = [3389, 3390]") {
		t.Fatalf("ports kept:\n%s", p.file())
	}
	// "These ports" without a port is the form's error.
	review = p.review(with(p.rdForm("/rd-gateway"), "ports", "these", "ports_list", ""), http.StatusUnprocessableEntity)
	if !strings.Contains(textOf(review), msgRDPortsEmpty) {
		t.Errorf("these ports without a port:\n%s", mainText(review))
	}
	// Invalid names and keepalive go under their fields.
	review = p.review(with(p.rdForm("/rd-gateway"), "names", "rdg.internal.example\n192.0.2.10", "keepalive", "1 minute"), http.StatusUnprocessableEntity)
	for id, msg := range map[string]string{"f-names": `Entry 2: "192.0.2.10" is an IP address; names are DNS names`, "f-keepalive": `invalid duration "1 minute"`} {
		slot := review[strings.Index(review, `id="`+id+`-e"`):]
		slot = slot[:strings.Index(slot, "</div>")]
		if !strings.Contains(textOf(slot), msg) {
			t.Errorf("%s: %q not under its field:\n%s", id, msg, slot)
		}
	}
	// Turning it off while a rule has the action: the validator's error,
	// linked to the rule.
	review = p.review(with(p.rdForm("/rd-gateway"), "on", ""), http.StatusUnprocessableEntity)
	if !strings.Contains(review, `<a href="/rules/rdg">Rule <code>rdg</code></a>: action: &#34;rd-gateway&#34; needs [rd_gateway] on this instance`) {
		t.Errorf("turning off with a rule:\n%s", mainText(review))
	}
}

// TestAdminRDGatewayStates checks the states of the RD Gateway page of
// design 0013 D14: off, with "Turn on the RD Gateway", which opens the
// settings and writes the table with a notice that the certificate is
// created at the reload; serving but unreachable, with a link to a new
// rule that the rule editor fills with the action and the first name;
// unavailable with the reason; a certificate that expires within 30
// days; and Windows, which lists its install command first and opens the
// client setup on mstsc.
func TestAdminRDGatewayStates(t *testing.T) {
	p := newPipeline(t)
	off := regexp.MustCompile(`(?s)\[rd_gateway\]\nnames = \["rdg.internal.example"\]\n\n\[\[rule\]\]\nname = "rdg"\n.*?action = "rd-gateway"\n\n`).ReplaceAllString(gatewayConfig, "")
	if off == gatewayConfig {
		t.Fatal("no table removed")
	}
	g := p.f.withGateway(off, []string{"rdg.internal.example"}, p.f.clock.Now())
	body := p.get("/rd-gateway")
	for _, want := range []string{"<h3>The RD Gateway is off</h3>", `<a class="btn primary" href="/rd-gateway?turn=on#settings" data-turn-on>Turn on the RD Gateway</a>`,
		`<a class="btn" href="/forwards">Open Forwards</a>`} {
		if !strings.Contains(body, want) {
			t.Errorf("off page lacks %q", want)
		}
	}
	if strings.Contains(body, `id="rd-form"`) || strings.Contains(body, "Client setup") {
		t.Error("the off page shows the settings or the client setup")
	}
	body = p.get("/rd-gateway?turn=on")
	if !strings.Contains(body, `<input type="checkbox" id="f-on" name="on" value="true" checked`) || !strings.Contains(body, "data-guard-dirty") {
		t.Errorf("turn on:\n%s", mainText(body))
	}
	review := p.review(with(p.rdForm("/rd-gateway?turn=on"), "names", "rdg.internal.example"), http.StatusOK)
	if text := textOf(review); !strings.Contains(text, "[rd_gateway] added: names rdg.internal.example") ||
		!strings.Contains(text, "cuttle creates the certificate for these names when it reloads") ||
		!strings.Contains(text, "the RD Gateway is unreachable: it has no listener and no rule hands tunnels to it") {
		t.Errorf("turn-on review:\n%s", mainText(review))
	}
	p.apply(review)
	if !strings.Contains(p.file(), "[rd_gateway]\nnames = [\"rdg.internal.example\"]\n") {
		t.Fatalf("after turning on:\n%s", p.file())
	}
	// Serving, but unreachable: the link adds a rule for the first name.
	body = p.get("/rd-gateway")
	if !strings.Contains(body, `<span class="rd-state off">Serving, but unreachable</span>`) ||
		!strings.Contains(body, `<a href="/rules/new?action=rd-gateway">Add a rule for rdg.internal.example</a>`) {
		t.Errorf("unreachable:\n%s", mainText(body))
	}
	rule := p.ruleForm("/rules/new?action=rd-gateway")
	if rule.Get("action") != "rd-gateway" || rule.Get("hosts") != "rdg.internal.example" || rule.Get("ports") != "443" || rule.Get("name") != "rdg" {
		t.Errorf("prefilled rule %v", rule)
	}
	if body := p.get("/rules/new?action=rd-gateway"); !strings.Contains(body, `<div class="field if-rd-gateway"><div class="notice">`) ||
		!strings.Contains(body, "Nothing is dialed for these names") {
		t.Errorf("the rule editor lacks the rd-gateway notice")
	}

	// Unavailable, with the reason, and no certificate.
	p.f.be.mu.Lock()
	p.f.be.status.RDGateway.State = control.RDGatewayUnavailable
	p.f.be.status.RDGateway.Error = "Cannot load the certificate pair: key.pem is readable by its group (mode 0640); make it private with chmod 600"
	p.f.be.status.RDGateway.Certificate = nil
	p.f.be.mu.Unlock()
	body = p.get("/rd-gateway")
	for _, want := range []string{`<span class="rd-state bad">Unavailable</span>`, "key.pem is readable by its group (mode 0640)",
		"<h3>The certificate pair did not load</h3>", "Forwards and the proxy serve on."} {
		if !strings.Contains(body, want) {
			t.Errorf("unavailable page lacks %q", want)
		}
	}

	// A certificate that expires within 30 days.
	if err := (&rdgw.CertStore{Dir: g.dir}).Create([]string{"rdg.internal.example"}, p.f.clock.Now().Add(-815*24*time.Hour), nil); err != nil {
		t.Fatal(err)
	}
	p.f.be.mu.Lock()
	g.load(p.f.be)
	p.f.be.mu.Unlock()
	body = p.get("/rd-gateway")
	if !strings.Contains(body, "Expires in 9 days</span>") || strings.Contains(body, "Covers every name") {
		t.Errorf("expiring certificate:\n%s", mainText(body))
	}

	// Windows: the install command for mstsc first, and the setup opens
	// on mstsc.
	w := newFixtureOn(t, true, testListen, sysx.Windows)
	w.withExampleOn(sysx.Windows)
	if err := os.WriteFile(w.be.path, []byte(gatewayConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	wcfg, _, err := config.LoadFor(w.be.path, sysx.Windows)
	if err != nil {
		t.Fatal(err)
	}
	w.be.mu.Lock()
	w.be.cfg, w.be.start = wcfg, wcfg
	w.be.status.Paths.RDGateway.Path = g.dir
	g.load(w.be)
	w.be.mu.Unlock()
	wb := w.browser()
	wb.login()
	body = bodyOf(t, wb.get("/rd-gateway"))
	if win, mac := strings.Index(body, "certutil -user"), strings.Index(body, "security add-trusted-cert"); win < 0 || mac < 0 || win > mac ||
		!strings.Contains(body, `<input type="radio" name="guide-client" value="mstsc" checked><span>mstsc on Windows</span>`) ||
		!strings.Contains(body, "A Remote Desktop gateway on this PC") {
		t.Errorf("Windows page:\n%s", mainText(body))
	}
}

// TestAdminRDGatewayTraffic checks RU3 of design 0013 (D14): the overview
// shows the route rd-gateway in its sentence, bar, and legend with the
// note that a session counts twice, the RD Gateway panel, the forwards in
// the configuration summary, and the status lines; the domains page
// offers the route rd-gateway while [rd_gateway] is configured or rows
// of it exist (OI-0006 BD-R4); Live shows the kinds with the forward's
// name and the session; the banner shows within 30 days of the
// certificate's expiry, when names are not covered, and while the RD
// Gateway is unavailable, on these three pages only; the restart-required
// link for forward opens Forwards (OI-0006 BA-R2); the navigation shows
// its dots; and Test a URL explains a channel and reads a bare host as
// port 3389.
func TestAdminRDGatewayTraffic(t *testing.T) {
	p := newPipeline(t)
	g := p.f.withGateway(gatewayConfig, []string{"rdg.internal.example"}, p.f.clock.Now().Add(-24*time.Hour))
	record(p.f.be.st, statsKey("rdg.internal.example", "rd-gateway", "rdg"), 96, true, false, 120<<10, 23<<20)
	record(p.f.be.st, statsKey("pc1.internal.example", "direct", "work-pcs"), 41, true, false, 580<<10, 40<<20)
	flush(t, p.f.be.st)
	p.f.be.mu.Lock()
	p.f.be.status.Forwards = []control.Forward{{Name: "ssh", Listen: "127.0.0.1:2222", Target: "build.internal.example:22", State: "retrying", Error: "address in use"}}
	p.f.be.status.Tunnels = append(p.f.be.status.Tunnels,
		control.Tunnel{Target: "build.internal.example:22", Kind: "forward", Forward: "ssh", Action: "direct", Source: "local", AgeS: 61, Up: 1 << 10, Down: 2 << 10})
	p.f.be.restart = []string{"forward"}
	p.f.be.mu.Unlock()

	body := p.get("/")
	text := textOf(body)
	for _, want := range []string{`<span class="rt c-rd-gateway">rd-gateway</span>`, `<span class="lg c-rd-gateway">rd-gateway</span>`,
		`<p class="legend-note">A Remote Desktop session counts twice here`, `<h3>Handed to the RD Gateway</h3>`,
		`<h2 id="rdst-h">RD Gateway</h2>`, `<span class="state up">Serving</span>`, `<a href="/rd-gateway#sessions">2 open sessions</a>`,
		`<dt>Forwards</dt><dd><a class="num" href="/forwards">0</a>, <span class="state retrying">1 retrying</span></dd>`,
		`<dt>Restart required</dt><dd><a href="/forwards"><code>forward</code></a></dd>`,
		`<a class="btn sm" href="/forwards">Open Forwards</a>`,
		"serving through rd-gateway rules, any credentials, 2 sessions",
		`<dt>rd_gateway_sessions_active</dt><dd>2</dd>`,
		`<span class="dot" aria-hidden="true"></span><span class="sr"> (a listener retries)</span>`} {
		if !strings.Contains(body, want) {
			t.Errorf("overview lacks %q", want)
		}
	}
	if !strings.Contains(text, "% to rd-gateway, and") {
		t.Errorf("overview sentence:\n%s", text)
	}

	// Domains: the route filter offers rd-gateway, and filters by it.
	body = p.get("/domains?route=rd-gateway")
	if !strings.Contains(body, `<option value="rd-gateway" selected>rd-gateway</option>`) || !strings.Contains(body, "rdg.internal.example") ||
		strings.Contains(body, "pc1.internal.example</td>") {
		t.Errorf("domains filtered by rd-gateway:\n%s", mainText(body))
	}
	if body := p.get("/domains"); !strings.Contains(body, `<option value="rd-gateway">rd-gateway</option>`) {
		t.Error("domains does not offer rd-gateway")
	}

	// Live: outlined kind badges, the forward's name, and the session.
	body = p.get("/live")
	for _, want := range []string{
		`<span class="kind-cell"><span class="badge kind">channel</span><a class="k-sub" href="/rd-gateway#sessions" title="Gateway session">session c41f9a02</a></span>`,
		`<span class="kind-cell"><span class="badge kind">forward</span><a class="k-sub" href="/forwards">ssh</a></span>`,
		`<span class="badge rd-gateway"><span class="sw"></span>rd-gateway</span>`, "Active connections (6)",
		"The two tunnels of a gateway session are its OUT and IN connections."} {
		if !strings.Contains(body, want) {
			t.Errorf("live lacks %q", want)
		}
	}

	// Banners: on the three traffic pages, not on the others.
	banner := func(path string) string {
		b := p.get(path)
		i := strings.Index(b, `<div class="banners">`)
		return b[i : i+strings.Index(b[i:], `<div class="page">`)]
	}
	for _, path := range []string{"/", "/domains", "/live", "/rules"} {
		if strings.Contains(banner(path), "RD Gateway certificate") {
			t.Errorf("%s: a certificate banner for a good certificate", path)
		}
	}
	if err := (&rdgw.CertStore{Dir: g.dir}).Create([]string{"rdg.internal.example"}, p.f.clock.Now().Add(-815*24*time.Hour), nil); err != nil {
		t.Fatal(err)
	}
	p.f.be.mu.Lock()
	g.load(p.f.be)
	p.f.be.mu.Unlock()
	for _, path := range []string{"/", "/domains", "/live"} {
		if b := banner(path); !strings.Contains(b, "The RD Gateway certificate expires in 9 days, on 2026-12-05.") ||
			!strings.Contains(b, `<a class="btn sm" href="/rd-gateway#certificate">Open the certificate</a>`) {
			t.Errorf("%s: no expiry banner:\n%s", path, b)
		}
	}
	if b := banner("/rules"); strings.Contains(b, "RD Gateway certificate") {
		t.Error("/rules shows the certificate banner")
	}
	if body := p.get("/rules"); !strings.Contains(body, `<span class="dot" aria-hidden="true"></span><span class="sr"> (the certificate needs renewing)</span>`) {
		t.Error("no dot on RD Gateway for an expiring certificate")
	}
	// Names that the certificate does not cover.
	p.write(strings.Replace(gatewayConfig, `names = ["rdg.internal.example"]`, `names = ["rdg.internal.example", "rdg.office.example"]`, 1))
	p.f.be.Reload()
	if b := banner("/live"); !strings.Contains(textOf(b), "The RD Gateway certificate does not cover rdg.office.example.") {
		t.Errorf("no names banner:\n%s", b)
	}
	// Unavailable: an error banner and a bad dot.
	p.f.be.mu.Lock()
	p.f.be.status.RDGateway.State, p.f.be.status.RDGateway.Error = control.RDGatewayUnavailable, "Cannot load the certificate pair: no RD Gateway certificate"
	p.f.be.mu.Unlock()
	if b := banner("/domains"); !strings.Contains(b, "The RD Gateway is unavailable, so Remote Desktop clients cannot connect.") ||
		!strings.Contains(b, `<div class="banner error" role="alert">`) {
		t.Errorf("no unavailable banner:\n%s", b)
	}
	if body := p.get("/rules"); !strings.Contains(body, `<span class="dot bad" aria-hidden="true"></span><span class="sr"> (unavailable)</span>`) {
		t.Error("no bad dot on RD Gateway")
	}

	// Test a URL as a channel: a bare host is port 3389; a remote
	// session's port outside rd_gateway.ports is refused; a URL is not a
	// channel.
	body = p.get("/rules")
	if !strings.Contains(body, `<label class="test-kind"><input type="checkbox" id="test-channel" name="channel" value="1">As an RD Gateway channel</label>`) {
		t.Error("Test a URL lacks the channel checkbox")
	}
	for _, c := range []struct{ input, source, want string }{
		{"pc1.internal.example", "remote", "Read as pc1.internal.example:3389, the Remote Desktop port."},
		{"pc1.internal.example:3389", "remote", "pc1.internal.example:3389 (channel, remote client)"},
		{"pc1.internal.example:3389", "remote", "S_OK once the dial connects; a failed dial answers 0x800759DD"},
		{"pc1.internal.example:3390", "remote", "port: port 3390 is not in rd_gateway.ports, so no rule is tried"},
		{"pc1.internal.example:3390", "remote", "refused with 0x800759DA (access denied); nothing is dialed"},
		{"pc1.internal.example:3390", "local", "S_OK once the dial connects"},
		{"rdg.internal.example:443", "local", "refused with 0x800759DA: a channel would loop into this RD Gateway"},
		{"10.20.0.5:3389", "remote", "allowed: private address"},
		{"https://pc1.internal.example/", "remote", msgChannelURL},
	} {
		body := p.get("/rules?channel=1&source=" + c.source + "&test=" + url.QueryEscape(c.input))
		m := resultRE.FindStringSubmatch(body)
		if m == nil || !strings.Contains(textOf(m[2]), c.want) {
			t.Errorf("channel %s: want %q in:\n%v", c.input, c.want, m)
		}
	}
	// Without [rd_gateway] there is no checkbox, and channel=1 tests a
	// tunnel.
	off := regexp.MustCompile(`(?s)\[rd_gateway\]\nnames = \[[^\]]*\]\n\n\[\[rule\]\]\nname = "rdg"\n.*?action = "rd-gateway"\n\n`).ReplaceAllString(p.file(), "")
	p.write(off)
	body = p.get("/rules?channel=1&source=local&test=" + url.QueryEscape("pc1.internal.example:3389"))
	if strings.Contains(body, `id="test-channel"`) || !strings.Contains(textOf(body), "pc1.internal.example:3389 (tunnel, local client)") {
		t.Errorf("channel test without [rd_gateway]:\n%s", mainText(body))
	}
}

// TestAdminRDGatewayRowsOffer checks OI-0006 BD-R4: without [rd_gateway]
// the domains page offers rd-gateway only when the window has rows of
// that route.
func TestAdminRDGatewayRowsOffer(t *testing.T) {
	p := newPipeline(t)
	if body := p.get("/domains"); strings.Contains(body, `value="rd-gateway"`) {
		t.Error("rd-gateway offered without rows or [rd_gateway]")
	}
	record(p.f.be.st, stats.RowKey{Host: "rdg.internal.example", Action: "rd-gateway", Rule: "rdg", Source: "remote"}, 3, true, false, 1, 2)
	flush(t, p.f.be.st)
	if body := p.get("/domains"); !strings.Contains(body, `<option value="rd-gateway">rd-gateway</option>`) {
		t.Error("rd-gateway not offered with rows")
	}
}
