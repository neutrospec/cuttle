package sysx

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
)

// Open flags for the .bak check of design 0009 D12: a symbolic link fails
// the open with ELOOP, and a FIFO cannot hold it.
const (
	NoFollow = syscall.O_NOFOLLOW
	NonBlock = syscall.O_NONBLOCK
)

// Umask077 sets the umask to 077, so that every file and directory cuttle
// creates is private to the user (design 0006 D2).
func Umask077() { syscall.Umask(0o077) }

// IsLinkError reports the error of an open with NoFollow that met a
// symbolic link.
func IsLinkError(err error) bool { return errors.Is(err, syscall.ELOOP) }

// OpenFileLimit returns the soft limit on open files, RLIMIT_NOFILE, and
// whether it could be read (design 0003 D12).
func OpenFileLimit() (uint64, bool) {
	var rl syscall.Rlimit
	if syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rl) != nil {
		return 0, false
	}
	return rl.Cur, true
}

// fileOwner returns the user ID that owns the file.
func fileOwner(fi fs.FileInfo) (int, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(st.Uid), true
}

// openPrivate is os.OpenFile with mode 0600; the umask of Umask077 keeps
// it private.
func openPrivate(path string, flag int) (*os.File, error) { return os.OpenFile(path, flag, 0o600) }

// mkdirAllPrivate is os.MkdirAll with mode 0700.
func mkdirAllPrivate(dir string) error { return os.MkdirAll(dir, 0o700) }

// makePrivate drops the group and other permission bits of an existing
// file, following symbolic links, as the statistics store did before the
// seam (design 0006 D1).
func makePrivate(path string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if perm := fi.Mode().Perm(); perm&0o077 != 0 {
		return os.Chmod(path, perm&0o700)
	}
	return nil
}

// renameReplace is os.Rename, which replaces the target atomically.
func renameReplace(from, to string) error { return os.Rename(from, to) }

// windowsCheckFile cannot read a Windows security descriptor on darwin; it
// refuses the file with WindowsOnly, so that the callers' Windows wording
// and refusals can be tested on macOS (CheckFileFor).
func windowsCheckFile(f *os.File, _ Rule) (Problem, error) {
	if _, err := f.Stat(); err != nil {
		return Problem{}, err
	}
	return Problem{Kind: PlatformProblem, Text: WindowsOnly}, nil
}

// windowsCheckPath is windowsCheckFile for a path; a missing file is still
// an error that wraps fs.ErrNotExist.
func windowsCheckPath(path string, rule Rule) (Problem, error) {
	stat := os.Stat
	if !followLinks(rule) {
		stat = os.Lstat
	}
	if _, err := stat(path); err != nil {
		return Problem{}, err
	}
	return Problem{Kind: PlatformProblem, Text: WindowsOnly}, nil
}
