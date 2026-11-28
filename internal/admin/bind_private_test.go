package admin

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/neutrospec/cuttle/internal/config"
)

// bindPrivatePageConfig has a direct address rule with its own interface
// list and allow_private, for the admin part of design 0010 D6 and D12.
const bindPrivatePageConfig = `name = "cuttle-test"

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

[[rule]]
name = "office"
domains = ["internal.example"]
resolved_cidrs = ["10.20.0.0/16"]
action = "direct"
allow_private = true
interfaces = ["eth-a", "wifi"]
`

// listWarning is the 0008 D6 warning that a list does not apply to
// private addresses, which a rule with bind_private does not get.
const listWarning = "does not apply to loopback and private addresses"

// TestAdminBindPrivate checks the admin part of R14 of design 0010: the
// rule editor shows "Bind private addresses to these interfaces" with the
// list, so only with "Only these interfaces", and round-trips the key
// through review and save in canonical order after interfaces; the review
// no longer lists the list warning; "Use the default list" and another
// action drop the key, and a cleared checkbox unsets it; the chain shows
// the "bind private" badge; and Test a URL names the flag and the
// interfaces line of D9. TestFormCoverage lists the key.
func TestAdminBindPrivate(t *testing.T) {
	p := newPipeline(t)
	p.write(bindPrivatePageConfig)

	// The checkbox renders unchecked inside the list's body, which the
	// stylesheet shows only with "Only these interfaces".
	body := p.get("/rules/office")
	for _, want := range []string{
		`<input type="checkbox" id="f-bind_private" name="bind_private" value="true" aria-describedby="f-bind_private-hint f-bind_private-issues">`,
		"Bind private addresses to these interfaces", "is then dialed through these interfaces in this order",
		`<div class="f-issues" id="f-bind_private-issues">`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("editor lacks %q:\n%s", want, mainText(body))
		}
	}
	start, end := strings.Index(body, `<div class="ifl-body">`), strings.Index(body, `id="f-ifaces-issues"`)
	if at := strings.Index(body, `id="f-bind_private"`); start < 0 || at < start || at > end || strings.Count(body, `id="f-bind_private"`) != 1 {
		t.Errorf("the checkbox is not inside the list body once:\n%s", mainText(body))
	}

	// Review and save: the key after interfaces, and no list warning.
	form := with(p.ruleForm("/rules/office"), "bind_private", "true")
	body = p.review(form, http.StatusOK)
	want := p.docEdit(func(d *config.Doc) { d.Rules[0].BindPrivate = config.Some(true) })
	text := applyForm(t, body).Get("text")
	if text != want || !strings.Contains(text, "interfaces = [\"eth-a\", \"wifi\"]\nbind_private = true\n") {
		t.Fatalf("review candidate:\n%s\nwant\n%s", text, want)
	}
	if !strings.Contains(body, "Rule <code>office</code>: bind_private") {
		t.Errorf("review summary: %s", summaryOf(mainText(body)))
	}
	if strings.Contains(body, listWarning) {
		t.Errorf("review lists the list warning:\n%s", mainText(body))
	}
	p.apply(body)
	if p.file() != want {
		t.Fatalf("saved file:\n%s", p.file())
	}
	body = p.get("/rules/office")
	if !strings.Contains(body, `name="bind_private" value="true" checked`) {
		t.Errorf("the saved key is not checked:\n%s", mainText(body))
	}

	// The chain's badge, and Test a URL.
	body = p.get("/rules")
	if row := rowOf(t, body, "office"); !strings.Contains(row, `<span class="flag">via eth-a, wifi</span><span class="flag">bind private</span>`) {
		t.Errorf("office row flags:\n%s", row)
	}
	body = p.get("/rules?" + url.Values{"test": {"https://app.internal.example/"}, "addrs": {"10.20.0.5"}}.Encode())
	if got := textOf(resultRE.FindStringSubmatch(body)[2]); !strings.Contains(got, "allow_private, bind_private") ||
		!strings.Contains(got, "eth-a, wifi (rule office); public addresses, and private ones that only a default route or no route covers") {
		t.Errorf("test result: %q", got)
	}

	// "Use the default list" drops the key with the list, and so does
	// another action, even with the checkbox posted.
	form = with(p.ruleForm("/rules/office"), "ifaces", "default")
	body = p.review(form, http.StatusOK)
	want = p.docEdit(func(d *config.Doc) {
		d.Rules[0].Interfaces, d.Rules[0].BindPrivate = config.Opt[[]string]{}, config.Opt[bool]{}
	})
	if got := applyForm(t, body).Get("text"); got != want || strings.Contains(got, "bind_private") {
		t.Errorf("default list:\n%s", got)
	}
	form = with(p.ruleForm("/rules/office"), "action", "block")
	body = p.review(form, http.StatusOK)
	if got := applyForm(t, body).Get("text"); strings.Contains(got, "bind_private") || strings.Contains(got, "interfaces = ") {
		t.Errorf("block:\n%s", got)
	}

	// Clearing the checkbox unsets the key, and the list warning returns.
	form = p.ruleForm("/rules/office")
	form.Del("bind_private")
	body = p.review(form, http.StatusOK)
	want = p.docEdit(func(d *config.Doc) { d.Rules[0].BindPrivate = config.Opt[bool]{} })
	if got := applyForm(t, body).Get("text"); got != want || strings.Contains(got, "bind_private") {
		t.Errorf("cleared checkbox:\n%s", got)
	}
	if !strings.Contains(body, listWarning) {
		t.Errorf("review without the key lacks the list warning:\n%s", mainText(body))
	}
}
