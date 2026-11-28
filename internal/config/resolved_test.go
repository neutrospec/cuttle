package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestConfigResolvedCIDRs checks R1 of design 0010: each D11 error about
// resolved_cidrs has a sample that fails with its key path and line, each
// D11 warning has a sample that passes with it, including the two D1
// warnings that also apply to configurations without the new keys, and
// the containment and shadowing warnings of one rule and key stop at 20
// with one line that counts the rest. The samples of entries that an
// earlier rule's ports do not cover, and of a rule that a ports-only rule
// does not reach, also show that those warnings are not given there.
func TestConfigResolvedCIDRs(t *testing.T) {
	invalid, _ := filepath.Glob("testdata/resolved/invalid/*.toml")
	if len(invalid) < 8 {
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
	}
	valid, _ := filepath.Glob("testdata/resolved/valid/*.toml")
	for _, path := range valid {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		cfg, r := Parse(data, path)
		if cfg == nil || len(r.Warnings) > 0 {
			t.Errorf("%s: errors:\n%swarnings:\n%s", path, issues(r.Errors), issues(r.Warnings))
		}
	}
	warn, _ := filepath.Glob("testdata/resolved/warn/*.toml")
	if len(warn) < 8 {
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
		// Every warning of a sample is one it documents.
		if len(r.Warnings) != len(want) {
			t.Errorf("%s: %d warnings, %d documented:\n%s", path, len(r.Warnings), len(want), issues(r.Warnings))
		}
	}

	// The cap: 25 entries inside an earlier rule's entry, and 25 inside
	// another entry of the same rule, give 20 warnings each and one line
	// that counts the rest.
	var entries, nested []string
	for i := range 25 {
		entries = append(entries, fmt.Sprintf("%q", fmt.Sprintf("10.20.%d.0/24", i)))
		nested = append(nested, fmt.Sprintf("%q", fmt.Sprintf("10.30.%d.0/24", i)))
	}
	text := `name = "cuttle-test"
[proxy]
default = "direct"

[[rule]]
name = "office"
resolved_cidrs = ["10.20.0.0/16"]
action = "direct"
allow_private = true

[[rule]]
name = "later"
resolved_cidrs = ["10.30.0.0/16", ` + strings.Join(append(entries, nested...), ", ") + `]
action = "direct"
allow_private = true
`
	cfg, r := Parse([]byte(text), "cap.toml")
	if cfg == nil {
		t.Fatalf("cap sample rejected:\n%s", issues(r.Errors))
	}
	var counted []Issue
	per := 0
	for _, w := range r.Warnings {
		switch {
		case strings.HasPrefix(w.Key, "rule[2].resolved_cidrs["):
			per++
		case w.Key == "rule[2].resolved_cidrs":
			counted = append(counted, w)
		default:
			t.Errorf("unexpected warning %s", w)
		}
	}
	if per != 20 || len(counted) != 1 || counted[0].Msg != "… and 30 more" || counted[0].Line != 13 {
		t.Errorf("cap: %d entry warnings and %v, want 20 and one \"… and 30 more\" on line 13:\n%s", per, counted, issues(r.Warnings))
	}
}
