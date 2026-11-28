package config

import (
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/neutrospec/cuttle/internal/policy"
)

// TestConfigRemotePrivate checks G1 of design 0010: each D7 error of
// allow_remote_private has a sample that fails with its key path and line
// and with no other error: a rule that is not direct, one without
// allow_private, a ports-only rule, and each catch-all prefix by address
// in cidrs and in resolved_cidrs, where the widest allowed prefixes of the
// same list pass. The widest allowed prefixes form a valid sample without
// warnings. Each D11 warning has a sample that passes with exactly the
// warnings it documents: the key while proxy.remote.allow_direct is false,
// a prefix that contains a non-loopback listener, and one that overlaps
// proxy.remote.sources, both also in their NAT64 forms.
func TestConfigRemotePrivate(t *testing.T) {
	invalid, _ := filepath.Glob("testdata/remote/invalid/*.toml")
	if len(invalid) < 5 {
		t.Fatalf("only %d invalid samples", len(invalid))
	}
	for _, path := range invalid {
		want, data := readExpectations(t, path)
		cfg, r := Parse(data, path)
		if cfg != nil || len(r.Errors) == 0 {
			t.Errorf("%s: accepted", path)
			continue
		}
		checkExpectations(t, path, want, r)
		if len(r.Errors) != len(want) {
			t.Errorf("%s: %d errors, %d documented:\n%s", path, len(r.Errors), len(want), issues(r.Errors))
		}
	}
	valid, _ := filepath.Glob("testdata/remote/valid/*.toml")
	if len(valid) == 0 {
		t.Fatal("no valid sample")
	}
	for _, path := range valid {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		cfg, r := Parse(data, path)
		if cfg == nil || len(r.Warnings) > 0 {
			t.Errorf("%s: errors:\n%swarnings:\n%s", path, issues(r.Errors), issues(r.Warnings))
			continue
		}
		for _, rule := range cfg.Rules {
			if !rule.AllowRemotePrivate {
				t.Errorf("%s: rule %s lost allow_remote_private", path, rule.Name)
			}
		}
	}
	warn, _ := filepath.Glob("testdata/remote/warn/*.toml")
	if len(warn) < 3 {
		t.Fatalf("only %d warning samples", len(warn))
	}
	for _, path := range warn {
		want, data := readExpectations(t, path)
		cfg, r := Parse(data, path)
		if cfg == nil {
			t.Errorf("%s: rejected:\n%s", path, issues(r.Errors))
			continue
		}
		checkExpectations(t, path, want, r)
		if len(r.Warnings) != len(want) {
			t.Errorf("%s: %d warnings, %d documented:\n%s", path, len(r.Warnings), len(want), issues(r.Warnings))
		}
	}
}

// TestExplainRemotePrivate checks the remote column of design 0010 D7 in
// config.Explain (D9): a remote client's direct route through a rule with
// allow_remote_private names the flag and allows a private address, by
// name and as a literal, but not one inside proxy.remote.sources, also in
// its NAT64 form; without the flag the same address is refused; a local
// client's decision never carries the flag.
func TestExplainRemotePrivate(t *testing.T) {
	cfg, r := Parse([]byte(`name = "cuttle-test"
[proxy]
default = "direct"

[proxy.remote]
sources = ["10.8.0.1/32"]
allow_direct = true
default = "direct"

[[rule]]
name = "office"
domains = ["internal.example"]
cidrs = ["10.8.0.0/24", "10.20.0.0/16"]
action = "direct"
allow_private = true
allow_remote_private = true
`), "explain.toml")
	if cfg == nil {
		t.Fatalf("config: %v", r.Err())
	}
	explain := func(target string, src policy.SourceClass, addrs ...string) Explanation {
		t.Helper()
		var list []netip.Addr
		for _, s := range addrs {
			list = append(list, netip.MustParseAddr(s))
		}
		e, err := Explain(cfg, target, src, list)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	for _, c := range []struct {
		target string
		src    policy.SourceClass
		addrs  []string
		action string
		addr   string
	}{
		{"app.internal.example:443", policy.SourceRemote, []string{"10.21.0.5"}, "direct (allow_remote_private)",
			"dial 10.21.0.5: allowed, private address"},
		{"10.20.0.5:443", policy.SourceRemote, nil, "direct (allow_remote_private)", "allowed: private address"},
		{"10.8.0.1:443", policy.SourceRemote, nil, "direct (allow_remote_private)", "refused: private address, 502 destination_ip_prohibited"},
		{"edge.internal.example:443", policy.SourceRemote, []string{"64:ff9b::a08:1", "10.20.0.5"}, "direct (allow_remote_private)",
			"dial 64:ff9b::a08:1: refused, private address; 10.20.0.5: allowed, private address"},
		{"10.21.0.5:443", policy.SourceRemote, nil, "direct", "refused: private address, 502 destination_ip_prohibited"},
		{"app.internal.example:443", policy.SourceLocal, []string{"10.8.0.1"}, "direct (allow_private)",
			"dial 10.8.0.1: allowed, private address"},
	} {
		e := explain(c.target, c.src, c.addrs...)
		if got := e.ActionText(); got != c.action {
			t.Errorf("%s (%s): action %q, want %q", c.target, c.src, got, c.action)
		}
		if got := e.AddressText(); got != c.addr {
			t.Errorf("%s (%s): address %q, want %q", c.target, c.src, got, c.addr)
		}
		if c.src == policy.SourceLocal && e.AllowRemotePrivate {
			t.Errorf("%s: a local decision carries allow_remote_private", c.target)
		}
	}
	// A name without addresses: private addresses are among those allowed.
	if got := explain("app.internal.example:443", policy.SourceRemote).AddressText(); !strings.Contains(got, "private") {
		t.Errorf("unresolved remote name: %q", got)
	}
}
