package admin

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/sysx"
)

// TestPasswordFileWindows checks that the Windows decision keeps login
// disabled with its finding: on a host other than Windows no descriptor
// can be read, so every password file is refused (sysx.WindowsOnly).
func TestPasswordFileWindows(t *testing.T) {
	if sysx.Host() == sysx.Windows {
		t.Skip("reads real descriptors on Windows; sysx.TestPrivateFilesWindows covers OwnerOnly")
	}
	path := filepath.Join(t.TempDir(), "admin-password")
	if err := os.WriteFile(path, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := &passwordFile{path: path, check: func(f *os.File, r sysx.Rule) (sysx.Problem, error) {
		return sysx.CheckFileFor(sysx.Windows, f, r)
	}}
	st := p.load()
	if want := "the password file is not private: " + sysx.WindowsOnly; st.problem != want {
		t.Errorf("problem %q, want %q", st.problem, want)
	}
}

// TestPasswordFileProblems checks the wording of each finding of the
// password file's check, the owner check included, through an injected
// check (OI-0006 P-R3); sysx.TestCheckMode checks the decision itself with
// an injected user ID.
func TestPasswordFileProblems(t *testing.T) {
	path := filepath.Join(t.TempDir(), "admin-password")
	if err := os.WriteFile(path, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		pr   sysx.Problem
		want string
	}{
		{sysx.Problem{Kind: sysx.WrongMode, Mode: 0o640}, "the password file has mode 0640, not 0600"},
		{sysx.Problem{Kind: sysx.ForeignOwner, UID: os.Getuid() + 1}, "the password file is owned by another user"},
		{sysx.Problem{Kind: sysx.UnknownOwner}, "the password file's owner is unknown"},
		{sysx.Problem{Kind: sysx.PlatformProblem, Text: `BUILTIN\Users (S-1-5-32-545) can read it; run icacls "C:\x\admin-password" /remove:g "BUILTIN\Users"`},
			`the password file is not private: BUILTIN\Users (S-1-5-32-545) can read it; run icacls "C:\x\admin-password" /remove:g "BUILTIN\Users"`},
		{sysx.Problem{Kind: sysx.ProblemKind(42)}, "the password file cannot be checked: refused (problem 42)"},
	} {
		p := &passwordFile{path: path, check: func(*os.File, sysx.Rule) (sysx.Problem, error) { return c.pr, nil }}
		if got := p.load().problem; got != c.want {
			t.Errorf("%+v: %q, want %q", c.pr, got, c.want)
		}
	}
}

// TestPasswordFileKey checks the cache key of design 0011 D5: the same
// file with the same size and modification time is the same version; a
// new modification time or another file is not.
func TestPasswordFileKey(t *testing.T) {
	dir := t.TempDir()
	stat := func(p string) fileKey {
		t.Helper()
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		return fileKey{fi: fi, size: fi.Size(), mtime: fi.ModTime().UnixNano()}
	}
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	when := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, p := range []string{a, b} {
		if err := os.WriteFile(p, []byte("same"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, when, when); err != nil {
			t.Fatal(err)
		}
	}
	ka := stat(a)
	if !ka.same(stat(a)) {
		t.Error("the same file is not the same version")
	}
	if ka.same(stat(b)) {
		t.Error("another file with the same size and time is the same version")
	}
	if ka.same(fileKey{}) || (fileKey{}).same(ka) {
		t.Error("the zero key matches")
	}
	if err := os.Chtimes(a, when, when.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if ka.same(stat(a)) {
		t.Error("a new modification time is the same version")
	}
}
