package admin

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/neutrospec/cuttle/internal/config"
)

// failoverPageConfig has an upstream on a private literal with its own
// interface list and a direct address rule with its own list and
// allow_private, for the admin part of design 0012 (D10, D12).
const failoverPageConfig = `name = "cuttle-test"

[proxy]
listen = ["127.0.0.1:41728"]
default = "direct"

[admin]
listen = "127.0.0.1:41729"

[[interface]]
name = "eth-a"
mac = "00:00:5e:00:53:0a"

[[interface]]
name = "wifi"
device = "en0"
kind = "wifi"

[[upstream]]
name = "egress"
address = "10.30.0.10:8080"
disclosure = "none"
interfaces = ["eth-a", "wifi"]

[[rule]]
name = "partner"
domains = ["partner.example"]
action = "upstream:egress"

[[rule]]
name = "office"
domains = ["internal.example"]
resolved_cidrs = ["10.20.0.0/16"]
action = "direct"
allow_private = true
interfaces = ["eth-a", "wifi"]
`

// Markup of the two checkboxes as the editors render them unchecked:
// the second is disabled while the first is clear.
const (
	bindBox     = `<input type="checkbox" id="f-bind_private" name="bind_private" value="true" aria-describedby="f-bind_private-hint f-bind_private-issues">`
	failoverOff = `<input type="checkbox" id="f-failover_private" name="failover_private" value="true" disabled data-needs="bind_private" aria-describedby="f-failover_private-hint f-failover_private-issues">`
	failoverOn  = `<input type="checkbox" id="f-failover_private" name="failover_private" value="true" checked data-needs="bind_private" aria-describedby="f-failover_private-hint f-failover_private-issues">`
)

// TestAdminFailoverPrivate checks the T1 part of P8 of design 0012 (D10,
// D12): the upstream editor shows both checkboxes in the list's body with
// their hints, the second disabled while the first is clear, and
// round-trips both keys through review and save in canonical order after
// interfaces; the rule editor does the same for failover_private;
// clearing bind_private drops failover_private even when it is posted;
// "System routing", "Use the default list", and another action drop
// both; the upstream list and the rules chain show the badges; and Test a
// URL names failover_private and the interfaces line with its hint.
func TestAdminFailoverPrivate(t *testing.T) {
	p := newPipeline(t)
	p.write(failoverPageConfig)

	// Upstream editor.
	body := p.get("/upstreams/egress")
	for _, want := range []string{bindBox, failoverOff,
		"Bind private addresses to these interfaces", "Private addresses that only a default route covers use these interfaces.",
		"Fail over private addresses routed through these interfaces",
		"starts on that interface and moves to the others, in this order, when it fails. List only interfaces of the network that holds these addresses.",
		`<div class="f-issues" id="f-failover_private-issues">`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("upstream editor lacks %q:\n%s", want, mainText(body))
		}
	}
	start, end := strings.Index(body, `<div class="ifl-body">`), strings.Index(body, `id="f-ifaces-issues"`)
	for _, id := range []string{`id="f-bind_private"`, `id="f-failover_private"`} {
		if at := strings.Index(body, id); start < 0 || at < start || at > end || strings.Count(body, id) != 1 {
			t.Errorf("%s is not inside the list body once", id)
		}
	}
	form := with(p.upstreamForm("/upstreams/egress"), "bind_private", "true", "failover_private", "true")
	body = p.review(form, http.StatusOK)
	want := p.docEdit(func(d *config.Doc) {
		d.Upstreams[0].BindPrivate, d.Upstreams[0].FailoverPrivate = config.Some(true), config.Some(true)
	})
	text := applyForm(t, body).Get("text")
	if text != want || !strings.Contains(text, "interfaces = [\"eth-a\", \"wifi\"]\nbind_private = true\nfailover_private = true\n") {
		t.Fatalf("upstream review candidate:\n%s\nwant\n%s", text, want)
	}
	if !strings.Contains(body, "Upstream <code>egress</code>: bind_private") || !strings.Contains(body, "failover_private") {
		t.Errorf("review summary: %s", summaryOf(mainText(body)))
	}
	if strings.Contains(body, "dialed through system routing unless bind_private is set") {
		t.Errorf("review lists the private literal warning:\n%s", mainText(body))
	}
	p.apply(body)
	if p.file() != want {
		t.Fatalf("saved file:\n%s", p.file())
	}
	body = p.get("/upstreams/egress")
	if !strings.Contains(body, `name="bind_private" value="true" checked`) || !strings.Contains(body, failoverOn) {
		t.Errorf("the saved keys are not checked and enabled:\n%s", mainText(body))
	}
	body = p.get("/upstreams")
	if !strings.Contains(body, `<span class="badge">disclosure none</span><span class="badge">bind private</span><span class="badge">failover private</span>`) {
		t.Errorf("upstream list badges:\n%s", mainText(body))
	}
	// Test a URL through the upstream route.
	body = p.get("/rules?" + url.Values{"test": {"https://app.partner.example/"}}.Encode())
	if got := textOf(resultRE.FindStringSubmatch(body)[2]); !strings.Contains(got,
		"eth-a, wifi (upstream egress); public addresses, and private ones that only a default route or no route covers or whose route goes through a listed interface, that interface first") ||
		!strings.Contains(got, "One whose route goes through a listed interface uses that interface first and the rest after it.") {
		t.Errorf("upstream test result: %q", got)
	}

	// Clearing bind_private drops failover_private, though it is posted;
	// System routing drops both with the list.
	form = p.upstreamForm("/upstreams/egress")
	form.Del("bind_private")
	body = p.review(form, http.StatusOK)
	want = p.docEdit(func(d *config.Doc) {
		d.Upstreams[0].BindPrivate, d.Upstreams[0].FailoverPrivate = config.Opt[bool]{}, config.Opt[bool]{}
	})
	if got := applyForm(t, body).Get("text"); got != want || strings.Contains(got, "bind_private") || strings.Contains(got, "failover_private") {
		t.Errorf("cleared bind_private:\n%s", got)
	}
	body = p.review(with(p.upstreamForm("/upstreams/egress"), "ifaces", "system"), http.StatusOK)
	if got := applyForm(t, body).Get("text"); strings.Contains(got, "bind_private") || strings.Contains(got, "failover_private") ||
		strings.Count(got, "interfaces = [") != 1 {
		t.Errorf("system routing:\n%s", got)
	}
	// failover_private alone is not written.
	form = p.upstreamForm("/upstreams/egress")
	form.Del("bind_private")
	form.Del("failover_private")
	p.apply(p.review(form, http.StatusOK))
	form = with(p.upstreamForm("/upstreams/egress"), "failover_private", "true")
	body = p.review(form, http.StatusOK)
	if got := applyForm(t, body).Get("text"); strings.Contains(got, "failover_private") {
		t.Errorf("failover_private without bind_private:\n%s", got)
	}

	// Rule editor.
	body = p.get("/rules/office")
	for _, want := range []string{bindBox, failoverOff, "List only interfaces of the network that holds these addresses."} {
		if !strings.Contains(body, want) {
			t.Errorf("rule editor lacks %q:\n%s", want, mainText(body))
		}
	}
	form = with(p.ruleForm("/rules/office"), "bind_private", "true", "failover_private", "true")
	body = p.review(form, http.StatusOK)
	want = p.docEdit(func(d *config.Doc) {
		d.Rules[1].BindPrivate, d.Rules[1].FailoverPrivate = config.Some(true), config.Some(true)
	})
	text = applyForm(t, body).Get("text")
	if text != want || !strings.Contains(text, "interfaces = [\"eth-a\", \"wifi\"]\nbind_private = true\nfailover_private = true\n") {
		t.Fatalf("rule review candidate:\n%s\nwant\n%s", text, want)
	}
	if !strings.Contains(body, "Rule <code>office</code>: bind_private") {
		t.Errorf("review summary: %s", summaryOf(mainText(body)))
	}
	p.apply(body)
	if p.file() != want {
		t.Fatalf("saved file:\n%s", p.file())
	}
	if body = p.get("/rules/office"); !strings.Contains(body, failoverOn) {
		t.Errorf("the saved rule's failover_private is not checked and enabled:\n%s", mainText(body))
	}
	body = p.get("/rules")
	if row := rowOf(t, body, "office"); !strings.Contains(row, `<span class="flag">bind private</span><span class="flag">failover private</span>`) {
		t.Errorf("office row flags:\n%s", row)
	}
	body = p.get("/rules?" + url.Values{"test": {"https://app.internal.example/"}, "addrs": {"10.20.0.5"}}.Encode())
	if got := textOf(resultRE.FindStringSubmatch(body)[2]); !strings.Contains(got, "allow_private, bind_private, failover_private") ||
		!strings.Contains(got, "eth-a, wifi (rule office); public addresses, and private ones that only a default route or no route covers or whose route goes through a listed interface") ||
		!strings.Contains(got, "Any other private address uses system routing.") {
		t.Errorf("rule test result: %q", got)
	}

	// Clearing bind_private, the default list, and another action each
	// drop failover_private.
	form = p.ruleForm("/rules/office")
	form.Del("bind_private")
	body = p.review(form, http.StatusOK)
	want = p.docEdit(func(d *config.Doc) {
		d.Rules[1].BindPrivate, d.Rules[1].FailoverPrivate = config.Opt[bool]{}, config.Opt[bool]{}
	})
	if got := applyForm(t, body).Get("text"); got != want || strings.Contains(got, "bind_private") || strings.Contains(got, "failover_private") {
		t.Errorf("cleared bind_private:\n%s", got)
	}
	for _, change := range [][]string{{"ifaces", "default"}, {"action", "block"}} {
		body = p.review(with(p.ruleForm("/rules/office"), change...), http.StatusOK)
		if got := applyForm(t, body).Get("text"); strings.Contains(got, "bind_private") || strings.Contains(got, "failover_private") {
			t.Errorf("%v:\n%s", change, got)
		}
	}
}
