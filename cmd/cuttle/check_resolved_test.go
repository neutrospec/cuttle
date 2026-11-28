package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var warnHeader = regexp.MustCompile(`^# warn: (\d+) (\S*): (.+)$`)

// TestCheckResolvedWarnings checks the cuttle check part of R1 of design
// 0010: every warning sample of resolved_cidrs and of the D1 warnings
// passes cuttle check with exit status 0 and prints each warning it
// documents, with its line and key path.
func TestCheckResolvedWarnings(t *testing.T) {
	samples, _ := filepath.Glob("../../internal/config/testdata/resolved/warn/*.toml")
	if len(samples) < 8 {
		t.Fatalf("only %d samples", len(samples))
	}
	dir := t.TempDir()
	noEnv := func(string) (string, bool) { return "", false }
	for _, src := range samples {
		data, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		// A private copy, so that the file check of design 0006 D2 holds.
		path := filepath.Join(dir, filepath.Base(src))
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		code, out, errOut := runCLI(noEnv, "check", "--config", path)
		if code != 0 || !strings.Contains(out, ": ok, ") {
			t.Errorf("%s: exit %d\n%s%s", src, code, out, errOut)
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			m := warnHeader.FindStringSubmatch(line)
			if m == nil {
				break
			}
			if want := "warning: " + path + ":" + m[1] + ": " + m[2] + ": " + m[3]; !strings.Contains(out, want) {
				t.Errorf("%s: output lacks %q:\n%s", src, want, out)
			}
		}
	}
}
