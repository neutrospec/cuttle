package admin

import (
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/neutrospec/cuttle/internal/config"
)

// remotePrivatePageConfig has a gateway's address rule with allow_private
// and remote clients with direct routes, for the admin part of design
// 0010 D7 and D12.
const remotePrivatePageConfig = `name = "cuttle-test"

[proxy]
listen = ["127.0.0.1:41728"]
default = "direct"

[proxy.remote]
sources = ["10.8.0.1/32"]
allow_direct = true

[admin]
listen = "127.0.0.1:41729"

[[rule]]
name = "office"
domains = ["internal.example"]
resolved_cidrs = ["10.20.0.0/16"]
action = "direct"
allow_private = true
`

// issuesFor returns the text of the hidden holder of a field's issues in
// a form-issues block.
func issuesFor(t *testing.T, body, id string) string {
	t.Helper()
	start := strings.Index(body, `<div data-issues-for="`+id+`"`)
	if start < 0 {
		t.Fatalf("no issues holder for %s:\n%s", id, body)
	}
	end := strings.Index(body[start:], "</div>")
	return html.UnescapeString(textOf(body[start : start+end]))
}

// TestAdminRemotePrivate checks G6 of design 0010: the rule editor
// round-trips allow_remote_private through review and save in canonical
// order, and a cleared checkbox unsets it; the live check shows the error
// without allow_private and, while proxy.remote.allow_direct is false,
// the warning under the checkbox; on the Remote clients page, turning
// allow_direct off with a flagged rule saves after a review that lists
// the warning; the chain shows the "remote private" badge; and Test a URL
// for a remote client names the flag. TestFormCoverage lists the key.
func TestAdminRemotePrivate(t *testing.T) {
	p := newPipeline(t)
	p.write(remotePrivatePageConfig)

	// The checkbox renders unchecked with its hint and its issue slot.
	body := p.get("/rules/office")
	for _, want := range []string{`<input type="checkbox" id="f-allow_remote_private" name="allow_remote_private" value="true" aria-describedby="f-allow_remote_private-hint f-allow_remote_private-issues">`,
		"Let remote clients reach private addresses through this rule", "Every page in a remote client's browser can then reach",
		`<div class="f-issues" id="f-allow_remote_private-issues">`} {
		if !strings.Contains(body, want) {
			t.Errorf("editor lacks %q:\n%s", want, mainText(body))
		}
	}

	// The live check: the error without allow_private, under the field.
	form := p.ruleForm("/rules/office")
	form.Del("allow_private")
	form.Set("allow_remote_private", "true")
	res, body := p.fragment("/config/draft", with(form, "intent", "check"))
	if got := issuesFor(t, body, "f-allow_remote_private"); res.StatusCode != http.StatusUnprocessableEntity ||
		!strings.Contains(got, "needs allow_private on this rule, so that remote clients never reach more than local ones") {
		t.Errorf("check without allow_private: %d %q", res.StatusCode, got)
	}

	// Review and save: the key in canonical order after allow_private.
	form = with(p.ruleForm("/rules/office"), "allow_remote_private", "true")
	body = p.review(form, http.StatusOK)
	want := p.docEdit(func(d *config.Doc) { d.Rules[0].AllowRemotePrivate = config.Some(true) })
	text := applyForm(t, body).Get("text")
	if text != want || !strings.Contains(text, "allow_private = true\nallow_remote_private = true\n") {
		t.Fatalf("review candidate:\n%s\nwant\n%s", text, want)
	}
	if !strings.Contains(body, "Rule <code>office</code>: allow_remote_private") {
		t.Errorf("review summary: %s", summaryOf(mainText(body)))
	}
	p.apply(body)
	if p.file() != want {
		t.Fatalf("saved file:\n%s", p.file())
	}
	body = p.get("/rules/office")
	if !strings.Contains(body, `name="allow_remote_private" value="true" checked`) {
		t.Errorf("the saved key is not checked:\n%s", mainText(body))
	}

	// The chain's badge, and Test a URL for a remote client.
	body = p.get("/rules")
	if row := rowOf(t, body, "office"); !strings.Contains(row, `<span class="flag">allows private</span><span class="flag">remote private</span>`) {
		t.Errorf("office row flags:\n%s", row)
	}
	body = p.get("/rules?" + url.Values{"test": {"https://app.internal.example/"}, "addrs": {"10.20.0.5"}, "source": {"remote"}}.Encode())
	if got := textOf(resultRE.FindStringSubmatch(body)[2]); !strings.Contains(got, "allow_remote_private") ||
		!strings.Contains(got, "dial 10.20.0.5: allowed, private address") {
		t.Errorf("remote test: %q", got)
	}

	// The Remote clients page: turning allow_direct off always saves, and
	// its review lists the warning of the flagged rule.
	body = p.review(with(p.pageForm("/remote", settingsFormStart), "allow_direct", ""), http.StatusOK)
	if !strings.Contains(body, "no effect while proxy.remote.allow_direct is false") || !strings.Contains(body, "Apply changes") {
		t.Errorf("remote review:\n%s", mainText(body))
	}
	p.apply(body)
	if strings.Contains(p.file(), "allow_direct") || !strings.Contains(p.file(), "allow_remote_private = true") {
		t.Fatalf("after turning allow_direct off:\n%s", p.file())
	}

	// The live check now shows the warning under the checkbox.
	res, body = p.fragment("/config/draft", with(p.ruleForm("/rules/office"), "note", "Office", "intent", "check"))
	if got := issuesFor(t, body, "f-allow_remote_private"); res.StatusCode != http.StatusOK ||
		!strings.Contains(got, "no effect while proxy.remote.allow_direct is false") {
		t.Errorf("check while allow_direct is false: %d %q", res.StatusCode, got)
	}

	// Clearing the checkbox unsets the key.
	form = p.ruleForm("/rules/office")
	form.Del("allow_remote_private")
	body = p.review(form, http.StatusOK)
	want = p.docEdit(func(d *config.Doc) { d.Rules[0].AllowRemotePrivate = config.Opt[bool]{} })
	if got := applyForm(t, body).Get("text"); got != want || strings.Contains(got, "allow_remote_private") {
		t.Errorf("cleared checkbox:\n%s", got)
	}
}
