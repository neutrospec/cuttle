package netx

import (
	"errors"
	"fmt"
	"syscall"
)

// ErrBindUnsupported is the error of a dial bound to an interface on a
// platform without interface selection. Validation refuses every
// configuration that binds there (design 0011 D9), so a binding that still
// reached the dialer fails the dial instead of dialing unbound (D2).
var ErrBindUnsupported = errors.New("interface binding is not available on this platform")

// unsupportedControl is BindControl on a platform without interface
// selection: a control function that fails every dial it is given.
func unsupportedControl(index int) func(network, address string, c syscall.RawConn) error {
	return func(string, string, syscall.RawConn) error {
		return fmt.Errorf("bind to interface %d: %w", index, ErrBindUnsupported)
	}
}
