package sysx

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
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
	if p.OrHost().GOOS == Windows.GOOS {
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
	if p.OrHost().GOOS != Windows.GOOS {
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

// The Windows errors that OpenPrivate's sequence tells apart, as literals
// (design 0011 D2); TestWindowsLiterals checks them on Windows.
const (
	errorFileNotFound syscall.Errno = 2  // ERROR_FILE_NOT_FOUND
	errorFileExists   syscall.Errno = 80 // ERROR_FILE_EXISTS
)

// winOpen holds the Windows calls of OpenPrivate, so that tests run its
// create-or-open sequence and the owner check of an existing file on any
// host (design 0011 D5, OI-0006 AK-R2). Handles are Windows HANDLE values.
type winOpen struct {
	// create is CreateFile with CREATE_NEW and the private file
	// descriptor; noFollow adds FILE_FLAG_OPEN_REPARSE_POINT.
	create func(path string, access uint32, noFollow bool) (uintptr, error)
	// open is CreateFile with OPEN_EXISTING and no descriptor.
	open func(path string, access uint32) (uintptr, error)
	// security reads the owner and DACL of a handle.
	security func(h uintptr) (SecurityInfo, error)
	// close is CloseHandle.
	close func(h uintptr) error
	// user is the SID of the process token's user, and name resolves a SID
	// to its account name for the refusal's text.
	user string
	name func(sid string) string
}

// openPrivate is OpenPrivate on Windows. O_CREATE with O_EXCL creates the
// file, never through a link; O_CREATE alone tries CREATE_NEW first and
// opens the existing file only when that fails with ERROR_FILE_EXISTS,
// because OPEN_ALWAYS reports an existing file only through GetLastError,
// and a file removed between the two calls is created again. An existing
// file that it opens to write is refused with ErrUntrustedOwner, and its
// handle closed, when its owner is outside the trusted principals.
func (o winOpen) openPrivate(path string, flag int) (uintptr, error) {
	spec, err := openSpecFor(flag)
	if err != nil {
		return 0, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	var h uintptr
	created := false
	switch spec.create {
	case createNew:
		h, err = o.create(path, spec.access, true)
		created = err == nil
	case openExisting:
		h, err = o.open(path, spec.access)
	case createOrOpen:
		for range 3 {
			h, err = o.create(path, spec.access, false)
			if err == nil {
				created = true
				break
			}
			if !errors.Is(err, errorFileExists) {
				break
			}
			h, err = o.open(path, spec.access)
			if !errors.Is(err, errorFileNotFound) {
				break
			}
		}
	}
	if err != nil {
		return 0, err
	}
	if !created && spec.write {
		if err := o.checkOwner(h, path); err != nil {
			o.close(h)
			return 0, err
		}
	}
	return h, nil
}

// checkOwner refuses the existing file that h names with ErrUntrustedOwner
// when its owner is outside the trusted principals (TrustedOwner).
func (o winOpen) checkOwner(h uintptr, path string) error {
	si, err := o.security(h)
	if err != nil {
		return &fs.PathError{Op: "check", Path: path, Err: err}
	}
	return ownerRefusal(si, o.user, path, o.name)
}

// ownerRefusal is the TrustedOwner decision for an existing file that
// cuttle opens to write or makes private on Windows: nil for an owner in T,
// and otherwise an error that wraps ErrUntrustedOwner with the check's
// text (design 0011 D5).
func ownerRefusal(si SecurityInfo, user, path string, name func(sid string) string) error {
	if pr := checkSecurity(si, user, TrustedOwner).problem(path, user, si.Dir, name); !pr.OK() {
		return &fs.PathError{Op: "open", Path: path, Err: untrustedOwnerError{pr.String()}}
	}
	return nil
}

// CrashOutput sends the runtime's report of a panic or fatal error to the
// file at path as well as to stderr (design 0011 D6). On Windows nothing
// captures stderr as launchd does on macOS, so cuttle serve opens
// crash.log for appending with OpenPrivate, whose new file gets the private
// DACL and whose existing file must have a trusted owner (TrustedOwner,
// ErrUntrustedOwner), and passes it to debug.SetCrashOutput. On darwin it
// does nothing and creates no file.
func CrashOutput(path string) error {
	return crashOutputFor(Host(), path, OpenPrivate, setCrashOutput)
}

// crashOutputFor is CrashOutput with platform p's form and the open and the
// runtime call injected.
func crashOutputFor(p Platform, path string, open func(string, int) (*os.File, error), set func(*os.File) error) error {
	if p.OrHost().GOOS != Windows.GOOS {
		return nil
	}
	f, err := open(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE)
	if err != nil {
		return err
	}
	// SetCrashOutput keeps its own duplicate of the handle.
	defer f.Close()
	if err := set(f); err != nil {
		return &fs.PathError{Op: "set crash output", Path: path, Err: err}
	}
	return nil
}

// setCrashOutput passes f to the runtime.
func setCrashOutput(f *os.File) error { return debug.SetCrashOutput(f, debug.CrashOptions{}) }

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
