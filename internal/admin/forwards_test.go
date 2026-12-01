package admin

import (
	"net/http"
	"net/url"
	"os"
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
// listener, and old, whose entry a reload removed.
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
	record(f.be.st, stats.RowKey{Host: "rdg.internal.example", Action: "upstream", Upstream: "gateway", Rule: "restricted", Source: "local"},
		1204, true, false, 40<<10, 2<<20)
	flush(f.t, f.be.st)
}

// forwardForm loads the forward editor at path and returns its form.
func (p *pipeline) forwardForm(path string) url.Values {
	p.t.Helper()
	return formByID(p.t, p.get(path), "forward-form")
}

// TestAdminForwards checks RU1 of design 0013 (D14): the Forwards page
// lists each forward with its listener's state, bound, retrying, removed,
// or starting at the next start, which clients reach it, the route that
// the rules give its target for the listener's class with the rule, a
// blocked target, the open connections and their bytes, and the target's
// last 24 hours; the editor adds, edits, and deletes forwards through
// review and apply, with the restart notice for a new listener and D15's
// advice in the editor and the review; the validator's messages go under
// their fields; the live check shows the route that the draft gets; and
// "Test the target" explains the forward as cuttle explain --forward
// does.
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
		"<b>1,204</b> conn", "4 forwards, 2 open connections", "all connections to the target",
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
	if text := textOf(review); !strings.Contains(text, "Forward rdg-alt: note changed") || strings.Contains(text, fwdAdvice) {
		t.Errorf("note review:\n%s", mainText(review))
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

	// Delete, from the list's menu.
	body = p.get("/forwards")
	del := formByID(t, body, "fwddel-4")
	if del.Get("op") != opForwardDelete || del.Get("target") != "rdg-alt" {
		t.Fatalf("delete form %v", del)
	}
	review = p.review(del, http.StatusOK)
	if text := textOf(review); !strings.Contains(text, "Forward rdg-alt removed") ||
		!strings.Contains(text, "Until the next start its listener stays open and closes each new connection.") {
		t.Errorf("delete review:\n%s", mainText(review))
	}
	p.apply(review)
	if strings.Contains(p.file(), "rdg-alt") {
		t.Fatalf("after delete:\n%s", p.file())
	}
	// The delete notice counts the open connections of a bound listener.
	review = p.review(formByID(t, p.get("/forwards"), "fwddel-0"), http.StatusOK)
	if !strings.Contains(textOf(review), "Open connections continue; 2 are open now.") {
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
