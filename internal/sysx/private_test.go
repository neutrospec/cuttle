package sysx

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// fakeReplace is a replacer whose rename fails with the given errors in
// turn and whose clock advances only by the waits.
type fakeReplace struct {
	errs  []error
	calls int
	now   time.Time
	waits []time.Duration
}

func (f *fakeReplace) replacer() replacer {
	return replacer{
		rename: func(from, to string) error {
			f.calls++
			if from != "from" || to != "to" {
				return errors.New("wrong paths")
			}
			if len(f.errs) == 0 {
				return nil
			}
			err := f.errs[0]
			f.errs = f.errs[1:]
			return err
		},
		now:   func() time.Time { return f.now },
		sleep: func(d time.Duration) { f.waits = append(f.waits, d); f.now = f.now.Add(d) },
	}
}

// linkErr is an os.Rename-style error around errno.
func linkErr(errno syscall.Errno) error {
	return &os.LinkError{Op: "rename", Old: "from", New: "to", Err: errno}
}

// TestReplaceRetry checks Replace's retry (design 0011 D6, H6) with an
// injected rename and clock: on Windows, errors 5 and 32 are retried with
// waits from 10 ms doubling to 200 ms until the rename succeeds, other
// errors are not retried, and after 2 s the last error is returned; the
// darwin form renames once.
func TestReplaceRetry(t *testing.T) {
	ms := time.Millisecond
	t.Run("retried until success", func(t *testing.T) {
		f := &fakeReplace{errs: []error{linkErr(errorSharingViolation), linkErr(errorAccessDenied), linkErr(errorSharingViolation)}}
		if err := f.replacer().replace(Windows, "from", "to"); err != nil {
			t.Fatal(err)
		}
		if f.calls != 4 || len(f.waits) != 3 || f.waits[0] != 10*ms || f.waits[1] != 20*ms || f.waits[2] != 40*ms {
			t.Errorf("calls %d, waits %v", f.calls, f.waits)
		}
	})
	t.Run("other errors not retried", func(t *testing.T) {
		for _, err := range []error{linkErr(2), linkErr(3), linkErr(183), errors.New("plain"), &fs.PathError{Err: syscall.Errno(1)}} {
			f := &fakeReplace{errs: []error{err}}
			if got := f.replacer().replace(Windows, "from", "to"); got != err || f.calls != 1 || len(f.waits) != 0 {
				t.Errorf("%v: %v after %d calls, waits %v", err, got, f.calls, f.waits)
			}
		}
	})
	t.Run("last error after 2 s", func(t *testing.T) {
		var errs []error
		for i := range 100 {
			if i%2 == 0 {
				errs = append(errs, linkErr(errorAccessDenied))
			} else {
				errs = append(errs, linkErr(errorSharingViolation))
			}
		}
		f := &fakeReplace{errs: errs}
		start := f.now
		err := f.replacer().replace(Windows, "from", "to")
		if err == nil || !errors.Is(err, f.lastErr(errs)) {
			t.Fatalf("err %v", err)
		}
		if elapsed := f.now.Sub(start); elapsed != 2*time.Second {
			t.Errorf("gave up after %v", elapsed)
		}
		// 10+20+40+80+160 ms, eight waits of 200 ms, and a last wait cut to
		// the 90 ms left of the budget; the rename after it is the last.
		want := []time.Duration{10 * ms, 20 * ms, 40 * ms, 80 * ms, 160 * ms}
		for range 8 {
			want = append(want, 200*ms)
		}
		want = append(want, 90*ms)
		if f.calls != len(want)+1 || len(f.waits) != len(want) {
			t.Fatalf("calls %d, waits %v", f.calls, f.waits)
		}
		for i := range want {
			if f.waits[i] != want[i] {
				t.Errorf("wait %d is %v, want %v", i, f.waits[i], want[i])
			}
		}
	})
	t.Run("darwin renames once", func(t *testing.T) {
		f := &fakeReplace{errs: []error{linkErr(errorSharingViolation)}}
		if err := f.replacer().replace(Darwin, "from", "to"); !errors.Is(err, errorSharingViolation) || f.calls != 1 || len(f.waits) != 0 {
			t.Errorf("%v after %d calls", err, f.calls)
		}
		f = &fakeReplace{}
		if err := f.replacer().replace(Darwin, "from", "to"); err != nil || f.calls != 1 {
			t.Errorf("%v after %d calls", err, f.calls)
		}
	})
	if hostReplacer.now == nil || hostReplacer.sleep == nil || hostReplacer.rename == nil {
		t.Error("hostReplacer is incomplete")
	}
}

// lastErr returns the error the rename returned last.
func (f *fakeReplace) lastErr(errs []error) error { return errs[f.calls-1] }

// TestSyncDir checks SyncDir's two forms (design 0011 D6, H6): the Windows
// form does nothing and returns nil even for a missing directory, and the
// darwin form opens and syncs the directory.
func TestSyncDir(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent")
	if err := syncDirFor(Windows, missing); err != nil {
		t.Errorf("Windows: %v", err)
	}
	if err := syncDirFor(Darwin, missing); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("darwin, missing directory: %v", err)
	}
	if Host() == Darwin {
		if err := syncDirFor(Darwin, t.TempDir()); err != nil {
			t.Errorf("darwin: %v", err)
		}
		if err := SyncDir(t.TempDir()); err != nil {
			t.Errorf("SyncDir: %v", err)
		}
	}
}

// TestOpenSpec checks the Windows form of OpenPrivate's flags: the access
// mask, the creation mode, whether an existing file's owner is checked, and
// the refusal of flags it does not support.
func TestOpenSpec(t *testing.T) {
	const meta = readControl | fileReadAttributes
	appendAccess := uint32(fileAppendData | fileWriteAttributes | fileWriteEA | synchronize | meta)
	for _, c := range []struct {
		name string
		flag int
		want openSpec
	}{
		{"read", os.O_RDONLY, openSpec{genericRead | meta, openExisting, false}},
		{"write", os.O_WRONLY, openSpec{genericWrite | meta, openExisting, true}},
		{"read and write", os.O_RDWR, openSpec{genericRead | genericWrite | meta, openExisting, true}},
		{"temporary file", os.O_WRONLY | os.O_CREATE | os.O_EXCL, openSpec{genericWrite | meta, createNew, true}},
		{"statistics", os.O_RDWR | os.O_CREATE, openSpec{genericRead | genericWrite | meta, createOrOpen, true}},
		{"log", os.O_WRONLY | os.O_APPEND | os.O_CREATE, openSpec{appendAccess, createOrOpen, true}},
		{"append", os.O_WRONLY | os.O_APPEND, openSpec{appendAccess, openExisting, true}},
		{"read with create", os.O_RDONLY | os.O_CREATE, openSpec{genericRead | genericWrite | meta, createOrOpen, true}},
	} {
		got, err := openSpecFor(c.flag)
		if err != nil || got != c.want {
			t.Errorf("%s: %+v, %v; want %+v", c.name, got, err, c.want)
		}
		if got.access&fileWriteData != 0 {
			t.Errorf("%s: FILE_WRITE_DATA in %#x", c.name, got.access)
		}
	}
	for _, flag := range []int{os.O_WRONLY | os.O_TRUNC, os.O_RDWR | os.O_SYNC, os.O_WRONLY | os.O_RDWR} {
		if got, err := openSpecFor(flag); err == nil {
			t.Errorf("flag %#x accepted: %+v", flag, got)
		}
	}
}

// TestMkdirAll checks the directory walk of MkdirAllPrivate on Windows,
// here with os.Mkdir: missing parents are created in order with the given
// call, existing directories are left alone, a file in the way fails, and a
// directory that another process creates first passes.
func TestMkdirAll(t *testing.T) {
	root := t.TempDir()
	var made []string
	mkdir := func(p string) error { made = append(made, p); return os.Mkdir(p, 0o700) }
	target := filepath.Join(root, "a", "b", "c")
	if err := mkdirAll(target, mkdir); err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(root, "a"), filepath.Join(root, "a", "b"), target}
	if len(made) != len(want) || made[0] != want[0] || made[1] != want[1] || made[2] != want[2] {
		t.Errorf("made %v, want %v", made, want)
	}
	made = nil
	if err := mkdirAll(target, mkdir); err != nil || len(made) != 0 {
		t.Errorf("existing: %v, made %v", err, made)
	}
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := mkdirAll(filepath.Join(file, "x"), mkdir); err == nil {
		t.Error("a file in the way passed")
	}
	if err := mkdirAll(file, mkdir); err == nil {
		t.Error("a file at the path passed")
	}
	raced := filepath.Join(root, "raced")
	race := func(p string) error { os.Mkdir(p, 0o700); return errors.New("exists") }
	if err := mkdirAll(raced, race); err != nil {
		t.Errorf("a directory created meanwhile: %v", err)
	}
	failing := func(string) error { return errors.New("refused") }
	if err := mkdirAll(filepath.Join(root, "new"), failing); err == nil || err.Error() != "refused" {
		t.Errorf("a failing mkdir: %v", err)
	}
}

// TestUntrustedOwnerError checks that the refusal of OpenPrivate and
// MakePrivate is worded with the check's text and matches
// ErrUntrustedOwner through a path error.
func TestUntrustedOwnerError(t *testing.T) {
	err := error(&fs.PathError{Op: "open", Path: `C:\x\cuttle.log`, Err: untrustedOwnerError{"owned by " + testOther + ", not by this user, SYSTEM, or Administrators"}})
	if !errors.Is(err, ErrUntrustedOwner) {
		t.Error("not ErrUntrustedOwner")
	}
	if want := `open C:\x\cuttle.log: owned by ` + testOther + `, not by this user, SYSTEM, or Administrators`; err.Error() != want {
		t.Errorf("%q", err.Error())
	}
}
