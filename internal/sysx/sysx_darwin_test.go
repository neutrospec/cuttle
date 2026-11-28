package sysx

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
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

// TestDarwinPrivateFiles checks the darwin forms of the private-file calls
// (design 0011 D5, D6), which keep the behavior from before the seam:
// OpenPrivate creates mode 0600 and opens an existing file without changing
// it, MkdirAllPrivate creates 0700 and leaves an existing directory's mode,
// MakePrivate drops the group and other bits, and Replace renames, so the
// target takes the new file's mode rather than keeping its own.
func TestDarwinPrivateFiles(t *testing.T) {
	old := syscall.Umask(0)
	defer syscall.Umask(old)
	dir := t.TempDir()
	mode := func(p string) fs.FileMode {
		t.Helper()
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		return fi.Mode().Perm()
	}

	p := filepath.Join(dir, "new")
	f, err := OpenPrivate(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if m := mode(p); m != 0o600 {
		t.Errorf("OpenPrivate created mode %04o", m)
	}
	if _, err := OpenPrivate(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL); !errors.Is(err, fs.ErrExist) {
		t.Errorf("O_EXCL on an existing file: %v", err)
	}
	loose := filepath.Join(dir, "loose")
	if err := os.WriteFile(loose, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err = OpenPrivate(loose, os.O_WRONLY|os.O_APPEND|os.O_CREATE)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("new\n")
	f.Close()
	if data, _ := os.ReadFile(loose); string(data) != "old\nnew\n" || mode(loose) != 0o644 {
		t.Errorf("append to an existing file: %q, mode %04o", data, mode(loose))
	}

	sub := filepath.Join(dir, "a", "b")
	if err := MkdirAllPrivate(sub); err != nil {
		t.Fatal(err)
	}
	if mode(sub) != 0o700 || mode(filepath.Dir(sub)) != 0o700 {
		t.Errorf("MkdirAllPrivate modes %04o, %04o", mode(sub), mode(filepath.Dir(sub)))
	}
	open := filepath.Join(dir, "open")
	if err := os.Mkdir(open, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := MkdirAllPrivate(filepath.Join(open, "c")); err != nil || mode(open) != 0o755 {
		t.Errorf("existing directory: %v, mode %04o", err, mode(open))
	}

	for in, want := range map[fs.FileMode]fs.FileMode{0o644: 0o600, 0o666: 0o600, 0o600: 0o600, 0o640: 0o600, 0o755: 0o700, 0o400: 0o400} {
		p := filepath.Join(dir, "stats")
		os.Remove(p)
		if err := os.WriteFile(p, nil, in); err != nil {
			t.Fatal(err)
		}
		if err := MakePrivate(p); err != nil || mode(p) != want {
			t.Errorf("MakePrivate of %04o: %v, mode %04o", in, err, mode(p))
		}
	}
	if err := MakePrivate(filepath.Join(dir, "absent")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("MakePrivate of a missing file: %v", err)
	}

	if err := Replace(p, loose); err != nil {
		t.Fatal(err)
	}
	if mode(loose) != 0o600 {
		t.Errorf("Replace kept the old target's mode %04o", mode(loose))
	}
	if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("source after Replace: %v", err)
	}
	if err := Replace(filepath.Join(dir, "absent"), loose); err == nil || !strings.Contains(err.Error(), "rename") {
		t.Errorf("Replace of a missing file: %v", err)
	}
}
