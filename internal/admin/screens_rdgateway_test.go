package admin

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// TestAdminScreensRDGateway is the browser check of the pages of design
// 0013 D14 (RU4): the Forwards page with each forward's last 24 hours in
// one line on a phone and its menu's link to the forward's hosts (A14 of
// design 0005, TASK-0065), its editor dialog with the live check and the
// route it shows, the review with D15's advice, the RD
// Gateway page with its sessions, certificate, client setup, settings,
// renewal dialog, and its off state, the overview, live, and rules pages
// of a gateway instance with the route rd-gateway, and Test a URL as a
// channel, each at 1280 and 390 px in light and dark appearance without
// sideways scrolling or console errors; and without the script, the
// pages work as links and forms: both clients' setup steps show, Renew
// opens its confirmation page, the Forwards page shows, and the forward
// editor is a page.
//
// It starts a browser, so T0 and T1 skip it; scripts/admin-check runs it
// with CUTTLE_ADMIN_CHROME=1, and CUTTLE_ADMIN_CHROME_OUT names a
// directory for the screenshots.
func TestAdminScreensRDGateway(t *testing.T) {
	if os.Getenv("CUTTLE_ADMIN_CHROME") != "1" {
		t.Skip("starts headless Chrome; run scripts/admin-check")
	}
	s := newScreens(t)
	widths := []struct {
		px     int
		mobile bool
	}{{1280, false}, {390, true}}

	// The edge instance with forwards.
	s.f.withForwards()
	for _, scheme := range []string{"light", "dark"} {
		s.p.ColorScheme(scheme)
		for _, w := range widths {
			s.p.Viewport(w.px, 900, w.mobile)
			sfx := fmt.Sprintf("-%d-%s", w.px, scheme)
			s.p.Navigate(s.base + "/forwards")
			// The forward's own last 24 hours, in one line on a phone.
			var day struct {
				Text  string `json:"text"`
				Lines int    `json:"lines"`
			}
			s.eval(`(() => { const r = document.querySelector('.ent:has(a[href="/forwards/rdg"]) .r-traffic');
				return {text: r.textContent, lines: new Set([...r.children].map((d) => Math.round(d.getBoundingClientRect().top))).size}; })()`, &day)
			if !strings.Contains(day.Text, "1,014 conn") || !strings.Contains(day.Text, "2 failed") || (w.mobile && day.Lines != 1) {
				t.Errorf("rdg's last 24 hours%s: %+v", sfx, day)
			}
			s.check("forwards"+sfx, "Forwards")
			// The editor in its dialog: the live check shows the route
			// that the draft gets under Target.
			s.click(`.page-head a[data-fragment="forward-editor"]`)
			s.wait("the editor dialog", `document.getElementById("editor-dialog").open && document.getElementById("forward-form")`)
			s.typeInto("#f-name", "rdg-alt")
			s.typeInto("#f-listen", "127.0.0.1:18445")
			s.typeInto("#f-dest", "rdg.internal.example:443")
			s.wait("the route now", `/Route now:/.test(document.getElementById("target-route").textContent) && document.querySelector("#target-route .badge.upstream")`)
			var wide bool
			s.eval(`(() => { const d = document.getElementById("editor-dialog"); return d.scrollWidth > d.clientWidth; })()`, &wide)
			if wide {
				t.Errorf("the forward dialog%s scrolls sideways", sfx)
			}
			s.check("forward-dialog"+sfx, "Forwards")
			// A blocked target: the validator's warning under Target.
			s.typeInto("#f-dest", "tracker.example:443")
			s.wait("the blocked warning", `/is blocked for a local client/.test((document.getElementById("f-dest-issues") || {}).textContent || "") && document.querySelector("#target-route .badge.block")`)
			s.check("forward-dialog-blocked"+sfx, "Forwards")
			s.typeInto("#f-dest", "rdg.internal.example:443")
			s.click(`#forward-form [data-primary]`)
			s.wait("the review", `document.getElementById("review-dialog").open && document.querySelector("#review-dialog .notices")`)
			if got := s.text("#review-dialog .notices"); !strings.Contains(got, "Forward only to a service that uses TLS") || !strings.Contains(got, "forward changes apply at the next start.") {
				t.Errorf("forward review%s notices: %q", sfx, got)
			}
			s.check("forward-review"+sfx, "Forwards")
			s.press("Escape", "Escape", 27, 0)
			s.p.Navigate(s.base + "/forwards")
			// The row menu.
			s.click(`.ent:has(a[href="/forwards/rdg"]) details.r-menu > summary`)
			if got := s.text(`.ent:has(a[href="/forwards/rdg"]) .menu a[href="/domains?forward=rdg&window=24h"]`); got != "Hosts in the last 24 hours" {
				t.Errorf("rdg's menu%s: %q", sfx, got)
			}
			s.check("forwards-menu"+sfx, "Forwards")
		}
	}
	// Add one through the dialog, review, and apply.
	s.p.ColorScheme("light")
	s.p.Viewport(1280, 900, false)
	s.p.Navigate(s.base + "/forwards")
	s.click(`.page-head a[data-fragment="forward-editor"]`)
	s.wait("the editor dialog", `document.getElementById("editor-dialog").open && document.getElementById("forward-form")`)
	s.typeInto("#f-name", "rdg-alt")
	s.typeInto("#f-listen", "127.0.0.1:18445")
	s.typeInto("#f-dest", "rdg.internal.example:443")
	s.click(`#forward-form [data-primary]`)
	if toast := s.apply(); !strings.Contains(toast, "Restart required") {
		t.Errorf("toast after adding a forward: %q", toast)
	}
	if !strings.Contains(readFile(t, s.f.be.path), `name = "rdg-alt"`) {
		t.Fatal("the forward was not written")
	}
	s.clean("forwards")

	// The gateway instance.
	g := s.f.withGateway(gatewayConfig, []string{"rdg.internal.example"}, s.f.clock.Now().Add(-24*time.Hour))
	pages := []struct{ path, h1, name string }{
		{"/rd-gateway", "RD Gateway", "rd-gateway"},
		{"/", "Overview", "rd-overview"},
		{"/live", "Live", "rd-live"},
		{"/rules?channel=1&source=remote&test=pc1.internal.example", "Rules", "rd-channel-test"},
		{"/rd-gateway/renew", "Renew the certificate?", "rd-renew-page"},
	}
	record(s.f.be.st, statsKey("rdg.internal.example", "rd-gateway", "rdg"), 96, true, false, 120<<10, 23<<20)
	record(s.f.be.st, statsKey("pc1.internal.example", "direct", "work-pcs"), 41, true, false, 580<<10, 40<<20)
	flush(t, s.f.be.st)
	for _, scheme := range []string{"light", "dark"} {
		s.p.ColorScheme(scheme)
		for _, w := range widths {
			s.p.Viewport(w.px, 900, w.mobile)
			sfx := fmt.Sprintf("-%d-%s", w.px, scheme)
			for _, pg := range pages {
				s.p.Navigate(s.base + pg.path)
				s.check(pg.name+sfx, pg.h1)
			}
			// The fingerprint keeps its four lines inside its cell.
			s.p.Navigate(s.base + "/rd-gateway")
			var fp struct {
				Lines int  `json:"lines"`
				Wide  bool `json:"wide"`
			}
			s.eval(`(() => { const f = document.querySelector(".fp"); const dd = f.closest("dd");
				return {lines: f.querySelectorAll("span").length, wide: f.scrollWidth > dd.clientWidth + 1}; })()`, &fp)
			if fp.Lines != 4 || fp.Wide {
				t.Errorf("fingerprint%s: %+v", sfx, fp)
			}
			// The client setup's tabs switch the steps.
			s.click(`.guide-tabs input[value="mstsc"]`)
			var shown struct {
				Mac bool `json:"mac"`
				Win bool `json:"win"`
			}
			s.eval(`({mac: document.querySelector(".steps li.g-mac").offsetHeight > 0, win: document.querySelector(".steps li.g-win").offsetHeight > 0})`, &shown)
			if shown.Mac || !shown.Win {
				t.Errorf("mstsc tab%s: %+v", sfx, shown)
			}
			s.eval(`document.getElementById("clients").scrollIntoView()`, nil)
			s.check("rd-guide-mstsc"+sfx, "RD Gateway")
			// The renewal's confirmation dialog.
			s.click(`.cert-actions a[data-dialog="renew-dialog"]`)
			s.wait("the renew dialog", `document.getElementById("renew-dialog").open`)
			s.check("rd-renew"+sfx, "RD Gateway")
			s.press("Escape", "Escape", 27, 0)
			// The settings, with "These ports".
			s.click(`#rd-form input[name="ports"][value="these"]`)
			s.wait("the ports list", `document.querySelector("#rd-form .choice-sub").offsetHeight > 0`)
			s.eval(`document.getElementById("settings").scrollIntoView()`, nil)
			s.check("rd-settings"+sfx, "RD Gateway")
			s.click("#savebar-discard")
			s.p.WaitLoad()
		}
	}
	// Renew with the script: the dialog's form posts, and the page shows
	// the new fingerprint with its notice.
	s.p.ColorScheme("light")
	s.p.Viewport(1280, 900, false)
	s.p.Navigate(s.base + "/rd-gateway")
	old := g.fingerprint()
	s.click(`.cert-actions a[data-dialog="renew-dialog"]`)
	s.wait("the renew dialog", `document.getElementById("renew-dialog").open`)
	s.click(`#renew-dialog button[type="submit"]`)
	s.p.WaitLoad()
	if fp := g.fingerprint(); fp == old || !strings.Contains(s.text(".fp"), strings.Join(strings.Fields(fp)[:8], " ")) ||
		!strings.Contains(s.text(".toast"), "Certificate renewed and reloaded.") || !strings.Contains(s.text(".renewed"), "Renewed.") {
		t.Errorf("after renew: %q, %q", s.text(".fp"), s.text(".toast"))
	}
	s.check("rd-renewed-1280-light", "RD Gateway")
	// Change the names through review and apply, which warns that the
	// certificate keeps its names.
	s.eval(`document.getElementById("settings").scrollIntoView()`, nil)
	s.paste("f-names-entry", "rdg.office.example,")
	s.wait("the save bar", `!document.getElementById("savebar").hidden`)
	s.click("#savebar-submit")
	s.wait("the review", `document.getElementById("review-dialog").open && document.querySelector("#review-dialog .notices")`)
	if got := s.text("#review-dialog .notices"); !strings.Contains(got, "The certificate keeps its names until you renew it") {
		t.Errorf("names review: %q", got)
	}
	s.check("rd-names-review-1280-light", "RD Gateway")
	s.apply()
	s.p.Navigate(s.base + "/live")
	if got := s.text(".banners"); !strings.Contains(got, "The RD Gateway certificate does not cover rdg.office.example.") {
		t.Errorf("live banner: %q", got)
	}
	s.check("rd-banner-1280-light", "Live")

	// The off state.
	s.write(strings.Replace(strings.Replace(gatewayConfig, "[rd_gateway]\nnames = [\"rdg.internal.example\"]\n\n", "", 1),
		"name = \"rdg\"\nhosts = [\"rdg.internal.example\"]\nports = [443]\naction = \"rd-gateway\"\n\n[[rule]]\n", "", 1))
	for _, scheme := range []string{"light", "dark"} {
		s.p.ColorScheme(scheme)
		for _, w := range widths {
			s.p.Viewport(w.px, 900, w.mobile)
			sfx := fmt.Sprintf("-%d-%s", w.px, scheme)
			s.p.Navigate(s.base + "/rd-gateway")
			s.check("rd-off"+sfx, "RD Gateway")
		}
	}
	s.p.ColorScheme("light")
	s.p.Viewport(1280, 900, false)
	s.p.Navigate(s.base + "/rd-gateway")
	s.click("a[data-turn-on]")
	s.p.WaitLoad()
	var focus string
	s.eval(`document.activeElement ? (document.activeElement.id || document.activeElement.className) : ""`, &focus)
	if !strings.Contains(focus, "f-names") {
		t.Errorf("Turn on focused %q", focus)
	}
	s.check("rd-turn-on-1280-light", "RD Gateway")
	s.write(gatewayConfig)

	// Without the script: both clients' steps, the confirmation page, and
	// the forward editor as a page.
	s.chrome.Call(s.p.Session, "Emulation.setScriptExecutionDisabled", map[string]any{"value": true}, nil)
	s.p.Navigate(s.base + "/rd-gateway")
	var plain struct {
		Script bool `json:"script"`
		Mac    bool `json:"mac"`
		Win    bool `json:"win"`
		Tabs   bool `json:"tabs"`
	}
	s.eval(`({script: document.documentElement.classList.contains("js"),
		mac: document.querySelector(".steps li.g-mac").offsetHeight > 0, win: document.querySelector(".steps li.g-win").offsetHeight > 0,
		tabs: document.querySelector(".guide-tabs").offsetHeight > 0})`, &plain)
	if plain.Script || !plain.Mac || !plain.Win || plain.Tabs {
		t.Errorf("client setup without the script: %+v", plain)
	}
	for _, scheme := range []string{"light", "dark"} {
		s.p.ColorScheme(scheme)
		for _, w := range widths {
			s.p.Viewport(w.px, 900, w.mobile)
			s.p.Navigate(s.base + "/rd-gateway")
			s.check(fmt.Sprintf("rd-gateway-noscript-%d-%s", w.px, scheme), "RD Gateway")
		}
	}
	s.p.ColorScheme("light")
	s.p.Viewport(1280, 900, false)
	s.p.Navigate(s.base + "/rd-gateway")
	s.click(`.cert-actions a[href="/rd-gateway/renew"]`)
	s.p.WaitLoad()
	if st := s.state(); st.Path != "/rd-gateway/renew" || st.H1 != "Renew the certificate?" {
		t.Errorf("renew without the script: %+v", st)
	}
	s.p.Navigate(s.base + "/forwards")
	s.f.withForwards()
	for _, scheme := range []string{"light", "dark"} {
		s.p.ColorScheme(scheme)
		for _, w := range widths {
			s.p.Viewport(w.px, 900, w.mobile)
			s.p.Navigate(s.base + "/forwards")
			s.check(fmt.Sprintf("forwards-noscript-%d-%s", w.px, scheme), "Forwards")
		}
	}
	s.p.ColorScheme("light")
	s.p.Viewport(1280, 900, false)
	s.p.Navigate(s.base + "/forwards")
	s.click(`a.e-name[href="/forwards/rdg"]`)
	s.p.WaitLoad()
	if st := s.state(); st.Path != "/forwards/rdg" || !strings.HasPrefix(st.H1, "Edit forward") {
		t.Errorf("forward editor without the script: %+v", st)
	}
	s.check("forward-page-noscript-1280-light", "Edit forward")
	s.clean("without the script")
	s.chrome.Call(s.p.Session, "Emulation.setScriptExecutionDisabled", map[string]any{"value": false}, nil)
	s.chrome.Close()
}
