package config

import (
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/authority"
	"github.com/neutrospec/cuttle/internal/policy"
	"github.com/neutrospec/cuttle/internal/sysx"
)

// TestConfigRDGateway checks RG4 of design 0013 and BA-R1 of OI-0006:
// each D12 error of [rd_gateway] has a sample that fails with its key
// path and line and no other error, an upstream at a forward's or the RD
// Gateway's listener among them; each warning sample passes with exactly
// the warnings it documents; the valid samples parse to the table with
// normalized names and the defaults, and survive the canonical writer with
// [rd_gateway] after [proxy.remote]; every sample gives the same report on
// the Windows platform; the policy takes rd_gateway.ports as the port
// policy of remote channels; and RestartRequired lists rd_gateway.listen
// when it changes and only then.
func TestConfigRDGateway(t *testing.T) {
	invalid, _ := filepath.Glob("testdata/rdgateway/invalid/*.toml")
	if len(invalid) < 18 {
		t.Fatalf("only %d invalid samples", len(invalid))
	}
	for _, path := range invalid {
		want, data := readExpectations(t, path)
		cfg, r := ParseFor(data, path, sysx.Darwin)
		if cfg != nil || len(r.Errors) == 0 {
			t.Errorf("%s: accepted", path)
			continue
		}
		checkExpectations(t, path, want, r)
		if len(r.Errors) != len(want) {
			t.Errorf("%s: %d errors, %d documented:\n%s", path, len(r.Errors), len(want), issues(r.Errors))
		}
	}
	warn, _ := filepath.Glob("testdata/rdgateway/warn/*.toml")
	if len(warn) < 4 {
		t.Fatalf("only %d warning samples", len(warn))
	}
	for _, path := range warn {
		want, data := readExpectations(t, path)
		cfg, r := ParseFor(data, path, sysx.Darwin)
		if cfg == nil {
			t.Errorf("%s: rejected:\n%s", path, issues(r.Errors))
			continue
		}
		checkExpectations(t, path, want, r)
		if len(r.Warnings) != len(want) {
			t.Errorf("%s: %d warnings, %d documented:\n%s", path, len(r.Warnings), len(want), issues(r.Warnings))
		}
	}

	parse := func(text string) (*Config, *Report) {
		t.Helper()
		c, r := ParseFor([]byte(text), "t.toml", sysx.Darwin)
		if c == nil {
			t.Fatalf("%s", issues(r.Errors))
		}
		return c, r
	}
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	full := read("testdata/rdgateway/valid/gateway.toml")
	cfg, r := parse(full)
	if len(r.Warnings) > 0 {
		t.Errorf("gateway.toml warnings:\n%s", issues(r.Warnings))
	}
	want := &RDGateway{Names: []string{"rdg.internal.example", "rdg.office.example"}, Listen: netip.MustParseAddrPort("10.8.0.6:443"),
		Ports: []uint16{3389, 3390}, Keepalive: 30 * time.Second}
	if !reflect.DeepEqual(cfg.RDGateway, want) {
		t.Errorf("rd_gateway %+v, want %+v", cfg.RDGateway, want)
	}
	if s := cfg.PolicySettings(); !slices.Equal(s.ChannelPorts, []uint16{3389, 3390}) {
		t.Errorf("channel ports %v", s.ChannelPorts)
	}
	defaults, r := parse(read("testdata/rdgateway/valid/defaults.toml"))
	if len(r.Warnings) > 0 {
		t.Errorf("defaults.toml warnings:\n%s", issues(r.Warnings))
	}
	want = &RDGateway{Names: []string{"rdg.internal.example"}, Listen: netip.MustParseAddrPort("127.0.0.1:18443"),
		Ports: []uint16{3389}, Keepalive: time.Minute}
	if !reflect.DeepEqual(defaults.RDGateway, want) {
		t.Errorf("defaults %+v, want %+v", defaults.RDGateway, want)
	}
	// Without the table the RD Gateway is off and channels have no port.
	off, _ := parse("name = \"x\"\n[proxy]\ndefault = \"direct\"\n")
	if off.RDGateway != nil || off.PolicySettings().ChannelPorts != nil || off.RDGatewayListen().IsValid() {
		t.Errorf("without [rd_gateway]: %+v", off.RDGateway)
	}
	// ports = [] refuses every remote channel; keepalive "0s" turns the
	// keepalives off and, with idle_timeout "0s", the budget warning too.
	empty, r := parse("name = \"x\"\n[proxy]\ndefault = \"direct\"\nidle_timeout = \"0s\"\n[rd_gateway]\nnames = [\"rdg.example.net\"]\nlisten = \"127.0.0.1:1\"\nports = []\nkeepalive = \"0s\"\n")
	if g := empty.RDGateway; g == nil || len(g.Ports) != 0 || g.Keepalive != 0 || len(r.Warnings) != 0 {
		t.Errorf("empty ports and no keepalive: %+v, %s", g, issues(r.Warnings))
	}
	pc, err := authority.ParseConnect("pc.example.net:3389")
	if err != nil {
		t.Fatal(err)
	}
	d := policy.New(empty.PolicySettings()).Decide(pc, policy.KindChannel, policy.SourceRemote, nil)
	if d.Rule != policy.RulePort {
		t.Errorf("remote channel with ports = []: rule %q", d.Rule)
	}

	// The keys pass on the Windows platform, and every sample gives the
	// same report there.
	all, _ := filepath.Glob("testdata/rdgateway/*/*.toml")
	for _, path := range all {
		data := read(path)
		_, wr := ParseFor([]byte(data), path, sysx.Windows)
		_, dr := ParseFor([]byte(data), path, sysx.Darwin)
		if !reflect.DeepEqual(wr, dr) {
			t.Errorf("%s: Windows %+v, darwin %+v", path, wr, dr)
		}
	}

	// The canonical writer keeps the table, after [proxy.remote] and
	// before [admin], keys in the order of D12; a table without keys is
	// written too, so that its required key shows as an error.
	checkCanonical(t, "gateway.toml", []byte(full))
	doc, _, _ := DocOfFor([]byte(full), "gateway.toml", sysx.Darwin)
	wantDoc := Some(DocRDGateway{Names: Some([]string{"RDG.Internal.Example.", "rdg.office.example"}), Listen: Some("10.8.0.6:443"),
		Ports: Some([]int64{3389, 3390}), Keepalive: Some("30s")})
	if !reflect.DeepEqual(doc.RDGateway, wantDoc) {
		t.Errorf("doc %+v", doc.RDGateway)
	}
	enc := string(doc.Encode())
	remote, gw, rule := strings.Index(enc, "[proxy.remote]"), strings.Index(enc, "[rd_gateway]"), strings.Index(enc, "[[rule]]")
	if remote < 0 || gw < remote || rule < gw {
		t.Errorf("table order: remote %d, rd_gateway %d, rule %d\n%s", remote, gw, rule, enc)
	}
	if !strings.Contains(enc, "[rd_gateway]\nnames = [\"RDG.Internal.Example.\", \"rdg.office.example\"]\nlisten = \"10.8.0.6:443\"\nports = [3389, 3390]\nkeepalive = \"30s\"\n") {
		t.Errorf("rd_gateway keys not in the canonical order:\n%s", enc)
	}
	c := doc.Clone()
	c.RDGateway.V.Names.V[0] = "changed"
	if doc.RDGateway.V.Names.V[0] != "RDG.Internal.Example." {
		t.Error("Clone shares the names")
	}
	bare := &Doc{Name: "x", Proxy: DocProxy{Default: "direct"}, RDGateway: Some(DocRDGateway{})}
	if _, r := ParseFor(bare.Encode(), "bare.toml", sysx.Darwin); len(r.Errors) != 1 || r.Errors[0].Key != "rd_gateway.names" {
		t.Errorf("table without keys: %s", issues(r.Errors))
	}

	// restart_required lists rd_gateway.listen while it differs: a changed
	// listener, and a removed or added table with a listener.
	for _, c := range []struct {
		name, from, to string
		restart        bool
	}{
		{"names", `"rdg.office.example"]`, `"rdg.other.example"]`, false},
		{"ports", "ports = [3389, 3390]", "ports = [3389]", false},
		{"keepalive", `keepalive = "30s"`, `keepalive = "1m"`, false},
		{"listen", `listen = "10.8.0.6:443"`, `listen = "10.8.0.6:8443"`, true},
		{"no listen", `listen = "10.8.0.6:443"`, ``, true},
	} {
		if !strings.Contains(full, c.from) {
			t.Fatalf("%s: sample lacks %q", c.name, c.from)
		}
		next, _ := parse(strings.Replace(full, c.from, c.to, 1))
		if got := RestartRequired(cfg, next); slices.Contains(got, "rd_gateway.listen") != c.restart {
			t.Errorf("%s: restart_required %v", c.name, got)
		}
	}
	if got := RestartRequired(cfg, off); !slices.Contains(got, "rd_gateway.listen") {
		t.Errorf("removed table: restart_required %v", got)
	}
	noListen, _ := parse("name = \"x\"\n[proxy]\ndefault = \"direct\"\n[rd_gateway]\nnames = [\"rdg.example.net\"]\n")
	if got := RestartRequired(off, noListen); slices.Contains(got, "rd_gateway.listen") {
		t.Errorf("added table without a listener: restart_required %v", got)
	}
}

// TestConfigRDGatewayAction checks the configuration part of RH1 of
// design 0013: action = "rd-gateway" without [rd_gateway], in either
// default, and with a key that requires direct each fail with their key
// path and line and no other error; the unreachable warning appears with
// neither a listener nor an rd-gateway rule, and an rd-gateway rule
// silences it; the valid sample decides the gateway name rd-gateway for
// local and remote clients, and the canonical writer keeps the action;
// the samples without interfaces give the same report on the Windows
// platform.
func TestConfigRDGatewayAction(t *testing.T) {
	invalid, _ := filepath.Glob("testdata/rdaction/invalid/*.toml")
	if len(invalid) < 6 {
		t.Fatalf("only %d invalid samples", len(invalid))
	}
	for _, path := range invalid {
		want, data := readExpectations(t, path)
		cfg, r := ParseFor(data, path, sysx.Darwin)
		if cfg != nil || len(r.Errors) == 0 {
			t.Errorf("%s: accepted", path)
			continue
		}
		checkExpectations(t, path, want, r)
		if len(r.Errors) != len(want) {
			t.Errorf("%s: %d errors, %d documented:\n%s", path, len(r.Errors), len(want), issues(r.Errors))
		}
	}
	warn, _ := filepath.Glob("testdata/rdaction/warn/*.toml")
	if len(warn) < 1 {
		t.Fatal("no warning sample")
	}
	for _, path := range warn {
		want, data := readExpectations(t, path)
		cfg, r := ParseFor(data, path, sysx.Darwin)
		if cfg == nil {
			t.Errorf("%s: rejected:\n%s", path, issues(r.Errors))
			continue
		}
		checkExpectations(t, path, want, r)
		if len(r.Warnings) != len(want) {
			t.Errorf("%s: %d warnings, %d documented:\n%s", path, len(r.Warnings), len(want), issues(r.Warnings))
		}
	}

	path := "testdata/rdaction/valid/handoff.toml"
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg, r := ParseFor(data, path, sysx.Darwin)
	if cfg == nil {
		t.Fatalf("%s: rejected:\n%s", path, issues(r.Errors))
	}
	if len(r.Warnings) > 0 {
		t.Errorf("%s: warnings without a listener but with an rd-gateway rule:\n%s", path, issues(r.Warnings))
	}
	if got := cfg.Rules[0].Route; got != (policy.Route{Action: policy.ActionRDGateway}) || got.String() != "rd-gateway" {
		t.Errorf("rule rdg: route %+v", got)
	}
	p := policy.New(cfg.PolicySettings())
	rdg, err := authority.ParseConnect("rdg.internal.example:443")
	if err != nil {
		t.Fatal(err)
	}
	for _, src := range []policy.SourceClass{policy.SourceLocal, policy.SourceRemote} {
		if d := p.Decide(rdg, policy.KindConnect, src, nil); d.Rule != "rdg" || d.Action != policy.ActionRDGateway || d.AllowPrivate {
			t.Errorf("%s CONNECT: rule %q, action %s", src, d.Rule, d.Action)
		}
	}
	checkCanonical(t, path, data)
	doc, _, _ := DocOfFor(data, path, sysx.Darwin)
	if enc := string(doc.Encode()); !strings.Contains(enc, "ports = [443]\naction = \"rd-gateway\"\n") {
		t.Errorf("the canonical form lost the action:\n%s", enc)
	}

	// Glob returns the host's separators, backslashes on Windows, so the
	// sample is skipped by its base name rather than a suffix with '/'.
	all, _ := filepath.Glob("testdata/rdaction/*/*.toml")
	for _, path := range all {
		if filepath.Base(path) == "interfaces.toml" {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		_, wr := ParseFor(data, path, sysx.Windows)
		_, dr := ParseFor(data, path, sysx.Darwin)
		if !reflect.DeepEqual(wr, dr) {
			t.Errorf("%s: Windows %+v, darwin %+v", path, wr, dr)
		}
	}
}
