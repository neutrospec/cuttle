package config

import (
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/neutrospec/cuttle/internal/policy"
	"github.com/neutrospec/cuttle/internal/sysx"
)

// TestConfigBindPrivate checks R14 of design 0010: bind_private on a rule
// that is not direct, and on a rule without its own interfaces, fails
// with its key path and line and no other error; a valid rule with the
// key, allow_private, and private cidrs has no warning, because the 0008
// D6 list warning is absent for its private addresses (D11), while the
// same rule with bind_private = false and a rule without the key keep
// that warning, and a rule with the key keeps a warning for loopback,
// which stays on system routing: with allow_loopback, with cidrs that
// are all loopback, and with non-public cidrs that include loopback. The
// canonical form writes the key after interfaces (D12).
func TestConfigBindPrivate(t *testing.T) {
	invalid, _ := filepath.Glob("testdata/bind/invalid/*.toml")
	if len(invalid) < 2 {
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
	data, err := os.ReadFile("testdata/bind/valid/bind.toml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, r := ParseFor(data, "bind.toml", sysx.Darwin)
	if cfg == nil || len(r.Warnings) > 0 {
		t.Fatalf("valid sample: errors:\n%swarnings:\n%s", issues(r.Errors), issues(r.Warnings))
	}
	if rule := cfg.Rules[0]; !rule.BindPrivate || strings.Join(rule.Interfaces, ",") != "eth-a,eth-b" {
		t.Errorf("rule %+v", rule)
	}
	warn, _ := filepath.Glob("testdata/bind/warn/*.toml")
	if len(warn) < 2 {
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

	// Canonical order: name, ..., allow_private, interfaces, bind_private.
	d, _, rep := DocOfFor(data0(t, "testdata/bind/valid/bind.toml"), "bind.toml", sysx.Darwin)
	if d == nil {
		t.Fatalf("DocOf: %v", rep.Err())
	}
	if !d.Rules[0].BindPrivate.Set || !d.Rules[0].BindPrivate.V {
		t.Fatalf("doc rule %+v", d.Rules[0])
	}
	out := string(d.Encode())
	if !strings.Contains(out, "allow_private = true\ninterfaces = [\"eth-a\", \"eth-b\"]\nbind_private = true\n") {
		t.Errorf("canonical form:\n%s", out)
	}
	if again, r := ParseFor([]byte(out), "canonical.toml", sysx.Darwin); again == nil || !again.Rules[0].BindPrivate {
		t.Errorf("canonical form does not parse with the key: %v", r.Err())
	}
	// A cleared key is not written.
	d.Rules[0].BindPrivate = Opt[bool]{}
	if out := string(d.Encode()); strings.Contains(out, "bind_private") {
		t.Errorf("unset key written:\n%s", out)
	}
}

func data0(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestExplainBindPrivate checks the bind_private clause of R14 (design
// 0010 D9): a direct route decided by a rule with bind_private names the
// flag, and its interfaces line says that private addresses are bound
// only when a default route alone covers them or no route does; the
// explanation makes no route query, since it has no route source at all.
// Without the key the line keeps "public addresses only".
func TestExplainBindPrivate(t *testing.T) {
	cfg, r := ParseFor(data0(t, "testdata/bind/valid/bind.toml"), "bind.toml", sysx.Darwin)
	if cfg == nil {
		t.Fatalf("config: %v", r.Err())
	}
	for _, c := range []struct {
		target string
		addrs  []string
		action string
		ifaces string
		addr   string
	}{
		{"app.internal.example:443", nil, "direct (allow_private, bind_private)",
			"eth-a, eth-b (rule office); public addresses, and private ones that only a default route or no route covers",
			"checked after resolution; allows public and private addresses"},
		{"10.20.0.5:443", nil, "direct (allow_private, bind_private)",
			"eth-a, eth-b (rule office); public addresses, and private ones that only a default route or no route covers",
			"allowed: private address"},
		{"app.example.net:443", []string{"10.20.0.5"}, "direct (allow_private, bind_private)",
			"eth-a, eth-b (rule office); public addresses, and private ones that only a default route or no route covers",
			"dial 10.20.0.5: allowed, private address"},
		{"other.example:443", nil, "direct", "system routing", "checked after resolution; allows public addresses"},
	} {
		var list []netip.Addr
		for _, s := range c.addrs {
			list = append(list, netip.MustParseAddr(s))
		}
		e, err := Explain(cfg, c.target, policy.SourceLocal, list)
		if err != nil {
			t.Fatal(err)
		}
		if got := e.ActionText(); got != c.action {
			t.Errorf("%s: action %q, want %q", c.target, got, c.action)
		}
		if got := e.InterfacesText(); got != c.ifaces {
			t.Errorf("%s: interfaces %q, want %q", c.target, got, c.ifaces)
		}
		if got := e.AddressText(); got != c.addr {
			t.Errorf("%s: address %q, want %q", c.target, got, c.addr)
		}
	}

	// Without the key: the same list, public addresses only.
	cfg, r = ParseFor([]byte(strings.Replace(string(data0(t, "testdata/bind/valid/bind.toml")), "bind_private = true\n", "", 1)), "plain.toml", sysx.Darwin)
	if cfg == nil {
		t.Fatalf("config: %v", r.Err())
	}
	e, err := Explain(cfg, "app.internal.example:443", policy.SourceLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := e.InterfacesText(); got != "eth-a, eth-b (rule office); public addresses only" || e.BindPrivate {
		t.Errorf("without the key: %q, bind_private %v", got, e.BindPrivate)
	}
}
