package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/config"
	"github.com/neutrospec/cuttle/internal/sysx"
	"github.com/neutrospec/cuttle/internal/testenv"
)

// chromeRules are the rules of the browser check besides loopback: an
// early rule that shadows a later one, and a second rule to move.
const chromeRules = `
[[rule]]
name = "early"
domains = ["shadow.example"]
action = "block"

[[rule]]
name = "second"
domains = ["two.example"]
action = "block"
`

// chromeNewPassword is the password the check changes to.
const chromeNewPassword = "a different and longer passphrase"

// formFlows drives the form flows of design 0009 W26 in a running
// instance with the script: add a rule by pasting three domains into the
// list input, see the live check flag an invalid entry and the live test
// shadowed by an earlier rule, apply and see the toast; reorder two rules
// by keyboard and review once; add an upstream; define an interface from
// the detected table; change the password and stay signed in; and route a
// host from the domains page in four activations, and once more without
// the script. Every flow ends in the file.
func formFlows(t *testing.T, chrome *testenv.Chrome, p *testenv.ChromePage, base, proxyAddr, cfgPath string,
	shoot func(string), clean func(string)) {
	t.Helper()
	// Two blocked requests, so that the domains page has hosts to route
	// once the statistics flush, every 10 s, while the other flows run.
	for _, host := range []string{"route-me.example", "noscript-me.example"} {
		blockedConnect(t, proxyAddr, host+":443")
	}

	eval := func(expr string, v any) {
		t.Helper()
		p.Eval(expr, v)
	}
	wait := func(what, expr string) {
		t.Helper()
		var ok bool
		eval(`new Promise((r) => { const t0 = Date.now(); (function poll() {
			let v = false; try { v = !!(`+expr+`); } catch (e) {}
			if (v || Date.now() - t0 > 8000) r(v); else setTimeout(poll, 50); })(); })`, &ok)
		if !ok {
			t.Fatalf("timed out waiting for %s: %s", what, expr)
		}
	}
	click := func(sel string) {
		t.Helper()
		eval(`(() => { const e = document.querySelector(`+jsString(sel)+`); if (!e) throw new Error("no " + `+jsString(sel)+`); e.click(); return true })()`, nil)
	}
	typeInto := func(sel, value string) {
		t.Helper()
		eval(`(() => { const i = document.querySelector(`+jsString(sel)+`); i.focus(); i.value = `+jsString(value)+`;
			i.dispatchEvent(new Event("input", {bubbles: true})); i.dispatchEvent(new Event("change", {bubbles: true})); return true })()`, nil)
	}
	text := func(sel string) string {
		t.Helper()
		var v string
		eval(`(document.querySelector(`+jsString(sel)+`) || {}).textContent || ""`, &v)
		return strings.Join(strings.Fields(v), " ")
	}
	press := func(key, code string, vk int) {
		t.Helper()
		for _, typ := range []string{"rawKeyDown", "keyUp"} {
			chrome.Call(p.Session, "Input.dispatchKeyEvent", map[string]any{"type": typ, "key": key, "code": code, "windowsVirtualKeyCode": vk}, nil)
		}
	}
	// apply presses Apply changes in the review dialog and returns the
	// toast of the page it returns to.
	apply := func(what string) string {
		t.Helper()
		wait(what+" review", `document.getElementById("review-dialog").open && document.querySelector("#review-dialog .dlg-foot .btn.primary")`)
		shoot("flow-" + what + "-review")
		click("#review-dialog .dlg-foot .btn.primary")
		p.WaitLoad()
		toast := text(".toast")
		if !strings.Contains(toast, "Saved and reloaded") {
			t.Errorf("%s: toast %q", what, toast)
		}
		clean(what)
		return toast
	}
	doc := func() *config.Doc {
		t.Helper()
		data, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		d, _, rep := config.DocOfFor(data, cfgPath, sysx.Darwin)
		if d == nil {
			t.Fatalf("invalid file: %v", rep.Errors)
		}
		return d
	}
	ruleNames := func() string {
		var out []string
		for _, r := range doc().Rules {
			out = append(out, r.Name)
		}
		return strings.Join(out, " ")
	}

	// A rule from three pasted domains. An invalid entry is flagged by
	// the live check; the live test, with the rule last, shows that the
	// earlier rule early matches first; first in the chain, it applies.
	p.Navigate(base + "/rules/new")
	eval(`(() => { const i = document.getElementById("f-domains-entry"); i.focus();
		const dt = new DataTransfer(); dt.setData("text/plain", "a.example, b.example\nx.shadow.example *.bad.example");
		i.dispatchEvent(new ClipboardEvent("paste", {clipboardData: dt, bubbles: true, cancelable: true})); return true })()`, nil)
	wait("the live check", `document.querySelector("#f-domains-issues .err") && document.querySelector("#f-domains + .tokens .tok.bad")`)
	if got := text("#f-domains-issues .err"); !strings.Contains(got, "Entry 4") || !strings.Contains(got, "wildcards are not supported") {
		t.Errorf("live check: %q", got)
	}
	shoot("flow-rule-live-check")
	click(`#f-domains + .tokens .tok.bad button`)
	typeInto("#f-position", "last")
	typeInto("#rule-test-url", "https://x.shadow.example/")
	wait("the live test", `document.querySelector("#rule-test .shadow")`)
	if got := text("#rule-test .shadow"); got != "Rule 2, early, matches first." || !strings.Contains(text("#rule-test"), "This rule matches") {
		t.Errorf("live test: %q", text("#rule-test"))
	}
	shoot("flow-rule-live-test")
	wait("the check without the wildcard", `!document.querySelector("#f-domains-issues .err")`)
	typeInto("#f-position", "first")
	click(`.rule-form [data-primary]`)
	apply("rule")
	if r, i := doc().Rule("a.example"); i != 0 || strings.Join(r.Domains.V, ",") != "a.example,b.example,x.shadow.example" || r.Action != "direct" {
		t.Errorf("added rule at %d: %+v", i, r)
	}

	// Reorder by keyboard: second moves above early, and one review
	// applies it.
	p.Navigate(base + "/rules")
	eval(`document.querySelector('.rule[data-name="second"] .handle').focus()`, nil)
	press(" ", "Space", 32)
	press("ArrowUp", "ArrowUp", 38)
	press(" ", "Space", 32)
	wait("the save bar", `!document.getElementById("savebar").hidden`)
	click("#savebar-submit")
	apply("reorder")
	if got := ruleNames(); got != "a.example loopback second early" {
		t.Errorf("rules after the reorder: %s", got)
	}

	// An upstream from the dialog.
	p.Navigate(base + "/upstreams")
	click(`.page-head a[data-fragment="upstream-editor"]`)
	wait("the upstream dialog", `document.getElementById("editor-dialog").open && document.getElementById("upstream-form")`)
	typeInto(`#upstream-form input[name="name"]`, "gateway")
	typeInto(`#upstream-form input[name="address"]`, "127.0.0.1:9")
	click(`#upstream-form input[name="disclosure"][value="via"]`)
	shoot("flow-upstream-dialog")
	click(`#upstream-form [data-primary]`)
	apply("upstream")
	if u, i := doc().Upstream("gateway"); i < 0 || u.Address != "127.0.0.1:9" || u.Disclosure != "via" {
		t.Errorf("added upstream: %d %+v", i, u)
	}

	// An interface defined from the detected table of this Mac. Only its
	// name is logged.
	p.Navigate(base + "/interfaces")
	var define string
	eval(`(document.querySelector('a[data-fragment="editor-slot"][href^="/interfaces/new?device="]') || {}).textContent || ""`, &define)
	if define == "" {
		// The table lists only interfaces that are not loopback and have
		// a six-byte hardware address (design 0008 D15), and the flow
		// needs one of them; the table's content is not logged.
		cause := "this Mac has no interface that is not loopback and has a six-byte hardware address"
		var readErr bool
		eval(`!!document.querySelector('#detected .banner.error')`, &readErr)
		if readErr {
			cause = "the page could not read the interface table"
		}
		t.Errorf("the detected table offers no Define…: %s, which the interface flow needs", cause)
	} else {
		click(`a[data-fragment="editor-slot"][href^="/interfaces/new?device="]`)
		wait("the define dialog", `document.getElementById("editor-dialog").open && document.querySelector("#editor-slot [data-block=editor]")`)
		click(`#editor-slot [data-primary]`)
		apply("interface")
		if d := doc(); len(d.Interfaces) != 1 {
			t.Errorf("%d interfaces defined", len(d.Interfaces))
		} else {
			t.Logf("defined interface %s from the detected table", d.Interfaces[0].Name)
		}
	}

	// The password, and the browser stays signed in.
	p.Navigate(base + "/account")
	typeInto("#pw-current", adminTestPassword)
	typeInto("#pw-new", chromeNewPassword)
	typeInto("#pw-confirm", chromeNewPassword)
	click(`.account-form [data-primary]`)
	p.WaitLoad()
	if s := readState(t, p); s.Path != "/account" || s.H1 != "Account" || !strings.Contains(text(".toast"), "Password changed.") {
		t.Errorf("after the password change: %+v, toast %q", s, text(".toast"))
	}
	clean("password")
	if s := navigateState(t, p, base+"/rules"); s.Path != "/rules" {
		t.Errorf("not signed in after the password change: %+v", s)
	}

	// Route a host from the domains page in four activations: Route…,
	// the route, Review changes, and Apply changes.
	routeLink := func(host string) string {
		return `a[data-fragment="route-editor"][aria-label="Route ` + host + `…"]`
	}
	deadline := time.Now().Add(25 * time.Second)
	for {
		p.Navigate(base + "/domains?route=block")
		var found bool
		eval(`!!document.querySelector(`+jsString(routeLink("route-me.example"))+`) && !!document.querySelector(`+jsString(routeLink("noscript-me.example"))+`)`, &found)
		if found {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the blocked hosts did not reach the domains page")
		}
		time.Sleep(time.Second)
	}
	activations := 0
	click(routeLink("route-me.example"))
	activations++
	wait("the route dialog", `document.getElementById("route-dialog").open && document.getElementById("route-form")`)
	if now := text("#route-form .verdict"); !strings.Contains(now, "Currently block by the default route") {
		t.Errorf("route dialog: %q", now)
	}
	click(`#route-form input[name="action"][value="direct"]`)
	activations++
	shoot("flow-route-dialog")
	click(`#route-form [data-primary]`)
	activations++
	activations++ // Apply changes
	apply("route")
	if s := readState(t, p); s.Path != "/domains" || activations != 4 {
		t.Errorf("after Route a host: %+v in %d activations", s, activations)
	}
	if r, i := doc().Rule("route-me.example"); i != 0 || strings.Join(r.Hosts.V, ",") != "route-me.example" || r.Action != "direct" {
		t.Errorf("routed host: rule %d %+v", i, r)
	}

	// Without the script: the page, the review page, and back.
	chrome.Call(p.Session, "Emulation.setScriptExecutionDisabled", map[string]any{"value": true}, nil)
	p.Navigate(base + "/domains?route=block")
	click(routeLink("noscript-me.example"))
	p.WaitLoad()
	if s := readState(t, p); s.Path != "/rules/new" || s.H1 != "Route noscript-me.example" {
		t.Errorf("Route… without the script: %+v", s)
	}
	click(`#route-form input[name="action"][value="upstream:gateway"]`)
	click(`#route-form [data-primary]`)
	p.WaitLoad()
	click(".review-form .btn.primary")
	p.WaitLoad()
	if s := readState(t, p); s.Path != "/domains" || !strings.Contains(text(".toast"), "Saved and reloaded") {
		t.Errorf("Route a host without the script: %+v", s)
	}
	if r, i := doc().Rule("noscript-me.example"); i != 0 || r.Action != "upstream:gateway" {
		t.Errorf("routed host without the script: rule %d %+v", i, r)
	}
	clean("route without the script")
	chrome.Call(p.Session, "Emulation.setScriptExecutionDisabled", map[string]any{"value": false}, nil)

	pastedPrefixFlow(t, p, base, eval, wait, click, text, apply, doc, shoot)
	remotePrivateFlow(t, p, base, eval, wait, click, text, apply, doc, shoot)
	bindPrivateFlow(t, p, base, eval, wait, click, text, apply, doc, shoot)
}

// bindPrivateFlow is the browser part of R14 of design 0010 and of P8 of
// design 0012: in a new direct rule, "Bind private addresses to these
// interfaces" is hidden while "Use the default list" is chosen and shows
// with "Only these interfaces"; "Fail over private addresses routed
// through these interfaces" is disabled until the first box is ticked,
// and clearing the first clears and disables it again. With the interface
// defined from the detected table added to the list and both boxes
// ticked, the rule saves with the keys after interfaces, and the chain
// shows the "bind private" and "failover private" badges. Choosing the
// default list again hides the checkboxes.
func bindPrivateFlow(t *testing.T, p *testenv.ChromePage, base string, eval func(string, any), wait func(string, string),
	click func(string), text func(string) string, apply func(string) string, doc func() *config.Doc, shoot func(string)) {
	t.Helper()
	defs := doc().Interfaces
	if len(defs) == 0 {
		// The interface flow reported why it defined none.
		return
	}
	name := defs[0].Name
	visible := func() bool {
		t.Helper()
		var v bool
		eval(`document.getElementById("f-bind_private").checkVisibility()`, &v)
		return v
	}
	p.Navigate(base + "/rules/new")
	eval(`(() => { const n = document.getElementById("f-name"); n.value = "office-bind"; n.dispatchEvent(new Event("input", {bubbles: true}));
		const d = document.getElementById("f-domains-entry"); d.focus(); d.value = "bind.internal.example";
		d.dispatchEvent(new KeyboardEvent("keydown", {key: "Enter", bubbles: true, cancelable: true}));
		document.querySelector('.rule-form input[name="action"][value="direct"]').click();
		document.querySelector('.rule-form input[name="allow_private"]').click(); return true })()`, nil)
	if visible() {
		t.Error("bind_private shows with the default list")
	}
	click(`.rule-form input[name="ifaces"][value="only"]`)
	if !visible() {
		t.Error("bind_private is hidden with Only these interfaces")
	}
	// failover reports the second box's state as "checked,disabled".
	failover := func() string {
		t.Helper()
		var v string
		eval(`(() => { const f = document.getElementById("f-failover_private"); return f.checked + "," + f.disabled })()`, &v)
		return v
	}
	if got := failover(); got != "false,true" {
		t.Errorf("failover_private before bind_private: %s, want unchecked and disabled", got)
	}
	click("#f-bind_private")
	if got := failover(); got != "false,false" {
		t.Errorf("failover_private after ticking bind_private: %s, want enabled", got)
	}
	click("#f-failover_private")
	click("#f-bind_private")
	if got := failover(); got != "false,true" {
		t.Errorf("failover_private after clearing bind_private: %s, want cleared and disabled", got)
	}
	eval(`(() => { const s = document.querySelector('.rule-form select[data-ifl-add]'); s.value = `+jsString(name)+`;
		s.dispatchEvent(new Event("change", {bubbles: true})); return true })()`, nil)
	wait("the added interface", `document.querySelector('.rule-form .iflist li[data-n=`+jsString(name)+`]')`)
	click("#f-bind_private")
	click("#f-failover_private")
	shoot("flow-bind-private")
	click(`.rule-form [data-primary]`)
	apply("bind private")
	r, i := doc().Rule("office-bind")
	if i < 0 || !r.BindPrivate.V || !r.FailoverPrivate.V || !r.AllowPrivate.V || strings.Join(r.Interfaces.V, ",") != name || r.Action != "direct" {
		t.Errorf("office-bind rule at %d: %+v", i, r)
	}
	p.Navigate(base + "/rules")
	if got := text(`.rule[data-name="office-bind"] .flags`); !strings.Contains(got, "bind private") || !strings.Contains(got, "failover private") {
		t.Errorf("office-bind flags: %q", got)
	}
	p.Navigate(base + "/rules/office-bind")
	if !visible() {
		t.Error("bind_private is hidden in the saved rule's editor")
	}
	if got := failover(); got != "true,false" {
		t.Errorf("failover_private in the saved rule's editor: %s, want checked and enabled", got)
	}
	click(`.rule-form input[name="ifaces"][value="default"]`)
	if visible() {
		t.Error("bind_private shows after choosing the default list")
	}
	// Take the choice back, so that leaving the page later does not ask.
	click(`.rule-form input[name="ifaces"][value="only"]`)
}

// remotePrivateFlow is the browser part of G6 of design 0010: with
// remote direct routes allowed, a new rule with "Let remote clients reach
// private addresses" but without "Allow private" shows the live error
// under the checkbox, which goes once Allow private is ticked; the rule
// saves with the key, and the chain shows the "remote private" badge.
// Turning Allow direct off on the Remote clients page saves after a
// review that lists the no-effect warning, which the rule editor's live
// check then shows under the checkbox.
func remotePrivateFlow(t *testing.T, p *testenv.ChromePage, base string, eval func(string, any), wait func(string, string),
	click func(string), text func(string) string, apply func(string) string, doc func() *config.Doc, shoot func(string)) {
	t.Helper()
	p.Navigate(base + "/remote")
	click(`.settings-form input[name="allow_direct"]`)
	click(`.settings-form [data-primary]`)
	apply("allow direct")
	if d := doc(); !d.Remote.AllowDirect.V {
		t.Fatalf("allow_direct not saved: %+v", d.Remote)
	}

	p.Navigate(base + "/rules/new")
	eval(`(() => { const n = document.getElementById("f-name"); n.value = "office"; n.dispatchEvent(new Event("input", {bubbles: true}));
		const d = document.getElementById("f-domains-entry"); d.focus(); d.value = "internal.example";
		d.dispatchEvent(new KeyboardEvent("keydown", {key: "Enter", bubbles: true, cancelable: true}));
		document.querySelector('.rule-form input[name="action"][value="direct"]').click();
		document.getElementById("f-allow_remote_private").click(); return true })()`, nil)
	wait("the live error", `document.querySelector("#f-allow_remote_private-issues .err")`)
	if got := text("#f-allow_remote_private-issues .err"); !strings.Contains(got, "needs allow_private on this rule") {
		t.Errorf("live error: %q", got)
	}
	var invalid bool
	eval(`document.getElementById("field-allow_remote_private").classList.contains("invalid") &&
		document.getElementById("f-allow_remote_private").getAttribute("aria-invalid") === "true"`, &invalid)
	if !invalid {
		t.Errorf("the checkbox is not marked invalid")
	}
	shoot("flow-remote-private-error")
	click(`.rule-form input[name="allow_private"]`)
	wait("the error to go", `!document.querySelector("#f-allow_remote_private-issues .err, #f-allow_remote_private-issues .wrn")`)
	click(`.rule-form [data-primary]`)
	apply("remote private")
	if r, i := doc().Rule("office"); i != 0 || !r.AllowRemotePrivate.V || !r.AllowPrivate.V || r.Action != "direct" {
		t.Errorf("office rule at %d: %+v", i, r)
	}
	p.Navigate(base + "/rules")
	if got := text(`.rule[data-name="office"] .flags`); !strings.Contains(got, "remote private") {
		t.Errorf("office flags: %q", got)
	}

	p.Navigate(base + "/remote")
	click(`.settings-form input[name="allow_direct"]`)
	click(`.settings-form [data-primary]`)
	wait("the remote review", `document.getElementById("review-dialog").open`)
	if got := text("#review-dialog"); !strings.Contains(got, "no effect while proxy.remote.allow_direct is false") {
		t.Errorf("remote review lacks the warning: %q", got)
	}
	apply("allow direct off")
	if d := doc(); d.Remote.AllowDirect.Set {
		t.Errorf("allow_direct still set: %+v", d.Remote)
	}
	p.Navigate(base + "/rules/office")
	// A change that is taken back starts the live check and leaves the
	// form unchanged, so leaving the page later does not ask.
	eval(`(() => { const n = document.getElementById("f-note"); n.value = "Office"; n.dispatchEvent(new Event("input", {bubbles: true}));
		n.value = ""; n.dispatchEvent(new Event("input", {bubbles: true})); return true })()`, nil)
	wait("the live warning", `document.querySelector("#f-allow_remote_private-issues .wrn")`)
	if got := text("#f-allow_remote_private-issues .wrn"); got != "no effect while proxy.remote.allow_direct is false" {
		t.Errorf("live warning: %q", got)
	}
	shoot("flow-remote-private-warning")
}

// pastedPrefixFlow is the W26 flow of design 0010 R11: a pasted list of
// 601 prefixes turns the list input into its text area with the count
// and first entries, saves as one list, and keeps its count line when the
// editor opens again; then Test a URL's "Look up" resolves localhost once
// through the instance, fills "Resolves to", and marks the rule that
// matched by address. The rule blocks port 8080 only, so no request of
// Chrome's reaches its address condition and makes a lookup.
func pastedPrefixFlow(t *testing.T, p *testenv.ChromePage, base string, eval func(string, any), wait func(string, string),
	click func(string), text func(string) string, apply func(string) string, doc func() *config.Doc, shoot func(string)) {
	t.Helper()
	list := []string{"127.0.0.0/8"}
	for i := range 600 {
		list = append(list, fmt.Sprintf("10.%d.%d.0/24", 100+i/256, i%256))
	}
	p.Navigate(base + "/rules/new")
	eval(`(() => { const n = document.getElementById("f-name"); n.value = "pasted"; n.dispatchEvent(new Event("input", {bubbles: true}));
		const i = document.getElementById("f-resolved_cidrs-entry"); i.focus();
		const dt = new DataTransfer(); dt.setData("text/plain", `+jsString(strings.Join(list, ", "))+`);
		i.dispatchEvent(new ClipboardEvent("paste", {clipboardData: dt, bubbles: true, cancelable: true}));
		const pe = document.getElementById("f-ports-entry"); pe.focus(); pe.value = "8080";
		pe.dispatchEvent(new KeyboardEvent("keydown", {key: "Enter", bubbles: true, cancelable: true}));
		document.querySelector('.rule-form input[name="action"][value="block"]').click(); return true })()`, nil)
	wait("the long list", `!document.getElementById("f-resolved_cidrs").hidden && !document.querySelector("#f-resolved_cidrs + .tokens")`)
	if got := text("#f-resolved_cidrs ~ [data-list-count]"); got != "601 entries: 127.0.0.0/8, 10.100.0.0/24, 10.100.1.0/24, …" {
		t.Errorf("long list count: %q", got)
	}
	shoot("flow-pasted-prefixes")
	click(`.rule-form [data-primary]`)
	apply("pasted prefixes")
	if r, i := doc().Rule("pasted"); i != 0 || len(r.ResolvedCIDRs.V) != len(list) || r.ResolvedCIDRs.V[600] != list[600] ||
		len(r.Ports.V) != 1 || r.Ports.V[0] != 8080 || r.Action != "block" {
		t.Errorf("pasted rule at %d: %d prefixes, ports %v, action %s", i, len(r.ResolvedCIDRs.V), r.Ports.V, r.Action)
	}
	p.Navigate(base + "/rules/pasted")
	var counts int
	eval(`document.querySelectorAll("#f-resolved_cidrs ~ [data-list-count]").length`, &counts)
	if got := text("#f-resolved_cidrs ~ [data-list-count]"); counts != 1 || !strings.HasPrefix(got, "601 entries: 127.0.0.0/8") {
		t.Errorf("editor of the pasted rule: %d count lines, %q", counts, got)
	}

	// Look up: one lookup of localhost through the instance; the addresses
	// fill Resolves to, and the chain marks the rule.
	p.Navigate(base + "/rules")
	eval(`(() => { const i = document.getElementById("test-url"); i.value = "http://localhost:8080/"; return true })()`, nil)
	click(`#rules-test-form [data-lookup]`)
	wait("the lookup", `document.querySelector("#rules-test .result") && document.getElementById("test-addrs").value.includes("127.0.0.1")`)
	if got := text("#rules-test .result"); !strings.Contains(got, "by address: 127.0.0.1 in 127.0.0.0/8") || !strings.Contains(got, "looked up: ") {
		t.Errorf("look up result: %q", got)
	}
	wait("the chain marks", `document.querySelector('.rule[data-name="pasted"].matched')`)
	shoot("flow-look-up")
	// Resolves to, typed: a test without a lookup.
	eval(`(() => { const a = document.getElementById("test-addrs"); a.value = "10.101.30.9";
		a.dispatchEvent(new Event("input", {bubbles: true})); return true })()`, nil)
	wait("the test with given addresses", `(document.querySelector("#rules-test .result") || {}).textContent.includes("10.101.30.9 in 10.101.30.0/24")`)
	if got := text("#rules-test .result"); !strings.Contains(got, "given: 10.101.30.9") {
		t.Errorf("resolves to result: %q", got)
	}
}

// navigateState loads u and reads the page.
func navigateState(t *testing.T, p *testenv.ChromePage, u string) pageState {
	t.Helper()
	p.Navigate(u)
	return readState(t, p)
}

// blockedConnect sends a CONNECT for target through the proxy, whose
// block default refuses it before any lookup.
func blockedConnect(t *testing.T, proxyAddr, target string) {
	t.Helper()
	c, err := net.Dial("tcp", proxyAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	io.WriteString(c, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n")
	res, err := http.ReadResponse(bufio.NewReader(c), &http.Request{Method: http.MethodConnect})
	if err != nil || res.StatusCode != http.StatusForbidden {
		t.Fatalf("CONNECT %s: %v %v", target, res, err)
	}
}
