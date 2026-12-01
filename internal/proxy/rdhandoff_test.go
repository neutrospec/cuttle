package proxy

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/rdgw"
	"github.com/neutrospec/cuttle/internal/stats"
	"github.com/neutrospec/cuttle/internal/testenv"
	"github.com/neutrospec/cuttle/internal/testenv/tsgu"
)

// handoffConfig is a gateway instance whose RD Gateway has no listener:
// the rule rdg hands CONNECT tunnels to rdg.cuttle.test:443 to it, and so
// does the loopback forward rdg (design 0013 D3). Remote clients come
// from 10.8.0.0/24 with the block default; pc.cuttle.test is a target PC
// for local and remote sessions.
const handoffConfig = `
name = "cuttle-gateway"

[proxy]
default = "direct"
connect_timeout = "300ms"

[proxy.remote]
sources = ["10.8.0.0/24"]
allow_direct = true
default = "block"

[admin]
listen = ""

[rd_gateway]
names = ["rdg.cuttle.test"]

[[forward]]
name = "rdg"
listen = "127.0.0.1:18444"
target = "rdg.cuttle.test:443"

[[rule]]
name = "rdg"
hosts = ["rdg.cuttle.test"]
ports = [443]
action = "rd-gateway"

[[rule]]
name = "blocked"
domains = ["blocked.cuttle.test"]
action = "block"

[[rule]]
name = "pcs"
hosts = ["pc.cuttle.test", "hole.cuttle.test"]
action = "direct"
allow_private = true
allow_remote_private = true
`

// connectDial returns a test client's Dial that opens a CONNECT tunnel to
// target through e as a client at peer and checks that the answer is
// exactly the 200. With pipelined, the client's first bytes, its TLS
// ClientHello, leave before the 200 has arrived, so that the proxy hands
// them over with the connection.
func (e *env) connectDial(peer, target string, pipelined bool) func() (net.Conn, error) {
	return func() (net.Conn, error) {
		c, err := net.DialTimeout("tcp", e.proxyAddr(peer), 5*time.Second)
		if err != nil {
			return nil, err
		}
		if _, err := io.WriteString(c, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n"); err != nil {
			c.Close()
			return nil, err
		}
		ec := &establishedConn{Conn: c}
		if !pipelined {
			if _, err := ec.Read(nil); err != nil {
				c.Close()
				return nil, err
			}
		}
		return ec, nil
	}
}

// establishedConn reads and checks the exact 200 of a CONNECT before its
// first read.
type establishedConn struct {
	net.Conn
	once sync.Once
	err  error
}

func (c *establishedConn) Read(b []byte) (int, error) {
	c.once.Do(func() {
		got := make([]byte, len(connectEstablished))
		if _, err := io.ReadFull(c.Conn, got); err != nil {
			c.err = err
		} else if string(got) != connectEstablished {
			c.err = fmt.Errorf("CONNECT answered %q", got)
		}
	})
	if c.err != nil || len(b) == 0 {
		return 0, c.err
	}
	return c.Conn.Read(b)
}

// connectAnswer sends CONNECT target as a client at peer and returns the
// answer's status, read as the answer to a CONNECT, so that a 200 has no
// body; the connection is closed.
func (e *env) connectAnswer(peer, target string) int {
	e.t.Helper()
	c := e.dialFrom(peer)
	defer c.Close()
	io.WriteString(c, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n")
	res, err := http.ReadResponse(bufio.NewReader(c), &http.Request{Method: http.MethodConnect})
	if err != nil {
		e.t.Fatalf("CONNECT %s: %v", target, err)
	}
	return res.StatusCode
}

// linesOf returns the decision lines of kind with action.
func linesOf(ds []map[string]string, kind, action string) []map[string]string {
	var out []map[string]string
	for _, d := range ds {
		if d["kind"] == kind && d["action"] == action {
			out = append(out, d)
		}
	}
	return out
}

// waitLines waits until n decision lines of kind with action are logged
// and returns them.
func (e *env) waitLines(n int, kind, action string) []map[string]string {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		ls := linesOf(e.logs.decisions(), kind, action)
		if len(ls) >= n {
			return ls
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("want %d %s lines with action %s, have %d:\n%s", n, kind, action, len(ls), e.logs.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// runSession opens a session with o, a channel to pc.cuttle.test:3389,
// sends the X.224 request, which the target at index conn must receive,
// reads want target bytes, and closes.
func (g *gwEnv) runSession(t *testing.T, o tsgu.Options, conn, want int) {
	t.Helper()
	c := g.session(t, o)
	if res, err := c.Channel(3389, 10*time.Second, "pc.cuttle.test"); err != nil || res.ErrorCode != rdgw.SOK {
		t.Fatalf("channel: %+v, %v", res, err)
	}
	if err := c.Send(rdgw.Data{Payload: x224}); err != nil {
		t.Fatal(err)
	}
	if got := g.target.WaitReceived(conn, len(x224), 10*time.Second); !bytes.Equal(got, x224) {
		t.Errorf("target received % x", got)
	}
	if want > 0 {
		if got, _, err := c.ReadData(want, 10*time.Second); err != nil || !bytes.Equal(got, testenv.TargetPattern(want)) {
			t.Errorf("target bytes: %d, %v", len(got), err)
		}
	}
	c.Close()
}

// checkHandoffLines checks the two lines of a session's handed-over
// connections and its channel line: the same session, route rd-gateway
// with status 200 and the bytes of the TLS stream on the handed-over
// lines, and the client prefix on all three.
func checkHandoffLines(t *testing.T, handed []map[string]string, ch map[string]string, client string) {
	t.Helper()
	sid := ch["session"]
	if !sessionIDRe.MatchString(sid) {
		t.Fatalf("channel line session %q", sid)
	}
	if len(handed) != 2 {
		t.Fatalf("%d handed-over lines, want 2: %v", len(handed), handed)
	}
	for _, d := range handed {
		checkDecision(t, d, map[string]string{"rule": "rdg", "action": "rd-gateway", "upstream": "", "interface": "",
			"session": sid, "outcome": "ok", "status": "200"})
		if !strings.HasPrefix(d["client"], client) || d["up"] == "0" || d["down"] == "0" {
			t.Errorf("handed-over line %v", d)
		}
	}
	checkDecision(t, ch, map[string]string{"rule": "pcs", "action": "direct", "outcome": "ok", "target": "pc.cuttle.test:3389"})
	if !strings.HasPrefix(ch["client"], client) {
		t.Errorf("channel client %q", ch["client"])
	}
}

// TestRDGatewayHandoff checks RH2 of design 0013 (D3, D7, D13) and
// OI-0006 BB-R4: a remote CONNECT rdg.cuttle.test:443 decided by the
// rd-gateway rule gets exactly the 200, completes TLS with the generated
// certificate as the client's only root, and runs a whole session to the
// mock target, also when the client pipelines its ClientHello; the
// handed-over connections' lines have route rd-gateway and the channel
// line's session; status lists them while open; nothing is dialed or
// looked up for the tunnels. A plain-HTTP request to the name gets 400. A
// forward whose target the rule decides is handed over without a 200, and
// its local session's channel decided rd-gateway is refused with
// 0x800759DA without a dial. While the certificate is broken a CONNECT
// gets 503 and a forward's connection is closed, both with outcome
// unavailable. Without the rule the same CONNECT is decided as before,
// 403 with rule remote-default; proven by mutation. Shutdown ends the
// handed-over connections with outcome shutdown.
func TestRDGatewayHandoff(t *testing.T) {
	g := newGatewayEnv(t, handoffConfig, envOptions{remote: []string{"10.8.0.2"}}, testenv.RDPSend(100000))
	conn := 0
	for _, pipelined := range []bool{false, true} {
		o := g.opts("")
		o.Dial = g.connectDial("10.8.0.2", "rdg.cuttle.test:443", pipelined)
		c := g.session(t, o)
		if res, err := c.Channel(3389, 10*time.Second, "pc.cuttle.test"); err != nil || res.ErrorCode != rdgw.SOK {
			t.Fatalf("pipelined %v: channel %+v, %v", pipelined, res, err)
		}
		// Status lists both handed-over connections with the session.
		var handed []TunnelStatus
		for _, ts := range g.p.Tunnels() {
			if ts.Action == "rd-gateway" {
				handed = append(handed, ts)
			}
		}
		if len(handed) != 2 || handed[0].Session == "" || handed[0].Session != handed[1].Session || handed[0].Kind != "connect" ||
			handed[0].Source != "remote" || handed[0].Target != "rdg.cuttle.test:443" {
			t.Errorf("pipelined %v: status %+v", pipelined, handed)
		}
		if n := g.gauge(stats.TunnelsActive); n != 2 {
			t.Errorf("tunnels_active %d while the session is open", n)
		}
		if err := c.Send(rdgw.Data{Payload: x224}); err != nil {
			t.Fatal(err)
		}
		if got := g.target.WaitReceived(conn, len(x224), 10*time.Second); !bytes.Equal(got, x224) {
			t.Errorf("target received % x", got)
		}
		if got, _, err := c.ReadData(100000, 10*time.Second); err != nil || !bytes.Equal(got, testenv.TargetPattern(100000)) {
			t.Errorf("target bytes: %d, %v", len(got), err)
		}
		c.Close()
		conn++
		handedLines := g.waitLines(2*conn, "connect", "rd-gateway")[2*conn-2:]
		ch := g.waitChannels(conn)[conn-1]
		checkHandoffLines(t, handedLines, ch, "10.8.0.2:")
		checkDecision(t, ch, map[string]string{"source": "remote"})
	}
	waitFor(t, "tunnels_active 0", func() bool { return g.gauge(stats.TunnelsActive) == 0 })
	waitFor(t, "sessions 0", func() bool { return g.gauge(stats.RDGatewaySessionsActive) == 0 })
	if n := g.gauge(stats.DecisionsTotal, "kind", "connect", "action", "rd-gateway"); n != 4 {
		t.Errorf("decisions_total{kind=connect,action=rd-gateway} %d", n)
	}
	if g.gauge(stats.BytesTotal, "action", "rd-gateway", "direction", "up") == 0 || g.gauge(stats.BytesTotal, "action", "rd-gateway", "direction", "down") == 0 {
		t.Error("no bytes_total for rd-gateway")
	}
	// Nothing is dialed or looked up for the handed-over tunnels.
	onlyDials(t, g.net, "10.20.0.5:3389")
	if slices.Contains(g.net.Lookups(), "rdg.cuttle.test") {
		t.Errorf("lookups %v", g.net.Lookups())
	}

	// Plain HTTP to the name.
	res, body := g.rawFrom("10.8.0.2", "GET http://rdg.cuttle.test:443/ HTTP/1.1\r\nHost: rdg.cuttle.test:443\r\n\r\n")
	generatedHeaders(t, res, http.StatusBadRequest, "cuttle-gateway; error=http_request_error")
	if string(body) != "cuttle: the RD Gateway takes only CONNECT tunnels (rdg.cuttle.test:443)\n" {
		t.Errorf("body %q", body)
	}
	checkDecision(t, g.waitLines(1, "http", "rd-gateway")[0], map[string]string{"outcome": "bad_request", "status": "400", "rule": "rdg"})

	// A forward's connection is handed over without a 200; its local
	// session's channel decided rd-gateway is refused without a dial
	// (BB-R4), and the session goes on.
	o := g.opts("")
	o.Dial = func() (net.Conn, error) { return g.dialForward("rdg", ""), nil }
	c := g.session(t, o)
	if res, err := c.Channel(443, 10*time.Second, "rdg.cuttle.test"); err != nil || res.ErrorCode != rdgw.EProxyAccessDenied {
		t.Errorf("channel decided rd-gateway: %+v, %v", res, err)
	}
	refused := g.waitChannels(conn + 1)[conn]
	checkDecision(t, refused, map[string]string{"rule": "rdg", "action": "rd-gateway", "outcome": "blocked", "status": "403",
		"hresult": "0x800759DA", "source": "local"})
	if res, err := c.Channel(3389, 10*time.Second, "pc.cuttle.test"); err != nil || res.ErrorCode != rdgw.SOK {
		t.Fatalf("channel after the refusal: %+v, %v", res, err)
	}
	c.Send(rdgw.Data{Payload: x224})
	if got := g.target.WaitReceived(conn, len(x224), 10*time.Second); !bytes.Equal(got, x224) {
		t.Errorf("target received % x", got)
	}
	c.Close()
	fwdLines := g.waitLines(2, "forward", "rd-gateway")
	checkHandoffLines(t, fwdLines, g.waitChannels(conn + 2)[conn+1], "127.0.0.1:")
	for _, d := range fwdLines {
		checkDecision(t, d, map[string]string{"forward": "rdg", "target": "rdg.cuttle.test:443", "source": "local"})
	}
	waitFor(t, "forwards_active 0", func() bool { return g.gauge(stats.ForwardsActive) == 0 })
	onlyDials(t, g.net, "10.20.0.5:3389")

	// A broken certificate makes the RD Gateway unavailable: 503 for the
	// CONNECT, a closed forward connection, and a warning.
	certPath := filepath.Join(g.certDir, rdgw.CertFile)
	good, err := os.ReadFile(certPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(certPath, []byte("not a certificate\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := g.p.Reload(mustParse(t, handoffConfig)); err != nil {
		t.Fatal(err)
	}
	res, body = g.rawFrom("10.8.0.2", "CONNECT rdg.cuttle.test:443 HTTP/1.1\r\nHost: rdg.cuttle.test:443\r\n\r\n")
	generatedHeaders(t, res, http.StatusServiceUnavailable, `cuttle-gateway; error=destination_unavailable; details="RD Gateway unavailable"`)
	if string(body) != "cuttle: RD Gateway unavailable (rdg.cuttle.test:443)\n" {
		t.Errorf("503 body %q", body)
	}
	checkDecision(t, g.waitLines(5, "connect", "rd-gateway")[4], map[string]string{"outcome": "unavailable", "status": "503",
		"error": "destination_unavailable"})
	closedNoByte(t, g.dialForward("rdg", ""))
	checkDecision(t, g.waitLines(3, "forward", "rd-gateway")[2], map[string]string{"outcome": "unavailable", "status": "503"})
	if !strings.Contains(g.logs.String(), `msg="rd gateway unavailable"`) {
		t.Error("no unavailable warning")
	}
	if err := os.WriteFile(certPath, good, 0o600); err != nil {
		t.Fatal(err)
	}

	// Without the rule, the CONNECT is decided as before.
	norule := strings.Replace(handoffConfig, `action = "rd-gateway"`, `action = "block"`, 1)
	norule = strings.Replace(norule, `name = "rdg"
hosts = ["rdg.cuttle.test"]`, `name = "other"
hosts = ["other.cuttle.test"]`, 1)
	if err := g.p.Reload(mustParse(t, norule)); err != nil {
		t.Fatal(err)
	}
	if code := g.connectAnswer("10.8.0.2", "rdg.cuttle.test:443"); code != http.StatusForbidden {
		t.Fatalf("CONNECT without the rule: %d", code)
	}
	checkDecision(t, byTarget(t, linesOf(g.logs.decisions(), "connect", "block"), "connect", "rdg.cuttle.test:443"),
		map[string]string{"rule": "remote-default", "outcome": "blocked", "status": "403"})

	// Shutdown ends a handed-over session with outcome shutdown.
	if err := g.p.Reload(mustParse(t, handoffConfig)); err != nil {
		t.Fatal(err)
	}
	o = g.opts("")
	o.Dial = g.connectDial("10.8.0.2", "rdg.cuttle.test:443", false)
	c = g.session(t, o)
	if res, err := c.Channel(3389, 10*time.Second, "pc.cuttle.test"); err != nil || res.ErrorCode != rdgw.SOK {
		t.Fatalf("channel before shutdown: %+v, %v", res, err)
	}
	g.p.Close()
	for _, d := range g.waitLines(7, "connect", "rd-gateway")[5:] {
		checkDecision(t, d, map[string]string{"outcome": "shutdown"})
	}
	checkDecision(t, g.waitChannels(conn + 3)[conn+2], map[string]string{"outcome": "shutdown"})
}
