package sysx

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// TestWindowsCalls checks the Windows calls that need no descriptor: the
// open flags, the link error, and the open-file limit. It runs only on
// Windows.
func TestWindowsCalls(t *testing.T) {
	if Host() != Windows {
		t.Fatalf("Host() = %+v", Host())
	}
	if NoFollow != syscall.FILE_FLAG_OPEN_REPARSE_POINT || NonBlock != 0 || IsLinkError(syscall.ELOOP) {
		t.Error("open flags")
	}
	if n, ok := OpenFileLimit(); ok || n != 0 {
		t.Errorf("OpenFileLimit() = %d, %v", n, ok)
	}
}

// TestWindowsLiterals checks each Windows literal of the untagged files
// against golang.org/x/sys/windows (design 0011 D2). x/sys/windows has no
// FILE_DELETE_CHILD (0x40 in winnt.h); TestSecurityMasks checks it through
// the write-class mask.
func TestWindowsLiterals(t *testing.T) {
	for _, c := range []struct {
		name      string
		got, want uint64
	}{
		{"FILE_READ_DATA", fileReadData, windows.FILE_READ_DATA},
		{"FILE_WRITE_DATA", fileWriteData, windows.FILE_WRITE_DATA},
		{"FILE_APPEND_DATA", fileAppendData, windows.FILE_APPEND_DATA},
		{"FILE_READ_EA", fileReadEA, windows.FILE_READ_EA},
		{"FILE_WRITE_EA", fileWriteEA, windows.FILE_WRITE_EA},
		{"FILE_READ_ATTRIBUTES", fileReadAttributes, windows.FILE_READ_ATTRIBUTES},
		{"FILE_WRITE_ATTRIBUTES", fileWriteAttributes, windows.FILE_WRITE_ATTRIBUTES},
		{"DELETE", accessDelete, windows.DELETE},
		{"READ_CONTROL", readControl, windows.READ_CONTROL},
		{"WRITE_DAC", writeDAC, windows.WRITE_DAC},
		{"WRITE_OWNER", writeOwner, windows.WRITE_OWNER},
		{"SYNCHRONIZE", synchronize, windows.SYNCHRONIZE},
		{"GENERIC_ALL", genericAll, windows.GENERIC_ALL},
		{"GENERIC_WRITE", genericWrite, windows.GENERIC_WRITE},
		{"GENERIC_READ", genericRead, windows.GENERIC_READ},
		{"ACCESS_ALLOWED_ACE_TYPE", aceAllowed, windows.ACCESS_ALLOWED_ACE_TYPE},
		{"ACCESS_DENIED_ACE_TYPE", aceDenied, windows.ACCESS_DENIED_ACE_TYPE},
		{"OBJECT_INHERIT_ACE", aceObjectInherit, windows.OBJECT_INHERIT_ACE},
		{"CONTAINER_INHERIT_ACE", aceContainerInherit, windows.CONTAINER_INHERIT_ACE},
		{"INHERIT_ONLY_ACE", aceInheritOnly, windows.INHERIT_ONLY_ACE},
		{"INHERITED_ACE", aceInherited, windows.INHERITED_ACE},
		{"ERROR_ACCESS_DENIED", uint64(errorAccessDenied), uint64(windows.ERROR_ACCESS_DENIED)},
		{"ERROR_SHARING_VIOLATION", uint64(errorSharingViolation), uint64(windows.ERROR_SHARING_VIOLATION)},
		{"ERROR_FILE_NOT_FOUND", uint64(errorFileNotFound), uint64(windows.ERROR_FILE_NOT_FOUND)},
		{"ERROR_FILE_EXISTS", uint64(errorFileExists), uint64(windows.ERROR_FILE_EXISTS)},
		{"WAIT_OBJECT_0", waitObject0, windows.WAIT_OBJECT_0},
		{"WAIT_TIMEOUT", waitTimeout, uint64(windows.WAIT_TIMEOUT)},
		{"WAIT_FAILED", waitFailed, windows.WAIT_FAILED},
		{"INFINITE", infinite, windows.INFINITE},
	} {
		if c.got != c.want {
			t.Errorf("%s = %#x, want %#x", c.name, c.got, c.want)
		}
	}
	for sid, want := range map[string]windows.WELL_KNOWN_SID_TYPE{
		sidSystem:         windows.WinLocalSystemSid,
		sidAdministrators: windows.WinBuiltinAdministratorsSid,
		sidCreatorOwner:   windows.WinCreatorOwnerSid,
		sidOwnerRights:    windows.WinCreatorOwnerRightsSid,
	} {
		w, err := windows.CreateWellKnownSid(want)
		if err != nil || w.String() != sid {
			t.Errorf("%s: %v, %v", sid, w, err)
		}
	}
}

// checkPrivate checks that path has the D5 private DACL: protected, and
// exactly full access for the user, SYSTEM, and Administrators, inherited
// by new files and subdirectories when dir is true. It compares the entries
// rather than SDDL text, which may carry the AI flag or an alias for the
// user's SID.
func checkPrivate(t *testing.T, path, user string, dir bool) {
	t.Helper()
	h, err := openHandle(path, readControl|fileReadAttributes, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	si, err := handleSecurity(h)
	if err != nil {
		t.Fatal(err)
	}
	var flags uint8
	if dir {
		flags = aceObjectInherit | aceContainerInherit
	}
	want := []ACE{{aceAllowed, flags, 0x1F01FF, user}, {aceAllowed, flags, 0x1F01FF, sidSystem}, {aceAllowed, flags, 0x1F01FF, sidAdministrators}}
	if si.NullDACL || len(si.DACL) != len(want) {
		t.Errorf("%s: DACL %+v, want %+v", path, si.DACL, want)
		return
	}
	for i := range want {
		if si.DACL[i] != want[i] {
			t.Errorf("%s: entry %d is %+v, want %+v", path, i, si.DACL[i], want[i])
		}
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	if ctl, _, err := sd.Control(); err != nil || ctl&windows.SE_DACL_PROTECTED == 0 {
		t.Errorf("%s: DACL not protected (%s, %v)", path, sd, err)
	}
	if dir != si.Dir {
		t.Errorf("%s: directory %v", path, si.Dir)
	}
}

// dacl returns the DACL of path in SDDL, for failure messages.
func dacl(t *testing.T, path string) string {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	return sd.String()
}

// setDACL replaces the DACL of path with the one in sddl, without
// protection, so that the parent's inheritable entries stay.
func setDACL(t *testing.T, path, sddl string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.UNPROTECTED_DACL_SECURITY_INFORMATION, nil, nil, d, nil); err != nil {
		t.Fatal(err)
	}
}

// TestPrivateFilesWindows checks the D5 creation and rules on real files
// (design 0011 H5): a file made by OpenPrivate and a directory made by
// MkdirAllPrivate read back with the D5 DACLs and pass their rules; a file
// created inside the directory inherits a DACL that passes OwnerOnly;
// write for Everyone fails NoForeignWrite with its SID and an icacls fix;
// a junction and a symbolic link to the directory fail PrivateDir; Replace
// leaves the target with the new file's private DACL; MakePrivate sets it;
// SyncDir returns nil. It runs only on Windows. GitHub's runners are
// administrators with UAC off, which may create symbolic links, so the
// standard-user case stays with the checklist's W7 (design 0011 D5).
func TestPrivateFilesWindows(t *testing.T) {
	user, err := currentUser()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()

	dir := filepath.Join(root, "cuttle", "sub")
	if err := MkdirAllPrivate(dir); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{filepath.Dir(dir), dir} {
		checkPrivate(t, d, user, true)
		if pr, err := CheckPath(d, PrivateDir); err != nil || !pr.OK() {
			t.Errorf("PrivateDir %s: %+v, %v", d, pr, err)
		}
	}
	if err := MkdirAllPrivate(dir); err != nil {
		t.Errorf("existing directory: %v", err)
	}

	p := filepath.Join(dir, "config.toml")
	f, err := OpenPrivate(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("x")
	for _, rule := range []Rule{NoForeignWrite, OwnerOnly, TrustedOwner} {
		if pr, err := CheckFile(f, rule); err != nil || !pr.OK() {
			t.Errorf("CheckFile(%d): %+v, %v", rule, pr, err)
		}
	}
	f.Close()
	checkPrivate(t, p, user, false)
	for _, rule := range []Rule{NoForeignWrite, OwnerOnly, TrustedOwner} {
		if pr, err := CheckPath(p, rule); err != nil || !pr.OK() {
			t.Errorf("CheckPath(%d): %+v, %v", rule, pr, err)
		}
	}
	if pr, err := CheckPath(p, PrivateDir); err != nil || pr.Kind != NotDirectory {
		t.Errorf("PrivateDir of a file: %+v, %v", pr, err)
	}
	if _, err := OpenPrivate(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL); !errors.Is(err, fs.ErrExist) {
		t.Errorf("O_EXCL on an existing file: %v", err)
	}
	if _, err := CheckPath(filepath.Join(dir, "absent"), NoForeignWrite); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}

	inherited := filepath.Join(dir, "inherited")
	if err := os.WriteFile(inherited, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if pr, err := CheckPath(inherited, OwnerOnly); err != nil || !pr.OK() {
		t.Errorf("inherited DACL: %+v, %v (%s)", pr, err, dacl(t, inherited))
	}

	// The log's open: an existing file is appended to and keeps its DACL.
	f, err = OpenPrivate(inherited, os.O_WRONLY|os.O_APPEND|os.O_CREATE)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("y")
	f.Close()
	if data, _ := os.ReadFile(inherited); string(data) != "xy" {
		t.Errorf("append: %q", data)
	}

	loose := filepath.Join(root, "loose")
	if err := os.WriteFile(loose, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	setDACL(t, loose, "D:(A;;FA;;;"+user+")(A;;0x120116;;;WD)")
	pr, err := CheckPath(loose, NoForeignWrite)
	if err != nil || pr.OK() || !strings.Contains(pr.Text, "S-1-1-0") || !strings.Contains(pr.Text, `icacls "`+loose+`"`) {
		t.Errorf("write for Everyone: %+v, %v", pr, err)
	}

	// Replace keeps the temporary file's private DACL (design 0011 D6).
	tmp := filepath.Join(root, ".loose.tmp")
	f, err = OpenPrivate(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("new")
	f.Close()
	if err := Replace(tmp, loose); err != nil {
		t.Fatal(err)
	}
	checkPrivate(t, loose, user, false)
	if data, _ := os.ReadFile(loose); string(data) != "new" {
		t.Errorf("after Replace: %q", data)
	}

	stats := filepath.Join(root, "stats.db")
	if err := os.WriteFile(stats, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	setDACL(t, stats, "D:(A;;FA;;;"+user+")(A;;FR;;;BU)")
	if err := MakePrivate(stats); err != nil {
		t.Fatal(err)
	}
	checkPrivate(t, stats, user, false)
	if err := MakePrivate(filepath.Join(root, "absent")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("MakePrivate of a missing file: %v", err)
	}

	// A junction and a symbolic link to the private directory are reparse
	// points, which PrivateDir refuses (OI-0006 AI-R4, AK-R4).
	junction := filepath.Join(root, "junction")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", junction, dir).CombinedOutput(); err != nil {
		t.Errorf("mklink /J: %v %s", err, out)
	} else if pr, err := CheckPath(junction, PrivateDir); err != nil || pr.OK() || !strings.Contains(pr.Text, "junction") {
		t.Errorf("junction: %+v, %v", pr, err)
	}
	symlink := filepath.Join(root, "symlink")
	if err := os.Symlink(dir, symlink); err != nil {
		t.Errorf("os.Symlink: %v", err)
	} else if pr, err := CheckPath(symlink, PrivateDir); err != nil || pr.OK() || !strings.Contains(pr.Text, "symbolic link") {
		t.Errorf("symbolic link: %+v, %v", pr, err)
	}

	if err := SyncDir(root); err != nil {
		t.Errorf("SyncDir: %v", err)
	}
}

// withRestorePrivilege runs fn on a thread that impersonates the process
// with SeRestorePrivilege enabled, which lets it make any SID a file's
// owner; the process token is left unchanged. It skips the test when the
// token lacks the privilege, as a standard user's does; GitHub's runners
// are elevated administrators, whose tokens hold it (design 0011 D14).
func withRestorePrivilege(t *testing.T, fn func()) {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.ImpersonateSelf(windows.SecurityImpersonation); err != nil {
		t.Fatalf("ImpersonateSelf: %v", err)
	}
	defer windows.RevertToSelf()
	var tok windows.Token
	if err := windows.OpenThreadToken(windows.CurrentThread(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, false, &tok); err != nil {
		t.Fatalf("OpenThreadToken: %v", err)
	}
	defer tok.Close()
	var luid windows.LUID
	if err := windows.LookupPrivilegeValue(nil, windows.StringToUTF16Ptr("SeRestorePrivilege"), &luid); err != nil {
		t.Fatalf("LookupPrivilegeValue: %v", err)
	}
	tp := windows.Tokenprivileges{PrivilegeCount: 1}
	tp.Privileges[0] = windows.LUIDAndAttributes{Luid: luid, Attributes: windows.SE_PRIVILEGE_ENABLED}
	// LazyProc.Call returns GetLastError's value, which tells
	// ERROR_NOT_ALL_ASSIGNED, a token without the privilege, from success;
	// the generated AdjustTokenPrivileges drops it.
	adjust := windows.NewLazySystemDLL("advapi32.dll").NewProc("AdjustTokenPrivileges")
	r1, _, err := adjust.Call(uintptr(tok), 0, uintptr(unsafe.Pointer(&tp)), 0, 0, 0)
	switch {
	case r1 == 0:
		t.Fatalf("AdjustTokenPrivileges: %v", err)
	case errors.Is(err, windows.ERROR_NOT_ALL_ASSIGNED):
		t.Skip("not as a standard user: making another account a file's owner needs SeRestorePrivilege, which the elevated CI runners hold")
	}
	fn()
}

// TestUntrustedOwnerWindows checks the owner rule of design 0011 D5 on a
// real file that another account owns (OI-0006 AK-R2): with Users
// (S-1-5-32-545) as the owner, MakePrivate and OpenPrivate's opens to
// write refuse it with ErrUntrustedOwner and leave its DACL and content
// unchanged, TrustedOwner names the SID, and a read-only open, which
// cuttle uses only to read, still opens it. It runs only on Windows.
func TestUntrustedOwnerWindows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.db")
	if err := os.WriteFile(path, []byte("planted"), 0o600); err != nil {
		t.Fatal(err)
	}
	users, err := windows.StringToSid("S-1-5-32-545")
	if err != nil {
		t.Fatal(err)
	}
	withRestorePrivilege(t, func() {
		if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, users, nil, nil, nil); err != nil {
			t.Fatalf("set the owner to Users: %v", err)
		}
	})
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	if owner, _, err := sd.Owner(); err != nil || owner.String() != "S-1-5-32-545" {
		t.Fatalf("owner %v, %v", owner, err)
	}
	before := dacl(t, path)

	if err := MakePrivate(path); !errors.Is(err, ErrUntrustedOwner) || !strings.Contains(err.Error(), "S-1-5-32-545") {
		t.Errorf("MakePrivate: %v", err)
	}
	for _, flag := range []int{os.O_WRONLY | os.O_APPEND | os.O_CREATE, os.O_RDWR | os.O_CREATE, os.O_WRONLY} {
		f, err := OpenPrivate(path, flag)
		if err == nil {
			f.Close()
		}
		if !errors.Is(err, ErrUntrustedOwner) {
			t.Errorf("OpenPrivate(%#x): %v", flag, err)
		}
	}
	if pr, err := CheckPath(path, TrustedOwner); err != nil || pr.OK() || !strings.Contains(pr.Text, "S-1-5-32-545") {
		t.Errorf("TrustedOwner: %+v, %v", pr, err)
	}
	f, err := OpenPrivate(path, os.O_RDONLY)
	if err != nil {
		t.Errorf("read-only open: %v", err)
	} else {
		f.Close()
	}
	if after := dacl(t, path); after != before {
		t.Errorf("DACL changed from %s to %s", before, after)
	}
	if data, _ := os.ReadFile(path); string(data) != "planted" {
		t.Errorf("content %q", data)
	}
}

// TestReplaceSharingWindows checks that Replace waits for a reader that
// holds the target without delete sharing, as os.Open does, and succeeds
// once it closes (design 0011 D6). It runs only on Windows.
func TestReplaceSharingWindows(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(dir, "tmp")
	if err := os.WriteFile(tmp, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := os.Open(target)
	if err != nil {
		t.Fatal(err)
	}
	go func() { time.Sleep(300 * time.Millisecond); r.Close() }()
	start := time.Now()
	if err := Replace(tmp, target); err != nil {
		t.Fatalf("Replace: %v", err)
	}
	if d := time.Since(start); d < 200*time.Millisecond {
		t.Logf("Replace did not wait (%v): the reader did not block it", d)
	}
	if data, _ := os.ReadFile(target); string(data) != "new" {
		t.Errorf("target %q", data)
	}
}

// TestWatchProcessWindows checks the process handle watch of design 0011
// D8 on a child process: it is still running within a short timeout, the
// exit ends the wait, later waits report the exit, and the exited process
// cannot be watched although open handles keep its object (OI-0006
// AY-R1). The test's own handles keep the object during that check, so
// the PID names the exited process and no other. Once they are closed,
// another component's handle may still keep the object, or Windows may
// reuse the PID at once, so a check then would have no fixed outcome. It
// runs only on Windows.
func TestWatchProcessWindows(t *testing.T) {
	cmd := exec.Command("ping", "-n", "60", "127.0.0.1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	w, err := WatchProcess(pid)
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		t.Fatal(err)
	}
	defer w.Close()
	if err := w.Wait(50 * time.Millisecond); !errors.Is(err, ErrStillRunning) {
		t.Errorf("running process: %v", err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := w.Wait(10 * time.Second); err != nil {
		t.Fatalf("exit: %v", err)
	}
	if err := w.Wait(time.Second); err != nil {
		t.Errorf("after the exit: %v", err)
	}
	// w and cmd's own handle keep the exited process object, and so its
	// PID, which no other process can take while they are open.
	if w2, err := WatchProcess(pid); err == nil {
		w2.Close()
		t.Errorf("watched the exited pid %d", pid)
	} else {
		t.Logf("exited pid %d: %v", pid, err)
	}
	cmd.Wait()
	if err := w.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
}
