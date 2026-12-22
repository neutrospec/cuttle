package admin

import (
	"context"
	"fmt"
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

// withForwardHistory adds statistics of earlier hours to withForwards:
// ssh-build has 1 connection in the current hour, 2 more 3 hours ago, 4
// more 3 days ago, and 8 more, 3 of them failed, 20 days ago, the last
// to a second host, each of 1 KiB up and 2 KiB down; and rdg, rdg-lan,
// and old have rows 20 days ago, rdg enough for a five-digit count.
func (f *fixture) withForwardHistory() {
	f.t.Helper()
	at := func(ago time.Duration, rec func(st *stats.Stats)) {
		f.clock.Add(-ago)
		rec(f.be.st)
		flush(f.t, f.be.st)
		f.clock.Add(ago)
	}
	const day = 24 * time.Hour
	build := fwdKey("ssh-build", "build.internal.example", "local")
	at(0, func(st *stats.Stats) { record(st, build, 1, true, false, 1<<10, 2<<10) })
	at(3*time.Hour, func(st *stats.Stats) { record(st, build, 2, true, false, 1<<10, 2<<10) })
	at(3*day, func(st *stats.Stats) { record(st, build, 4, true, false, 1<<10, 2<<10) })
	at(20*day, func(st *stats.Stats) {
		old := fwdKey("ssh-build", "build-old.internal.example", "local")
		record(st, old, 5, true, false, 1<<10, 2<<10)
		record(st, old, 3, true, true, 1<<10, 2<<10)
		record(st, fwdKey("rdg", "rdg.internal.example", "local"), 26050, true, false, 0, 2<<20)
		record(st, fwdKey("rdg", "rdg.internal.example", "local"), 36, true, true, 0, 0)
		record(st, fwdKey("rdg-lan", "rdg.internal.example", "remote"), 4, true, false, 0, 100<<20)
		record(st, fwdKey("old", "old.internal.example", "local"), 1, true, false, 0, 6<<20)
	})
}

// fwdKey is the key of a forward's connections to host through the
// gateway by rule restricted; an empty name keys CONNECT tunnels.
func fwdKey(name, host, source string) stats.RowKey {
	return stats.RowKey{Host: host, Action: "upstream", Upstream: "gateway", Rule: "restricted", Source: source, Forward: name}
}

// fwdRowRE matches a row of the Forwards page: its name and its traffic.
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
// bytes, and, without a window chosen, the forward's own last 24 hours,
// so that two forwards to one target show their own numbers, with a
// removed listener's totals only while no entry of the file has its name,
// a menu item for its hosts, and the window with its start above the
// column; the editor adds, edits, renames, and deletes forwards through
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
		"4 forwards, 2 open connections", `<span class="meta">Traffic: last 24 hours, since 2026-11-24 13:00</span>`, `<span>Last 24 hours</span>`,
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

// presetsRE matches the presets control.
var presetsRE = regexp.MustCompile(`<nav class="seg sm" aria-label="Window">(.*?)</nav>`)

// fwdPresets is the presets control of the Forwards page with current
// marked, or no preset for "".
func fwdPresets(current string) string {
	var b strings.Builder
	for _, p := range stats.Presets {
		b.WriteString(`<a href="/forwards?window=` + p + `"`)
		if p == current {
			b.WriteString(` aria-current="true"`)
		}
		b.WriteString(">" + p + "</a>")
	}
	return b.String()
}

// closeStats closes the backend's statistics, so that every query fails.
func (f *fixture) closeStats() {
	f.t.Helper()
	if err := f.be.st.Close(context.Background()); err != nil {
		f.t.Fatal(err)
	}
}

// TestAdminForwardsWindow checks A15 and A16 of design 0005 (0013 D14,
// "Traffic window of the Forwards page"): under each preset, and 24h
// without one, the Forwards page shows the totals of exactly the rows
// inside the window, with the column header, the row label, the toolbar
// line with the window's start in local time, and the row menu's item
// named after it, only the preset in force marked, and a hosts link whose
// rows add up to the forward's figures; two forwards to one target keep
// their own numbers, and a removed listener shows its name's totals only
// while no entry of the file has the name. An unknown preset gets 400
// with the reason and the list without traffic; a date range is ignored;
// without forwards or without statistics the control is absent, and after
// a failed query it stays; and the other configuration pages keep their
// 24 hours.
func TestAdminForwardsWindow(t *testing.T) {
	p := newPipeline(t)
	// Without forwards the page has no toolbar and no control.
	body := p.get("/forwards?window=7d")
	if presetsRE.MatchString(body) || strings.Contains(body, "t-window") || !strings.Contains(body, "<h3>No forwards</h3>") {
		t.Errorf("the empty state shows a window:\n%s", mainText(body))
	}

	p.f.withForwards()
	p.f.withForwardHistory()
	// Five minutes into the hour, a preset still starts on the hour.
	p.f.clock.Add(5 * time.Minute)
	windows := []struct {
		preset, label, since string
		// build is ssh-build's connections, KiB, and failures; rows are
		// the figures of the other forwards.
		build            [3]int
		figures          string
		rdg, lan, oldRow string
	}{
		{"1h", "Last hour", "2026-11-25 12:00", [3]int{1, 3, 0}, "1 conn 3.0 KiB", "1,014 conn 2.0 GiB 2 failed", "190 conn 195.9 MiB", "14 conn 294.0 MiB"},
		{"24h", "Last 24 hours", "2026-11-24 13:00", [3]int{3, 9, 0}, "3 conn 9.0 KiB", "1,014 conn 2.0 GiB 2 failed", "190 conn 195.9 MiB", "14 conn 294.0 MiB"},
		{"7d", "Last 7 days", "2026-11-18 13:00", [3]int{7, 21, 0}, "7 conn 21.0 KiB", "1,014 conn 2.0 GiB 2 failed", "190 conn 195.9 MiB", "14 conn 294.0 MiB"},
		{"30d", "Last 30 days", "2026-10-26 13:00", [3]int{15, 45, 3}, "15 conn 45.0 KiB 3 failed", "27,100 conn 52.9 GiB 38 failed", "194 conn 595.9 MiB", "15 conn 300.0 MiB"},
	}
	wantRows := func(i int) string {
		w := windows[i]
		l := w.label + ": "
		return strings.Join([]string{"rdg: " + l + w.rdg, "rdg-lan: " + l + w.lan, "ssh-build: " + l + w.figures,
			"trap: " + l + "0 conn 0 B", "old (removed): " + l + w.oldRow}, "\n")
	}
	for i, w := range windows {
		body := p.get("/forwards?window=" + w.preset)
		checkMarkup(t, "forwards "+w.preset, body, true, "/forwards")
		if got := strings.Join(fwdTraffic(body), "\n"); got != wantRows(i) {
			t.Errorf("%s:\n%s\nwant\n%s", w.preset, got, wantRows(i))
		}
		name := strings.ToLower(w.label)
		for _, want := range []string{
			`<span>Open now</span><span>` + w.label + `</span>`,
			`<div class="t-window"><span class="meta">Traffic: ` + name + `, since ` + w.since + `</span><nav`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s lacks %q", w.preset, want)
			}
		}
		if m := presetsRE.FindAllStringSubmatch(body, -1); len(m) != 1 || m[0][1] != fwdPresets(w.preset) {
			t.Errorf("%s: presets %q, want %q", w.preset, m, fwdPresets(w.preset))
		}
		// Every other name of a window is absent.
		for _, o := range windows {
			if o.preset != w.preset && (strings.Contains(body, o.label) || strings.Contains(body, strings.ToLower(o.label))) {
				t.Errorf("%s names the window %q", w.preset, o.label)
			}
		}
		if n := strings.Count(body, "Hosts in the "+name+"</a>"); n != 4 {
			t.Errorf("%s: Hosts in the %s on %d rows, want the 4 of the file", w.preset, name, n)
		}
		// The menu's hosts add up to the row's figures.
		href := "/domains?forward=ssh-build&window=" + w.preset
		if !strings.Contains(body, `<a role="menuitem" href="`+strings.ReplaceAll(href, "&", "&amp;")+`">`) {
			t.Errorf("%s lacks the hosts link %s", w.preset, href)
		}
		var sum [3]int
		for _, r := range rows(p.get(href)) {
			if len(r) < 8 || r[1] == "Host" {
				continue
			}
			var conns, failed int
			var up, down float64
			if _, err := fmt.Sscanf(r[4]+" "+r[5]+" "+r[6]+" "+r[7], "%d %d %f KiB %f KiB", &conns, &failed, &up, &down); err != nil {
				t.Fatalf("%s: domain row %q: %v", w.preset, r, err)
			}
			sum[0], sum[1], sum[2] = sum[0]+conns, sum[1]+int(up+down), sum[2]+failed
		}
		if sum != w.build {
			t.Errorf("%s: the hosts of ssh-build add up to %v, want %v", w.preset, sum, w.build)
		}
	}
	// Without a preset, and with an empty one, the default; a date range
	// is ignored, complete or not.
	for _, q := range []string{"", "?window=", "?from=2026-11-01&to=2026-11-02", "?from=2026-11-01", "?window=24h&from=2026-11-01&to=2026-11-02"} {
		body := p.get("/forwards" + q)
		if got := strings.Join(fwdTraffic(body), "\n"); got != wantRows(1) {
			t.Errorf("/forwards%s:\n%s\nwant\n%s", q, got, wantRows(1))
		}
		if m := presetsRE.FindStringSubmatch(body); m == nil || m[1] != fwdPresets("24h") {
			t.Errorf("/forwards%s: presets %q", q, m)
		}
	}
	// A removed listener whose name an entry of the file has.
	p.f.be.mu.Lock()
	p.f.be.status.Forwards = append(p.f.be.status.Forwards,
		control.Forward{Name: "rdg", Listen: "127.0.0.1:8444", Target: "rdg.internal.example:443", State: "removed", Since: p.f.clock.Now().Add(-3 * time.Hour)})
	p.f.be.mu.Unlock()
	if got := strings.Join(fwdTraffic(p.get("/forwards?window=30d")), "\n"); got != wantRows(3)+"\nrdg (removed): " {
		t.Errorf("a removed listener of a name in the file under 30d:\n%s", got)
	}
	p.f.be.mu.Lock()
	p.f.be.status.Forwards = p.f.be.status.Forwards[:4]
	p.f.be.mu.Unlock()
	// The start is in the server's local time.
	loc := p.f.s.loc
	p.f.s.loc = time.FixedZone("UTC+2", 2*60*60)
	if body := p.get("/forwards?window=1h"); !strings.Contains(body, "Traffic: last hour, since 2026-11-25 14:00<") {
		t.Errorf("the start two hours east of UTC:\n%s", mainText(body))
	}
	p.f.s.loc = loc

	// An unknown preset: 400 with the reason as the first banner, and the
	// list without traffic.
	res := p.b.doWith(p.h, req{method: http.MethodGet, path: "/forwards?window=2h"})
	body = bodyOf(t, res)
	checkMarkup(t, "forwards 2h", body, true, "/forwards")
	banners := body[strings.Index(body, `<div class="banners">`):]
	if res.StatusCode != http.StatusBadRequest || !strings.HasPrefix(banners, `<div class="banners"><div class="banner error" role="alert">`) ||
		!strings.Contains(banners[:strings.Index(banners, "</strong>")], `unknown window &#34;2h&#34;; use 1h, 24h, 7d, or 30d`) {
		t.Errorf("window=2h: %d\n%s", res.StatusCode, mainText(body))
	}
	if got := strings.Join(fwdTraffic(body), "\n"); got != "rdg: \nrdg-lan: \nssh-build: \ntrap: \nold (removed): " {
		t.Errorf("window=2h shows figures:\n%s", got)
	}
	for _, want := range []string{`<span>Open now</span><span>Traffic</span>`, `<div class="t-window"><nav`, `<span class="state bound">Bound since 09:00</span>`,
		`<span class="state retrying">Retrying every 30 s</span>`, `<span class="open-n">2 connections</span>`, `href="/forwards/rdg" data-fragment`} {
		if !strings.Contains(body, want) {
			t.Errorf("window=2h lacks %q", want)
		}
	}
	if strings.Contains(body, "Hosts in the") || strings.Contains(body, "Traffic: ") {
		t.Errorf("window=2h names a window:\n%s", mainText(body))
	}
	if m := presetsRE.FindStringSubmatch(body); m == nil || m[1] != fwdPresets("") {
		t.Errorf("window=2h: presets %q", m)
	}

	// The other configuration pages have no window.
	for _, path := range []string{"/rules?window=7d", "/upstreams?window=7d"} {
		if body := p.get(path); !strings.Contains(body, "Traffic: last 24 hours<") || presetsRE.MatchString(body) {
			t.Errorf("%s:\n%s", path, mainText(body))
		}
	}

	// After a failed query the reason shows and the control stays, so
	// that a shorter window can be chosen.
	p.f.closeStats()
	body = p.get("/forwards?window=30d")
	if !strings.Contains(body, `<span class="meta">Statistics unavailable: the query failed</span>`) || strings.Contains(body, "Hosts in the") ||
		strings.Contains(strings.Join(fwdTraffic(body), "\n"), "conn") {
		t.Errorf("after a failed query:\n%s", mainText(body))
	}
	if m := presetsRE.FindStringSubmatch(body); m == nil || m[1] != fwdPresets("30d") {
		t.Errorf("after a failed query: presets %q", m)
	}
	// Without statistics there is no control.
	p.f.be.mu.Lock()
	p.f.be.st = nil
	p.f.be.mu.Unlock()
	body = p.get("/forwards?window=30d")
	if !strings.Contains(body, `<div class="t-window"><span class="meta">Statistics unavailable</span></div>`) || presetsRE.MatchString(body) ||
		strings.Contains(body, "Hosts in the") {
		t.Errorf("without statistics:\n%s", mainText(body))
	}
}

// TestAdminForwardsWindowReturn checks A17 of design 0005 (0013 D14): a
// window other than the default travels through an edit. The links to the
// editor carry it, and the forms of the editor and of Delete… return to
// it through review and apply, a refused draft, a review refused because
// the forward is gone, and an apply refused because the file changed; the
// editor page's Cancel, breadcrumb, "Back to forwards", and Discard keep
// it. The default window has no query, and the editor ignores a value
// that is not a preset. The navigation and the reload banner open the
// default, and a delete's review gives the last 24 hours under any
// window.
func TestAdminForwardsWindowReturn(t *testing.T) {
	p := newPipeline(t)
	const list = "/forwards?window=7d"
	// Both links of the empty state to the editor carry the window.
	if body := p.get(list); strings.Count(body, `href="/forwards/new?window=7d"`) != 2 {
		t.Errorf("the empty state's links:\n%s", mainText(body))
	}
	p.f.withForwards()
	p.f.withForwardHistory()
	returns := func(what string, form url.Values, want string) {
		t.Helper()
		if got := form.Get("return"); got != want {
			t.Errorf("%s returns to %q, want %q", what, got, want)
		}
	}
	applied := func(what, review, want string) {
		t.Helper()
		returns(what+"'s review", applyForm(t, review), want)
		if loc := p.apply(review).Header.Get("Location"); loc != want {
			t.Errorf("%s redirects to %q, want %q", what, loc, want)
		}
	}
	// editor checks an editor page's links back and its Discard.
	editor := func(what, body, back, discard string) {
		t.Helper()
		for _, want := range []string{`<p class="crumbs"><a href="` + back + `">Forwards</a> /</p>`, `<a class="btn" href="` + back + `" data-close>Cancel</a>`,
			`data-guard-discard="` + discard + `"`} {
			if !strings.Contains(body, want) {
				t.Errorf("%s lacks %q", what, want)
			}
		}
		returns(what, formByID(t, body, "forward-form"), back)
	}

	// The list's links carry the window, and its deletes return to it.
	body := p.get(list)
	for _, want := range []string{`<a class="btn primary" href="/forwards/new?window=7d" data-fragment="forward-editor">`,
		`<a class="e-name" href="/forwards/rdg?window=7d" data-fragment="forward-editor">`, `<a role="menuitem" href="/forwards/rdg?window=7d" data-fragment="forward-editor">`} {
		if !strings.Contains(body, want) {
			t.Errorf("%s lacks %q", list, want)
		}
	}
	if m := regexp.MustCompile(`href="/forwards/[^"?]*"`).FindAllString(body, -1); m != nil {
		t.Errorf("%s links to the editor without the window: %q", list, m)
	}
	returns("Delete…", formByID(t, body, "fwddel-0"), list)
	// While the file differs from the running configuration, the banner's
	// Reload now returns to the default window.
	p.write(exampleConfig)
	body = p.get(list)
	if i := strings.Index(body, `action="/config/reload"`); i < 0 || !strings.Contains(body[i:i+400], `name="return" value="/forwards">`) {
		t.Errorf("the reload banner:\n%s", mainText(body))
	}
	p.write(forwardsConfig)

	// Add, edit, and delete, each through review and apply.
	body = p.get("/forwards/new?window=7d")
	editor("the new forward's editor", body, list, "/forwards/new?window=7d")
	fields := []string{"name", "rdg-alt", "listen", "127.0.0.1:18445", "dest", "rdg.internal.example:443"}
	applied("adding", p.review(with(formByID(t, body, "forward-form"), fields...), http.StatusOK), list)
	body = p.get("/forwards/rdg-alt?window=7d")
	editor("the editor", body, list, "/forwards/rdg-alt?window=7d")
	returns("the editor's Delete forward", formByID(t, body, "forward-delete"), list)
	applied("editing", p.review(with(formByID(t, body, "forward-form"), "note", "A second port"), http.StatusOK), list)
	// Back to editing rebuilds the editor from the review's form.
	form := formByID(t, p.get("/forwards/rdg-alt?window=7d"), "forward-form")
	review := p.review(with(form, "note", "Again"), http.StatusOK)
	res, body := p.post("/config/draft", with(applyForm(t, review), "intent", "edit"))
	if res.StatusCode != http.StatusOK {
		t.Fatalf("back to editing: %d\n%s", res.StatusCode, mainText(body))
	}
	editor("back to editing", body, list, "/forwards/rdg-alt?window=7d")
	applied("deleting", p.review(formByID(t, p.get(list), "fwddel-4"), http.StatusOK), list)
	if strings.Contains(p.file(), "rdg-alt") {
		t.Fatalf("after delete:\n%s", p.file())
	}
	// The dialog's editor, as the script loads it.
	res = p.b.doWith(p.h, req{method: http.MethodGet, path: "/forwards/rdg?window=7d", header: http.Header{"Cuttle-Fragment": {"1"}}})
	returns("the dialog's editor", formByID(t, bodyOf(t, res), "forward-form"), list)

	// A refused draft keeps the window: 422 for a new forward, and for an
	// existing one.
	body = p.review(with(formByID(t, p.get("/forwards/new?window=7d"), "forward-form"), "name", "RDG", "listen", "127.0.0.1:18445", "dest", "rdg.internal.example:443"),
		http.StatusUnprocessableEntity)
	editor("a refused new forward", body, list, "/forwards/new?window=7d")
	form = formByID(t, p.get("/forwards/rdg?window=7d"), "forward-form")
	editor("a refused edit", p.review(with(form, "dest", "rdg.internal.example"), http.StatusUnprocessableEntity), list, "/forwards/rdg?window=7d")
	// The file changes between review and apply: 409, and Review again
	// returns to the window.
	review = p.review(with(form, "note", "Mine"), http.StatusOK)
	p.write(strings.Replace(p.file(), `name = "trap"`, "name = \"trap\"\nnote = \"theirs\"", 1))
	res, body = p.post("/config/apply", applyForm(t, review))
	if res.StatusCode != http.StatusConflict || !strings.Contains(body, `<a class="btn quiet" href="`+list+`" data-close>Cancel</a>`) {
		t.Errorf("apply after a change: %d\n%s", res.StatusCode, mainText(body))
	}
	returns("the refused apply", applyForm(t, body), list)
	applied("reviewing again", p.review(applyForm(t, body), http.StatusOK), list)
	// The forward is gone: 409 at the review, whose link reloads the list.
	form = formByID(t, p.get("/forwards/rdg?window=7d"), "forward-form")
	p.write(strings.Replace(p.file(), `name = "rdg"`, `name = "rdg-moved"`, 1))
	body = p.review(with(form, "note", "Late"), http.StatusConflict)
	if !strings.Contains(body, `<a class="btn" href="`+list+`">Reload the page</a>`) {
		t.Errorf("a review of a forward that is gone:\n%s", mainText(body))
	}
	returns("the refused review", applyForm(t, body), list)
	// The page of an unknown forward leads back to the window.
	res = p.b.doWith(p.h, req{method: http.MethodGet, path: "/forwards/rdg?window=7d"})
	if body := bodyOf(t, res); res.StatusCode != http.StatusNotFound || strings.Count(body, `href="`+list+`"`) != 2 {
		t.Errorf("unknown forward: %d\n%s", res.StatusCode, mainText(body))
	}
	p.write(forwardsConfig)

	// The default window has no query.
	for _, path := range []string{"/forwards", "/forwards?window=24h", "/forwards?window="} {
		body := p.get(path)
		for _, want := range []string{`href="/forwards/new" data-fragment`, `<a class="e-name" href="/forwards/rdg" data-fragment`, `<a role="menuitem" href="/forwards/rdg" data-fragment`} {
			if !strings.Contains(body, want) {
				t.Errorf("%s lacks %q", path, want)
			}
		}
		returns("Delete… on "+path, formByID(t, body, "fwddel-0"), "/forwards")
	}
	body = p.get("/forwards/rdg")
	editor("the default window's editor", body, "/forwards", "/forwards/rdg")
	applied("editing in the default window", p.review(with(formByID(t, body, "forward-form"), "note", "Changed"), http.StatusOK), "/forwards")
	// The editor ignores the default and any value that is not a preset.
	for _, q := range []string{"24h", "2h", "", "7d%26x%3D1"} {
		editor("the editor under "+q, p.get("/forwards/rdg?window="+q), "/forwards", "/forwards/rdg")
		editor("the new forward's editor under "+q, p.get("/forwards/new?window="+q), "/forwards", "/forwards/new")
	}

	// The navigation opens the default from every window, and a delete's
	// review gives the last 24 hours: 3 connections, not the hour's 1 or
	// the 15 of 30 days.
	for _, w := range stats.Presets {
		body := p.get("/forwards?window=" + w)
		if n := strings.Count(body, `<a href="/forwards" aria-current="page">`); n != 2 {
			t.Errorf("%s: %d navigation links to the default window, want 2", w, n)
		}
		review := p.review(formByID(t, body, "fwddel-2"), http.StatusOK)
		if text := textOf(review); !strings.Contains(text, "This forward accepted 3 connections (9.0 KiB) in the last 24 hours.") {
			t.Errorf("delete review under %s:\n%s", w, mainText(review))
		}
	}

	// A read-only page shows the forward and leads back to the window.
	p.write(forwardsConfig + "\n[[forward]]\nname = \"broken\"\n")
	if body := p.get(list); !strings.Contains(body, `<a role="menuitem" href="/forwards/rdg?window=7d" data-fragment="forward-editor">`) {
		t.Errorf("read-only list:\n%s", mainText(body))
	}
	if body := p.get("/forwards/rdg?window=7d"); !strings.Contains(body, `<a class="btn" href="`+list+`" data-close>Back to forwards</a>`) {
		t.Errorf("read-only editor:\n%s", mainText(body))
	}
}
