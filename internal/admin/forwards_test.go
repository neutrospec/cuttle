package admin

import (
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/config"
	"github.com/neutrospec/cuttle/internal/control"
	"github.com/neutrospec/cuttle/internal/stats"
	"github.com/neutrospec/cuttle/internal/sysx"
)

// forwardsConfig is exampleConfig as an edge instance with forwards
// (design 0013 Configuration examples): a loopback forward for clients
// on this machine, one on a LAN address for remote clients, one to a
// build host, and one on the LAN whose target the remote default blocks,
// which a local client would reach direct.
var forwardsConfig = strings.Replace(exampleConfig, "[admin]\n", `[proxy.remote]
sources = ["192.0.2.30/32"]

[admin]
`, 1) + `
[[forward]]
name = "rdg"
note = "Windows App on this machine"
listen = "127.0.0.1:18443"
target = "rdg.internal.example:443"

[[forward]]
name = "rdg-lan"
listen = "192.0.2.20:18443"
target = "rdg.internal.example:443"

[[forward]]
name = "ssh-build"
listen = "127.0.0.1:2222"
target = "build.internal.example:22"

[[forward]]
name = "trap"
listen = "192.0.2.20:18444"
target = "www.example.com:443"
`

// withForwards writes forwardsConfig and gives the backend the state of
// an instance that started with it: rdg bound with two open connections,
// rdg-lan retrying, ssh-build added since the start, so without a
// listener, and old, whose entry a reload removed. Its statistics hold
// the connections of rdg and rdg-lan, which share a target, and of old
// under their names (design 0013 D13), beside CONNECT tunnels to the
// same target, which count under the host but no forward; ssh-build and
// trap have none.
func (f *fixture) withForwards() {
	f.t.Helper()
	if err := os.WriteFile(f.be.path, []byte(forwardsConfig), 0o600); err != nil {
		f.t.Fatal(err)
	}
	cfg, _, err := config.LoadFor(f.be.path, sysx.Darwin)
	if err != nil {
		f.t.Fatal(err)
	}
	now := f.clock.Now()
	f.be.mu.Lock()
	f.be.cfg, f.be.start = cfg, cfg
	f.be.status.Forwards = []control.Forward{
		{Name: "rdg", Listen: "127.0.0.1:18443", Target: "rdg.internal.example:443", State: "bound", Since: now.Add(-3 * time.Hour), Active: 2},
		{Name: "rdg-lan", Listen: "192.0.2.20:18443", Target: "rdg.internal.example:443", State: "retrying",
			Error: "listen tcp 192.0.2.20:18443: bind: can't assign requested address"},
		{Name: "trap", Listen: "192.0.2.20:18444", Target: "www.example.com:443", State: "bound", Since: now.Add(-3 * time.Hour)},
		{Name: "old", Listen: "127.0.0.1:8443", Target: "old.internal.example:443", State: "removed", Since: now.Add(-3 * time.Hour)},
	}
	f.be.status.Tunnels = append(f.be.status.Tunnels,
		control.Tunnel{Target: "rdg.internal.example:443", Kind: "forward", Forward: "rdg", Action: "upstream", Upstream: "gateway", Source: "local", AgeS: 3720, Up: 3 << 20, Down: 88 << 20},
		control.Tunnel{Target: "rdg.internal.example:443", Kind: "forward", Forward: "rdg", Action: "upstream", Upstream: "gateway", Source: "local", AgeS: 3700, Up: 1 << 20, Down: 2 << 20},
	)
	f.be.status.Counters[stats.ForwardsActive] = 2
	f.be.mu.Unlock()
	record(f.be.st, fwdKey("", "rdg.internal.example", "local"), 1204, true, false, 40<<10, 2<<20)
	record(f.be.st, fwdKey("rdg", "rdg.internal.example", "local"), 1012, true, false, 44<<10, 2<<20)
	record(f.be.st, fwdKey("rdg", "rdg.internal.example", "local"), 2, true, true, 0, 0)
	record(f.be.st, fwdKey("rdg-lan", "rdg.internal.example", "remote"), 190, true, false, 32<<10, 1<<20)
	record(f.be.st, fwdKey("old", "old.internal.example", "local"), 14, true, false, 1<<20, 20<<20)
	flush(f.t, f.be.st)
}

// fwdKey is the key of a forward's connections to host through the
// gateway by rule restricted; an empty name keys CONNECT tunnels.
func fwdKey(name, host, source string) stats.RowKey {
	return stats.RowKey{Host: host, Action: "upstream", Upstream: "gateway", Rule: "restricted", Source: source, Forward: name}
}

// fwdRowRE matches a row of the Forwards page: its name and its last 24
// hours.
var fwdRowRE = regexp.MustCompile(`(?s)<li class="(ent fwd[^"]*)">.*?class="e-name"[^>]*>([^<]+)<.*?<div class="r-traffic">(.*?)</div>\n(?:<span|<details) class="r-menu`)

// fwdTraffic returns the rows of the Forwards page as "name: traffic",
// with " (removed)" after a removed listener's name.
func fwdTraffic(body string) []string {
	var out []string
	for _, m := range fwdRowRE.FindAllStringSubmatch(body, -1) {
		name := m[2]
		if strings.Contains(m[1], "removed") {
			name += " (removed)"
		}
		out = append(out, name+": "+textOf(m[3]))
	}
	return out
}

// forwardForm loads the forward editor at path and returns its form.
func (p *pipeline) forwardForm(path string) url.Values {
	p.t.Helper()
	return formByID(p.t, p.get(path), "forward-form")
}

// TestAdminForwards checks RU1 of design 0013 (D14) and A13 of design
// 0005: the Forwards page lists each forward with its listener's state,
// bound, retrying, removed, or starting at the next start, which clients
// reach it, the route that the rules give its target for the listener's
// class with the rule, a blocked target, the open connections and their
// bytes, and the forward's own last 24 hours, so that two forwards to one
// target show their own numbers, with a removed listener's totals only
// while no entry of the file has its name, and a menu item for its
// hosts; the editor adds, edits, renames, and deletes forwards through
// review and apply, with the restart notice for a new listener, D15's
// advice in the editor and the review, the rename's notice about
// statistics, and the delete's last 24 hours; the validator's messages go
// under their fields; the live check shows the route that the draft
// gets; "Test the target" explains the forward as cuttle explain
// --forward does; and without statistics the page says so.
func TestAdminForwards(t *testing.T) {
	p := newPipeline(t)
	p.f.withForwards()
	body := p.get("/forwards")
	checkMarkup(t, "forwards", body, true, "/forwards")
	for _, want := range []string{
		`<a class="e-name" href="/forwards/rdg" data-fragment="forward-editor">rdg</a><span class="e-note">Windows App on this machine</span>`,
		`<span class="state bound">Bound since 09:00</span>`, `Clients on this Mac`,
		`<span class="state retrying">Retrying every 30 s</span><span class="hint">listen tcp 192.0.2.20:18443: bind: can&#39;t assign requested address</span>`,
		`Remote clients that <a href="/remote">proxy.remote.sources</a> allows`,
		`<span class="badge restart">Restart</span><span class="hint">Starts listening at the next start.</span>`,
		`<span class="state removed">Removed</span><span class="hint">Its listener closes new connections until the next start.</span>`,
		`<span class="badge upstream"><span class="sw"></span>upstream <b>gateway</b></span><span class="via">rule <a class="name-code" href="/rules/restricted">restricted</a> (#2), for local clients</span>`,
		`rule <a class="name-code" href="/rules/restricted">restricted</a> (#2), for remote clients`,
		// The route for the listener's class: a local client would go
		// direct by the default.
		`<span class="badge block"><span class="sw"></span>block</span><span class="via"><span class="name-code">remote-default</span>, for remote clients</span><p class="wrn">Every connection is closed.</p>`,
		`<span class="open-n">2 connections</span><span class="hint">4.0 MiB up, 90.0 MiB down</span>`,
		"4 forwards, 2 open connections", `<span class="meta">Traffic: last 24 hours</span>`, `<span>Last 24 hours</span>`,
		`<a role="menuitem" href="/domains?forward=rdg&amp;window=24h"><svg`,
		`href="/rules?forward=rdg&amp;source=local&amp;test=rdg.internal.example%3A443"`, "Test the target",
		"Forward only to services that use TLS for their own name or authenticate their clients",
		`<span class="sr">Warnings: target: www.example.com:443 is blocked for a remote client of this listener (rule remote-default); every connection to it will be closed</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("forwards page lacks %q", want)
		}
	}
	if strings.Count(body, `form="fwddel-`) != 4 {
		t.Errorf("Delete… on %d rows, want the 4 of the file", strings.Count(body, `form="fwddel-`))
	}
	if n := strings.Count(body, "Hosts in the last 24 hours</a>"); n != 4 {
		t.Errorf("Hosts in the last 24 hours on %d rows, want the 4 of the file", n)
	}
	// Each forward's own last 24 hours: rdg and rdg-lan share a target
	// but not their numbers, and neither counts the CONNECT tunnels to
	// it; ssh-build and trap have zeros; old's listener shows its name's.
	traffic := strings.Join(fwdTraffic(body), "\n")
	if want := strings.Join([]string{
		"rdg: Last 24 hours: 1,014 conn 2.0 GiB 2 failed",
		"rdg-lan: Last 24 hours: 190 conn 195.9 MiB",
		"ssh-build: Last 24 hours: 0 conn 0 B",
		"trap: Last 24 hours: 0 conn 0 B",
		"old (removed): Last 24 hours: 14 conn 294.0 MiB",
	}, "\n"); traffic != want {
		t.Errorf("last 24 hours:\n%s\nwant\n%s", traffic, want)
	}
	if !strings.Contains(body, `<div class="r-fail">2 failed</div>`) || strings.Contains(body, "all connections to the target") {
		t.Error("the failures of rdg, or the old note on target traffic")
	}
	// A removed listener whose name an entry of the file has shows no
	// totals, so that the name's never show twice.
	p.f.be.mu.Lock()
	p.f.be.status.Forwards = append(p.f.be.status.Forwards,
		control.Forward{Name: "rdg", Listen: "127.0.0.1:8444", Target: "rdg.internal.example:443", State: "removed", Since: p.f.clock.Now().Add(-3 * time.Hour)})
	p.f.be.mu.Unlock()
	if got := fwdTraffic(p.get("/forwards")); len(got) != 6 || got[0] != "rdg: Last 24 hours: 1,014 conn 2.0 GiB 2 failed" || got[5] != "rdg (removed): " {
		t.Errorf("a removed listener of a name in the file:\n%s", strings.Join(got, "\n"))
	}
	p.f.be.mu.Lock()
	p.f.be.status.Forwards = p.f.be.status.Forwards[:4]
	p.f.be.mu.Unlock()
	// The removed listener has no menu, and its row strikes the name.
	if !strings.Contains(body, `<li class="ent fwd removed">`) || strings.Contains(body, `href="/forwards/old"`) {
		t.Error("the removed listener's row")
	}

	// Add, through review and apply: a new listener needs a restart, and
	// the review repeats D15's advice.
	editor := p.get("/forwards/new")
	checkMarkup(t, "new forward", editor, true, "/forwards")
	for _, want := range []string{`<label for="f-listen">Listen <span class="badge restart">Restart</span></label>`,
		"Each connection to this address goes to the target, routed by the rules as a CONNECT to it. Clients must trust the target, not cuttle.",
		`<div class="notice caution" id="target-advice">`, fwdAdvice} {
		if !strings.Contains(editor, want) {
			t.Errorf("new forward editor lacks %q", want)
		}
	}
	form := with(formByID(t, editor, "forward-form"), "name", "rdg-alt", "listen", "127.0.0.1:18445", "dest", "rdg.internal.example:443", "note", "A second port")
	want := p.docEdit(func(d *config.Doc) {
		d.AddForward(config.DocForward{Name: "rdg-alt", Listen: "127.0.0.1:18445", Target: "rdg.internal.example:443", Note: config.Some("A second port")})
	})
	review := p.review(form, http.StatusOK)
	if got := applyForm(t, review).Get("text"); got != want {
		t.Fatalf("new forward:\n%s\nwant\n%s", got, want)
	}
	text := textOf(review)
	for _, want := range []string{"Review: add forward rdg-alt", "Forward rdg-alt added", "forward changes apply at the next start.", fwdAdvice} {
		if !strings.Contains(text, want) {
			t.Errorf("add review lacks %q:\n%s", want, mainText(review))
		}
	}
	res := p.apply(review)
	if loc := res.Header.Get("Location"); loc != "/forwards" || p.file() != want {
		t.Fatalf("after apply: %s\n%s", loc, p.file())
	}

	// Edit: a changed target repeats the advice; the editor of an
	// existing forward shows its route.
	editor = p.get("/forwards/rdg-alt")
	if !strings.Contains(editor, `<div class="route-now" id="target-route" aria-live="polite"><span>Route now:</span><span class="badge upstream">`) {
		t.Errorf("the editor does not show the route now:\n%s", mainText(editor))
	}
	form = with(formByID(t, editor, "forward-form"), "dest", "build.internal.example:22")
	review = p.review(form, http.StatusOK)
	if text := textOf(review); !strings.Contains(text, "Forward rdg-alt: target rdg.internal.example:443 → build.internal.example:22") ||
		!strings.Contains(text, fwdAdvice) {
		t.Errorf("edit review:\n%s", mainText(review))
	}
	// A note alone does not repeat the advice.
	review = p.review(with(formByID(t, editor, "forward-form"), "note", "Changed"), http.StatusOK)
	if text := textOf(review); !strings.Contains(text, "Forward rdg-alt: note changed") || strings.Contains(text, fwdAdvice) ||
		strings.Contains(text, "Statistics keep traffic") {
		t.Errorf("note review:\n%s", mainText(review))
	}
	// A rename says that statistics keep traffic by forward name.
	review = p.review(with(formByID(t, editor, "forward-form"), "name", "rdg-new"), http.StatusOK)
	if text := textOf(review); !strings.Contains(text, "Statistics keep traffic by forward name, so forward rdg-new shows no traffic until connections reach it under its new name.") ||
		strings.Contains(text, fwdAdvice) {
		t.Errorf("rename review:\n%s", mainText(review))
	}

	// The live check of a draft answers the field issues and the route
	// that the draft gets now; a blocked target gets the validator's
	// warning under Target.
	res, frag := p.fragment("/config/draft", with(formByID(t, p.get("/forwards/new"), "forward-form"), "intent", "check",
		"name", "probe", "listen", "127.0.0.1:18446", "dest", "pixel.example.com:443"))
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(frag, `<div class="stack" data-block="forward-issues">`) ||
		!strings.Contains(frag, `<div hidden data-route-now><span>Route now:</span><span class="badge block">`) ||
		!strings.Contains(frag, "pixel.example.com:443 is blocked for a local client of this listener (rule ads)") {
		t.Errorf("live check: %d\n%s", res.StatusCode, frag)
	}

	// Validator messages under their fields, and nothing written.
	before := p.file()
	form = with(formByID(t, p.get("/forwards/new"), "forward-form"), "name", "RDG", "listen", "0.0.0.0:443", "dest", "rdg.internal.example")
	review = p.review(form, http.StatusUnprocessableEntity)
	for id, msg := range map[string]string{
		"f-name":   `"RDG" does not match ^[a-z][a-z0-9-]{0,31}$`,
		"f-listen": `"0.0.0.0:443" is a wildcard address; listen on explicit addresses only`,
		"f-dest":   `"rdg.internal.example" is not host:port`,
	} {
		slot := review[strings.Index(review, `id="`+id+`-issues"`):]
		slot = slot[:strings.Index(slot, "</div>")]
		if !strings.Contains(textOf(slot), msg) {
			t.Errorf("%s: %q not under its field:\n%s", id, msg, slot)
		}
		if !strings.Contains(review, `href="#`+id+`"`) {
			t.Errorf("%s: no link in the error summary", id)
		}
	}
	if p.file() != before {
		t.Fatal("a refused review wrote the file")
	}

	// Delete, from the list's menu: the review gives the forward's last
	// 24 hours.
	record(p.f.be.st, fwdKey("rdg-alt", "rdg.internal.example", "local"), 1, true, false, 1<<10, 2<<10)
	flush(t, p.f.be.st)
	body = p.get("/forwards")
	del := formByID(t, body, "fwddel-4")
	if del.Get("op") != opForwardDelete || del.Get("target") != "rdg-alt" {
		t.Fatalf("delete form %v", del)
	}
	review = p.review(del, http.StatusOK)
	if text := textOf(review); !strings.Contains(text, "Forward rdg-alt removed") ||
		!strings.Contains(text, "This forward accepted 1 connection (3.0 KiB) in the last 24 hours. Open connections continue. Until the next start its listener stays open and closes each new connection.") {
		t.Errorf("delete review:\n%s", mainText(review))
	}
	p.apply(review)
	if strings.Contains(p.file(), "rdg-alt") {
		t.Fatalf("after delete:\n%s", p.file())
	}
	// The delete notice counts the open connections of a bound listener.
	review = p.review(formByID(t, p.get("/forwards"), "fwddel-0"), http.StatusOK)
	if !strings.Contains(textOf(review), "This forward accepted 1,014 connections (2.0 GiB) in the last 24 hours. Open connections continue; 2 are open now.") {
		t.Errorf("delete review of rdg:\n%s", mainText(review))
	}

	// "Test the target" explains the forward with its listener's class,
	// as cuttle explain --forward does: kind forward, no port policy.
	body = p.get("/rules?forward=rdg-lan&source=remote&test=" + url.QueryEscape("rdg.internal.example:443"))
	res2 := resultRE.FindStringSubmatch(body)
	if res2 == nil || !strings.Contains(textOf(res2[2]), "rdg.internal.example:443 (forward rdg-lan, remote client)") ||
		!strings.Contains(res2[2], `<span class="badge upstream">`) {
		t.Errorf("Test the target:\n%s", mainText(body))
	}

	// The editor without the script is a page; an unknown name is 404.
	if res := p.b.doWith(p.h, req{method: http.MethodGet, path: "/forwards/nope"}); res.StatusCode != http.StatusNotFound {
		t.Errorf("unknown forward: %d", res.StatusCode)
	}
	fragRes := p.b.doWith(p.h, req{method: http.MethodGet, path: "/forwards/rdg", header: http.Header{"Cuttle-Fragment": {"1"}}})
	if fb := bodyOf(t, fragRes); !strings.HasPrefix(fb, `<div class="up-editor" data-block="forward-editor">`) || !strings.Contains(fb, `<h2 id="editor-h">Edit forward`) {
		t.Errorf("editor fragment:\n%s", fb)
	}

	// Without statistics, the toolbar says so, and the rows, the menus,
	// and the delete's review leave the traffic out.
	p.f.be.mu.Lock()
	p.f.be.st = nil
	p.f.be.mu.Unlock()
	body = p.get("/forwards")
	if !strings.Contains(body, `<span class="meta">Statistics unavailable</span>`) || strings.Contains(body, "Hosts in the last 24 hours") ||
		strings.Contains(body, "Last 24 hours: ") {
		t.Errorf("forwards without statistics:\n%s", mainText(body))
	}
	review = p.review(formByID(t, body, "fwddel-0"), http.StatusOK)
	if text := textOf(review); strings.Contains(text, "This forward accepted") || !strings.Contains(text, "Open connections continue; 2 are open now.") {
		t.Errorf("delete review without statistics:\n%s", mainText(review))
	}
}

// fwdLinkRE matches a name of the overview's Forwards table.
var fwdLinkRE = regexp.MustCompile(`<a class="name-code" href="([^"]+)" aria-label="Hosts of forward ([^"]+) in the domain table">`)

// TestAdminForwardTraffic checks A11 and A12 of design 0005 (D9): the
// overview's Forwards table lists the forwards with rows in the window
// and those of the running configuration, with their connections,
// failures, bytes, and targets, "Not in the configuration" for a name it
// no longer has and zeros for an idle one, by bytes, then connections,
// then name, each name linking to its hosts over the same window, and is
// absent without forwards and forward rows and without statistics; the
// domains page filters by forward, says so with a link that drops the
// filter, keeps the filter in the presets and the form, offers the
// configured forwards, a name that only the window's rows have, and a
// requested name, refuses a malformed name with 400 and the reason, and
// has no Forward select when nothing names a forward.
func TestAdminForwardTraffic(t *testing.T) {
	p := newPipeline(t)
	// Without forwards and forward rows: no section, no select.
	if body := p.get("/"); strings.Contains(body, `id="fwds-h"`) {
		t.Error("the overview shows forwards without any")
	}
	body := p.get("/domains")
	if strings.Contains(body, `id="f-forward"`) || !strings.Contains(body, "Hosts by route, rule, source, and interface, ordered by bytes.") {
		t.Errorf("domains without forwards:\n%s", mainText(body))
	}

	p.f.withForwards()
	body = p.get("/")
	i := strings.Index(body, `<h2 id="fwds-h">Forwards</h2>`)
	if i < 0 || i < strings.Index(body, `<h2 id="ifaces-h">`) || i > strings.Index(body, `aria-label="States and configuration"`) {
		t.Fatalf("the overview's Forwards section, after the interfaces and before the states:\n%s", mainText(body))
	}
	section := body[i:]
	section = section[:strings.Index(section, "</section>")]
	if !strings.Contains(section, "<p>Connections each forward accepted, by its name. Their bytes also count in their routes above.</p>") {
		t.Errorf("the section's line:\n%s", section)
	}
	var got []string
	for _, r := range rows(section)[1:] {
		got = append(got, strings.Join(r, " | "))
	}
	want := []string{
		"rdg | rdg.internal.example:443 | 1,014 | 2 | 43.5 MiB | 2.0 GiB | ",
		"old | Not in the configuration | 14 | 0 | 14.0 MiB | 280.0 MiB | ",
		"rdg-lan | rdg.internal.example:443 | 190 | 0 | 5.9 MiB | 190.0 MiB | ",
		"ssh-build | build.internal.example:22 | 0 | 0 | 0 B | 0 B | ",
		"trap | www.example.com:443 | 0 | 0 | 0 B | 0 B | ",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("the Forwards table:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	links := fwdLinkRE.FindAllStringSubmatch(section, -1)
	if len(links) != 5 || links[0][1] != "/domains?forward=rdg&amp;window=24h" || links[1][2] != "old" {
		t.Errorf("the names' links: %q", links)
	}
	for _, c := range []string{`<td class="barcol"><span class="bar"><i class="w20"></i></span></td>`, `<td data-label="Target"><span class="muted">Not in the configuration</span></td>`} {
		if !strings.Contains(section, c) {
			t.Errorf("the Forwards table lacks %q", c)
		}
	}
	// The links keep the window.
	if body := p.get("/?window=1h"); !strings.Contains(body, `href="/domains?forward=rdg-lan&amp;window=1h"`) {
		t.Errorf("1h links:\n%s", mainText(body))
	}

	// The domains page filters by forward: the forward's rows alone,
	// not the CONNECT tunnels to the same host.
	body = p.get("/domains?forward=rdg")
	if h := hosts(body); len(h) != 1 || h[0] != "rdg.internal.example" || !hasRow(body, "1", "rdg.internal.example", "upstream gateway", "restricted", "1,014", "2") {
		t.Errorf("forward rdg: %v\n%s", h, mainText(body))
	}
	for _, want := range []string{
		"Hosts by route, rule, source, interface, and forward, ordered by bytes.",
		`<p class="meta">Accepted by forward <code>rdg</code> only. <a href="/domains?">Show all traffic</a></p>`,
		`<option value="">all traffic</option><option value="rdg" selected>rdg</option><option value="rdg-lan">rdg-lan</option><option value="ssh-build">ssh-build</option><option value="trap">trap</option><option value="old">old</option></select>`,
		`<a href="/domains?forward=rdg&amp;interface=all&amp;route=all&amp;source=all&amp;window=7d">7d</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("forward rdg lacks %q", want)
		}
	}
	if body := p.get("/domains"); !hasRow(body, "1", "rdg.internal.example", "upstream gateway", "restricted", "2,408") ||
		!strings.Contains(body, `<option value="" selected>all traffic</option>`) || strings.Contains(body, "Accepted by forward") {
		t.Errorf("all traffic:\n%s", mainText(body))
	}
	// The link that drops the filter keeps the others.
	body = p.get("/domains?forward=rdg-lan&source=remote&window=1h&rule=restricted")
	if h := hosts(body); len(h) != 1 || !strings.Contains(body, `<a href="/domains?rule=restricted&amp;source=remote&amp;window=1h">Show all traffic</a>`) {
		t.Errorf("forward rdg-lan: %v\n%s", h, mainText(body))
	}
	// A requested name that neither the configuration nor the window has
	// stays in the select, and selects nothing.
	body = p.get("/domains?forward=gone")
	if hosts(body) != nil || !strings.Contains(body, `<option value="old">old</option><option value="gone" selected>gone</option></select>`) {
		t.Errorf("forward gone:\n%s", mainText(body))
	}
	for q, reason := range map[string]string{
		"RDP": `unknown forward &#34;RDP&#34;; use a forward&#39;s name`, "-x": `unknown forward &#34;-x&#34;`,
		strings.Repeat("a", 33): `unknown forward &#34;` + strings.Repeat("a", 33) + `&#34;`,
	} {
		res := p.b.doWith(p.h, req{method: http.MethodGet, path: "/domains?forward=" + url.QueryEscape(q)})
		if body := bodyOf(t, res); res.StatusCode != http.StatusBadRequest || !strings.Contains(body, reason) {
			t.Errorf("forward=%s: %d\n%s", q, res.StatusCode, mainText(body))
		}
	}

	// The names that only the window's rows have: without forwards in
	// the running configuration, the select offers them by name, and the
	// overview lists them alone.
	cfg, _ := config.ParseFor([]byte(exampleConfig), p.f.be.path, sysx.Darwin)
	if cfg == nil {
		t.Fatal("exampleConfig does not parse")
	}
	p.f.be.mu.Lock()
	p.f.be.cfg = cfg
	p.f.be.mu.Unlock()
	if body := p.get("/domains"); !strings.Contains(body, `<option value="" selected>all traffic</option><option value="old">old</option><option value="rdg">rdg</option><option value="rdg-lan">rdg-lan</option></select>`) {
		t.Errorf("names of the window's rows:\n%s", mainText(body))
	}
	if links := fwdLinkRE.FindAllStringSubmatch(p.get("/"), -1); len(links) != 3 {
		t.Errorf("the overview without a configuration: %q", links)
	}

	// Without statistics: no section.
	p.f.be.mu.Lock()
	p.f.be.st = nil
	p.f.be.mu.Unlock()
	if body := p.get("/"); strings.Contains(body, `id="fwds-h"`) {
		t.Error("the overview shows forwards without statistics")
	}
}

// TestAdminForwardsEmpty checks the empty state and the read-only state
// of the Forwards page (design 0013 D14, 0009 D3.13).
func TestAdminForwardsEmpty(t *testing.T) {
	p := newPipeline(t)
	body := p.get("/forwards")
	if !strings.Contains(body, "<h3>No forwards</h3><p>Add one to pass a TCP port, such as an RD Gateway's, through the chain.</p>") {
		t.Errorf("empty state:\n%s", mainText(body))
	}
	p.f.withForwards()
	if err := os.WriteFile(p.f.be.path, []byte(forwardsConfig+"\n[[forward]]\nname = \"broken\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	body = p.get("/forwards")
	if strings.Contains(body, `form="fwddel-`) || strings.Contains(body, "/forwards/new") || !strings.Contains(body, ">View</a>") {
		t.Errorf("read-only forwards page offers changes:\n%s", mainText(body))
	}
}
