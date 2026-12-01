//go:build darwin

package main

import (
	"fmt"
	"io"
	"net/netip"
	"strconv"
	"strings"

	"github.com/neutrospec/cuttle/internal/testenv"
)

// runRDPTarget runs the mock RDP target of design 0013 for the device
// checks (Device checks, RD1): a TCP listener on loopback that records
// what each connection sends and, by mode, stays silent, echoes, sends a
// number of bytes, or closes. On stop it prints, per connection, the bytes
// received and whether they began with an X.224 connection request, so
// that the check can record that a client's bytes arrived.
func runRDPTarget(args []string, stdout, stderr io.Writer, wait func()) int {
	fs := newFlags("rdp-target", stderr)
	listen := fs.String("listen", "127.0.0.1:18389", "loopback `IP:port` to listen on")
	mode := fs.String("mode", "silent", "silent, echo, close, or send:N")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "mockenv rdp-target: unexpected arguments %q\n", fs.Args())
		return 2
	}
	ap, err := netip.ParseAddrPort(*listen)
	if err != nil || !ap.Addr().IsLoopback() {
		fmt.Fprintf(stderr, "mockenv rdp-target: -listen %q is not a loopback IP:port\n", *listen)
		return 2
	}
	m, err := parseRDPMode(*mode)
	if err != nil {
		fmt.Fprintf(stderr, "mockenv rdp-target: %v\n", err)
		return 2
	}
	r, err := testenv.StartRDPTarget(ap.String(), m)
	if err != nil {
		fmt.Fprintf(stderr, "mockenv rdp-target: %v\n", err)
		return 2
	}
	fmt.Fprintf(stdout, "rdp-target listening on %s, mode %s; stop with Ctrl-C or SIGTERM\n", r.Addr, *mode)
	wait()
	r.Close()
	for i := range r.Conns() {
		got := r.Received(i)
		fmt.Fprintf(stdout, "connection %d: received %d bytes, X.224 connection request: %s\n", i+1, len(got), yesNo(isX224Request(got)))
	}
	return 0
}

func parseRDPMode(s string) (testenv.RDPMode, error) {
	switch {
	case s == "silent":
		return testenv.RDPSilent, nil
	case s == "echo":
		return testenv.RDPEcho, nil
	case s == "close":
		return testenv.RDPClose, nil
	case strings.HasPrefix(s, "send:"):
		n, err := strconv.Atoi(s[len("send:"):])
		if err == nil && n > 0 {
			return testenv.RDPSend(n), nil
		}
	}
	return testenv.RDPMode{}, fmt.Errorf("-mode %q is not silent, echo, close, or send:N", s)
}

// isX224Request reports bytes that begin with a TPKT header (version 3)
// around an X.224 connection request (code 0xE0).
func isX224Request(b []byte) bool {
	return len(b) >= 7 && b[0] == 3 && b[1] == 0 && b[5]&0xf0 == 0xe0
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}
