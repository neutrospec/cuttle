package proxy

import (
	"bufio"
	"bytes"
	"context"
	crand "crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/stats"
	"github.com/neutrospec/cuttle/internal/testenv"
)

// fwdHandle is the test listener of one forward: the real address that
// clients dial, the counts of the reads and writes that cuttle makes on
// its connections, and the peer it reports.
type fwdHandle struct {
	addr  string
	io    *ioCountListener
	peers *peerListener
}

// peerListener reports the peer that the test set for the connections it
// accepts next, or the real loopback address when none is set (design
// 0007 D4).
type peerListener struct {
	net.Listener
	mu       sync.Mutex
	peer     netip.Addr
	accepted atomic.Int64
}

func (l *peerListener) set(peer string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.peer = netip.Addr{}
	if peer != "" {
		l.peer = netip.MustParseAddr(peer)
	}
}

func (l *peerListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	peer := l.peer
	l.mu.Unlock()
	if peer.IsValid() {
		port := c.RemoteAddr().(*net.TCPAddr).Port
		c = &reportedPeer{Conn: c, remote: &net.TCPAddr{IP: peer.AsSlice(), Port: port}}
	}
	l.accepted.Add(1)
	return c, nil
}

type reportedPeer struct {
	net.Conn
	remote net.Addr
}

func (c *reportedPeer) RemoteAddr() net.Addr { return c.remote }

func (c *reportedPeer) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return errors.ErrUnsupported
}

// CloseWrite half-closes a counted connection, so that a relay through it
// keeps its half-close.
func (c *ioCountConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return errors.ErrUnsupported
}

// dialForward connects to the listener of forward name as a client that
// the instance sees at peer, or at the loopback address for "", and waits
// until the listener has accepted the connection.
func (e *env) dialForward(name, peer string) net.Conn {
	e.t.Helper()
	h := e.fwd[name]
	if h == nil {
		e.t.Fatalf("no listener for forward %s", name)
	}
	h.peers.set(peer)
	before := h.peers.accepted.Load()
	c, err := net.DialTimeout("tcp", h.addr, 5*time.Second)
	if err != nil {
		e.t.Fatal(err)
	}
	c.SetDeadline(time.Now().Add(20 * time.Second))
	e.t.Cleanup(func() { c.Close() })
	waitFor(e.t, "accept on forward "+name, func() bool { return h.peers.accepted.Load() > before })
	return c
}

// closedNoByte checks that cuttle closes c without writing a byte; the
// client writes nothing.
func closedNoByte(t *testing.T, c net.Conn) {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	n, err := c.Read(make([]byte, 64))
	var ne net.Error
	if n != 0 || err == nil || (errors.As(err, &ne) && ne.Timeout()) {
		t.Fatalf("connection not closed without a byte: read %d bytes, %v", n, err)
	}
}

// forwardDecision returns the only decision line of forward name.
func forwardDecision(t *testing.T, ds []map[string]string, name string) map[string]string {
	t.Helper()
	var found []map[string]string
	for _, d := range ds {
		if d["kind"] == "forward" && d["forward"] == name {
			found = append(found, d)
		}
	}
	if len(found) != 1 {
		t.Fatalf("want one decision of forward %s, have %d: %v", name, len(found), ds)
	}
	return found[0]
}

// writeCountConn counts the bytes a client wrote.
type writeCountConn struct {
	net.Conn
	written atomic.Int64
}

func (c *writeCountConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	c.written.Add(int64(n))
	return n, err
}

// tlsOver runs a TLS handshake and one GET /echo for serverName on c,
// trusting only roots, closes the connection, and returns the echo and the
// leaf's issuer.
func tlsOver(t *testing.T, c net.Conn, serverName string, roots *testenv.CA) (testenv.Request, string) {
	t.Helper()
	tc := tls.Client(c, &tls.Config{ServerName: serverName, RootCAs: roots.Pool()})
	if err := tc.Handshake(); err != nil {
		t.Fatalf("TLS through the forward: %v", err)
	}
	io.WriteString(tc, "GET /echo HTTP/1.1\r\nHost: "+serverName+"\r\nConnection: close\r\n\r\n")
	res, err := http.ReadResponse(bufio.NewReader(tc), nil)
	if err != nil {
		t.Fatal(err)
	}
	var rec testenv.Request
	json.NewDecoder(res.Body).Decode(&rec)
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("GET through the forward: %d", res.StatusCode)
	}
	issuer := tc.ConnectionState().PeerCertificates[0].Issuer.CommonName
	tc.Close()
	return rec, issuer
}

// forwardTarget returns the only decision line of forward name for target.
func forwardTarget(t *testing.T, ds []map[string]string, name, target string) map[string]string {
	t.Helper()
	var found []map[string]string
	for _, d := range ds {
		if d["kind"] == "forward" && d["forward"] == name && d["target"] == target {
			found = append(found, d)
		}
	}
	if len(found) != 1 {
		t.Fatalf("want one decision of forward %s for %s, have %d: %v", name, target, len(found), ds)
	}
	return found[0]
}

// forwardDirectConfig forwards to the HTTPS origin and to a raw bulk
// destination through a direct rule.
const forwardDirectConfig = baseConfig + `
[[forward]]
name = "web"
listen = "127.0.0.1:18443"
target = "fwd.cuttle.test:443"

[[forward]]
name = "bulk"
listen = "127.0.0.1:18444"
target = "bulk.cuttle.test:9000"

[[rule]]
name = "forwarded"
hosts = ["fwd.cuttle.test", "bulk.cuttle.test"]
action = "direct"
`

// TestForwardDirect checks FW2 of design 0013: a local client of a forward
// to a raw destination under a direct rule transfers 1,048,576 bytes down
// and 65,536 up, counted exactly, with partial progress while open, the
// connection listed as a forward tunnel and in forwards_active but not in
// tunnels_active; its decision line has kind=forward forward=<name>, the
// rule, outcome=ok status=200, and the bytes; forwards_active returns to 0
// and decisions_total{kind="forward"} is 1. A client of a forward to
// fwd.cuttle.test:443 completes TLS with the origin and verifies its
// certificate, and one that trusts another root fails. Two connections at
// once get two outbound connections (design 0013 D2, one to one).
func TestForwardDirect(t *testing.T) {
	now := time.Now()
	st, _ := openStats(t, func() time.Time { return now }, nil)
	e := newEnvWith(t, forwardDirectConfig, envOptions{stats: st.Recorder()})
	e.net.Map("fwd.cuttle.test", "203.0.113.10")
	live := e.p.Live()
	const up, down, half = 65536, 1 << 20, 1 << 19

	// A raw destination: it reads the whole upload, sends half of the
	// download, waits for the test, and sends the rest.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	gotUp, release, served := make(chan []byte, 1), make(chan struct{}), make(chan error, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			served <- err
			return
		}
		defer c.Close()
		buf := make([]byte, up)
		if _, err := io.ReadFull(c, buf); err != nil {
			served <- err
			return
		}
		gotUp <- buf
		payload := testenv.Pattern(down)
		if _, err := c.Write(payload[:half]); err != nil {
			served <- err
			return
		}
		<-release
		_, err = c.Write(payload[half:])
		served <- err
	}()
	e.net.Map("bulk.cuttle.test", "203.0.113.20")
	e.net.Route("203.0.113.20:9000", ln.Addr().(*net.TCPAddr).AddrPort())

	c := e.dialForward("bulk", "")
	upload := make([]byte, up)
	crand.Read(upload)
	if _, err := c.Write(upload); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-gotUp:
		if !bytes.Equal(got, upload) {
			t.Fatal("upload changed in transit")
		}
	case err := <-served:
		t.Fatalf("destination: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("upload did not arrive")
	}
	first := make([]byte, half)
	if _, err := io.ReadFull(c, first); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "partial counts", func() bool {
		return e.bytesOf("direct", "up") == up && e.bytesOf("direct", "down") == half
	})
	checkUsage := func(wantDown, wantConnects int64) {
		t.Helper()
		rows := flushRows(t, st)
		if len(rows) != 1 || rows[0].Forward != "bulk" || rows[0].BytesUp != up ||
			rows[0].BytesDown != wantDown || rows[0].Connects != wantConnects {
			t.Errorf("forward usage %+v, want %d up, %d down, %d connects", rows, up, wantDown, wantConnects)
		}
	}
	checkUsage(half, 0)
	if got := live.Get(stats.ForwardsActive); got != 1 {
		t.Errorf("forwards_active %d while open", got)
	}
	if got := live.Get(stats.TunnelsActive); got != 0 {
		t.Errorf("tunnels_active %d for a forward", got)
	}
	if ts := e.p.Tunnels(); len(ts) != 1 || ts[0].Kind != "forward" || ts[0].Forward != "bulk" ||
		ts[0].Target != "bulk.cuttle.test:9000" || ts[0].Up != up || ts[0].Down != half || ts[0].Action != "direct" {
		t.Errorf("tunnel list %+v", ts)
	}
	if fs := e.p.Forwards(); len(fs) != 2 || fs[1].Name != "bulk" || fs[1].Active != 1 || fs[1].State != ListenerBound ||
		fs[1].Listen != "127.0.0.1:18444" || fs[1].Target != "bulk.cuttle.test:9000" {
		t.Errorf("forwards %+v", fs)
	}
	if d := e.logs.decisions(); len(d) != 0 {
		t.Errorf("decision logged while open: %v", d)
	}
	close(release)
	rest, err := io.ReadAll(c)
	if err != nil || !bytes.Equal(append(first, rest...), testenv.Pattern(down)) {
		t.Fatalf("download: %d bytes, %v", half+len(rest), err)
	}
	if err := <-served; err != nil {
		t.Fatal(err)
	}
	c.Close()
	d := forwardDecision(t, e.waitDecisions(1), "bulk")
	checkUsage(down, 1)
	checkDecision(t, d, map[string]string{"kind": "forward", "forward": "bulk", "source": "local", "target": "bulk.cuttle.test:9000",
		"rule": "forwarded", "action": "direct", "outcome": "ok", "status": "200", "up": strconv.Itoa(up), "down": strconv.Itoa(down)})
	if !strings.HasPrefix(d["client"], "127.0.0.1:") {
		t.Errorf("client %q", d["client"])
	}
	if e.bytesOf("direct", "up") != up || e.bytesOf("direct", "down") != down {
		t.Errorf("bytes_total up %d down %d", e.bytesOf("direct", "up"), e.bytesOf("direct", "down"))
	}
	waitFor(t, "forwards_active 0", func() bool { return live.Get(stats.ForwardsActive) == 0 })
	if got := live.Get(stats.DecisionsTotal, "kind", "forward", "action", "direct"); got != 1 {
		t.Errorf("decisions_total{kind=forward} %d", got)
	}
	if ts := e.p.Tunnels(); len(ts) != 0 {
		t.Errorf("tunnel list after close %+v", ts)
	}

	// TLS with the origin through the forward, verified against the test
	// root; another root fails verification.
	rec, issuer := tlsOver(t, e.dialForward("web", ""), "fwd.cuttle.test", e.ca)
	if rec.URI != "/echo" || rec.Host != "fwd.cuttle.test" || issuer != "cuttle test origin root" {
		t.Errorf("echo %+v issuer %q", rec, issuer)
	}
	other := testenv.NewCA(t, "unrelated root")
	tc := tls.Client(e.dialForward("web", ""), &tls.Config{ServerName: "fwd.cuttle.test", RootCAs: other.Pool()})
	if err := tc.Handshake(); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Errorf("another root: %v", err)
	}
	tc.Close()

	// One outbound connection per accepted connection: two forward
	// connections open at once reach the origin on two connections.
	e.net.Reset()
	before := e.https.Connections()
	a, b := e.dialForward("web", ""), e.dialForward("web", "")
	for _, c := range []net.Conn{a, b} {
		tlsOver(t, c, "fwd.cuttle.test", e.ca)
	}
	if got := e.https.Connections() - before; got != 2 {
		t.Errorf("origin connections %d for two forward connections", got)
	}
	if got := dialsTo(e.net, "203.0.113.10:443"); got != 2 {
		t.Errorf("dials %d for two forward connections", got)
	}
	waitFor(t, "five forward decisions", func() bool {
		return live.Get(stats.DecisionsTotal, "kind", "forward", "action", "direct") == 5
	})
	for _, d := range e.logs.decisions()[1:] {
		checkDecision(t, d, map[string]string{"kind": "forward", "forward": "web", "target": "fwd.cuttle.test:443",
			"rule": "forwarded", "status": "200"})
	}
}

// gateUpstream is a one-connection upstream proxy that reads the CONNECT
// head, waits for the test, records whether any byte followed the head
// before its answer, then answers 200 and relays to origin.
type gateUpstream struct {
	addr    netip.AddrPort
	head    chan string
	release chan struct{}
	early   chan bool
}

func newGateUpstream(t *testing.T, origin netip.AddrPort) *gateUpstream {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	g := &gateUpstream{addr: ln.Addr().(*net.TCPAddr).AddrPort(), head: make(chan string, 1), release: make(chan struct{}),
		early: make(chan bool, 1)}
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(20 * time.Second))
		br := bufio.NewReader(c)
		var head strings.Builder
		for {
			line, err := br.ReadString('\n')
			head.WriteString(line)
			if err != nil {
				return
			}
			if line == "\r\n" {
				break
			}
		}
		g.head <- head.String()
		<-g.release
		c.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		_, perr := br.Peek(1)
		g.early <- perr == nil
		c.SetDeadline(time.Now().Add(20 * time.Second))
		io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\n")
		o, err := net.Dial("tcp", origin.String())
		if err != nil {
			return
		}
		defer o.Close()
		go io.Copy(o, br)
		io.Copy(c, o)
	}()
	return g
}

// forwardUpstreamConfig forwards through a via upstream, a none upstream,
// a gate upstream, and a blackholed upstream.
const forwardUpstreamConfig = baseConfig + `
[[upstream]]
name = "rec"
address = "10.8.0.6:3128"
disclosure = "via"

[[upstream]]
name = "egress"
address = "10.8.0.7:3128"
disclosure = "none"

[[upstream]]
name = "gate"
address = "10.8.0.8:3128"
disclosure = "none"

[[upstream]]
name = "hole"
address = "10.8.0.9:3128"
disclosure = "via"
connect_timeout = "300ms"

[[forward]]
name = "via"
listen = "127.0.0.1:18443"
target = "fwd.cuttle.test:443"

[[forward]]
name = "none"
listen = "127.0.0.1:18444"
target = "FwdNone.cuttle.test:443"

[[forward]]
name = "gated"
listen = "127.0.0.1:18445"
target = "gated.cuttle.test:443"

[[forward]]
name = "deny"
listen = "127.0.0.1:18446"
target = "deny.cuttle.test:443"

[[forward]]
name = "hole"
listen = "127.0.0.1:18447"
target = "hole.cuttle.test:443"

[[rule]]
name = "via"
hosts = ["fwd.cuttle.test", "deny.cuttle.test"]
action = "upstream:rec"

[[rule]]
name = "none"
hosts = ["fwdnone.cuttle.test"]
action = "upstream:egress"

[[rule]]
name = "gated"
hosts = ["gated.cuttle.test"]
action = "upstream:gate"

[[rule]]
name = "hole"
hosts = ["hole.cuttle.test"]
action = "upstream:hole"
`

// TestForwardUpstream checks FW3 of design 0013: through a via recording
// upstream the head is exactly the request line and Host with the
// normalized target and one cuttle Via entry; through a none upstream, the
// first two lines only; a ClientHello sent before the upstream's 200
// reaches the upstream only after its answer and completes TLS with the
// origin; an upstream 403 closes the client connection with no byte and
// logs outcome=upstream_status status=502 upstream_status=403; a
// blackholed upstream starts the hold, and the next connection is closed
// at once with outcome=unavailable. No dial goes anywhere but the
// upstreams.
func TestForwardUpstream(t *testing.T) {
	e := newEnv(t, forwardUpstreamConfig)
	rec := e.recorder("10.8.0.6:3128", testenv.UpstreamOptions{}, "fwd.cuttle.test", "deny.cuttle.test")
	rec.SetMode("deny.cuttle.test", testenv.Status(http.StatusForbidden, ""))
	egress := e.recorder("10.8.0.7:3128", testenv.UpstreamOptions{}, "fwdnone.cuttle.test")
	gate := newGateUpstream(t, e.https.Addr)
	e.net.Route("10.8.0.8:3128", gate.addr)
	e.net.Blackhole("10.8.0.9")
	n := 0

	// via: request line, Host, and cuttle's Via entry, nothing else.
	rec1, _ := tlsOver(t, e.dialForward("via", ""), "fwd.cuttle.test", e.ca)
	if rec1.Host != "fwd.cuttle.test" {
		t.Errorf("echo %+v", rec1)
	}
	if rs := rec.Requests(); len(rs) != 1 ||
		string(rs[0].Head) != "CONNECT fwd.cuttle.test:443 HTTP/1.1\r\nHost: fwd.cuttle.test:443\r\nVia: 1.1 cuttle-test (cuttle)\r\n\r\n" {
		t.Errorf("via head: %+v", rs)
	}
	n++
	checkDecision(t, forwardDecision(t, e.waitDecisions(n), "via"), map[string]string{"rule": "via", "action": "upstream",
		"upstream": "rec", "outcome": "ok", "status": "200"})

	// none: the request line and Host only, with the normalized target.
	tlsOver(t, e.dialForward("none", ""), "fwdnone.cuttle.test", e.ca)
	if rs := egress.Requests(); len(rs) != 1 ||
		string(rs[0].Head) != "CONNECT fwdnone.cuttle.test:443 HTTP/1.1\r\nHost: fwdnone.cuttle.test:443\r\n\r\n" {
		t.Errorf("none head: %+v", rs)
	}
	n++
	checkDecision(t, forwardDecision(t, e.waitDecisions(n), "none"), map[string]string{"target": "fwdnone.cuttle.test:443",
		"upstream": "egress", "outcome": "ok"})

	// The ClientHello, written before the upstream answers, waits in the
	// client socket and reaches the upstream after its 200.
	cc := &writeCountConn{Conn: e.dialForward("gated", "")}
	tc := tls.Client(cc, &tls.Config{ServerName: "gated.cuttle.test", RootCAs: e.ca.Pool()})
	hs := make(chan error, 1)
	go func() { hs <- tc.Handshake() }()
	waitFor(t, "ClientHello written", func() bool { return cc.written.Load() > 0 })
	select {
	case h := <-gate.head:
		if h != "CONNECT gated.cuttle.test:443 HTTP/1.1\r\nHost: gated.cuttle.test:443\r\n\r\n" {
			t.Errorf("gate head %q", h)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no CONNECT at the gate upstream")
	}
	close(gate.release)
	if <-gate.early {
		t.Error("client bytes reached the upstream before its 200")
	}
	if err := <-hs; err != nil {
		t.Fatalf("TLS after the 200: %v", err)
	}
	tc.Close()
	n++
	checkDecision(t, forwardDecision(t, e.waitDecisions(n), "gated"), map[string]string{"outcome": "ok", "status": "200"})

	// An upstream 403: closed without a byte.
	closedNoByte(t, e.dialForward("deny", ""))
	n++
	checkDecision(t, forwardDecision(t, e.waitDecisions(n), "deny"), map[string]string{"outcome": "upstream_status",
		"status": "502", "upstream_status": "403", "up": "0", "down": "0"})

	// A blackholed upstream times out and starts the hold; the next
	// connection is closed at once.
	start := time.Now()
	closedNoByte(t, e.dialForward("hole", ""))
	if el := time.Since(start); el < 250*time.Millisecond || el > 3*time.Second {
		t.Errorf("timed-out forward closed after %v", el)
	}
	n++
	waitFor(t, "hole decision", func() bool { return len(e.logs.decisions()) == n })
	start = time.Now()
	closedNoByte(t, e.dialForward("hole", ""))
	if el := time.Since(start); el > time.Second {
		t.Errorf("held forward closed after %v", el)
	}
	n++
	ds := e.waitDecisions(n)
	checkDecision(t, ds[n-2], map[string]string{"forward": "hole", "outcome": "timeout", "status": "504", "upstream": "hole"})
	checkDecision(t, ds[n-1], map[string]string{"forward": "hole", "outcome": "unavailable", "status": "503", "upstream": "hole"})
	if got := dialsTo(e.net, "10.8.0.9:3128"); got != 1 {
		t.Errorf("%d dials to the held upstream", got)
	}
	onlyDials(t, e.net, "10.8.0.6:3128", "10.8.0.7:3128", "10.8.0.8:3128", "10.8.0.9:3128")
	if got := e.p.Live().Get(stats.DecisionsTotal, "kind", "forward", "action", "upstream"); got != int64(n) {
		t.Errorf("decisions_total{kind=forward,action=upstream} %d, want %d", got, n)
	}
}

// TestForwardRefused checks FW4 of design 0013: a block rule, a failed
// lookup, a name that resolves to loopback without allow_loopback, and a
// refused origin each close the client connection with no byte written,
// no fallback dial, and the outcome and status of design 0002 D6 on the
// decision line.
func TestForwardRefused(t *testing.T) {
	cfg := baseConfig + `
[[forward]]
name = "blocked"
listen = "127.0.0.1:18443"
target = "blocked.cuttle.test:443"

[[forward]]
name = "nowhere"
listen = "127.0.0.1:18444"
target = "nowhere.cuttle.test:443"

[[forward]]
name = "lo"
listen = "127.0.0.1:18445"
target = "lo.cuttle.test:443"

[[forward]]
name = "refused"
listen = "127.0.0.1:18446"
target = "refused.cuttle.test:443"
`
	e := newEnv(t, cfg)
	e.net.Map("lo.cuttle.test", "127.0.0.1")
	e.net.Map("refused.cuttle.test", "203.0.113.40")
	for i, c := range []struct {
		name, rule, action, outcome, status, errType string
	}{
		{"blocked", "blocked", "block", "blocked", "403", "http_request_denied"},
		{"nowhere", "default", "direct", "dns_error", "502", "dns_error"},
		{"lo", "default", "direct", "prohibited", "502", "destination_ip_prohibited"},
		{"refused", "default", "direct", "refused", "502", "connection_refused"},
	} {
		closedNoByte(t, e.dialForward(c.name, ""))
		d := forwardDecision(t, e.waitDecisions(i+1), c.name)
		checkDecision(t, d, map[string]string{"kind": "forward", "rule": c.rule, "action": c.action, "outcome": c.outcome,
			"status": c.status, "error": c.errType, "up": "0", "down": "0"})
		if h := e.fwd[c.name].io; h.writes.Load() != 0 {
			t.Errorf("%s: %d writes to the client", c.name, h.writes.Load())
		}
	}
	// Only the refused origin was dialed, once; nothing fell back.
	if ds := e.net.Dials(); len(ds) != 1 || ds[0].String() != "203.0.113.40:443" {
		t.Errorf("dials %v", ds)
	}
	waitFor(t, "forwards_active 0", func() bool { return e.p.Live().Get(stats.ForwardsActive) == 0 })
}

// forwardRemoteConfig admits 10.8.0.1 and 10.8.0.6 with two connections
// each, and forwards on a non-loopback address to a target on port 8443,
// outside proxy.remote.ports, to one without a rule, and to one with a
// direct rule while allow_direct is false.
const forwardRemoteConfig = baseConfig + `
[proxy.remote]
sources = ["10.8.0.1/32", "10.8.0.6/32"]
max_connections_per_source = 2

[[upstream]]
name = "rec"
address = "10.8.0.9:3128"
disclosure = "via"

[[forward]]
name = "rdp"
listen = "10.8.0.5:8443"
target = "fwd.cuttle.test:8443"

[[forward]]
name = "unmatched"
listen = "10.8.0.5:8444"
target = "other.cuttle.test:8443"

[[forward]]
name = "direct"
listen = "10.8.0.5:8445"
target = "open.cuttle.test:8443"

[[rule]]
name = "rdp"
hosts = ["fwd.cuttle.test"]
action = "upstream:rec"

[[rule]]
name = "open"
hosts = ["open.cuttle.test"]
action = "direct"
`

// TestForwardRemote checks FW5 of design 0013 on forward listeners that
// report remote peers: a source outside proxy.remote.sources is closed on
// accept, before cuttle reads or writes a byte, counted with
// reason="source", and warned about, with no decision and no lookup or
// dial; an admitted source gets a forward to port 8443, outside
// proxy.remote.ports, decided by the rules with no rule port, while a
// CONNECT to the same target on the proxy port gets rule port; with no
// matching rule it gets rule remote-default, and a direct rule without
// allow_direct gets remote-direct; max_connections_per_source applies.
// The source check is proven by mutation.
func TestForwardRemote(t *testing.T) {
	e := newEnvWith(t, forwardRemoteConfig, envOptions{remote: []string{"10.8.0.1"}})
	rec := e.recorder("10.8.0.9:3128", testenv.UpstreamOptions{}, "fwd.cuttle.test")
	rec.SetMode("fwd.cuttle.test", testenv.Buffered([]byte("hello")))
	live := e.p.Live()
	rejected := func(reason string) int64 { return live.Get(stats.ConnectionsRejectedTotal, "reason", reason) }

	// A source outside the allowlist.
	closedNoByte(t, e.dialForward("rdp", "198.51.100.7"))
	waitFor(t, "source rejection", func() bool { return rejected("source") == 1 })
	if h := e.fwd["rdp"].io; h.reads.Load() != 0 || h.writes.Load() != 0 {
		t.Errorf("rejected source: reads %d, writes %d", h.reads.Load(), h.writes.Load())
	}
	waitForLog(t, e.logs, `msg="rejected source" source=198.51.100.7 reason="not in proxy.remote.sources"`)
	if len(e.logs.decisions()) != 0 || live.Get(stats.ConnectionsTotal) != 0 || len(e.net.Events()) != 0 {
		t.Fatalf("a rejected source was served: %v %v", e.logs.decisions(), e.net.Events())
	}

	// An admitted source: port 8443 is not refused.
	c := e.dialForward("rdp", "10.8.0.1")
	got := make([]byte, 5)
	if _, err := io.ReadFull(c, got); err != nil || string(got) != "hello" {
		t.Fatalf("forward from an admitted source: %q %v", got, err)
	}
	io.WriteString(c, "ping")
	if _, err := io.ReadFull(c, got[:4]); err != nil || string(got[:4]) != "ping" {
		t.Fatalf("echo: %q %v", got[:4], err)
	}
	c.Close()
	d := forwardDecision(t, e.waitDecisions(1), "rdp")
	checkDecision(t, d, map[string]string{"source": "remote", "target": "fwd.cuttle.test:8443", "rule": "rdp",
		"action": "upstream", "outcome": "ok", "status": "200"})
	if !strings.HasPrefix(d["client"], "10.8.0.1:") {
		t.Errorf("client %q", d["client"])
	}
	res, _ := e.rawFrom("10.8.0.1", "CONNECT fwd.cuttle.test:8443 HTTP/1.1\r\nHost: fwd.cuttle.test:8443\r\n\r\n")
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("CONNECT to port 8443 on the proxy port: %d", res.StatusCode)
	}
	checkDecision(t, byTarget(t, e.waitDecisions(2), "connect", "fwd.cuttle.test:8443"), map[string]string{"rule": "port"})

	// The remote default, and a direct rule without allow_direct.
	closedNoByte(t, e.dialForward("unmatched", "10.8.0.1"))
	checkDecision(t, forwardDecision(t, e.waitDecisions(3), "unmatched"), map[string]string{"source": "remote",
		"rule": "remote-default", "action": "block", "outcome": "blocked", "status": "403"})
	closedNoByte(t, e.dialForward("direct", "10.8.0.1"))
	checkDecision(t, forwardDecision(t, e.waitDecisions(4), "direct"), map[string]string{"source": "remote",
		"rule": "remote-direct", "action": "block", "outcome": "blocked", "status": "403"})
	for _, ev := range e.net.DialEvents() {
		if ev.Addr.String() != "10.8.0.9:3128" {
			t.Errorf("dial %s", ev)
		}
	}

	// max_connections_per_source: two open forwards from 10.8.0.6, the
	// third closed at accept with reason limit.
	for range 2 {
		c := e.dialForward("rdp", "10.8.0.6")
		if _, err := io.ReadFull(c, got); err != nil {
			t.Fatalf("forward from 10.8.0.6: %v", err)
		}
	}
	closedNoByte(t, e.dialForward("rdp", "10.8.0.6"))
	waitFor(t, "limit rejection", func() bool { return rejected("limit") == 1 })
	waitForLog(t, e.logs, `msg="connection limit reached" source=10.8.0.6 limit=proxy.remote.max_connections_per_source max=2`)
	if rejected("source") != 1 {
		t.Errorf("rejected for source %d", rejected("source"))
	}
}

// echoTarget starts a raw destination that writes tag on each connection
// and then echoes, and routes the test address at to it.
func echoTarget(t *testing.T, n *testenv.Net, at, tag string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				io.WriteString(c, tag)
				io.Copy(c, c)
			}()
		}
	}()
	n.Route(at, ln.Addr().(*net.TCPAddr).AddrPort())
}

// readTag reads len(want) bytes from c and compares them.
func readTag(t *testing.T, c net.Conn, want string) {
	t.Helper()
	got := make([]byte, len(want))
	if _, err := io.ReadFull(c, got); err != nil || string(got) != want {
		t.Fatalf("read %q, %v; want %q", got, err, want)
	}
}

// TestForwardLifecycle checks FW6 of design 0013 in process: a forward
// whose non-loopback listener cannot bind is retrying in the status while
// the proxy serves, and once it binds it logs listener bound with the
// forward's name and serves; a reload that changes a forward's target
// sends the next connection to the new target while an open one
// continues; a reload that removes a forward makes its listener close new
// connections without a decision and log one line, and the status shows
// it removed; shutdown closes an open forward with outcome=shutdown and
// ends one that is still dialing with outcome=shutdown.
func TestForwardLifecycle(t *testing.T) {
	cfg := baseConfig + `
[proxy.remote]
sources = ["10.8.0.1/32"]
allow_direct = true
ports = [9000]

[[forward]]
name = "move"
listen = "127.0.0.1:18443"
target = "a.cuttle.test:9000"

[[forward]]
name = "gone"
listen = "127.0.0.1:18444"
target = "a.cuttle.test:9000"

[[forward]]
name = "late"
listen = "192.0.2.1:18445"
target = "a.cuttle.test:9000"

[[forward]]
name = "hole"
listen = "127.0.0.1:18446"
target = "hole.cuttle.test:9000"

[[rule]]
name = "targets"
domains = ["a.cuttle.test", "b.cuttle.test", "hole.cuttle.test"]
action = "direct"
`
	var attempts atomic.Int64
	var late net.Listener
	var lateMu sync.Mutex
	bind := func(network, address string) (net.Listener, error) {
		if address != "192.0.2.1:18445" {
			return nil, errors.New("unexpected bind of " + address)
		}
		if attempts.Add(1) < 3 {
			return nil, &net.OpError{Op: "listen", Net: network, Err: syscall.EADDRNOTAVAIL}
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		lateMu.Lock()
		late = ln
		lateMu.Unlock()
		return testenv.SourceListener(ln, netip.MustParseAddr("10.8.0.1")), nil
	}
	e := newEnvWith(t, cfg, envOptions{forwardRetry: []string{"late"}, bind: bind, retryEvery: 50 * time.Millisecond})
	e.net.Map("a.cuttle.test", "203.0.113.21")
	e.net.Map("b.cuttle.test", "203.0.113.22")
	e.net.Map("hole.cuttle.test", "203.0.113.23")
	e.net.Blackhole("203.0.113.23")
	echoTarget(t, e.net, "203.0.113.21:9000", "A")
	echoTarget(t, e.net, "203.0.113.22:9000", "B")

	// The non-loopback listener retries while the proxy serves, then binds.
	if fs := e.p.Forwards(); len(fs) != 4 || fs[2].Name != "late" || fs[2].State != ListenerRetrying || fs[2].Error == "" {
		t.Errorf("forwards at start %+v", fs)
	}
	res, _ := e.raw("CONNECT blocked.cuttle.test:443 HTTP/1.1\r\nHost: blocked.cuttle.test:443\r\n\r\n")
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("proxy port: %d", res.StatusCode)
	}
	waitForLog(t, e.logs, `msg="listener bound" address=192.0.2.1:18445`)
	if !strings.Contains(e.logs.String(), "forward=late") {
		t.Errorf("listener bound line lacks the forward's name:\n%s", e.logs.String())
	}
	if fs := e.p.Forwards(); fs[2].State != ListenerBound || fs[2].Error != "" {
		t.Errorf("late forward %+v", fs[2])
	}
	lateMu.Lock()
	lateAddr := late.Addr().String()
	lateMu.Unlock()
	lc, err := net.DialTimeout("tcp", lateAddr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	lc.SetDeadline(time.Now().Add(10 * time.Second))
	readTag(t, lc, "A")
	lc.Close()
	n := 2 // the CONNECT and the late forward
	checkDecision(t, forwardDecision(t, e.waitDecisions(n), "late"), map[string]string{"source": "remote", "outcome": "ok"})

	// A target change applies to the next connection; an open one
	// continues.
	open := e.dialForward("move", "")
	readTag(t, open, "A")
	next := strings.Replace(cfg, `target = "a.cuttle.test:9000"`, `target = "b.cuttle.test:9000"`, 1)
	next = strings.Replace(next, "[[forward]]\nname = \"gone\"\nlisten = \"127.0.0.1:18444\"\ntarget = \"a.cuttle.test:9000\"\n", "", 1)
	if err := e.p.Reload(mustParse(t, next)); err != nil {
		t.Fatal(err)
	}
	moved := e.dialForward("move", "")
	readTag(t, moved, "B")
	io.WriteString(open, "still")
	readTag(t, open, "still")
	moved.Close()
	n++
	checkDecision(t, forwardTarget(t, e.waitDecisions(n), "move", "b.cuttle.test:9000"), map[string]string{"outcome": "ok"})

	// The removed forward's listener closes new connections and says so
	// once.
	for range 2 {
		closedNoByte(t, e.dialForward("gone", ""))
	}
	waitForLog(t, e.logs, `msg="forward removed; restart to close its listener" forward=gone address=127.0.0.1:18444`)
	if got := strings.Count(e.logs.String(), "forward removed;"); got != 1 {
		t.Errorf("%d removal lines", got)
	}
	if fs := e.p.Forwards(); fs[1].Name != "gone" || fs[1].State != ListenerRemoved || fs[1].Target != "" {
		t.Errorf("removed forward %+v", fs[1])
	}
	if got := len(e.logs.decisions()); got != n {
		t.Errorf("%d decisions, want %d", got, n)
	}

	// Shutdown ends the open forward and one that is still dialing.
	dialing := e.dialForward("hole", "")
	waitFor(t, "dial to the blackhole", func() bool { return dialsTo(e.net, "203.0.113.23:9000") == 1 })
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := e.p.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	closedNoByte(t, dialing)
	open.SetReadDeadline(time.Now().Add(5 * time.Second))
	if b, err := io.ReadAll(open); err != nil || len(b) != 0 {
		t.Errorf("open forward after shutdown: %q %v", b, err)
	}
	ds := e.waitDecisions(n + 2)
	checkDecision(t, forwardTarget(t, ds, "move", "a.cuttle.test:9000"), map[string]string{"outcome": "shutdown",
		"status": "200", "up": "5", "down": "6"})
	checkDecision(t, forwardTarget(t, ds, "hole", "hole.cuttle.test:9000"), map[string]string{"outcome": "shutdown"})
	if got := e.p.Live().Get(stats.ForwardsActive); got != 0 {
		t.Errorf("forwards_active %d after shutdown", got)
	}
	if _, err := net.DialTimeout("tcp", e.fwd["move"].addr, time.Second); err == nil {
		t.Error("forward listener still accepts after shutdown")
	}
}
