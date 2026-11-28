package stats

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// TestPrepareFileTightens checks that an existing database file and its
// -wal and -shm files lose their group and other permissions before SQLite
// opens them (design 0006 D1, OI-0006 Q-R1), a missing -wal or -shm is
// not created, and the owner's own bits stay.
func TestPrepareFileTightens(t *testing.T) {
	old := syscall.Umask(0)
	defer syscall.Umask(old)
	dir := t.TempDir()
	path := filepath.Join(dir, "stats.db")
	for p, mode := range map[string]os.FileMode{path: 0o644, path + "-wal": 0o664, path + "-shm": 0o640} {
		if err := os.WriteFile(p, nil, mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := prepareFile(path); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		fi, err := os.Stat(p)
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: mode %v, %v; want 0600", filepath.Base(p), fi.Mode(), err)
		}
	}

	fresh := filepath.Join(dir, "fresh.db")
	if err := prepareFile(fresh); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(fresh); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("new database file: %v, %v", fi.Mode(), err)
	}
	for _, p := range []string{fresh + "-wal", fresh + "-shm"} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Errorf("%s created: %v", filepath.Base(p), err)
		}
	}
}
