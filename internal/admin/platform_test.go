package admin

import (
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/neutrospec/cuttle/internal/config"
	"github.com/neutrospec/cuttle/internal/sysx"
)

// newPipelineOn is newPipeline for a server with platform p's validation
// and wording, signed in, over the example as p runs it.
func newPipelineOn(t *testing.T, p sysx.Platform) *pipeline {
	t.Helper()
	f := newFixtureOn(t, true, testListen, p)
	f.withExampleOn(p)
	f.withLinks()
	pl := &pipeline{t: t, f: f, h: f.s}
	pl.b = f.browser()
	pl.csrf = pl.b.login()
	return pl
}

// unavailablePanel is the notice of design 0011 D9.
const unavailablePanel = `<div class="empty" role="status"><h3>Interface selection is not available on Windows</h3><p>Direct routes and upstreams follow Windows routing.</p></div>`

// interfaceMarkers are the parts of the pages that only interface
// selection has: links to the Interfaces page, the interface list editor
// and its inputs, the bind_private and failover_private checkboxes and
// badges (design 0012 D12, D14), the proxy page's Interfaces section, and
// the domains page's interface filter.
var interfaceMarkers = []string{`href="/interfaces`, `data-iflist`, `name="ifaces_list"`, `name="bind_private"`, `name="failover_private"`,
	`name="interfaces"`, `<h2>Interfaces</h2>`, `name="interface"`, `id="ifstate-h"`, `name="interface_attempt_timeout" value`}

// TestAdminWindowsPlatform checks the admin UI with the Windows platform
// (design 0011 D9, H14): no page links to the Interfaces page, and the
// navigation has no Interfaces entry; /interfaces, /interfaces/new, a
// Define… link, and a definition's page answer 200 with the D9 notice and
// read no interface table; the rule, upstream, and proxy forms render no
// interface field and no bind_private checkbox; a rule saved from its
// form, new or edited, has no interfaces or bind_private key, and a proxy
// save keeps the interface timings; the domains page has no interface
// filter; and the pages say this PC where macOS says this Mac. The same
// pages on darwin keep every interface part and say this Mac.
func TestAdminWindowsPlatform(t *testing.T) {
	pages := []string{"/", "/domains", "/live", "/rules", "/rules/new", "/rules/loopback", "/rules/restricted",
		"/upstreams", "/upstreams/new", "/upstreams/gateway", "/proxy", "/remote", "/general", "/account", "/settings"}
	t.Run("windows", func(t *testing.T) {
		p := newPipelineOn(t, sysx.Windows)
		for _, path := range pages {
			body := p.get(path)
			for _, m := range interfaceMarkers {
				if path == "/proxy" && m == `name="interface_attempt_timeout" value` {
					continue // the hidden input that carries the timing
				}
				if strings.Contains(body, m) {
					t.Errorf("%s has %q", path, m)
				}
			}
			if strings.Contains(body, "this Mac") || strings.Contains(body, "macOS routing") {
				t.Errorf("%s says this Mac or macOS routing", path)
			}
		}
		for _, path := range []string{"/interfaces", "/interfaces/new", "/interfaces/new?device=en8", "/interfaces/eth-a"} {
			res := p.b.doWith(p.h, req{method: http.MethodGet, path: path})
			body := bodyOf(t, res)
			if res.StatusCode != http.StatusOK || !strings.Contains(body, unavailablePanel) || !strings.Contains(body, "<h1>Interfaces</h1>") ||
				strings.Contains(body, "Detected on") || strings.Contains(body, `href="/interfaces`) {
				t.Errorf("%s: %d:\n%s", path, res.StatusCode, body)
			}
		}
		if n := p.f.be.linkReads; n != 0 {
			t.Errorf("the interface table was read %d times", n)
		}
		// The host noun.
		for path, want := range map[string]string{
			"/rules/loopback": "Allow loopback and this PC&#39;s own addresses",
			"/general":        "Hourly traffic per host, kept on this PC.",
			"/remote":         "never this PC or its loopback.",
		} {
			if body := p.get(path); !strings.Contains(body, strings.ReplaceAll(want, "&#39;", "'")) && !strings.Contains(body, want) {
				t.Errorf("%s lacks %q", path, want)
			}
		}
		// Signed out, as the sign-in page shows only then.
		res := p.f.browser().get("/login")
		if body := bodyOf(t, res); !strings.Contains(body, "The admin UI of this PC's cuttle instance.") {
			t.Errorf("login page:\n%s", body)
		}
		if body := p.get("/domains"); !strings.Contains(body, "Hosts by route, rule, and source, ordered by bytes.") {
			t.Errorf("domains lead:\n%s", body)
		}

		// A new direct rule saved from its form.
		form := with(formByID(t, p.get("/rules/new"), "rule-form"), "name", "nas", "domains", "nas.home.arpa",
			"allow_private", "true")
		if form.Get("ifaces") != "default" {
			t.Errorf("new rule form ifaces %q", form.Get("ifaces"))
		}
		p.apply(p.review(form, http.StatusOK))
		// An edit of a direct rule.
		form = with(formByID(t, p.get("/rules/loopback"), "rule-form"), "note", "edited")
		p.apply(p.review(form, http.StatusOK))
		d := docOf(t, p.file())
		for _, name := range []string{"nas", "loopback"} {
			r, i := d.Rule(name)
			if i < 0 || r.Interfaces.Set || r.BindPrivate.Set {
				t.Errorf("rule %s: %+v", name, r)
			}
		}
		if r, _ := d.Rule("nas"); r.Action != "direct" || !r.AllowPrivate.Set {
			t.Errorf("rule nas: %+v", r)
		}
		if strings.Contains(p.file(), "interface") {
			t.Errorf("the file names interfaces:\n%s", p.file())
		}
		// An upstream saved from its form.
		form = with(formByID(t, p.get("/upstreams/gateway"), "upstream-form"), "note", "edited")
		if form.Get("ifaces") != "system" {
			t.Errorf("upstream form ifaces %q", form.Get("ifaces"))
		}
		p.apply(p.review(form, http.StatusOK))
		if u, _ := docOf(t, p.file()).Upstream("gateway"); u.Interfaces.Set || u.Note.V != "edited" {
			t.Errorf("upstream gateway: %+v", u)
		}
		// A proxy save keeps the interface timings, which stay valid, the
		// recheck cap among them (design 0012 D12, D14).
		p.write(strings.Replace(p.file(), "[proxy]\n", "[proxy]\ninterface_attempt_timeout = \"2s\"\ninterface_demotion = \"1m\"\ninterface_recheck_max = \"10m\"\n", 1))
		proxyPage := p.get("/proxy")
		if !strings.Contains(proxyPage, `<input type="hidden" name="interface_recheck_max" value="10m">`) {
			t.Errorf("the Windows proxy page lacks the cap's hidden input")
		}
		form = with(pageForm(t, proxyPage, settingsFormStart), "connect_timeout", "20s")
		if form.Get("interface_attempt_timeout") != "2s" || form.Get("interface_demotion") != "1m" || form.Get("interface_recheck_max") != "10m" {
			t.Errorf("proxy form timings: %q %q %q", form.Get("interface_attempt_timeout"), form.Get("interface_demotion"), form.Get("interface_recheck_max"))
		}
		p.apply(p.review(form, http.StatusOK))
		px := docOf(t, p.file()).Proxy
		if px.ConnectTimeout.V != "20s" || px.InterfaceAttemptTimeout.V != "2s" || px.InterfaceDemotion.V != "1m" ||
			px.InterfaceRecheckMax.V != "10m" || px.Interfaces.Set {
			t.Errorf("proxy after the save: %+v", px)
		}

		// A candidate with interface keys is refused with the D9 message,
		// through the Advanced editor's validation.
		form = with(p.editorForm(), "text", p.file()+"\n[[interface]]\nname = \"eth-a\"\nmac = \"00:00:5e:00:53:0a\"\n")
		if body := p.review(form, http.StatusUnprocessableEntity); !strings.Contains(body, "interface[1]: "+config.InterfacesUnavailable) {
			t.Errorf("review of interface keys:\n%s", body)
		}
	})
	t.Run("darwin", func(t *testing.T) {
		p := newPipelineOn(t, sysx.Darwin)
		for path, want := range map[string][]string{
			"/":                {`href="/interfaces"`, `id="ifstate-h"`},
			"/domains":         {`name="interface"`, "Hosts by route, rule, source, and interface, ordered by bytes."},
			"/rules/loopback":  {`data-iflist`, `name="bind_private"`, `name="failover_private"`, "Allow loopback and this Mac's own addresses"},
			"/upstreams/lab":   {`data-iflist`, `name="ifaces"`, `name="bind_private"`, `name="failover_private"`},
			"/proxy":           {`data-iflist`, `<h2>Interfaces</h2>`, `name="interface_attempt_timeout"`},
			"/interfaces":      {"Detected on this Mac", `href="/interfaces/new"`},
			"/interfaces/new":  {"A name for one of this Mac&#39;s network interfaces"},
			"/remote":          {"never this Mac or its loopback."},
			"/general":         {"kept on this Mac."},
			"/interfaces/wifi": {`name="device"`},
		} {
			body := p.get(path)
			for _, w := range want {
				if !strings.Contains(body, w) {
					t.Errorf("%s lacks %q", path, w)
				}
			}
			if strings.Contains(body, unavailablePanel) || strings.Contains(body, "this PC") {
				t.Errorf("%s has the Windows wording", path)
			}
		}
	})
}

// platformTexts are the texts of TestAdminPlatformWording on one
// platform.
type platformTexts struct {
	// restart follows the restart-only keys in a save's toast; the shell
	// banner shows it on its own line.
	restart, review, rule, connect, liveHead string
}

var (
	macOSTexts = platformTexts{
		restart:  "Restart with <code>brew services restart cuttle</code> to use the new values.",
		review:   "Nothing is written until you apply the review. Command-Enter reviews.",
		rule:     "The password file must have mode 0600 and belong to the user that runs\ncuttle.",
		connect:  "Name lookup and connect, all addresses and interfaces together; 100ms to 10m.",
		liveHead: `<th>Source</th><th>Interface</th><th class="n">Age</th>`,
	}
	// html/template writes the plus sign of Ctrl+Enter as &#43;.
	windowsTexts = platformTexts{
		restart:  "Restart cuttle (<code>cuttle stop</code>, then start it again) to use the new values.",
		review:   "Nothing is written until you apply the review. Ctrl&#43;Enter reviews.",
		rule:     "The password file must have an owner-only access list and belong to the user that runs\ncuttle.",
		connect:  "Name lookup and connect, all addresses together; 100ms to 10m.",
		liveHead: `<th>Source</th><th class="n">Age</th>`,
	}
)

// TestAdminPlatformWording checks the texts that differ by platform beyond
// HostNoun (design 0011 D9, OI-0006 AN-R1): the restart line of the shell
// banner and of a save's toast, the review shortcut of the Proxy, Remote
// clients, General, and Advanced forms, the password file's rule on the
// disabled sign-in page, the Live page's Interface column, and the
// Connect hint. Each platform shows its own form and never the other's,
// and on Windows no page shows a macOS form.
func TestAdminPlatformWording(t *testing.T) {
	for _, c := range []struct {
		name        string
		p           sysx.Platform
		want, other platformTexts
	}{{"windows", sysx.Windows, windowsTexts, macOSTexts}, {"darwin", sysx.Darwin, macOSTexts, windowsTexts}} {
		t.Run(c.name, func(t *testing.T) {
			p := newPipelineOn(t, c.p)
			check := func(what, body, want, other string) {
				t.Helper()
				if !strings.Contains(body, want) || strings.Contains(body, other) {
					t.Errorf("%s: want %q and not %q:\n%s", what, want, other, body)
				}
			}
			for _, path := range []string{"/proxy", "/remote", "/general", "/settings"} {
				check(path+": review shortcut", p.get(path), c.want.review, c.other.review)
			}
			check("/proxy: Connect hint", p.get("/proxy"), c.want.connect, c.other.connect)
			live := p.get("/live")
			check("/live: columns", live, c.want.liveHead, c.other.liveHead)
			if n := strings.Count(live, `data-label="Interface"`); (n == 5) != c.p.InterfaceSelection || (n != 0 && n != 5) {
				t.Errorf("/live: %d Interface cells for 5 tunnels", n)
			}

			p.f.be.mu.Lock()
			p.f.be.restart = []string{"proxy.listen"}
			p.f.be.mu.Unlock()
			for _, path := range []string{"/", "/live", "/settings", "/proxy"} {
				check(path+": restart banner", p.get(path), "<span>"+c.want.restart+"</span>", c.other.restart)
			}
			if c.p == sysx.Windows {
				// No page shows a macOS form, banners included.
				for _, path := range []string{"/", "/domains", "/live", "/rules", "/rules/new", "/rules/loopback", "/upstreams",
					"/upstreams/new", "/upstreams/gateway", "/proxy", "/remote", "/general", "/account", "/settings"} {
					body := p.get(path)
					for _, m := range []string{"brew services", "Command-Enter", "mode 0600", `data-label="Interface"`, "<th>Interface</th>",
						"interfaces together"} {
						if strings.Contains(body, m) {
							t.Errorf("%s has %q", path, m)
						}
					}
				}
			}
			p.f.be.mu.Lock()
			p.f.be.restart = nil
			p.f.be.mu.Unlock()

			// The toast of a settings form save, shown after the redirect,
			// and of an Advanced save, with a restart-only key.
			p.save("/proxy", "listen", "127.0.0.1:41730")
			check("proxy save: toast", p.get("/proxy"), "<code>proxy.listen</code> changes apply at the next start. "+c.want.restart, c.other.restart)
			text := strings.Replace(p.file(), `"127.0.0.1:41730"`, `"127.0.0.1:41731"`, 1)
			form := with(p.editorForm(), "text", text)
			res, body := p.post("/settings", form)
			if res.StatusCode != http.StatusOK {
				t.Fatalf("Advanced save: %d:\n%s", res.StatusCode, body)
			}
			check("Advanced save: toast", body, "<code>proxy.listen</code> changes apply at the next start. "+c.want.restart, c.other.restart)

			// The sign-in page without a usable password file.
			if err := os.Remove(p.f.pwPath); err != nil {
				t.Fatal(err)
			}
			check("/login: password rule", bodyOf(t, p.f.browser().get("/login")), c.want.rule, c.other.rule)
		})
	}
}
