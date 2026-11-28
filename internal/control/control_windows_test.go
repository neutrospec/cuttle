package control

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// winDir returns a short directory for socket paths under %TEMP% on C:
// (design 0011 D14).
func winDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("", "c")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

// TestListenWindows checks the control socket rules of design 0011 D7 on
// Windows: Listen creates the socket directory with the private DACL, which
// passes CheckDir, and serves; a stale socket and a regular file at the
// socket path are removed with an info line; a directory at the path is
// refused; a directory that grants Users read access fails CheckDir with
// the SID. It runs only on Windows.
func TestListenWindows(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))

	dir := filepath.Join(winDir(t), "cuttle")
	path := filepath.Join(dir, "control.sock")
	l, err := Listen(path, log)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckDir(dir); err != nil {
		t.Errorf("CheckDir of the new directory: %v", err)
	}
	Serve(l, &fakeService{name: "first"}, slog.New(slog.DiscardHandler))
	if st, err := NewClient(path).Status(context.Background()); err != nil || st.Name != "first" {
		t.Errorf("status: %+v %v", st, err)
	}
	if _, err := Listen(path, log); !errors.Is(err, ErrRunning) {
		t.Errorf("second Listen: %v", err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	l.Close()

	// A stale socket is removed.
	l, err = Listen(path, log)
	if err != nil {
		t.Fatalf("stale socket: %v", err)
	}
	l.Close()
	if !strings.Contains(logs.String(), "msg=\"removed stale control socket\"") {
		t.Errorf("log: %s", logs.String())
	}

	// A regular file that refuses connections is stale on Windows.
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err = Listen(path, log)
	if err != nil {
		t.Fatalf("regular file: %v", err)
	}
	l.Close()

	// A directory is never removed.
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if l, err := Listen(path, log); err == nil {
		l.Close()
		t.Error("Listen replaced a directory")
	}
	if fi, err := os.Lstat(path); err != nil || !fi.IsDir() {
		t.Errorf("directory: %v %v", fi, err)
	}

	open := filepath.Join(winDir(t), "open")
	if err := os.Mkdir(open, 0o700); err != nil {
		t.Fatal(err)
	}
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + tu.User.Sid.String() + ")(A;OICI;FR;;;BU)")
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(open, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, d, nil); err != nil {
		t.Fatal(err)
	}
	err = CheckDir(open)
	if !errors.Is(err, ErrInsecureDir) || !strings.Contains(err.Error(), "S-1-5-32-545") || !strings.Contains(err.Error(), "icacls") {
		t.Errorf("readable directory: %v", err)
	}
	if l, err := Listen(filepath.Join(open, "control.sock"), log); err == nil {
		l.Close()
		t.Error("Listen accepted a readable directory")
	}
}
