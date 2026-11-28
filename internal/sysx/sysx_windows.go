package sysx

import (
	"io/fs"
	"syscall"
)

// Open flags for the .bak check of design 0009 D12 (design 0011 D5): with
// FILE_FLAG_OPEN_REPARSE_POINT, which os.OpenFile accepts in its flag's
// high bits, a link is opened as itself and refused as not a regular file.
// A Windows path names no FIFO, so NonBlock is 0.
const (
	NoFollow = syscall.FILE_FLAG_OPEN_REPARSE_POINT
	NonBlock = 0
)

// Umask077 does nothing: Windows has no umask, and the private DACLs of
// design 0011 D5 (M5.2) take its place.
func Umask077() {}

// IsLinkError is false: an open with NoFollow opens a link as itself
// instead of failing.
func IsLinkError(error) bool { return false }

// OpenFileLimit reports no limit: Windows has no RLIMIT_NOFILE, and a
// process may hold millions of handles (design 0011 D2).
func OpenFileLimit() (uint64, bool) { return 0, false }

// fileOwner is never called on Windows, where check refuses every file
// before it reads an owner.
func fileOwner(fs.FileInfo) (int, bool) { return 0, false }
