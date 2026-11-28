package netx

import (
	"context"
	"errors"
	"net"
	"syscall"

	"github.com/neutrospec/cuttle/internal/sysx"
)

// ErrClass is the class of a connection error (design 0011 D3). Callers
// decide on the class, never on an errno, so that the Winsock codes that a
// Windows socket returns give the reasons and outcomes that errno values
// give on darwin.
type ErrClass uint8

// The classes of design 0011 D3. HostDown is kept apart from NetDown,
// which D3 merges, so that a bound dial that fails with EHOSTDOWN still
// does not mark the interface table stale, as before the classes.
const (
	ErrClassOther ErrClass = iota
	ErrClassRefused
	ErrClassReset
	ErrClassPipe
	ErrClassNetUnreachable
	ErrClassHostUnreachable
	ErrClassNetDown
	ErrClassHostDown
	ErrClassAddrNotAvail
	ErrClassNoInterface
	ErrClassNotPermitted
	ErrClassTimedOut
)

var errClassNames = [...]string{"other", "refused", "reset", "pipe", "net_unreachable", "host_unreachable",
	"net_down", "host_down", "addr_not_avail", "no_interface", "not_permitted", "timed_out"}

func (c ErrClass) String() string {
	if int(c) < len(errClassNames) {
		return errClassNames[c]
	}
	return "other"
}

// errnoEntry maps one error number to its class. In each table the first
// entry of a class is the number that PlatformErrno returns for it.
type errnoEntry struct {
	errno syscall.Errno
	class ErrClass
}

// darwinErrnos and winsockErrnos are the tables of design 0011 D3, written
// as literals so that both compile and are tested on every platform. A
// darwin test checks the first against syscall, and a windows test the
// second against golang.org/x/sys/windows.
var (
	darwinErrnos = []errnoEntry{
		{61, ErrClassRefused},         // ECONNREFUSED
		{54, ErrClassReset},           // ECONNRESET
		{32, ErrClassPipe},            // EPIPE
		{51, ErrClassNetUnreachable},  // ENETUNREACH
		{65, ErrClassHostUnreachable}, // EHOSTUNREACH
		{50, ErrClassNetDown},         // ENETDOWN
		{64, ErrClassHostDown},        // EHOSTDOWN
		{49, ErrClassAddrNotAvail},    // EADDRNOTAVAIL
		{6, ErrClassNoInterface},      // ENXIO
		{1, ErrClassNotPermitted},     // EPERM
		{13, ErrClassNotPermitted},    // EACCES
		{60, ErrClassTimedOut},        // ETIMEDOUT
	}
	winsockErrnos = []errnoEntry{
		{10061, ErrClassRefused},         // WSAECONNREFUSED
		{10054, ErrClassReset},           // WSAECONNRESET
		{10053, ErrClassReset},           // WSAECONNABORTED
		{64, ErrClassReset},              // ERROR_NETNAME_DELETED
		{10058, ErrClassPipe},            // WSAESHUTDOWN
		{10051, ErrClassNetUnreachable},  // WSAENETUNREACH
		{10065, ErrClassHostUnreachable}, // WSAEHOSTUNREACH
		{10050, ErrClassNetDown},         // WSAENETDOWN
		{10064, ErrClassHostDown},        // WSAEHOSTDOWN
		{10049, ErrClassAddrNotAvail},    // WSAEADDRNOTAVAIL
		{10013, ErrClassNotPermitted},    // WSAEACCES
		{10060, ErrClassTimedOut},        // WSAETIMEDOUT
	}
)

// errnoTable returns the platform's table.
func errnoTable(p sysx.Platform) []errnoEntry {
	if p.OrHost().GOOS == sysx.Windows.GOOS {
		return winsockErrnos
	}
	return darwinErrnos
}

// ErrorClass classifies err with the running platform's table.
func ErrorClass(err error) ErrClass { return ErrorClassFor(err, sysx.Host()) }

// ErrorClassFor classifies err with platform p's table, for tests of the
// other platform's decisions.
func ErrorClassFor(err error, p sysx.Platform) ErrClass { return errorClass(err, errnoTable(p)) }

// errorClass takes the first syscall.Errno in err's chain and looks it up
// in table. An error without an errno, or with one outside the table, is
// ErrClassOther.
func errorClass(err error, table []errnoEntry) ErrClass {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return ErrClassOther
	}
	for _, e := range table {
		if e.errno == errno {
			return e.class
		}
	}
	return ErrClassOther
}

// PlatformErrno returns the running platform's number for a class, so
// that the failures internal/testenv injects mean the same on every
// platform. ErrClassOther and an unknown class give 0.
func PlatformErrno(c ErrClass) syscall.Errno { return platformErrno(c, errnoTable(sysx.Host())) }

func platformErrno(c ErrClass, table []errnoEntry) syscall.Errno {
	for _, e := range table {
		if e.class == c {
			return e.errno
		}
	}
	return 0
}

// IsTimeout reports a timeout: an error whose net.Error says so, or one of
// class timed_out, because a Windows Errno reports Timeout only for the
// numbers Go invents (design 0011 D3).
func IsTimeout(err error) bool { return timeoutClass(err, ErrorClass(err)) }

func timeoutClass(err error, c ErrClass) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout() || c == ErrClassTimedOut
}

// failoverClass reports the local and path errors that say an interface
// cannot carry the connection now (design 0008 D8).
func failoverClass(c ErrClass) bool {
	switch c {
	case ErrClassNetUnreachable, ErrClassHostUnreachable, ErrClassNetDown, ErrClassHostDown,
		ErrClassAddrNotAvail, ErrClassNoInterface:
		return true
	}
	return false
}

// staleClass reports the bound-dial errors that show a stale interface
// table (design 0008 D5).
func staleClass(c ErrClass) bool {
	return c == ErrClassNoInterface || c == ErrClassAddrNotAvail || c == ErrClassNetDown
}

// refusedClass reports the errors that end a dial plan with the result
// refused (design 0008 D8).
func refusedClass(c ErrClass) bool { return c == ErrClassRefused || c == ErrClassReset }

// reasonClass is the reason of a connect error in its detail.
func reasonClass(err error, c ErrClass) string {
	switch c {
	case ErrClassRefused:
		return "connection refused"
	case ErrClassReset:
		return "connection reset"
	case ErrClassHostUnreachable:
		return "host unreachable"
	case ErrClassNetUnreachable:
		return "network unreachable"
	case ErrClassNetDown, ErrClassHostDown:
		return "network down"
	case ErrClassAddrNotAvail:
		return "address not available"
	case ErrClassNoInterface:
		return "no such interface"
	case ErrClassNotPermitted:
		return "not permitted"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	return "error"
}
