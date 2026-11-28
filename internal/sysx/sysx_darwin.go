package sysx

import (
	"errors"
	"io/fs"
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
