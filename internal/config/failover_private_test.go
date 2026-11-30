package config

import (
	"net/netip"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/policy"
	"github.com/neutrospec/cuttle/internal/sysx"
)

// TestConfigFailoverPrivate checks P1 of design 0012 (D11, D14): each
// error has a sample that fails with its key path and line and no other
// error, bind_private on an upstream without its own interfaces,
// failover_private without bind_private on a rule and on an upstream,
// both keys on an upstream: rule, which gets both errors with the
// failover_private message of OI-0006 AV-R4, and interface_recheck_max
// of 500ms and 2h; failover_private = false without bind_private passes;
// each warning sample has exactly its documented warnings: bind_private
// on upstreams at a public and a loopback literal, none for their
// failover_private; the split list warning for a loopback literal and for
// a private literal without bind_private, none for a private literal with
// it; the "has no interfaces" warning for a public literal and a name but
// not for a private or loopback literal; and interface_recheck_max = 10s
// with interface_demotion = 30s, which is not shown without a list,
// with demotion off, or for a file that does not set the cap, such as one
// with interface_demotion = 6m alone. With the Windows platform, bind_private and
// failover_private on an upstream and failover_private on a rule, each
// false, get the one 0011 D9 error and nothing else, and
// interface_recheck_max none. The canonical form writes the keys after
// interfaces and bind_private (D12).
func TestConfigFailoverPrivate(t *testing.T) {
	invalid, _ := filepath.Glob("testdata/failover/invalid/*.toml")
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

	data := data0(t, "testdata/failover/valid/failover.toml")
	cfg, r := ParseFor(data, "failover.toml", sysx.Darwin)
	if cfg == nil || len(r.Warnings) > 0 {
		t.Fatalf("valid sample: errors:\n%swarnings:\n%s", issues(r.Errors), issues(r.Warnings))
	}
	if u := cfg.Upstreams[0]; !u.BindPrivate || !u.FailoverPrivate || strings.Join(u.Interfaces, ",") != "eth-a,eth-b" {
		t.Errorf("upstream egress %+v", u)
	}
	if u := cfg.Upstreams[1]; u.BindPrivate || u.FailoverPrivate {
		t.Errorf("upstream plain %+v", u)
	}
	if r := cfg.Rules[2]; r.Name != "office" || !r.BindPrivate || !r.FailoverPrivate {
		t.Errorf("rule office %+v", r)
	}
	if r := cfg.Rules[3]; r.Name != "lan" || r.BindPrivate || r.FailoverPrivate {
		t.Errorf("rule lan %+v", r)
	}

	warn, _ := filepath.Glob("testdata/failover/warn/*.toml")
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
		for _, w := range r.Warnings {
			if strings.HasSuffix(w.Key, ".failover_private") {
				t.Errorf("%s: warning for failover_private: %s", path, w)
			}
		}
	}

	// The recheck cap: its default, and no warning without a list or with
	// demotion off (design 0012 D9, D11).
	if cfg.Proxy.InterfaceRecheckMax != 5*time.Minute {
		t.Errorf("default interface_recheck_max %v", cfg.Proxy.InterfaceRecheckMax)
	}
	for _, text := range []string{
		"name = \"cuttle-test\"\n[proxy]\ndefault = \"direct\"\ninterface_demotion = \"30s\"\ninterface_recheck_max = \"10s\"\n",
		strings.Replace(string(data0(t, "testdata/failover/warn/recheck-max.toml")), `interface_demotion = "30s"`, `interface_demotion = "0s"`, 1),
	} {
		c, r := ParseFor([]byte(text), "cap.toml", sysx.Darwin)
		if c == nil || len(r.Warnings) != 0 || c.Proxy.InterfaceRecheckMax != 10*time.Second {
			t.Errorf("cap below the base without effect: %v %v\n%s", r.Errors, r.Warnings, text)
		}
	}
	// A file that sets a demotion above the 5m default and no cap, as a
	// 0.3.0 file may, gets no warning about the key it does not have.
	if c, r := ParseFor(data0(t, "testdata/failover/valid/demotion-without-cap.toml"), "demotion-without-cap.toml", sysx.Darwin); c == nil ||
		len(r.Errors)+len(r.Warnings) != 0 || c.Proxy.InterfaceDemotion != 6*time.Minute || c.Proxy.InterfaceRecheckMax != 5*time.Minute {
		t.Errorf("demotion 6m without a cap: errors %v, warnings %v", r.Errors, r.Warnings)
	}

	// Windows: each key, whatever its value, gets the one D9 error;
	// interface_recheck_max is valid and has no effect (D14).
	src := `name = "cuttle-test"
[proxy]
default = "direct"
interface_recheck_max = "2m"

[[upstream]]
name = "egress"
address = "10.30.0.10:8080"
disclosure = "none"
bind_private = false
failover_private = false

[[rule]]
name = "partner"
domains = ["partner.example"]
action = "upstream:egress"

[[rule]]
name = "lan"
domains = ["lan.example"]
action = "direct"
failover_private = false
`
	_, wr := ParseFor([]byte(src), "w.toml", sysx.Windows)
	want := []Issue{
		{File: "w.toml", Line: lineOf(t, src, "bind_private", 1), Key: "upstream[1].bind_private", Msg: InterfacesUnavailable},
		{File: "w.toml", Line: lineOf(t, src, "failover_private", 1), Key: "upstream[1].failover_private", Msg: InterfacesUnavailable},
		{File: "w.toml", Line: lineOf(t, src, "failover_private", 2), Key: "rule[2].failover_private", Msg: InterfacesUnavailable},
	}
	got := slices.Clone(wr.Errors)
	slices.SortFunc(got, func(a, b Issue) int { return a.Line - b.Line })
	if !reflect.DeepEqual(got, want) || len(wr.Warnings) != 0 {
		t.Errorf("Windows:\n got %v, warnings %v\nwant %v", got, wr.Warnings, want)
	}
	if dc, dr := ParseFor([]byte(src), "w.toml", sysx.Darwin); dc == nil || len(dr.Errors)+len(dr.Warnings) != 0 ||
		dc.Proxy.InterfaceRecheckMax != 2*time.Minute {
		t.Errorf("darwin: %v %v", dr.Errors, dr.Warnings)
	}

	// Canonical order: interfaces, bind_private, failover_private, in
	// both tables.
	d, _, rep := DocOfFor(data, "failover.toml", sysx.Darwin)
	if d == nil {
		t.Fatalf("DocOf: %v", rep.Err())
	}
	if u := d.Upstreams[0]; !u.BindPrivate.V || !u.FailoverPrivate.V || !d.Upstreams[1].FailoverPrivate.Set || d.Upstreams[1].FailoverPrivate.V {
		t.Fatalf("doc upstreams %+v", d.Upstreams)
	}
	if !d.Rules[2].FailoverPrivate.V || !d.Rules[3].FailoverPrivate.Set {
		t.Fatalf("doc rules %+v", d.Rules)
	}
	out := string(d.Encode())
	for _, want := range []string{
		"disclosure = \"none\"\ninterfaces = [\"eth-a\", \"eth-b\"]\nbind_private = true\nfailover_private = true\n\n[[upstream]]",
		"allow_private = true\ninterfaces = [\"eth-a\", \"eth-b\"]\nbind_private = true\nfailover_private = true\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("canonical form lacks %q:\n%s", want, out)
		}
	}
	if again, r := ParseFor([]byte(out), "canonical.toml", sysx.Darwin); again == nil || !again.Upstreams[0].FailoverPrivate ||
		!again.Rules[2].FailoverPrivate || !reflect.DeepEqual(again.Upstreams, cfg.Upstreams) {
		t.Errorf("canonical form does not parse with the keys: %v", r.Err())
	}
	// Cleared keys are not written.
	d.Upstreams[0].FailoverPrivate, d.Upstreams[1].FailoverPrivate = Opt[bool]{}, Opt[bool]{}
	d.Rules[2].FailoverPrivate, d.Rules[3].FailoverPrivate = Opt[bool]{}, Opt[bool]{}
	if out := string(d.Encode()); strings.Contains(out, "failover_private") {
		t.Errorf("unset key written:\n%s", out)
	}

	// The upstream keys count as settings, so that a reload gives a new
	// transport (design 0012 D5).
	a := cfg.Upstreams[0]
	for _, b := range []Upstream{a, a, a} {
		if !a.Equal(b) {
			t.Fatal("equal upstreams differ")
		}
	}
	b := a
	b.FailoverPrivate = false
	c := a
	c.BindPrivate = false
	if a.Equal(b) || a.Equal(c) {
		t.Error("Equal ignores bind_private or failover_private")
	}
}

// TestExplainFailoverPrivate checks P7 of design 0012 (D10, OI-0006
// AV-R3): config.Explain prints the interfaces line for an upstream and a
// rule with bind_private alone and with both keys, the 0008 line without
// them, and names failover_private among a rule's direct flags; the
// explanation makes no route query, since it has no route source at all.
func TestExplainFailoverPrivate(t *testing.T) {
	const (
		bindOnly = "public addresses, and private ones that only a default route or no route covers"
		both     = "public addresses, and private ones that only a default route or no route covers or whose route goes through a listed interface, that interface first"
	)
	base := string(data0(t, "testdata/failover/valid/failover.toml"))
	for _, c := range []struct {
		name, text, target string
		action, ifaces     string
		bind, failover     bool
	}{
		{"upstream with both", base, "app.partner.example:443", "upstream:egress -> 10.30.0.10:8080 (disclosure none)",
			"eth-a, eth-b (upstream egress); " + both, true, true},
		{"upstream with bind_private", strings.Replace(base, "bind_private = true\nfailover_private = true\n\n[[upstream]]", "bind_private = true\n\n[[upstream]]", 1),
			"app.partner.example:443", "upstream:egress -> 10.30.0.10:8080 (disclosure none)", "eth-a, eth-b (upstream egress); " + bindOnly, true, false},
		{"upstream without the keys", strings.Replace(base, "bind_private = true\nfailover_private = true\n\n[[upstream]]", "\n[[upstream]]", 1),
			"app.partner.example:443", "upstream:egress -> 10.30.0.10:8080 (disclosure none)", "eth-a, eth-b (upstream egress); public addresses only", false, false},
		{"rule with both", base, "10.20.0.5:443", "direct (allow_private, bind_private, failover_private)",
			"eth-a, eth-b (rule office); " + both, true, true},
		{"rule with bind_private", strings.Replace(base, "bind_private = true\nfailover_private = true\n\n[[rule]]\nname = \"lan\"", "bind_private = true\n\n[[rule]]\nname = \"lan\"", 1),
			"10.20.0.5:443", "direct (allow_private, bind_private)", "eth-a, eth-b (rule office); " + bindOnly, true, false},
		{"system routing", base, "other.example:443", "upstream:plain -> 10.30.0.11:8080 (disclosure none)", "system routing", false, false},
	} {
		cfg, r := ParseFor([]byte(c.text), "x.toml", sysx.Darwin)
		if cfg == nil {
			t.Fatalf("%s: %v", c.name, r.Err())
		}
		e, err := Explain(cfg, c.target, policy.SourceLocal, []netip.Addr{netip.MustParseAddr("10.20.0.5")})
		if err != nil {
			t.Fatal(err)
		}
		if got := e.ActionText(); got != c.action {
			t.Errorf("%s: action %q, want %q", c.name, got, c.action)
		}
		if got := e.InterfacesText(); got != c.ifaces {
			t.Errorf("%s: interfaces %q, want %q", c.name, got, c.ifaces)
		}
		if bind, failover := e.PrivatePlacement(); bind != c.bind || failover != c.failover {
			t.Errorf("%s: placement %v %v, want %v %v", c.name, bind, failover, c.bind, c.failover)
		}
	}
}
