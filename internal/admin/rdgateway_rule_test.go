package admin

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/neutrospec/cuttle/internal/config"
	"github.com/neutrospec/cuttle/internal/stats"
	"github.com/neutrospec/cuttle/internal/sysx"
)

// rdGatewayTable is an [rd_gateway] table for the rule editor's option.
const rdGatewayTable = `
[rd_gateway]
names = ["rdg.internal.example"]
listen = "127.0.0.1:18445"
`

// actionOption is the rule editor's radio of the rd-gateway action.
const actionOption = `<input type="radio" name="action" value="rd-gateway"`

// TestAdminRuleRDGateway checks the rule editor part of RH6 of design
// 0013 (D14): the action control offers "RD Gateway on this instance"
// only while [rd_gateway] is configured or the form already has the
// action, with D14's hint; a new rule with the action round-trips
// through review and apply, its editor shows the action checked, an
// untouched form changes nothing, and the chain shows the action as a
// badge; a direct rule changed to the action loses its direct keys;
// without [rd_gateway] a posted rd-gateway action is refused on the
// action field and the re-rendered form keeps the choice; Test a URL
// says what the action does for a tunnel and for plain HTTP.
func TestAdminRuleRDGateway(t *testing.T) {
	p := newPipeline(t)
	for _, path := range []string{"/rules/new", "/rules/restricted"} {
		if body := p.get(path); strings.Contains(body, actionOption) || strings.Contains(body, "RD Gateway on this instance") {
			t.Errorf("%s offers rd-gateway without [rd_gateway]", path)
		}
	}
	// Without [rd_gateway] the validator refuses the action on its field,
	// and the form keeps it, so that the operator sees the choice.
	form := with(p.ruleForm("/rules/new"), "name", "rdg", "hosts", "rdg.internal.example", "ports", "443", "action", "rd-gateway",
		"position", "first")
	body := p.review(form, http.StatusUnprocessableEntity)
	if !strings.Contains(textOf(body), `"rd-gateway" needs [rd_gateway] on this instance`) ||
		!strings.Contains(body, actionOption+` checked>`) || !strings.Contains(body, `href="#f-action"`) {
		t.Errorf("rd-gateway without [rd_gateway]:\n%s", mainText(body))
	}

	p.write(exampleConfig + rdGatewayTable)
	body = p.get("/rules/new")
	if !strings.Contains(body, actionOption+`><span class="rd-gateway">RD Gateway on this instance</span>`) ||
		!strings.Contains(body, `<span class="h-rd-gateway">Hands CONNECT tunnels for these names to this instance's RD Gateway. Use it for the gateway name that an edge instance forwards.</span>`) {
		t.Errorf("new rule form without the option or its hint:\n%s", mainText(body))
	}
	form = with(p.ruleForm("/rules/new"), "name", "rdg", "hosts", "rdg.internal.example", "ports", "443", "action", "rd-gateway",
		"position", "first")
	rdg := config.DocRule{Name: "rdg", Hosts: config.Some([]string{"rdg.internal.example"}), Ports: config.Some([]int64{443}),
		Action: "rd-gateway"}
	want := p.docEdit(func(d *config.Doc) { d.InsertRule(rdg, 0) })
	body = p.review(form, http.StatusOK)
	if got := applyForm(t, body).Get("text"); got != want {
		t.Fatalf("new rd-gateway rule:\n%s\nwant\n%s", got, want)
	}
	p.apply(body)
	if p.file() != want || !strings.Contains(p.file(), "ports = [443]\naction = \"rd-gateway\"\n") {
		t.Fatalf("file after apply:\n%s", p.file())
	}
	body = p.get("/rules/rdg")
	if !strings.Contains(body, actionOption+` checked>`) {
		t.Errorf("the editor of an rd-gateway rule does not show the action")
	}
	if got := p.ruleForm("/rules/rdg").Get("action"); got != "rd-gateway" {
		t.Errorf("editor form action %q", got)
	}
	if body := p.review(p.ruleForm("/rules/rdg"), http.StatusOK); !strings.Contains(body, "No change to the configuration.") {
		t.Errorf("untouched rd-gateway rule:\n%s", mainText(body))
	}
	if row := rowOf(t, p.get("/rules"), "rdg"); !strings.Contains(row, `<span class="badge rd-gateway"><span class="sw"></span>rd-gateway</span>`) {
		t.Errorf("chain row without the rd-gateway badge:\n%s", row)
	}

	// A direct rule with flags becomes an rd-gateway rule without them.
	body = p.review(with(p.ruleForm("/rules/loopback"), "action", "rd-gateway"), http.StatusOK)
	nd, _, _ := config.DocOfFor([]byte(applyForm(t, body).Get("text")), "x", sysx.Darwin)
	if r, _ := nd.Rule("loopback"); r.Action != "rd-gateway" || r.AllowLoopback.Set || r.Interfaces.Set {
		t.Errorf("direct to rd-gateway keeps direct keys: %+v", r)
	}

	// Test a URL says what the action does.
	for target, answer := range map[string]string{
		"https://rdg.internal.example/":    "Answer 200, then this instance's RD Gateway takes the tunnel; nothing is dialed",
		"http://rdg.internal.example:443/": "Answer 400: the RD Gateway takes only CONNECT tunnels",
	} {
		body := p.get("/rules?" + url.Values{"test": {target}, "source": {"local"}}.Encode())
		m := resultRE.FindStringSubmatch(body)
		if m == nil {
			t.Fatalf("%s: no result:\n%s", target, mainText(body))
		}
		if got := textOf(m[2]); !strings.Contains(got, answer) || !strings.Contains(m[0]+m[2], `badge rd-gateway`) || strings.Contains(got, "Interfaces ") {
			t.Errorf("%s: result %q", target, got)
		}
	}
}

// TestAdminRDGatewayTrafficRows checks that statistics rows of the route
// rd-gateway (design 0013 D13) leave the Overview and the Domains page
// working: the Overview keeps its route summary and Interfaces section,
// gives the route a panel titled for the RD Gateway with its badge, and
// links to the domain table filtered by the route, which lists the host;
// no page shows a query error.
func TestAdminRDGatewayTrafficRows(t *testing.T) {
	f := newFixture(t, true)
	f.withExample()
	f.be.mu.Lock()
	st := f.be.st
	f.be.mu.Unlock()
	record(st, stats.RowKey{Host: "rdg.internal.example", Action: "rd-gateway", Rule: "rdg", Source: "remote"}, 2, true, false, 3<<10, 900<<10)
	flush(t, st)
	b := f.browser()
	b.login()
	body := bodyOf(t, b.get("/"))
	if strings.Contains(body, "Statistics query failed") {
		t.Fatalf("overview query error:\n%s", textOf(body))
	}
	for _, want := range []string{
		`<section class="panel c-rd-gateway">`,
		`<h3>Handed to the RD Gateway</h3><span class="badge rd-gateway"><span class="sw"></span>rd-gateway</span>`,
		`href="/domains?route=rd-gateway&amp;window=24h"`,
		`id="top-h"`, `id="ifaces-h"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("overview lacks %q", want)
		}
	}
	sentence := regexp.MustCompile(`(?s)<p class="hero-sentence">(.*?)</p>`).FindStringSubmatch(body)
	if sentence == nil || !strings.Contains(html.UnescapeString(tagRE.ReplaceAllString(sentence[1], "")), "to rd-gateway") {
		t.Errorf("sentence: %q", sentence)
	}
	res := b.get("/domains?route=rd-gateway&window=24h")
	body = bodyOf(t, res)
	if res.StatusCode != http.StatusOK || strings.Contains(body, "Statistics query failed") || strings.Contains(body, "unknown route") {
		t.Fatalf("domains filtered by rd-gateway: %d\n%s", res.StatusCode, textOf(body))
	}
	cells := regexp.MustCompile(`<td class="host lead-cell">([^<]*)</td>`).FindAllStringSubmatch(body, -1)
	if len(cells) != 1 || cells[0][1] != "rdg.internal.example" ||
		!strings.Contains(body, `<option value="rd-gateway" selected>`) || !strings.Contains(body, `<span class="badge rd-gateway">`) {
		t.Errorf("domains filtered by rd-gateway: hosts %q\n%s", cells, textOf(body))
	}
}
