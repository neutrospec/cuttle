package sysx

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// ErrUntrustedOwner is wrapped by the error of OpenPrivate and MakePrivate
// on Windows for an existing file whose owner is outside the trusted
// principals, before cuttle writes to it or sets its DACL: an owner may
// always change a file's DACL, so a file that another account planted would
// stay under that account's control (design 0011 D5). The file is left
// unchanged.
var ErrUntrustedOwner = errors.New("file owner is not trusted")

// untrustedOwnerError words an ErrUntrustedOwner refusal with the check's
// text.
type untrustedOwnerError struct{ text string }

func (e untrustedOwnerError) Error() string        { return e.text }
func (e untrustedOwnerError) Is(target error) bool { return target == ErrUntrustedOwner }

// OpenPrivate opens or creates path with os.OpenFile's flags; a file it
// creates is private to the user (design 0011 D5). On darwin it is
// os.OpenFile with mode 0600 under the umask. On Windows a new file gets the
// protected file DACL of privateSDDL, which Windows ignores for a file that
// exists already, and an existing file that it opens to write is refused
// with ErrUntrustedOwner when its owner is outside the trusted principals.
// The handle shares read, write, and delete access, so that cuttle's own
// renames are never blocked by it. On Windows the flags may combine only
// O_RDONLY, O_WRONLY, O_RDWR, O_CREATE, O_EXCL, and O_APPEND.
func OpenPrivate(path string, flag int) (*os.File, error) { return openPrivate(path, flag) }

// MkdirAllPrivate creates dir and its missing parents, each private to the
// user: mode 0700 under the umask on darwin, and the protected directory
// DACL of privateSDDL, whose entries new files and subdirectories inherit,
// on Windows. Existing directories keep their modes and DACLs, as the XDG
// specification requires (design 0006 D1, 0011 D5).
func MkdirAllPrivate(dir string) error { return mkdirAllPrivate(dir) }

// MakePrivate makes an existing statistics file private (design 0005 D4,
// 0011 D5): on darwin it drops the group and other permission bits, and on
// Windows it sets the protected file DACL after checking that the owner is
// trusted (ErrUntrustedOwner). A missing file gives an error that wraps
// fs.ErrNotExist.
func MakePrivate(path string) error { return makePrivate(path) }

// Replace renames from to to, replacing to, for the atomic write of design
// 0004 D7 (design 0011 D6). On darwin it is os.Rename. On Windows it is
// MoveFileEx with MOVEFILE_REPLACE_EXISTING and MOVEFILE_WRITE_THROUGH,
// retried while it fails with ERROR_ACCESS_DENIED or
// ERROR_SHARING_VIOLATION, for up to 2 s with waits from 10 ms doubling to
// 200 ms: antivirus scanners and indexers open new files briefly without
// delete sharing. The renamed file keeps its own DACL, so the temporary
// file's private DACL replaces whatever the old target had.
func Replace(from, to string) error { return hostReplacer.replace(Host(), from, to) }

// SyncDir makes the renames in dir durable (design 0004 D7, 0011 D6). On
// darwin it opens and syncs the directory. On Windows it does nothing:
// FlushFileBuffers needs write access, which a directory handle opened for
// reading lacks, and MOVEFILE_WRITE_THROUGH waits for the rename to reach
// the disk instead.
func SyncDir(dir string) error { return syncDirFor(Host(), dir) }

// syncDirFor is SyncDir with platform p's form.
func syncDirFor(p Platform, dir string) error {
	if p.GOOS == Windows.GOOS {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// The retry budget of Replace on Windows (design 0011 D6).
const (
	replaceBudget    = 2 * time.Second
	replaceFirstWait = 10 * time.Millisecond
	replaceMaxWait   = 200 * time.Millisecond
)

// The Windows errors that Replace retries, as literals (design 0011 D2);
// TestWindowsLiterals checks them on Windows.
const (
	errorAccessDenied     syscall.Errno = 5  // ERROR_ACCESS_DENIED
	errorSharingViolation syscall.Errno = 32 // ERROR_SHARING_VIOLATION
)

// replacer holds the calls of Replace, so that tests run each platform's
// form with an injected rename and clock.
type replacer struct {
	rename func(from, to string) error
	now    func() time.Time
	sleep  func(time.Duration)
}

var hostReplacer = replacer{rename: renameReplace, now: time.Now, sleep: time.Sleep}

// replace is Replace with platform p's form: one rename on darwin, and on
// Windows the retry of design 0011 D6, which returns the last error once
// the budget is spent.
func (r replacer) replace(p Platform, from, to string) error {
	if p.GOOS != Windows.GOOS {
		return r.rename(from, to)
	}
	deadline := r.now().Add(replaceBudget)
	wait := replaceFirstWait
	for {
		err := r.rename(from, to)
		if err == nil || !retryReplace(err) {
			return err
		}
		left := deadline.Sub(r.now())
		if left <= 0 {
			return err
		}
		r.sleep(min(wait, left))
		wait = min(2*wait, replaceMaxWait)
	}
}

// retryReplace reports a Windows rename error that a scanner or indexer
// holding the file briefly can cause.
func retryReplace(err error) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && (errno == errorAccessDenied || errno == errorSharingViolation)
}

// createMode is how OpenPrivate opens a file on Windows.
type createMode int

const (
	openExisting createMode = iota // OPEN_EXISTING
	createNew                      // CREATE_NEW: O_CREATE with O_EXCL
	createOrOpen                   // CREATE_NEW, then OPEN_EXISTING if the file exists
)

// openSpec is the Windows form of OpenPrivate's flags.
type openSpec struct {
	access uint32 // the CreateFile access mask
	create createMode
	// write reports that the file is opened to write, so that an existing
	// file's owner is checked (TrustedOwner).
	write bool
}

// openSpecFor maps os.OpenFile flags to the CreateFile access and mode of
// OpenPrivate on Windows, as syscall.Open does: O_APPEND writes without
// FILE_WRITE_DATA, so that every write goes to the end of the file, and
// O_CREATE adds write access. READ_CONTROL and FILE_READ_ATTRIBUTES are
// always included, so that the owner and the attributes can be read from
// the handle, also from one that may only append. Flags that OpenPrivate
// does not support, such as O_TRUNC and O_SYNC, are refused rather than
// ignored.
func openSpecFor(flag int) (openSpec, error) {
	const known = os.O_RDONLY | os.O_WRONLY | os.O_RDWR | os.O_CREATE | os.O_EXCL | os.O_APPEND
	if extra := flag &^ known; extra != 0 {
		return openSpec{}, fmt.Errorf("unsupported open flags %#x", extra)
	}
	var s openSpec
	switch flag & (os.O_RDONLY | os.O_WRONLY | os.O_RDWR) {
	case os.O_RDONLY:
		s.access = genericRead
	case os.O_WRONLY:
		s.access = genericWrite
	case os.O_RDWR:
		s.access = genericRead | genericWrite
	default:
		return openSpec{}, fmt.Errorf("invalid access flags %#x", flag)
	}
	if flag&os.O_CREATE != 0 {
		s.access |= genericWrite
	}
	if flag&os.O_APPEND != 0 {
		s.access &^= genericWrite
		s.access |= fileAppendData | fileWriteAttributes | fileWriteEA | readControl | synchronize
	}
	s.access |= readControl | fileReadAttributes
	s.write = s.access&(genericWrite|fileAppendData) != 0
	switch {
	case flag&(os.O_CREATE|os.O_EXCL) == os.O_CREATE|os.O_EXCL:
		s.create = createNew
	case flag&os.O_CREATE != 0:
		s.create = createOrOpen
	}
	return s, nil
}

// mkdirAll creates path and its missing parents with mkdir, as os.MkdirAll
// does: an existing directory passes, an existing file in the way fails,
// and a directory that appears between the check and mkdir passes.
func mkdirAll(path string, mkdir func(string) error) error {
	if fi, err := os.Stat(path); err == nil {
		if fi.IsDir() {
			return nil
		}
		return &fs.PathError{Op: "mkdir", Path: path, Err: syscall.ENOTDIR}
	}
	if parent := filepath.Dir(path); parent != path {
		if err := mkdirAll(parent, mkdir); err != nil {
			return err
		}
	}
	if err := mkdir(path); err != nil {
		if fi, lerr := os.Lstat(path); lerr == nil && fi.IsDir() {
			return nil
		}
		return err
	}
	return nil
}
