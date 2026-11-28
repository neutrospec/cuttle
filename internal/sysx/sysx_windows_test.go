package sysx

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// TestWindowsCalls checks the Windows calls on a real file: until M5.2,
// CheckFile and CheckPath refuse every file and directory under every rule
// (design 0011 D2). It runs only on Windows.
func TestWindowsCalls(t *testing.T) {
	if Host() != Windows {
		t.Fatalf("Host() = %+v", Host())
	}
	if NoFollow != syscall.FILE_FLAG_OPEN_REPARSE_POINT || NonBlock != 0 || IsLinkError(syscall.ELOOP) {
		t.Error("open flags")
	}
	if n, ok := OpenFileLimit(); ok || n != 0 {
		t.Errorf("OpenFileLimit() = %d, %v", n, ok)
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "file")
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, rule := range []Rule{NoForeignWrite, OwnerOnly, PrivateDir, TrustedOwner} {
		for _, path := range []string{p, dir} {
			if got, err := CheckPath(path, rule); err != nil || got.Kind != PlatformProblem || got.Text != NotImplementedOnWindows {
				t.Errorf("CheckPath(%s, %d) = %+v, %v", path, rule, got, err)
			}
		}
		if got, err := CheckFile(f, rule); err != nil || got.Kind != PlatformProblem {
			t.Errorf("CheckFile(%d) = %+v, %v", rule, got, err)
		}
	}
}
