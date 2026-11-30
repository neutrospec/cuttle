package admin

import (
	"strings"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/control"
)

// TestAdminInterfacesRecheck checks the T1 part of criterion K5 of design
// 0012 (D12): the Interfaces page and the overview say "Demoted, recheck
// in …, every …" for a demoted interface and "Demoted, recheck due" once
// its recheck time has passed; the Proxy page shows the cap after "First
// recheck after demotion" with its placeholder, and a save writes it
// after interface_demotion in the canonical form.
func TestAdminInterfacesRecheck(t *testing.T) {
	p := newPipeline(t)
	demote := func(at time.Time) {
		p.f.be.mu.Lock()
		defer p.f.be.mu.Unlock()
		p.f.be.status.Interfaces[0] = control.Interface{Name: "eth-a", Device: "en7", State: "demoted", Families: []string{"ipv4"},
			Since: p.f.clock.Now().Add(-10 * time.Minute), RecheckAt: at.UTC().Format(time.RFC3339Nano), RecheckInterval: "4m0s",
			RechecksFailed: 3}
	}
	check := func(want string) {
		t.Helper()
		badge := `<span class="state demoted">` + want + `</span>`
		for _, path := range []string{"/interfaces", "/"} {
			if body := p.get(path); !strings.Contains(body, badge) {
				t.Errorf("%s lacks %q", path, badge)
			}
		}
	}
	demote(p.f.clock.Now().Add(3*time.Minute + 12*time.Second))
	check("Demoted, recheck in 3 min, every 4 min")
	demote(p.f.clock.Now().Add(-5 * time.Second))
	check("Demoted, recheck due")
	for _, path := range []string{"/interfaces", "/"} {
		if strings.Contains(p.get(path), "Demoted until") {
			t.Errorf("%s still says Demoted until", path)
		}
	}

	body := p.get("/proxy")
	first, longest := strings.Index(body, ">First recheck after demotion<"), strings.Index(body, ">Longest recheck interval<")
	if first < 0 || longest < first || !strings.Contains(body, `placeholder="5m, the default"`) ||
		!strings.Contains(body, "up to the longest interval. 0s turns demotion off.") {
		t.Errorf("proxy page timings: first %d, longest %d", first, longest)
	}
	p.save("/proxy", "interface_recheck_max", "2m", "interface_demotion", "20s")
	if px := docOf(t, p.file()).Proxy; px.InterfaceRecheckMax.V != "2m" {
		t.Errorf("interface_recheck_max %+v", px.InterfaceRecheckMax)
	}
	if !strings.Contains(p.file(), "interface_demotion = \"20s\"\ninterface_recheck_max = \"2m\"\n") {
		t.Errorf("canonical order:\n%s", p.file())
	}
	if got := p.f.be.Config().Proxy.InterfaceRecheckMax; got != 2*time.Minute {
		t.Errorf("reloaded cap %v", got)
	}
	p.save("/proxy", "interface_recheck_max", "")
	if px := docOf(t, p.file()).Proxy; px.InterfaceRecheckMax.Set {
		t.Errorf("cleared cap still set: %+v", px.InterfaceRecheckMax)
	}
}
