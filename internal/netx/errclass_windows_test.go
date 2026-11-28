package netx

import (
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

// TestErrnoTablesWindows checks each Winsock literal of the D3 table
// against golang.org/x/sys/windows (design 0011 D2, H5). It runs only on
// Windows.
func TestErrnoTablesWindows(t *testing.T) {
	want := []errnoEntry{
		{windows.WSAECONNREFUSED, ErrClassRefused},
		{windows.WSAECONNRESET, ErrClassReset},
		{windows.WSAECONNABORTED, ErrClassReset},
		{windows.ERROR_NETNAME_DELETED, ErrClassReset},
		{windows.WSAESHUTDOWN, ErrClassPipe},
		{windows.WSAENETUNREACH, ErrClassNetUnreachable},
		{windows.WSAEHOSTUNREACH, ErrClassHostUnreachable},
		{windows.WSAENETDOWN, ErrClassNetDown},
		{windows.WSAEHOSTDOWN, ErrClassHostDown},
		{windows.WSAEADDRNOTAVAIL, ErrClassAddrNotAvail},
		{windows.WSAEACCES, ErrClassNotPermitted},
		{windows.WSAETIMEDOUT, ErrClassTimedOut},
	}
	if len(winsockErrnos) != len(want) {
		t.Fatalf("Winsock table has %d entries, want %d", len(winsockErrnos), len(want))
	}
	for i, w := range want {
		if winsockErrnos[i] != w {
			t.Errorf("entry %d: %d %v, want %d %v", i, int(winsockErrnos[i].errno), winsockErrnos[i].class, int(w.errno), w.class)
		}
	}
	if ErrorClass(syscall.Errno(windows.WSAECONNREFUSED)) != ErrClassRefused || PlatformErrno(ErrClassReset) != windows.WSAECONNRESET {
		t.Error("the running platform's table is not Windows'")
	}
}
