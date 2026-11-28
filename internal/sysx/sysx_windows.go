package sysx

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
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
// design 0011 D5 that OpenPrivate and MkdirAllPrivate set take its place.
func Umask077() {}

// IsLinkError is false: an open with NoFollow opens a link as itself
// instead of failing.
func IsLinkError(error) bool { return false }

// OpenFileLimit reports no limit: Windows has no RLIMIT_NOFILE, and a
// process may hold millions of handles (design 0011 D2).
func OpenFileLimit() (uint64, bool) { return 0, false }

// fileOwner finds no owner: Windows has no user IDs, so the darwin decision
// refuses every file here with UnknownOwner or its mode.
func fileOwner(fs.FileInfo) (int, bool) { return 0, false }

// The rest of this file is the Windows OS layer of design 0011 D5 and D6:
// it reads the owner, DACL, and attributes into SecurityInfo and passes the
// private descriptors to the system, and decides nothing.

// shareAll lets other handles read, write, and delete a file that cuttle
// holds open, so that its own renames are never blocked by its handle.
const shareAll = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE

// currentUser returns the SID of the process token's user, which an
// elevated process shares. A failure makes every check fail with it.
var currentUser = sync.OnceValues(func() (string, error) {
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", fmt.Errorf("read the user of the process token: %w", err)
	}
	return tu.User.Sid.String(), nil
})

// accountName returns DOMAIN\name for sid, or "" when it does not resolve.
func accountName(sid string) string {
	s, err := windows.StringToSid(sid)
	if err != nil {
		return ""
	}
	account, domain, _, err := s.LookupAccount("")
	switch {
	case err != nil || account == "":
		return ""
	case domain == "":
		return account
	}
	return domain + `\` + account
}

// handleSecurity reads the owner, the DACL, and the attributes of the
// object that h names. The handle needs READ_CONTROL.
func handleSecurity(h windows.Handle) (SecurityInfo, error) {
	var si SecurityInfo
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return si, fmt.Errorf("read attributes: %w", err)
	}
	si.Dir = info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0
	si.Reparse = info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return si, fmt.Errorf("read security descriptor: %w", err)
	}
	defer runtime.KeepAlive(sd)
	owner, _, err := sd.Owner()
	if err != nil {
		return si, fmt.Errorf("read owner: %w", err)
	}
	if owner != nil {
		si.Owner = owner.String()
	}
	dacl, _, err := sd.DACL()
	switch {
	case errors.Is(err, windows.ERROR_OBJECT_NOT_FOUND):
		// No DACL in the descriptor: no protection.
		si.NullDACL = true
		return si, nil
	case err != nil:
		return si, fmt.Errorf("read DACL: %w", err)
	case dacl == nil:
		si.NullDACL = true
		return si, nil
	}
	for i := range uint32(dacl.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return si, fmt.Errorf("read DACL entry %d: %w", i, err)
		}
		e := ACE{Type: ace.Header.AceType, Flags: ace.Header.AceFlags, Mask: uint32(ace.Mask)}
		// Only the allow and deny entries have the SID at SidStart; every
		// other type fails the check without its SID.
		if e.Type == aceAllowed || e.Type == aceDenied {
			e.SID = (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String()
		}
		si.DACL = append(si.DACL, e)
	}
	return si, nil
}

// decide applies rule to si for the file at path and words the finding.
func decide(si SecurityInfo, user, path string, rule Rule) Problem {
	return checkSecurity(si, user, rule).problem(path, user, si.Dir, accountName)
}

// windowsCheckFile reads the open file's security from its handle.
func windowsCheckFile(f *os.File, rule Rule) (Problem, error) {
	user, err := currentUser()
	if err != nil {
		return Problem{}, err
	}
	rc, err := f.SyscallConn()
	if err != nil {
		return Problem{}, err
	}
	var si SecurityInfo
	var serr error
	if err := rc.Control(func(fd uintptr) { si, serr = handleSecurity(windows.Handle(fd)) }); err != nil {
		return Problem{}, err
	}
	if serr != nil {
		return Problem{}, &fs.PathError{Op: "check", Path: f.Name(), Err: serr}
	}
	return decide(si, user, f.Name(), rule), nil
}

// windowsCheckPath opens path for READ_CONTROL alone and reads its security
// from that handle, so that the attributes and the descriptor belong to the
// same entry. It follows links, except under PrivateDir (followLinks).
func windowsCheckPath(path string, rule Rule) (Problem, error) {
	user, err := currentUser()
	if err != nil {
		return Problem{}, err
	}
	attrs := uint32(windows.FILE_FLAG_BACKUP_SEMANTICS)
	if !followLinks(rule) {
		attrs |= windows.FILE_FLAG_OPEN_REPARSE_POINT
	}
	h, err := openHandle(path, readControl|fileReadAttributes, windows.OPEN_EXISTING, attrs, nil)
	if err != nil {
		return Problem{}, err
	}
	defer windows.CloseHandle(h)
	si, err := handleSecurity(h)
	if err != nil {
		return Problem{}, &fs.PathError{Op: "check", Path: path, Err: err}
	}
	return decide(si, user, path, rule), nil
}

// openHandle is CreateFile with shareAll; an error is a *fs.PathError.
func openHandle(path string, access, mode, attrs uint32, sa *windows.SecurityAttributes) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return windows.InvalidHandle, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	h, err := windows.CreateFile(p, access, shareAll, sa, mode, attrs, 0)
	if err != nil {
		return windows.InvalidHandle, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	return h, nil
}

// privateAttributes returns the security attributes with the private
// descriptor for a new file or directory. The handle is not inherited.
func privateAttributes(user string, dir bool) (*windows.SecurityAttributes, error) {
	sd, err := windows.SecurityDescriptorFromString(privateSDDL(user, dir))
	if err != nil {
		return nil, fmt.Errorf("private security descriptor: %w", err)
	}
	sa := &windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	return sa, nil
}

// checkOwner refuses with ErrUntrustedOwner the existing file that h names
// when its owner is outside the trusted principals (TrustedOwner).
func checkOwner(h windows.Handle, path, user string) error {
	si, err := handleSecurity(h)
	if err != nil {
		return &fs.PathError{Op: "check", Path: path, Err: err}
	}
	if pr := decide(si, user, path, TrustedOwner); !pr.OK() {
		return &fs.PathError{Op: "open", Path: path, Err: untrustedOwnerError{pr.String()}}
	}
	return nil
}

func openPrivate(path string, flag int) (*os.File, error) {
	spec, err := openSpecFor(flag)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	user, err := currentUser()
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	sa, err := privateAttributes(user, false)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	attrs := uint32(windows.FILE_ATTRIBUTE_NORMAL)
	var h windows.Handle
	created := false
	switch spec.create {
	case createNew:
		// Never through a link, as syscall.Open does for O_EXCL.
		h, err = openHandle(path, spec.access, windows.CREATE_NEW, attrs|windows.FILE_FLAG_OPEN_REPARSE_POINT, sa)
		created = err == nil
	case openExisting:
		h, err = openHandle(path, spec.access, windows.OPEN_EXISTING, attrs, nil)
	case createOrOpen:
		// CREATE_NEW tells a new file from an existing one, which
		// OPEN_ALWAYS reports only through GetLastError; a file removed
		// between the two calls is created again.
		for range 3 {
			h, err = openHandle(path, spec.access, windows.CREATE_NEW, attrs, sa)
			if err == nil {
				created = true
				break
			}
			if !errors.Is(err, windows.ERROR_FILE_EXISTS) {
				break
			}
			h, err = openHandle(path, spec.access, windows.OPEN_EXISTING, attrs, nil)
			if !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
				break
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if !created && spec.write {
		if err := checkOwner(h, path, user); err != nil {
			windows.CloseHandle(h)
			return nil, err
		}
	}
	return os.NewFile(uintptr(h), path), nil
}

func mkdirAllPrivate(dir string) error {
	user, err := currentUser()
	if err != nil {
		return &fs.PathError{Op: "mkdir", Path: dir, Err: err}
	}
	sa, err := privateAttributes(user, true)
	if err != nil {
		return &fs.PathError{Op: "mkdir", Path: dir, Err: err}
	}
	return mkdirAll(dir, func(path string) error {
		p, err := windows.UTF16PtrFromString(path)
		if err == nil {
			err = windows.CreateDirectory(p, sa)
		}
		if err != nil {
			return &fs.PathError{Op: "mkdir", Path: path, Err: err}
		}
		return nil
	})
}

func makePrivate(path string) error {
	user, err := currentUser()
	if err != nil {
		return &fs.PathError{Op: "open", Path: path, Err: err}
	}
	h, err := openHandle(path, readControl|writeDAC|fileReadAttributes, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	if err := checkOwner(h, path, user); err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString(privateSDDL(user, false))
	if err != nil {
		return fmt.Errorf("private security descriptor: %w", err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("private security descriptor: %w", err)
	}
	err = windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
	runtime.KeepAlive(sd)
	if err != nil {
		return &fs.PathError{Op: "set DACL", Path: path, Err: err}
	}
	return nil
}

// renameReplace is MoveFileEx with MOVEFILE_REPLACE_EXISTING and
// MOVEFILE_WRITE_THROUGH; the error is an *os.LinkError, as os.Rename's.
func renameReplace(from, to string) error {
	f, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	t, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	if err := windows.MoveFileEx(f, t, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH); err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}
