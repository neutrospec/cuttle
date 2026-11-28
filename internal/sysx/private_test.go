package sysx

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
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

// fakeFiles is an injected Windows file system for winOpen: the owner SID
// of each existing file, the handles it gave out, and the calls made.
type fakeFiles struct {
	owners   map[string]string
	open     map[uintptr]string
	next     uintptr
	calls    []string
	vanish   bool  // the next open finds the file gone, as after a removal
	secErr   error // the error of security
	closed   []uintptr
	noFollow []bool
}

func (f *fakeFiles) handle(path string) uintptr {
	f.next++
	f.open[f.next] = path
	return f.next
}

func (f *fakeFiles) winOpen() winOpen {
	return winOpen{
		create: func(path string, access uint32, noFollow bool) (uintptr, error) {
			f.calls = append(f.calls, "create")
			f.noFollow = append(f.noFollow, noFollow)
			if _, ok := f.owners[path]; ok {
				return 0, &fs.PathError{Op: "open", Path: path, Err: errorFileExists}
			}
			f.owners[path] = testUser
			return f.handle(path), nil
		},
		open: func(path string, access uint32) (uintptr, error) {
			f.calls = append(f.calls, "open")
			if f.vanish {
				f.vanish = false
				delete(f.owners, path)
			}
			if _, ok := f.owners[path]; !ok {
				return 0, &fs.PathError{Op: "open", Path: path, Err: errorFileNotFound}
			}
			return f.handle(path), nil
		},
		security: func(h uintptr) (SecurityInfo, error) {
			f.calls = append(f.calls, "security")
			if f.secErr != nil {
				return SecurityInfo{}, f.secErr
			}
			return SecurityInfo{Owner: f.owners[f.open[h]], DACL: private(0)}, nil
		},
		close: func(h uintptr) error {
			f.calls = append(f.calls, "close")
			f.closed = append(f.closed, h)
			delete(f.open, h)
			return nil
		},
		user: testUser,
		name: testName,
	}
}

// TestOpenPrivateSequence checks OpenPrivate's create-or-open sequence on
// Windows with injected calls (design 0011 D5, OI-0006 AK-R2): a new file
// is created and not checked; an existing file opened to write is checked
// and passes with a trusted owner; one with another account as owner is
// refused with ErrUntrustedOwner, the SID, and its handle closed; a file
// opened only to read is not checked; O_EXCL creates without following a
// link and fails on an existing file without opening it; a file removed
// between the two calls is created again; and a failed security read
// refuses the file.
func TestOpenPrivateSequence(t *testing.T) {
	const (
		logPath   = `C:\Users\user\AppData\Local\cuttle\cuttle.log`
		crashPath = `C:\Users\user\AppData\Local\cuttle\crash.log`
		logFlags  = os.O_WRONLY | os.O_APPEND | os.O_CREATE
	)
	newFiles := func(owners map[string]string) *fakeFiles {
		return &fakeFiles{owners: owners, open: map[uintptr]string{}}
	}
	join := func(calls []string) string { return strings.Join(calls, ",") }

	t.Run("new file", func(t *testing.T) {
		f := newFiles(map[string]string{})
		h, err := f.winOpen().openPrivate(logPath, logFlags)
		if err != nil || h == 0 || join(f.calls) != "create" || f.noFollow[0] {
			t.Errorf("%d, %v, calls %v, noFollow %v", h, err, f.calls, f.noFollow)
		}
	})
	t.Run("existing file, trusted owner", func(t *testing.T) {
		for _, owner := range []string{testUser, sidAdministrators, sidSystem} {
			f := newFiles(map[string]string{logPath: owner})
			h, err := f.winOpen().openPrivate(logPath, logFlags)
			if err != nil || h == 0 || join(f.calls) != "create,open,security" || len(f.closed) != 0 {
				t.Errorf("owner %s: %d, %v, calls %v", owner, h, err, f.calls)
			}
		}
	})
	t.Run("existing file, untrusted owner", func(t *testing.T) {
		for _, c := range []struct{ path, owner string }{{logPath, testOther}, {crashPath, testOther}, {crashPath, sidUsers}, {crashPath, ""}} {
			f := newFiles(map[string]string{c.path: c.owner})
			h, err := f.winOpen().openPrivate(c.path, logFlags)
			if h != 0 || !errors.Is(err, ErrUntrustedOwner) || join(f.calls) != "create,open,security,close" || len(f.open) != 0 {
				t.Errorf("%s owned by %q: %d, %v, calls %v", c.path, c.owner, h, err, f.calls)
				continue
			}
			if c.owner != "" && !strings.Contains(err.Error(), c.owner) {
				t.Errorf("%q does not name %s", err, c.owner)
			}
			if !strings.HasPrefix(err.Error(), "open "+c.path+": ") {
				t.Errorf("%q does not name the path", err)
			}
		}
	})
	t.Run("existing file opened to write without creating", func(t *testing.T) {
		f := newFiles(map[string]string{logPath: testOther})
		if _, err := f.winOpen().openPrivate(logPath, os.O_WRONLY|os.O_APPEND); !errors.Is(err, ErrUntrustedOwner) || join(f.calls) != "open,security,close" {
			t.Errorf("%v, calls %v", err, f.calls)
		}
	})
	t.Run("read only", func(t *testing.T) {
		f := newFiles(map[string]string{logPath: testOther})
		if h, err := f.winOpen().openPrivate(logPath, os.O_RDONLY); err != nil || h == 0 || join(f.calls) != "open" {
			t.Errorf("%d, %v, calls %v", h, err, f.calls)
		}
	})
	t.Run("exclusive", func(t *testing.T) {
		f := newFiles(map[string]string{})
		if h, err := f.winOpen().openPrivate(logPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL); err != nil || h == 0 || join(f.calls) != "create" || !f.noFollow[0] {
			t.Errorf("new: %d, %v, calls %v, noFollow %v", h, err, f.calls, f.noFollow)
		}
		f = newFiles(map[string]string{logPath: testUser})
		if _, err := f.winOpen().openPrivate(logPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL); !errors.Is(err, errorFileExists) || join(f.calls) != "create" {
			t.Errorf("existing: %v, calls %v", err, f.calls)
		}
	})
	t.Run("removed between the calls", func(t *testing.T) {
		f := newFiles(map[string]string{logPath: testOther})
		f.vanish = true
		if h, err := f.winOpen().openPrivate(logPath, logFlags); err != nil || h == 0 || join(f.calls) != "create,open,create" {
			t.Errorf("%d, %v, calls %v", h, err, f.calls)
		}
	})
	t.Run("security unreadable", func(t *testing.T) {
		f := newFiles(map[string]string{logPath: testUser})
		f.secErr = errors.New("access denied")
		if h, err := f.winOpen().openPrivate(logPath, logFlags); h != 0 || err == nil || errors.Is(err, ErrUntrustedOwner) || join(f.calls) != "create,open,security,close" {
			t.Errorf("%d, %v, calls %v", h, err, f.calls)
		}
	})
	t.Run("unsupported flag", func(t *testing.T) {
		f := newFiles(map[string]string{})
		if _, err := f.winOpen().openPrivate(logPath, os.O_WRONLY|os.O_TRUNC); err == nil || len(f.calls) != 0 {
			t.Errorf("%v, calls %v", err, f.calls)
		}
	})
}

// TestCrashOutput checks the crash output of design 0011 D6: on Windows
// it opens an existing crash.log for appending through OpenPrivate, with
// flags whose existing file has its owner checked, passes the file to the
// runtime, and closes its own handle; an untrusted owner refuses the file
// and the runtime is never called; on darwin nothing is opened.
func TestCrashOutput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crash.log")
	if err := os.WriteFile(path, []byte("an earlier crash\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var opened []int
	var set []*os.File
	open := func(p string, flag int) (*os.File, error) {
		if p != path {
			return nil, errors.New("wrong path")
		}
		opened = append(opened, flag)
		return os.OpenFile(p, flag, 0o600)
	}
	setter := func(f *os.File) error { set = append(set, f); return nil }

	if err := crashOutputFor(Windows, path, open, setter); err != nil {
		t.Fatal(err)
	}
	if len(opened) != 1 || opened[0] != os.O_WRONLY|os.O_APPEND|os.O_CREATE || len(set) != 1 || set[0].Name() != path {
		t.Fatalf("opened %v, set %v", opened, set)
	}
	if spec, err := openSpecFor(opened[0]); err != nil || !spec.write || spec.create != createOrOpen {
		t.Errorf("the crash file's flags skip the owner check: %+v, %v", spec, err)
	}
	if _, err := set[0].Write([]byte("x")); err == nil {
		t.Error("crashOutputFor left its handle open")
	}

	refused := &fs.PathError{Op: "open", Path: path, Err: untrustedOwnerError{"owned by " + testOther + ", not by this user, SYSTEM, or Administrators"}}
	set = nil
	err := crashOutputFor(Windows, path, func(string, int) (*os.File, error) { return nil, refused }, setter)
	if !errors.Is(err, ErrUntrustedOwner) || len(set) != 0 {
		t.Errorf("untrusted owner: %v, set %v", err, set)
	}
	failing := func(*os.File) error { return errors.New("not supported") }
	if err := crashOutputFor(Windows, path, open, failing); err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("failing runtime call: %v", err)
	}

	opened, set = nil, nil
	if err := crashOutputFor(Darwin, path, open, setter); err != nil || len(opened) != 0 || len(set) != 0 {
		t.Errorf("darwin: %v, opened %v, set %v", err, opened, set)
	}
	if Host() == Darwin {
		absent := filepath.Join(t.TempDir(), "crash.log")
		if err := CrashOutput(absent); err != nil {
			t.Errorf("CrashOutput: %v", err)
		}
		if _, err := os.Stat(absent); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("CrashOutput created %s on darwin: %v", absent, err)
		}
	}
}
