package testenv

import (
	"bytes"
	"net"
	"sync"
	"testing"
	"time"
)

// RDPMode is what the mock RDP target does with a connection (design
// 0013 Interfaces).
type RDPMode struct {
	kind int
	n    int
}

const (
	rdpSilent = iota
	rdpEcho
	rdpSend
	rdpClose
)

// RDP target modes.
var (
	// RDPSilent records what arrives and sends nothing.
	RDPSilent = RDPMode{kind: rdpSilent}
	// RDPEcho sends back what arrives.
	RDPEcho = RDPMode{kind: rdpEcho}
	// RDPClose closes the connection after the first bytes arrive.
	RDPClose = RDPMode{kind: rdpClose}
)

// RDPSend sends n bytes of TargetPattern after the first bytes arrive, then
// records the rest in silence.
func RDPSend(n int) RDPMode { return RDPMode{kind: rdpSend, n: n} }

// TargetPattern returns the n bytes RDPSend sends: byte i is i mod 251,
// so that a reordering shows.
func TargetPattern(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i % 251)
	}
	return b
}

// RDPTarget is the mock RDP target: a TCP listener on loopback that
// records the bytes each connection sends, in accept order.
type RDPTarget struct {
	Addr string
	ln   net.Listener

	mu    sync.Mutex
	mode  RDPMode
	conns []*rdpConn
}

type rdpConn struct {
	c      net.Conn
	mu     sync.Mutex
	got    bytes.Buffer
	closed bool
}

// NewRDPTarget starts a target for a test, closed at its end.
func NewRDPTarget(t testing.TB, mode RDPMode) *RDPTarget {
	t.Helper()
	r, err := StartRDPTarget("127.0.0.1:0", mode)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	return r
}

// StartRDPTarget starts a target on addr, a loopback address.
func StartRDPTarget(addr string, mode RDPMode) (*RDPTarget, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	r := &RDPTarget{Addr: ln.Addr().String(), ln: ln, mode: mode}
	go r.accept()
	return r, nil
}

// SetMode sets the mode of the next connections.
func (r *RDPTarget) SetMode(m RDPMode) {
	r.mu.Lock()
	r.mode = m
	r.mu.Unlock()
}

func (r *RDPTarget) accept() {
	for {
		c, err := r.ln.Accept()
		if err != nil {
			return
		}
		rc := &rdpConn{c: c}
		r.mu.Lock()
		r.conns = append(r.conns, rc)
		mode := r.mode
		r.mu.Unlock()
		go rc.serve(mode)
	}
}

func (rc *rdpConn) serve(m RDPMode) {
	defer func() {
		rc.c.Close()
		rc.mu.Lock()
		rc.closed = true
		rc.mu.Unlock()
	}()
	buf := make([]byte, 32<<10)
	first := true
	for {
		n, err := rc.c.Read(buf)
		if n > 0 {
			rc.mu.Lock()
			rc.got.Write(buf[:n])
			rc.mu.Unlock()
			switch m.kind {
			case rdpEcho:
				if _, err := rc.c.Write(buf[:n]); err != nil {
					return
				}
			case rdpSend:
				if first {
					if _, err := rc.c.Write(TargetPattern(m.n)); err != nil {
						return
					}
				}
			case rdpClose:
				return
			}
			first = false
		}
		if err != nil {
			// The peer's close ends the connection, so that the gateway's
			// half-close never leaves it open.
			return
		}
	}
}

// Conns returns how many connections the target accepted.
func (r *RDPTarget) Conns() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.conns)
}

// Received returns the bytes connection i (0-based) has sent so far.
func (r *RDPTarget) Received(i int) []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	if i >= len(r.conns) {
		return nil
	}
	rc := r.conns[i]
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return bytes.Clone(rc.got.Bytes())
}

// Closed reports whether connection i has closed.
func (r *RDPTarget) Closed(i int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if i >= len(r.conns) {
		return false
	}
	rc := r.conns[i]
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return rc.closed
}

// WaitReceived waits until connection i has sent at least n bytes and
// returns them, or what arrived when timeout passed.
func (r *RDPTarget) WaitReceived(i, n int, timeout time.Duration) []byte {
	deadline := time.Now().Add(timeout)
	for {
		got := r.Received(i)
		if len(got) >= n || time.Now().After(deadline) {
			return got
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// CloseConns closes every open connection, as a target that ends its
// sessions.
func (r *RDPTarget) CloseConns() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rc := range r.conns {
		rc.c.Close()
	}
}

// Close stops the target and closes its connections.
func (r *RDPTarget) Close() {
	r.ln.Close()
	r.CloseConns()
}
