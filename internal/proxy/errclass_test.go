package proxy

import (
	"fmt"
	"io"
	"net"
	"os"
	"syscall"
	"testing"

	"github.com/neutrospec/cuttle/internal/netx"
	"github.com/neutrospec/cuttle/internal/sysx"
)

// TestExchangeErrorClasses checks the forwarding switch's closed case and
// isConnClosed with each platform's numbers (design 0011 D3, H2): every
// Winsock code gives the answer that its darwin errno gave before the
// classes, and EOF keeps its meaning.
func TestExchangeErrorClasses(t *testing.T) {
	wrap := func(e syscall.Errno) error {
		return &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("wsarecv", e)}
	}
	for _, c := range []struct {
		darwin, winsock []syscall.Errno
		closed          bool // the forwarding switch's "connection closed before the response"
		connClosed      bool // isConnClosed, for an upstream exchange
	}{
		{[]syscall.Errno{61}, []syscall.Errno{10061}, true, true},
		{[]syscall.Errno{54}, []syscall.Errno{10054, 10053, 64}, true, true},
		{[]syscall.Errno{32}, []syscall.Errno{10058}, false, true},
		{[]syscall.Errno{60}, []syscall.Errno{10060}, false, false},
		{[]syscall.Errno{51}, []syscall.Errno{10051}, false, false},
		{[]syscall.Errno{50, 64}, []syscall.Errno{10050, 10064}, false, false},
		{[]syscall.Errno{1, 13}, []syscall.Errno{10013}, false, false},
		{[]syscall.Errno{5}, []syscall.Errno{10022}, false, false},
	} {
		for _, side := range []struct {
			p      sysx.Platform
			errnos []syscall.Errno
		}{{sysx.Darwin, c.darwin}, {sysx.Windows, c.winsock}} {
			for _, e := range side.errnos {
				err := wrap(e)
				class := netx.ErrorClassFor(err, side.p)
				if got := closedExchange(err, class); got != c.closed {
					t.Errorf("%s %d: closed before the response %v, want %v", side.p.GOOS, int(e), got, c.closed)
				}
				if got := connClosed(err, class); got != c.connClosed {
					t.Errorf("%s %d: connection closed %v, want %v", side.p.GOOS, int(e), got, c.connClosed)
				}
			}
		}
	}
	for _, c := range []struct {
		err                error
		closed, connClosed bool
	}{
		{io.EOF, true, true},
		{fmt.Errorf("read: %w", io.EOF), true, true},
		{io.ErrUnexpectedEOF, false, true},
		{fmt.Errorf("malformed HTTP response"), false, false},
	} {
		for _, p := range []sysx.Platform{sysx.Darwin, sysx.Windows} {
			class := netx.ErrorClassFor(c.err, p)
			if closedExchange(c.err, class) != c.closed || connClosed(c.err, class) != c.connClosed {
				t.Errorf("%v on %s: closed %v, connection closed %v", c.err, p.GOOS, closedExchange(c.err, class), connClosed(c.err, class))
			}
		}
	}
}
