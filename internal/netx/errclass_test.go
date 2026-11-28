package netx

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/neutrospec/cuttle/internal/sysx"
)

// connectErr wraps an error number as a failed connect reports it, here
// with Windows' system call name.
func connectErr(e syscall.Errno) error {
	return &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connectex", e)}
}

// TestErrorClasses checks the D3 tables of design 0011 (H2): every darwin
// errno and every Winsock code gives its class with its own platform's
// table, and the decisions read from the class give, for each Winsock
// code, the answers that the comparisons with darwin errno values gave
// before the classes: failover, a stale interface table, the plan's
// refused result, the reason, and a timeout.
func TestErrorClasses(t *testing.T) {
	type answers struct {
		failover, stale, refused, timeout bool
		reason                            string
	}
	for _, c := range []struct {
		darwin  []syscall.Errno
		winsock []syscall.Errno
		class   ErrClass
		want    answers
	}{
		{[]syscall.Errno{61}, []syscall.Errno{10061}, ErrClassRefused, answers{refused: true, reason: "connection refused"}},
		{[]syscall.Errno{54}, []syscall.Errno{10054, 10053, 64}, ErrClassReset, answers{refused: true, reason: "connection reset"}},
		{[]syscall.Errno{32}, []syscall.Errno{10058}, ErrClassPipe, answers{reason: "error"}},
		{[]syscall.Errno{51}, []syscall.Errno{10051}, ErrClassNetUnreachable, answers{failover: true, reason: "network unreachable"}},
		{[]syscall.Errno{65}, []syscall.Errno{10065}, ErrClassHostUnreachable, answers{failover: true, reason: "host unreachable"}},
		{[]syscall.Errno{50}, []syscall.Errno{10050}, ErrClassNetDown, answers{failover: true, stale: true, reason: "network down"}},
		{[]syscall.Errno{64}, []syscall.Errno{10064}, ErrClassHostDown, answers{failover: true, reason: "network down"}},
		{[]syscall.Errno{49}, []syscall.Errno{10049}, ErrClassAddrNotAvail, answers{failover: true, stale: true, reason: "address not available"}},
		{[]syscall.Errno{6}, nil, ErrClassNoInterface, answers{failover: true, stale: true, reason: "no such interface"}},
		{[]syscall.Errno{1, 13}, []syscall.Errno{10013}, ErrClassNotPermitted, answers{reason: "not permitted"}},
		{[]syscall.Errno{60}, []syscall.Errno{10060}, ErrClassTimedOut, answers{timeout: true, reason: "error"}},
		// Numbers outside the tables: EIO and WSAEINVAL.
		{[]syscall.Errno{5}, []syscall.Errno{10022}, ErrClassOther, answers{reason: "error"}},
	} {
		for _, side := range []struct {
			p      sysx.Platform
			errnos []syscall.Errno
		}{{sysx.Darwin, c.darwin}, {sysx.Windows, c.winsock}} {
			for _, e := range side.errnos {
				name := fmt.Sprintf("%s %d", side.p.GOOS, int(e))
				err := connectErr(e)
				got := ErrorClassFor(err, side.p)
				if got != c.class {
					t.Errorf("%s: class %v, want %v", name, got, c.class)
				}
				a := answers{failoverClass(got), staleClass(got), refusedClass(got), timeoutClass(err, got), reasonClass(err, got)}
				if a != c.want {
					t.Errorf("%s: %+v, want %+v", name, a, c.want)
				}
			}
		}
	}

	// Each table gives its own numbers only: 10061 means nothing on
	// darwin, and 61 nothing on Windows.
	if c := ErrorClassFor(connectErr(10061), sysx.Darwin); c != ErrClassOther {
		t.Errorf("10061 on darwin: %v", c)
	}
	if c := ErrorClassFor(connectErr(61), sysx.Windows); c != ErrClassOther {
		t.Errorf("61 on Windows: %v", c)
	}
	// ERROR_NETNAME_DELETED shares 64 with darwin's EHOSTDOWN.
	if c := ErrorClassFor(connectErr(64), sysx.Windows); c != ErrClassReset {
		t.Errorf("64 on Windows: %v, want reset", c)
	}
	// Errors without an errno, and a bare errno.
	for _, err := range []error{errors.New("unrecognized"), context.Canceled, &net.OpError{Op: "dial", Err: context.DeadlineExceeded}} {
		for _, p := range []sysx.Platform{sysx.Darwin, sysx.Windows} {
			if c := ErrorClassFor(err, p); c != ErrClassOther {
				t.Errorf("%v on %s: %v", err, p.GOOS, c)
			}
		}
	}
	if c := ErrorClassFor(syscall.Errno(10061), sysx.Windows); c != ErrClassRefused {
		t.Errorf("bare 10061: %v", c)
	}
	if r := reasonClass(fmt.Errorf("dial: %w", context.Canceled), ErrClassOther); r != "canceled" {
		t.Errorf("canceled reason %q", r)
	}

	// PlatformErrno gives the first number of each class, and nothing for
	// other.
	for _, c := range []struct {
		class          ErrClass
		darwin, window syscall.Errno
	}{
		{ErrClassRefused, 61, 10061},
		{ErrClassReset, 54, 10054},
		{ErrClassNetUnreachable, 51, 10051},
		{ErrClassNoInterface, 6, 0},
		{ErrClassOther, 0, 0},
	} {
		if got := platformErrno(c.class, darwinErrnos); got != c.darwin {
			t.Errorf("darwin errno of %v: %d, want %d", c.class, got, c.darwin)
		}
		if got := platformErrno(c.class, winsockErrnos); got != c.window {
			t.Errorf("Windows errno of %v: %d, want %d", c.class, got, c.window)
		}
	}
	if got, want := PlatformErrno(ErrClassRefused), platformErrno(ErrClassRefused, errnoTable(sysx.Host())); got != want {
		t.Errorf("PlatformErrno(refused) = %d, want %d", got, want)
	}

	// Every class has a name, and the names are the D3 classes.
	var names []string
	for c := ErrClassOther; c <= ErrClassTimedOut; c++ {
		names = append(names, c.String())
	}
	if got := strings.Join(names, ","); got != "other,refused,reset,pipe,net_unreachable,host_unreachable,net_down,host_down,"+
		"addr_not_avail,no_interface,not_permitted,timed_out" {
		t.Errorf("class names %s", got)
	}
}

// TestBindUnsupported checks the Windows BindControl (design 0011 D2): its
// control function fails every dial with ErrBindUnsupported, so a binding
// that reached the dialer never dials unbound.
func TestBindUnsupported(t *testing.T) {
	control := unsupportedControl(7)
	for _, network := range []string{"tcp4", "tcp6"} {
		err := control(network, "192.0.2.1:443", nil)
		if !errors.Is(err, ErrBindUnsupported) {
			t.Errorf("%s: %v", network, err)
		}
		if IsFailover(err) || ErrorClass(err) != ErrClassOther {
			t.Errorf("%s: %v moves to the next interface", network, err)
		}
	}
}
