package netx

import (
	"syscall"
	"testing"
)

// TestErrnoTablesDarwin checks each darwin literal of the D3 table against
// syscall (design 0011 D2, H2).
func TestErrnoTablesDarwin(t *testing.T) {
	want := []errnoEntry{
		{syscall.ECONNREFUSED, ErrClassRefused},
		{syscall.ECONNRESET, ErrClassReset},
		{syscall.EPIPE, ErrClassPipe},
		{syscall.ENETUNREACH, ErrClassNetUnreachable},
		{syscall.EHOSTUNREACH, ErrClassHostUnreachable},
		{syscall.ENETDOWN, ErrClassNetDown},
		{syscall.EHOSTDOWN, ErrClassHostDown},
		{syscall.EADDRNOTAVAIL, ErrClassAddrNotAvail},
		{syscall.ENXIO, ErrClassNoInterface},
		{syscall.EPERM, ErrClassNotPermitted},
		{syscall.EACCES, ErrClassNotPermitted},
		{syscall.ETIMEDOUT, ErrClassTimedOut},
	}
	if len(darwinErrnos) != len(want) {
		t.Fatalf("darwin table has %d entries, want %d", len(darwinErrnos), len(want))
	}
	for i, w := range want {
		if darwinErrnos[i] != w {
			t.Errorf("entry %d: %d %v, want %d (%v) %v", i, int(darwinErrnos[i].errno), darwinErrnos[i].class, int(w.errno), w.errno, w.class)
		}
	}
	if ErrorClass(syscall.ECONNREFUSED) != ErrClassRefused || PlatformErrno(ErrClassReset) != syscall.ECONNRESET {
		t.Error("the running platform's table is not darwin's")
	}
}
