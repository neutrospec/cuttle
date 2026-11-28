package sysx

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// TestDarwinCalls checks the darwin calls against syscall and real files
// in a temporary directory: the open flags, the link error, the open-file
// limit, the owner, and CheckFile and CheckPath with each rule.
func TestDarwinCalls(t *testing.T) {
	if Host() != Darwin {
		t.Fatalf("Host() = %+v", Host())
	}
	if NoFollow != syscall.O_NOFOLLOW || NonBlock != syscall.O_NONBLOCK {
		t.Errorf("NoFollow %#x, NonBlock %#x", NoFollow, NonBlock)
	}
	if !IsLinkError(&fs.PathError{Op: "open", Err: syscall.ELOOP}) || IsLinkError(fs.ErrNotExist) {
		t.Error("IsLinkError")
	}
	if n, ok := OpenFileLimit(); !ok || n == 0 {
		t.Errorf("OpenFileLimit() = %d, %v", n, ok)
	}

	dir := t.TempDir()
	write := func(name string, mode fs.FileMode) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	private := write("private", 0o600)
	readable := write("readable", 0o644)
	groupWritable := write("group-writable", 0o620)
	priv := filepath.Join(dir, "priv")
	open := filepath.Join(dir, "open")
	for d, m := range map[string]fs.FileMode{priv: 0o700, open: 0o755} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(d, m); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(priv, link); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(private)
	if err != nil {
		t.Fatal(err)
	}
	if uid, ok := fileOwner(fi); !ok || uid != os.Getuid() {
		t.Errorf("fileOwner = %d, %v", uid, ok)
	}

	for _, c := range []struct {
		path string
		rule Rule
		want Problem
	}{
		{private, NoForeignWrite, Problem{}},
		{readable, NoForeignWrite, Problem{}},
		{groupWritable, NoForeignWrite, Problem{Kind: Writable, Mode: 0o620}},
		{private, OwnerOnly, Problem{}},
		{readable, OwnerOnly, Problem{Kind: WrongMode, Mode: 0o644}},
		{private, TrustedOwner, Problem{}},
		{priv, PrivateDir, Problem{}},
		{open, PrivateDir, Problem{Kind: WrongMode, Mode: 0o755}},
		{private, PrivateDir, Problem{Kind: NotDirectory}},
		// CheckPath follows links, as os.Stat does.
		{link, PrivateDir, Problem{}},
	} {
		got, err := CheckPath(c.path, c.rule)
		if err != nil || got != c.want {
			t.Errorf("CheckPath(%s, %d) = %+v, %v; want %+v", filepath.Base(c.path), c.rule, got, err, c.want)
		}
	}
	if _, err := CheckPath(filepath.Join(dir, "absent"), NoForeignWrite); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}

	f, err := os.Open(readable)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if got, err := CheckFile(f, OwnerOnly); err != nil || got != (Problem{Kind: WrongMode, Mode: 0o644}) {
		t.Errorf("CheckFile = %+v, %v", got, err)
	}
	f.Close()
	if _, err := CheckFile(f, OwnerOnly); err == nil {
		t.Error("CheckFile of a closed file passed")
	}
}
