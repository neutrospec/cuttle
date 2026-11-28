package testenv

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/neutrospec/cuttle/internal/sysx"
)

// skipOnWindows skips the calling test on Windows with the reason, as
// design 0011 D2 asks of the helpers that need macOS paths, descriptors
// beyond the standard three, or POSIX process groups and signals. The
// Windows CI job of design 0011 D14 lists these skips.
func skipOnWindows(t testing.TB, reason string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("not on Windows: " + reason)
	}
}

// RuntimeDir returns a fresh directory for XDG_RUNTIME_DIR that is private
// to the user and short enough for the control socket path (design 0007
// D4): on darwin a 0700 directory under /tmp, and on Windows a directory
// with the private DACL of design 0011 D5 under %TEMP%, which is on C: on
// the CI runners, never on their D: drive (design 0011 D14). It is removed
// when the test ends.
func RuntimeDir(t testing.TB) string {
	t.Helper()
	if runtime.GOOS != "windows" {
		rt, err := os.MkdirTemp("/tmp", "cuttle-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(rt) })
		if err := os.Chmod(rt, 0o700); err != nil {
			t.Fatal(err)
		}
		return rt
	}
	base, err := os.MkdirTemp("", "cuttle-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	rt := filepath.Join(base, "run")
	if err := sysx.MkdirAllPrivate(rt); err != nil {
		t.Fatal(err)
	}
	return rt
}

// SkipOnWindows skips the calling test on Windows with the reason, which
// names the assumption that does not hold there; the Windows CI job of
// design 0011 D14 lists these skips.
func SkipOnWindows(t testing.TB, reason string) {
	t.Helper()
	skipOnWindows(t, reason)
}

// Reasons of the Windows skips that several packages share.
const (
	// NoDirSyncFailure is the reason of the tests that make a directory
	// sync fail with a 0300 directory, which Windows does not refuse to
	// open; sysx.SyncDir does nothing there (design 0011 D6), so no write
	// reports ErrNotSynced.
	NoDirSyncFailure = "a 0300 directory that cannot be opened for its sync; sysx.SyncDir does nothing on Windows (design 0011 D6)"
	// UnixModes is the reason of the tests that rely on Unix mode bits,
	// which os.Chmod does not set on Windows beyond the read-only
	// attribute; DACLs replace them there (design 0011 D5).
	UnixModes = "Unix mode bits; os.Chmod sets only the read-only attribute on Windows, where DACLs replace modes (design 0011 D5)"
)

// The SIDs that the Windows forms below grant access to.
const (
	sidEveryone = "*S-1-1-0"
	sidUsers    = "*S-1-5-32-545"
)

// icacls runs icacls with args on Windows and fails the test if it fails.
func icacls(t testing.TB, args ...string) {
	t.Helper()
	if out, err := exec.Command("icacls", args...).CombinedOutput(); err != nil {
		t.Fatalf("icacls %q: %v\n%s", args, err, out)
	}
}

// LetOthersWrite gives other users write access to the file at path and
// returns a text that cuttle's refusal of such a file contains (design
// 0006 D2, 0011 D5): on darwin it sets mode, which must hold a group or
// other write bit, and on Windows, which has no modes, it grants Everyone
// (S-1-1-0) write access with icacls, which NoForeignWrite refuses.
func LetOthersWrite(t testing.TB, path string, mode fs.FileMode) string {
	t.Helper()
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		return "writable by group or others"
	}
	icacls(t, path, "/grant", sidEveryone+":(W)")
	return "S-1-1-0"
}

// LetOthersRead gives other users read access to the file at path (design
// 0005 D6, 0011 D5): on darwin it sets mode, and on Windows it grants Users
// (S-1-5-32-545) read access with icacls, which OwnerOnly refuses.
func LetOthersRead(t testing.TB, path string, mode fs.FileMode) {
	t.Helper()
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		return
	}
	icacls(t, path, "/grant", sidUsers+":(R)")
}

// MakePrivateAgain undoes LetOthersRead and LetOthersWrite on a file that
// cuttle created private: on darwin it sets mode 0600, and on Windows it
// removes the grants to Users and Everyone with icacls.
func MakePrivateAgain(t testing.TB, path string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	icacls(t, path, "/remove:g", sidUsers)
	icacls(t, path, "/remove:g", sidEveryone)
}

// CheckPrivateFile checks that the file at path is private to the user, as
// cuttle creates its files (design 0006 D2, 0011 D5): mode 0600 on darwin,
// and on Windows, which has no modes, the OwnerOnly rule that replaces it.
// It reports whether the file passed.
func CheckPrivateFile(t testing.TB, path string) bool {
	t.Helper()
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: mode %v, %v; want 0600", path, modeOf(fi), err)
			return false
		}
		return true
	}
	if pr, err := sysx.CheckPath(path, sysx.OwnerOnly); err != nil || !pr.OK() {
		t.Errorf("%s is not private: %v %v", path, pr, err)
		return false
	}
	return true
}

// CheckPrivateDir checks that dir is private to the user, as cuttle
// creates its directories: mode 0700 on darwin, and the PrivateDir rule on
// Windows. It reports whether the directory passed.
func CheckPrivateDir(t testing.TB, dir string) bool {
	t.Helper()
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
			t.Errorf("%s: mode %v, %v; want 0700", dir, modeOf(fi), err)
			return false
		}
		return true
	}
	if pr, err := sysx.CheckPath(dir, sysx.PrivateDir); err != nil || !pr.OK() {
		t.Errorf("directory %s is not private: %v %v", dir, pr, err)
		return false
	}
	return true
}

func modeOf(fi fs.FileInfo) any {
	if fi == nil {
		return "missing"
	}
	return fi.Mode()
}
