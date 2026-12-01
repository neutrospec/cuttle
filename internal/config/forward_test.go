package config

import (
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/neutrospec/cuttle/internal/policy"
	"github.com/neutrospec/cuttle/internal/sysx"
)

// TestConfigForward checks the configuration part of FW1 of design 0013:
// each D12 error of [[forward]] has a sample that fails with its key path
// and line and no other error; the warning sample passes with exactly the
// block warnings it documents, and a target that reaches an address rule
// first gets none; the valid sample passes without warnings and keeps its
// entries, with the target normalized and the note; every sample gives the
// same report on the Windows platform; and a [[forward]] with a note
// survives the canonical writer, in its place after the upstreams and
// before the rules. RestartRequired lists forward when the set of forward
// listeners changes and only then.
func TestConfigForward(t *testing.T) {
	invalid, _ := filepath.Glob("testdata/forward/invalid/*.toml")
	if len(invalid) < 15 {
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

	warn, _ := filepath.Glob("testdata/forward/warn/*.toml")
	if len(warn) == 0 {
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

	const valid = "testdata/forward/valid/forwards.toml"
	data, err := os.ReadFile(valid)
	if err != nil {
		t.Fatal(err)
	}
	cfg, r := ParseFor(data, valid, sysx.Darwin)
	if cfg == nil || len(r.Warnings) > 0 {
		t.Fatalf("%s: errors:\n%swarnings:\n%s", valid, issues(r.Errors), issues(r.Warnings))
	}
	want := []Forward{
		{Name: "rdg", Note: "Windows App on this machine", Listen: netip.MustParseAddrPort("127.0.0.1:443"), Target: "rdg.internal.example:443"},
		{Name: "rdg-lan", Listen: netip.MustParseAddrPort("192.0.2.20:443"), Target: "rdg.internal.example:443"},
		{Name: "ssh", Listen: netip.MustParseAddrPort("[::1]:2222"), Target: "[2001:db8::22]:22"},
		{Name: "addr", Listen: netip.MustParseAddrPort("127.0.0.1:2223"), Target: "files.internal.example:445"},
	}
	if !reflect.DeepEqual(cfg.Forwards, want) {
		t.Errorf("forwards:\n%+v\nwant\n%+v", cfg.Forwards, want)
	}
	if f, ok := cfg.Forward("rdg-lan"); !ok || f.Class() != policy.SourceRemote {
		t.Errorf("Forward(rdg-lan) = %+v, %v", f, ok)
	}
	if f, ok := cfg.ForwardAt(netip.MustParseAddrPort("[::1]:2222")); !ok || f.Name != "ssh" || f.Class() != policy.SourceLocal {
		t.Errorf("ForwardAt([::1]:2222) = %+v, %v", f, ok)
	}

	// The keys pass on the Windows platform, and every sample gives the
	// same report there.
	all, _ := filepath.Glob("testdata/forward/*/*.toml")
	for _, path := range all {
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

	// The canonical writer keeps every forward with its note, after the
	// upstreams and before the rules, keys in the order of D12.
	checkCanonical(t, valid, data)
	doc, _, _ := DocOfFor(data, valid, sysx.Darwin)
	if len(doc.Forwards) != 4 || doc.Forwards[0] != (DocForward{Name: "rdg", Listen: "127.0.0.1:443",
		Target: "RDG.Internal.Example:443", Note: Some("Windows App on this machine")}) {
		t.Errorf("doc forwards %+v", doc.Forwards)
	}
	enc := string(doc.Encode())
	up, fw, rule := strings.Index(enc, "[[upstream]]"), strings.Index(enc, "[[forward]]"), strings.Index(enc, "[[rule]]")
	if up < 0 || fw < up || rule < fw {
		t.Errorf("table order: upstream %d, forward %d, rule %d\n%s", up, fw, rule, enc)
	}
	if !strings.Contains(enc, "[[forward]]\nname = \"rdg-lan\"\nlisten = \"192.0.2.20:443\"\ntarget = \"rdg.internal.example:443\"\n") ||
		!strings.Contains(enc, "target = \"RDG.Internal.Example:443\"\nnote = \"Windows App on this machine\"\n") {
		t.Errorf("forward keys not in the canonical order:\n%s", enc)
	}
	// A clone is independent of its source.
	c := doc.Clone()
	c.Forwards[0].Name = "changed"
	if doc.Forwards[0].Name != "rdg" {
		t.Error("Clone shares the forwards")
	}

	// restart_required lists forward when the set of listeners changes.
	parse := func(text string) *Config {
		t.Helper()
		c, r := ParseFor([]byte(text), "t.toml", sysx.Darwin)
		if c == nil {
			t.Fatalf("%s", issues(r.Errors))
		}
		return c
	}
	base := string(data)
	for _, c := range []struct {
		name, from, to string
		restart        bool
	}{
		{"target", `target = "[2001:db8::22]:22"`, `target = "[2001:db8::23]:22"`, false},
		{"name", `name = "ssh"`, `name = "ssh2"`, false},
		{"note", `note = "Windows App on this machine"`, `note = "changed"`, false},
		{"listen", `listen = "[::1]:2222"`, `listen = "[::1]:2224"`, true},
		{"removed", "[[forward]]\nname = \"ssh\"\nlisten = \"[::1]:2222\"\ntarget = \"[2001:db8::22]:22\"\n", "", true},
	} {
		if !strings.Contains(base, c.from) {
			t.Fatalf("%s: sample lacks %q", c.name, c.from)
		}
		got := RestartRequired(parse(base), parse(strings.Replace(base, c.from, c.to, 1)))
		if slices.Contains(got, "forward") != c.restart {
			t.Errorf("%s: restart_required %v", c.name, got)
		}
	}
	added := base + "\n[[forward]]\nname = \"more\"\nlisten = \"127.0.0.1:2225\"\ntarget = \"more.example.com:443\"\n"
	if got := RestartRequired(parse(base), parse(added)); !reflect.DeepEqual(got, []string{"forward"}) {
		t.Errorf("added forward: restart_required %v", got)
	}
}
