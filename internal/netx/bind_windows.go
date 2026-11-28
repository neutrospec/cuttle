package netx

import "syscall"

// BindControl returns a net.Dialer control function that fails the dial
// with ErrBindUnsupported: interface selection is not available on
// Windows (design 0011 D2, D9).
func BindControl(index int) func(network, address string, c syscall.RawConn) error {
	return unsupportedControl(index)
}
