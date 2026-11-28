package admin

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/neutrospec/cuttle/internal/config"
	"github.com/neutrospec/cuttle/internal/sysx"
)

// resolvedPageConfig has an upstream rule by name and the gateway's
// address rule of design 0010 D13, for the Test a URL and rule editor
// tests of design 0010 D9 and D12.
const resolvedPageConfig = `name = "cuttle-test"

[proxy]
listen = ["127.0.0.1:41728"]
default = "direct"

[admin]
listen = "127.0.0.1:41729"

[[upstream]]
name = "gateway"
address = "192.0.2.6:3128"
disclosure = "via"

[[rule]]
name = "restricted"
domains = ["internal.example"]
action = "upstream:gateway"

[[rule]]
name = "pac-direct"
hosts = ["app.example.com"]
resolved_cidrs = ["10.20.0.0/16", "203.0.113.0/24"]
action = "direct"
allow_private = true
`

var addrsInputRE = regexp.MustCompile(`<input class="input mono" id="(?:rule-)?test-addrs" name="addrs"[^>]* value="([^"]*)"`)

// TestAdminTestURLResolved checks the admin part of R10 of design 0010:
// Test a URL says where a lookup is needed and what applies without one;
// "Resolves to" decides with the given addresses on a GET and marks the
// one that matched; a GET never resolves, whatever it asks; "Look up" is
// a post with the session's token that resolves once through the
// instance's Network and fills "Resolves to" with the answer; a refused
// token resolves nothing; and the rule editor's test takes the same
// addresses for the draft rule.
func TestAdminTestURLResolved(t *testing.T) {
	p := newPipeline(t)
	p.write(resolvedPageConfig)
	n := p.f.be.net
	n.Map("app.example.net", "198.18.0.9", "10.20.0.5")
	result := func(body string) string {
		t.Helper()
		m := resultRE.FindStringSubmatch(body)
		if m == nil {
			t.Fatalf("no result:\n%s", mainText(body))
		}
		return textOf(m[2])
	}
	contains := func(what, got string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: %q lacks %q", what, got, w)
			}
		}
	}

	// Without addresses: the rule that needs a lookup and the decision
	// that applies when no address matches.
	body := p.get("/rules?" + url.Values{"test": {"https://app.example.net/"}}.Encode())
	contains("not resolved", result(body), "default: no rule matched; proxy.default applies, when no address is in a resolved_cidrs prefix",
		"Lookup needed at rule pac-direct (#2); not performed; give addresses in Resolves to, or press Look up")
	// Resolves to: the given addresses decide, the matched one marked,
	// and the chain marks the rule.
	body = p.get("/rules?" + url.Values{"test": {"https://app.example.net/"}, "addrs": {"198.18.0.9, 10.20.0.5"}}.Encode())
	got := result(body)
	contains("resolves to", got, "Rule 2, pac-direct, by address: 10.20.0.5 in 10.20.0.0/16", "Lookup given: 198.18.0.9, 10.20.0.5",
		"Resolves to 198.18.0.9 10.20.0.5 matched", "Address dial 10.20.0.5: allowed, private address")
	if !strings.Contains(body, `<code class="addr matched">10.20.0.5</code>`) || strings.Contains(body, `<code class="addr matched">198.18.0.9`) {
		t.Errorf("the matched address is not marked alone:\n%s", mainText(body))
	}
	if rows := chainRows(body); len(rows) != 2 || rows[1][2] != "matched" || rows[0][2] != "passed" {
		t.Errorf("chain rows %v", rows)
	}
	if m := addrsInputRE.FindStringSubmatch(body); m == nil || html.UnescapeString(m[1]) != "198.18.0.9, 10.20.0.5" {
		t.Errorf("Resolves to keeps the input: %v", m)
	}
	body = p.get("/rules?" + url.Values{"test": {"https://app.example.net/"}, "addrs": {"10.20.0.5 bogus"}}.Encode())
	if got := result(body); got != `Resolves to: "bogus" is not an IP address` {
		t.Errorf("bad address: %q", got)
	}
	// A GET never resolves, also when it names Look up.
	p.get("/rules?" + url.Values{"test": {"https://app.example.net/"}, "lookup": {"1"}, "csrf": {p.csrf}}.Encode())
	// GET /rules/lookup is the editor of a rule named lookup.
	if res := p.b.doWith(p.h, req{method: http.MethodGet, path: "/rules/lookup?" + url.Values{"test": {"https://app.example.net/"}}.Encode()}); res.StatusCode != http.StatusNotFound {
		t.Errorf("GET /rules/lookup: %d", res.StatusCode)
	}
	if l := n.Lookups(); len(l) != 0 {
		t.Fatalf("a GET resolved: %v", l)
	}

	// Look up: one lookup through the instance's Network.
	res, body := p.post("/rules/lookup", url.Values{"csrf": {p.csrf}, "test": {"https://app.example.net/"}, "source": {"local"}})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("look up: %d:\n%s", res.StatusCode, body)
	}
	contains("looked up", result(body), "Rule 2, pac-direct, by address: 10.20.0.5 in 10.20.0.0/16", "Lookup looked up: 198.18.0.9, 10.20.0.5",
		"Resolves to 198.18.0.9 10.20.0.5 matched")
	if m := addrsInputRE.FindStringSubmatch(body); m == nil || m[1] != "198.18.0.9 10.20.0.5" {
		t.Errorf("Look up fills Resolves to: %v", m)
	}
	if l := n.Lookups(); !slices.Equal(l, []string{"app.example.net"}) {
		t.Errorf("lookups %v, want one", l)
	}
	// The script's request gets the block with the addresses to keep.
	_, body = p.fragment("/rules/lookup", url.Values{"csrf": {p.csrf}, "test": {"app.example.net"}})
	if !strings.Contains(body, `data-match="pac-direct" data-action="direct" data-addrs="198.18.0.9 10.20.0.5">`) {
		t.Errorf("look up fragment:\n%s", body)
	}
	// A failed lookup, and a post without the token.
	n.Reset()
	_, body = p.post("/rules/lookup", url.Values{"csrf": {p.csrf}, "test": {"gone.example.net:443"}})
	contains("failed", result(body), "Lookup looked up: failed, no such host", "Address lookup failed, 502 dns_error")
	res, _ = p.post("/rules/lookup", url.Values{"csrf": {"wrong"}, "test": {"app.example.net:443"}})
	if res.StatusCode != http.StatusForbidden || len(n.Lookups()) != 1 {
		t.Errorf("look up without the token: %d, lookups %v", res.StatusCode, n.Lookups())
	}

	// The editor: Resolves to and Look up test the draft with the same
	// addresses.
	n.Reset()
	form := with(p.ruleForm("/rules/new"), "name", "office-v6", "resolved_cidrs", "2001:db8::/32", "action", "block", "position", "first",
		"test", "https://app.example.net/", "addrs", "2001:db8::5", "source", "local")
	_, body = p.fragment("/config/draft", with(form, "intent", "test"))
	contains("editor, resolves to", textOf(body), "This rule matches", "Rule 1, office-v6, by address: 2001:db8::5 in 2001:db8::/32")
	_, body = p.fragment("/config/draft?lookup=1", with(form, "intent", "test", "addrs", ""))
	contains("editor, look up", textOf(body), "This rule does not match", "Rule 3, pac-direct, by address: 10.20.0.5",
		"Lookup looked up: 198.18.0.9, 10.20.0.5")
	if !strings.Contains(body, `data-addrs="198.18.0.9 10.20.0.5"`) || !slices.Equal(n.Lookups(), []string{"app.example.net"}) {
		t.Errorf("editor look up: lookups %v:\n%s", n.Lookups(), body)
	}
	// Without the script the page renders whole, with Resolves to filled.
	_, body = p.post("/config/draft?lookup=1", with(form, "intent", "test", "addrs", ""))
	if m := addrsInputRE.FindStringSubmatch(body); m == nil || m[1] != "198.18.0.9 10.20.0.5" || len(n.Lookups()) != 2 {
		t.Errorf("editor look up without the script: %v, lookups %v", m, n.Lookups())
	}
}

// TestAdminRuleResolved checks R11 of design 0010: the rule editor
// round-trips resolved_cidrs through review and save in canonical order;
// a paste of 600 prefixes, separated as a paste may be, saves as one list,
// and the editor shows its count and first entries; the rules chain shows
// resolved prefixes as "resolves to" chips after the other patterns, with
// "+N more", and the filter finds them.
func TestAdminRuleResolved(t *testing.T) {
	p := newPipeline(t)
	p.write(resolvedPageConfig)
	var list []string
	for i := range 600 {
		list = append(list, fmt.Sprintf("10.%d.%d.0/24", 100+i/256, i%256))
	}
	paste := strings.Join(list[:200], ", ") + "\n" + strings.Join(list[200:], " ")
	form := with(p.ruleForm("/rules/new"), "name", "pac-many", "hosts", "many.example", "cidrs", "198.51.100.0/24",
		"resolved_cidrs", paste, "action", "direct", "allow_private", "true", "position", "last")
	body := p.review(form, http.StatusOK)
	text := applyForm(t, body).Get("text")
	want := p.docEdit(func(d *config.Doc) {
		d.InsertRule(config.DocRule{Name: "pac-many", Hosts: config.Some([]string{"many.example"}), CIDRs: config.Some([]string{"198.51.100.0/24"}),
			ResolvedCIDRs: config.Some(list), Action: "direct", AllowPrivate: config.Some(true)}, 2)
	})
	if text != want {
		t.Fatalf("review candidate:\n%s\nwant\n%s", text, want)
	}
	if !strings.Contains(body, "Rule <code>pac-many</code> added") && !strings.Contains(body, "pac-many") {
		t.Errorf("review summary:\n%s", summaryOf(mainText(body)))
	}
	// Canonical order: cidrs, then resolved_cidrs, then action and flags.
	i, j := strings.Index(text, `cidrs = ["198.51.100.0/24"]`), strings.Index(text, "resolved_cidrs = [\n  \"10.100.0.0/24\",\n")
	k := j + strings.Index(text[j:], "]\naction = \"direct\"\nallow_private = true")
	if !(i > 0 && i < j && j < k) || strings.Count(text, "\n  \"10.1") != 600 {
		t.Errorf("canonical order: cidrs at %d, resolved_cidrs at %d, action at %d", i, j, k)
	}
	p.apply(body)
	if p.file() != want {
		t.Fatalf("saved file differs")
	}

	// The editor shows the count and first entries of the long list.
	body = p.get("/rules/pac-many")
	if !strings.Contains(body, `<p class="hint list-count" data-list-count>600 entries: 10.100.0.0/24, 10.100.1.0/24, 10.100.2.0/24, …</p>`) {
		t.Errorf("no count line:\n%s", mainText(body))
	}
	if got := splitList(formByID(t, body, "rule-form").Get("resolved_cidrs")); !slices.Equal(got, list) {
		t.Errorf("the editor's list has %d entries", len(got))
	}
	// An edit that removes one entry round-trips.
	body = p.review(with(p.ruleForm("/rules/pac-many"), "resolved_cidrs", strings.Join(list[1:], "\n")), http.StatusOK)
	if !strings.Contains(body, "Rule <code>pac-many</code>: resolved_cidrs −1") {
		t.Errorf("edit summary: %s", summaryOf(mainText(body)))
	}
	p.apply(body)
	if !strings.Contains(p.file(), "resolved_cidrs = [\n  \"10.100.1.0/24\",") {
		t.Errorf("edited file:\n%s", p.file())
	}

	// The chain: resolved prefixes as "resolves to" chips after the name
	// and CIDR patterns, then +N more; the filter searches them.
	body = p.get("/rules")
	if !strings.Contains(body, `<span class="chip">app.example.com</span><span class="chip res" title="Matches names that resolve into this prefix">`+
		`<span class="chip-k">resolves to</span> 10.20.0.0/16</span><span class="chip res" title="Matches names that resolve into this prefix">`+
		`<span class="chip-k">resolves to</span> 203.0.113.0/24</span></div>`) {
		t.Errorf("pac-direct chips:\n%s", mainText(body))
	}
	if !strings.Contains(body, `<span class="chip">many.example</span><span class="chip">198.51.100.0/24</span><span class="chip res" title="Matches names that resolve into this prefix">`+
		`<span class="chip-k">resolves to</span> 10.100.1.0/24</span><span class="chip res" title="Matches names that resolve into this prefix">`+
		`<span class="chip-k">resolves to</span> 10.100.2.0/24</span><span class="chip more">+597 more</span>`) {
		t.Errorf("pac-many chips:\n%s", mainText(body))
	}
	body = p.get("/rules?q=10.101.30.0")
	if rows := chainRows(body); len(rows) != 1 || rows[0][0] != "pac-many" {
		t.Errorf("filter by a resolved prefix: %v", rows)
	}
}

var targetAttrRE = regexp.MustCompile(`\s(action|formaction)="([^"]*)"`)

// TestRuleNamedLookup checks that "Look up" at POST /rules/lookup never
// collides with a rule named lookup (design 0010 D9): GET /rules/lookup
// is that rule's editor, every form and button of the editor posts under
// /config/ (a save, rename, or delete of a rule goes to /config/draft and
// /config/apply), so nothing the editor sends reaches /rules/lookup; the
// rule saves, renames,
// and deletes through them; POST /rules/lookup is still the lookup and
// leaves the file alone; and no other POST is served under /rules.
func TestRuleNamedLookup(t *testing.T) {
	p := newPipeline(t)
	p.write(strings.Replace(resolvedPageConfig, `name = "pac-direct"`, `name = "lookup"`, 1))
	p.f.be.net.Map("app.example.net", "10.20.0.5")

	body := p.get("/rules/lookup")
	if !strings.Contains(body, `<h1>Edit rule <span class="name-code">lookup</span></h1>`) {
		t.Fatalf("GET /rules/lookup is not the editor of rule lookup:\n%s", mainText(body))
	}
	var targets []string
	// The page's own forms: those inside <main>; the shell's sign-out
	// form posts to /logout.
	main := body[strings.Index(body, "<main"):strings.Index(body, "</main>")]
	for _, m := range targetAttrRE.FindAllStringSubmatch(main, -1) {
		targets = append(targets, m[1]+"="+html.UnescapeString(m[2]))
		if u, _ := url.Parse(html.UnescapeString(m[2])); u == nil || !strings.HasPrefix(u.Path, "/config/") {
			t.Errorf("the editor of rule lookup sends %s=%q", m[1], m[2])
		}
	}
	if len(targets) < 3 {
		t.Errorf("form targets %q", targets)
	}

	// Look up: the lookup, and the file stays as it was.
	before := p.file()
	res, body := p.post("/rules/lookup", url.Values{"csrf": {p.csrf}, "test": {"https://app.example.net/"}})
	if res.StatusCode != http.StatusOK || !strings.Contains(textOf(resultRE.FindStringSubmatch(body)[2]), "Rule 2, lookup, by address: 10.20.0.5 in 10.20.0.0/16") ||
		p.file() != before || len(p.f.be.net.Lookups()) != 1 {
		t.Errorf("look up beside a rule named lookup: %d, lookups %v", res.StatusCode, p.f.be.net.Lookups())
	}

	// Save and rename through the editor, then delete.
	p.apply(p.review(with(p.ruleForm("/rules/lookup"), "note", "Office prefixes"), http.StatusOK))
	if r, i := fileDoc(t, p.file()).Rule("lookup"); i != 1 || r.Note.V != "Office prefixes" {
		t.Fatalf("save of rule lookup: %d %+v", i, r)
	}
	p.apply(p.review(with(p.ruleForm("/rules/lookup"), "name", "office"), http.StatusOK))
	if _, i := fileDoc(t, p.file()).Rule("office"); i != 1 {
		t.Fatalf("rename of rule lookup:\n%s", p.file())
	}
	p.apply(p.review(with(p.ruleForm("/rules/office"), "name", "lookup"), http.StatusOK))
	del := formByID(t, p.get("/rules/lookup"), "rule-delete")
	p.apply(p.review(del, http.StatusOK))
	if _, i := fileDoc(t, p.file()).Rule("lookup"); i >= 0 {
		t.Fatalf("delete of rule lookup:\n%s", p.file())
	}

	// No other POST is served under /rules.
	for _, path := range []string{"/rules", "/rules/restricted", "/rules/new"} {
		res := p.b.doWith(p.h, req{method: http.MethodPost, path: path, form: url.Values{"csrf": {p.csrf}}})
		if res.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("POST %s: %d, want 405", path, res.StatusCode)
		}
	}
}

// fileDoc returns the model of a configuration text.
func fileDoc(t *testing.T, text string) *config.Doc {
	t.Helper()
	d, _, r := config.DocOfFor([]byte(text), "config.toml", sysx.Darwin)
	if d == nil {
		t.Fatalf("invalid file: %v", r.Errors)
	}
	return d
}
