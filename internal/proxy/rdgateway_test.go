package proxy

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/ntlm"
	"github.com/neutrospec/cuttle/internal/rdgw"
	"github.com/neutrospec/cuttle/internal/stats"
	"github.com/neutrospec/cuttle/internal/testenv"
	"github.com/neutrospec/cuttle/internal/testenv/tsgu"
)

// gatewayConfig is a gateway instance with its RD Gateway on a listener of
// its own (design 0013 D4): pc.cuttle.test and hole.cuttle.test are
// target PCs for local and remote sessions, 10.20.0.0/16 is private reach
// for local clients only, blocked.cuttle.test is blocked, and the remote
// default is direct, so that the address policy decides the rest.
const gatewayConfig = `
name = "cuttle-gateway"

[proxy]
default = "direct"
connect_timeout = "300ms"

[proxy.remote]
sources = ["10.8.0.0/24"]
allow_direct = true
default = "direct"

[admin]
listen = ""

[rd_gateway]
names = ["rdg.cuttle.test"]
listen = "127.0.0.1:18443"

[[rule]]
name = "loopback"
hosts = ["localhost"]
cidrs = ["127.0.0.0/8", "::1/128"]
action = "direct"
allow_loopback = true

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

[[rule]]
name = "lan"
cidrs = ["10.20.0.0/16"]
action = "direct"
allow_private = true
`

// gwEnv is an instance with an RD Gateway, its mock RDP target at
// 10.20.0.5:3389 for pc.cuttle.test, and the roots that trust the
// generated certificate.
type gwEnv struct {
	*env
	target *testenv.RDPTarget
	roots  *x509.CertPool
}

func newGatewayEnv(t *testing.T, cfgText string, opt envOptions, mode testenv.RDPMode) *gwEnv {
	t.Helper()
	e := newEnvWith(t, cfgText, opt)
	g := &gwEnv{env: e, target: testenv.NewRDPTarget(t, mode)}
	e.net.Map("pc.cuttle.test", "10.20.0.5")
	e.net.Map("hole.cuttle.test", "10.20.0.9")
	ap := netip.MustParseAddrPort(g.target.Addr)
	e.net.Route("10.20.0.5:3389", ap)
	e.net.Route("10.20.0.5:3390", ap)
	e.net.Blackhole("10.20.0.9")
	g.roots = gatewayRoots(t, e.certDir)
	return g
}

// gatewayRoots trusts only the RD Gateway's generated certificate.
func gatewayRoots(t *testing.T, dir string) *x509.CertPool {
	t.Helper()
	pemData, err := os.ReadFile(filepath.Join(dir, rdgw.CertFile))
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pemData) {
		t.Fatal("no certificate in cert.pem")
	}
	return pool
}

// dialGateway dials the RD Gateway's listener as a client that the
// instance sees at peer, or at the loopback address for "".
func (g *gwEnv) dialGateway(peer string) (net.Conn, error) {
	g.gw.peers.set(peer)
	return net.DialTimeout("tcp", g.gw.addr, 5*time.Second)
}

// opts returns client options for a client at peer.
func (g *gwEnv) opts(peer string) tsgu.Options {
	return tsgu.Options{
		Dial:       func() (net.Conn, error) { return g.dialGateway(peer) },
		ServerName: "rdg.cuttle.test", Roots: g.roots,
		User: "user", Domain: ".", Password: "secret", Workstation: "WS",
	}
}

// session opens a client session and runs the setup packets.
func (g *gwEnv) session(t *testing.T, o tsgu.Options) *tsgu.Client {
	t.Helper()
	c, err := tsgu.Dial(o)
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	t.Cleanup(c.Close)
	if _, _, _, err := c.Setup("CLIENT-PC"); err != nil {
		t.Fatalf("setup: %v", err)
	}
	return c
}

func (g *gwEnv) gauge(name string, labels ...string) int64 {
	return g.p.Live().Counter(name, labels...).Load()
}

// channelLines returns the decision lines of kind channel.
func channelLines(ds []map[string]string) []map[string]string {
	var out []map[string]string
	for _, d := range ds {
		if d["kind"] == "channel" {
			out = append(out, d)
		}
	}
	return out
}

// waitChannels waits until n channel lines are logged and returns them.
func (g *gwEnv) waitChannels(n int) []map[string]string {
	g.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		ls := channelLines(g.logs.decisions())
		if len(ls) >= n {
			return ls
		}
		if time.Now().After(deadline) {
			g.t.Fatalf("want %d channel lines, have %d:\n%s", n, len(ls), g.logs.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

var sessionIDRe = regexp.MustCompile(`^[0-9a-f]{8}$`)

// x224 is the 19 bytes of an X.224 connection request with a TPKT header.
var x224 = []byte{0x03, 0x00, 0x00, 0x13, 0x0e, 0xe0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01, 0x00, 0x08, 0x00, 0x03, 0x00, 0x00, 0x00}

// The limits of design 0013 D10 on the server's data packets: at most
// 4,086 data bytes, so that a whole packet, with its 8-byte header and
// 2-byte length, is at most 4,096 bytes. They are written as numbers,
// not as rdgw's constant, so that a change of the constant fails the
// tests.
const (
	maxServerData   = 4086
	maxServerPacket = 4096
)

// checkDataSizes checks the payload sizes of the server's data packets
// against maxServerData.
func checkDataSizes(t *testing.T, sizes []int) {
	t.Helper()
	for _, n := range sizes {
		if n > maxServerData {
			t.Errorf("data packet with %d data bytes, want at most %d", n, maxServerData)
		}
	}
}

// TestRDGatewaySession checks RG5 (design 0013 D5, D6, D8, D10): a local
// session on the listener, under each scheme and IN form, authenticates,
// gets the exact OUT and IN heads and the 10-byte seed, the D8 answers,
// and a channel to the mock target that relays the X.224 request and
// 100,000 target bytes, written in one write, in order in data packets of
// at most 4,086 data bytes; a client close gets its answer and closes the
// target, and the channel's line has kind channel, the session, and the
// payload bytes.
func TestRDGatewaySession(t *testing.T) {
	g := newGatewayEnv(t, gatewayConfig, envOptions{}, testenv.RDPSend(100000))
	for i, v := range []struct {
		name   string
		scheme string
		in     string
		resend bool
	}{
		{"negotiate chunked", "Negotiate", tsgu.INChunked, false},
		{"NTLM length with the OUT resend", "NTLM", tsgu.INLength, true},
		{"negotiate inline body", "Negotiate", tsgu.INInline, false},
	} {
		t.Run(strings.ReplaceAll(v.name, " ", "_"), func(t *testing.T) {
			o := g.opts("")
			o.Scheme, o.INBody, o.ResendOut = v.scheme, v.in, v.resend
			c, err := tsgu.Dial(o)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			for name, steps := range map[string][]tsgu.AuthStep{"OUT": c.OutSteps, "IN": c.InSteps} {
				if len(steps) != 2 || steps[0].Status != 401 || strings.Join(steps[0].WWWAuthenticate, "|") != "Negotiate|NTLM" {
					t.Errorf("%s first 401: %+v", name, steps)
					continue
				}
				if w := steps[1].WWWAuthenticate; steps[1].Status != 401 || len(w) != 1 || !strings.HasPrefix(w[0], v.scheme+" ") {
					t.Errorf("%s CHALLENGE under %s: %+v", name, v.scheme, steps[1])
				}
			}
			if c.OutHead != "HTTP/1.1 200 OK\r\nContent-Type: application/octet-stream\r\n\r\n" || len(c.Seed) != 10 {
				t.Errorf("OUT head %q, seed %d bytes", c.OutHead, len(c.Seed))
			}
			if c.InHead != "HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n" {
				t.Errorf("IN head %q", c.InHead)
			}
			hs, tr, ar, err := c.Setup("CLIENT-PC")
			if err != nil {
				t.Fatal(err)
			}
			if hs != (rdgw.HandshakeResponse{ErrorCode: rdgw.SOK, VerMajor: 1, VerMinor: 0, ServerVersion: 0, ExtendedAuth: 0}) {
				t.Errorf("handshake %+v", hs)
			}
			if tr.StatusCode != rdgw.SOK || tr.FieldsPresent != rdgw.TunnelResponseFieldTunnelID|rdgw.TunnelResponseFieldCaps ||
				tr.Caps != rdgw.CapIdleTimeout || tr.TunnelID == 0 {
				t.Errorf("tunnel response %+v", tr)
			}
			if ar.ErrorCode != rdgw.SOK || ar.RedirFlags != 0x80000000 || ar.IdleTimeout != 0 ||
				ar.FieldsPresent != rdgw.TunnelAuthResponseFieldRedirFlags|rdgw.TunnelAuthResponseFieldIdleTimeout {
				t.Errorf("authorize response %+v", ar)
			}
			res, err := c.Channel(3389, 10*time.Second, "pc.cuttle.test")
			if err != nil {
				t.Fatal(err)
			}
			if res.ErrorCode != rdgw.SOK || res.FieldsPresent != rdgw.ChannelResponseFieldChannelID || res.ChannelID != 1 {
				t.Errorf("channel response %+v", res)
			}
			// S_OK only after the target accepted: the dial had connected.
			if ds := g.net.DialEvents(); len(ds) == 0 || ds[len(ds)-1].Addr.String() != "10.20.0.5:3389" || !ds[len(ds)-1].Connected() {
				t.Errorf("dials at the channel response: %v", ds)
			}
			if err := c.Send(rdgw.Data{Payload: x224}); err != nil {
				t.Fatal(err)
			}
			if got := g.target.WaitReceived(i, len(x224), 10*time.Second); string(got) != string(x224) {
				t.Errorf("target received % x", got)
			}
			got, sizes, err := c.ReadData(100000, 10*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != string(testenv.TargetPattern(100000)) {
				t.Error("target bytes out of order or changed")
			}
			// rdgw.ReadPacket refuses a data packet whose length is not its
			// 8-byte header, 2-byte length, and data, so each packet here
			// is 10 bytes more than its data, at most 4,096 bytes.
			checkDataSizes(t, sizes)
			if err := c.Send(rdgw.CloseChannel{Status: rdgw.SOK}); err != nil {
				t.Fatal(err)
			}
			if p, err := tsgu.Expect[rdgw.CloseChannelResponse](c, 10*time.Second); err != nil || p.Status != rdgw.SOK {
				t.Errorf("close response %+v, %v", p, err)
			}
			waitFor(t, "target closed", func() bool { return g.target.Closed(i) })
			c.Close()
			line := g.waitChannels(i + 1)[i]
			checkDecision(t, line, map[string]string{"source": "local", "target": "pc.cuttle.test:3389", "rule": "pcs",
				"action": "direct", "outcome": "ok", "status": "200", "up": "19", "down": "100000"})
			if !sessionIDRe.MatchString(line["session"]) || line["hresult"] != "" || !strings.HasPrefix(line["client"], "127.0.0.1:") {
				t.Errorf("channel line %v", line)
			}
			waitFor(t, "sessions_active 0", func() bool { return g.gauge(stats.RDGatewaySessionsActive) == 0 })
		})
	}
	if n := g.gauge(stats.DecisionsTotal, "kind", "channel", "action", "direct"); n != 3 {
		t.Errorf("decisions_total channel %d", n)
	}
	if n := g.gauge(stats.RDGatewayAuthTotal, "result", "ok"); n != 6 {
		t.Errorf("auth ok %d, want 6", n)
	}
}

// TestRDGatewayTargetClose checks RG6 (design 0013 D8): when the target
// closes, the client gets a close channel with S_OK, and the session ends
// after the client's answer, or ClosingWait without one, by the gateway's
// clock.
func TestRDGatewayTargetClose(t *testing.T) {
	clock := newFakeClock()
	g := newGatewayEnv(t, gatewayConfig, envOptions{gatewayClock: clock.Now}, testenv.RDPClose)
	for i, answer := range []bool{true, false} {
		c := g.session(t, g.opts(""))
		if res, err := c.Channel(3389, 10*time.Second, "pc.cuttle.test"); err != nil || res.ErrorCode != rdgw.SOK {
			t.Fatalf("channel %+v, %v", res, err)
		}
		c.Send(rdgw.Data{Payload: x224})
		p, err := tsgu.Expect[rdgw.CloseChannel](c, 10*time.Second)
		if err != nil || p.Status != rdgw.SOK {
			t.Fatalf("server close %+v, %v", p, err)
		}
		if answer {
			c.Send(rdgw.CloseChannelResponse{Status: rdgw.SOK})
		} else {
			clock.Advance(rdgw.ClosingWait - time.Second)
			time.Sleep(50 * time.Millisecond)
			if c.OutClosed() {
				t.Fatal("session ended before the closing wait")
			}
			clock.Advance(time.Second)
		}
		waitFor(t, "OUT closed", c.OutClosed)
		checkDecision(t, g.waitChannels(i + 1)[i], map[string]string{"outcome": "ok", "up": "19", "down": "0"})
	}
	waitFor(t, "sessions_active 0", func() bool { return g.gauge(stats.RDGatewaySessionsActive) == 0 })
}

// TestRDGatewayChannels checks RG7 (design 0013 D10, D11): a remote
// session's channels are decided for a remote client, with rd_gateway.ports
// as their port policy; refusals and failures answer their HRESULT with
// the outcome and status of a CONNECT, refused ones without a dial; the
// session stays in channel after a refusal; only the first resource name
// is dialed; and through an upstream the head is synthetic. RG8's
// mutation proof treats the remote session as local.
func TestRDGatewayChannels(t *testing.T) {
	g := newGatewayEnv(t, gatewayConfig, envOptions{}, testenv.RDPSilent)
	c := g.session(t, g.opts("10.8.0.2"))
	n := 0
	refused := func(name string, port uint16, want uint32, line map[string]string) {
		t.Helper()
		before := len(g.net.Dials())
		res, err := c.Channel(port, 10*time.Second, name)
		if err != nil {
			t.Fatalf("%s:%d: %v", name, port, err)
		}
		if res.ErrorCode != want || res.FieldsPresent != 0 {
			t.Errorf("%s:%d: response %+v, want %#x", name, port, res, want)
		}
		n++
		got := g.waitChannels(n)[n-1]
		line["source"] = "remote"
		line["hresult"] = fmt.Sprintf("0x%08X", want)
		checkDecision(t, got, line)
		if !sessionIDRe.MatchString(got["session"]) || got["client"] == "" || !strings.HasPrefix(got["client"], "10.8.0.2:") {
			t.Errorf("%s:%d: line %v", name, port, got)
		}
		if line["outcome"] != "timeout" && line["outcome"] != "dns_error" && len(g.net.Dials()) != before {
			t.Errorf("%s:%d: dialed %v", name, port, g.net.Dials()[before:])
		}
	}
	refused("pc.cuttle.test", 3390, rdgw.EProxyAccessDenied, map[string]string{"rule": "port", "action": "block",
		"outcome": "blocked", "status": "403", "target": "pc.cuttle.test:3390"})
	refused("10.20.0.5", 3389, rdgw.EProxyAccessDenied, map[string]string{"rule": "lan", "action": "direct",
		"outcome": "prohibited", "status": "502"})
	refused("192.0.2.50", 3389, rdgw.EProxyAccessDenied, map[string]string{"rule": "remote-default",
		"outcome": "prohibited", "status": "502"})
	refused("127.0.0.1", 3389, rdgw.EProxyAccessDenied, map[string]string{"rule": "loopback", "outcome": "prohibited"})
	refused("x.blocked.cuttle.test", 3389, rdgw.EProxyAccessDenied, map[string]string{"rule": "blocked",
		"action": "block", "outcome": "blocked", "status": "403"})
	start := time.Now()
	refused("hole.cuttle.test", 3389, rdgw.EProxyConnectFailed, map[string]string{"rule": "pcs", "outcome": "timeout", "status": "504"})
	if d := time.Since(start); d < 200*time.Millisecond || d > time.Second {
		t.Errorf("blackholed target answered after %v, want about 300 ms", d)
	}
	refused("missing.cuttle.test", 3389, rdgw.EProxyConnectFailed, map[string]string{"outcome": "dns_error", "status": "502"})
	lookups := len(g.net.Lookups())
	refused("bücher.test", 3389, rdgw.EProxyConnectFailed, map[string]string{"outcome": "bad_request", "status": "400", "target": ""})
	refused("a..b", 3389, rdgw.EProxyConnectFailed, map[string]string{"outcome": "bad_request", "status": "400", "target": ""})
	if len(g.net.Lookups()) != lookups {
		t.Errorf("invalid names were looked up: %v", g.net.Lookups()[lookups:])
	}
	// After the refusals the same session opens a channel; only the
	// first resource name is dialed.
	before := len(g.net.Dials())
	res, err := c.Channel(3389, 10*time.Second, "pc.cuttle.test", "other.cuttle.test")
	if err != nil || res.ErrorCode != rdgw.SOK || res.ChannelID != 1 {
		t.Fatalf("allowed channel %+v, %v", res, err)
	}
	if ds := g.net.Dials()[before:]; len(ds) != 1 || ds[0].String() != "10.20.0.5:3389" {
		t.Errorf("dials %v", ds)
	}
	c.Close()
	n++
	checkDecision(t, g.waitChannels(n)[n-1], map[string]string{"rule": "pcs", "action": "direct", "outcome": "ok",
		"status": "200", "source": "remote", "target": "pc.cuttle.test:3389"})

	// Without allow_direct a direct channel is remote-direct, not dialed.
	noDirect := strings.Replace(strings.Replace(gatewayConfig, "allow_direct = true", "allow_direct = false", 1),
		"default = \"direct\"\n\n[admin]", "default = \"block\"\n\n[admin]", 1)
	if err := g.p.Reload(mustParse(t, strings.ReplaceAll(noDirect, "allow_remote_private = true\n", ""))); err != nil {
		t.Fatal(err)
	}
	c = g.session(t, g.opts("10.8.0.2"))
	refused("pc.cuttle.test", 3389, rdgw.EProxyAccessDenied, map[string]string{"rule": "remote-direct", "action": "block",
		"outcome": "blocked", "status": "403"})
	c.Close()
}

// TestRDGatewayChannelUpstream checks the upstream part of RG7: through a
// recording upstream with disclosure none, the channel's head is the
// request line and Host only, its 403 gives 0x800759DD with outcome
// upstream_status, and a passing upstream relays the channel.
func TestRDGatewayChannelUpstream(t *testing.T) {
	cfg := gatewayConfig + `
[[upstream]]
name = "egress"
address = "10.8.0.7:3128"
disclosure = "none"
`
	cfg = strings.Replace(cfg, "hosts = [\"pc.cuttle.test\", \"hole.cuttle.test\"]\naction = \"direct\"\nallow_private = true\nallow_remote_private = true",
		"hosts = [\"pc.cuttle.test\", \"deny.cuttle.test\"]\naction = \"upstream:egress\"", 1)
	if !strings.Contains(cfg, "upstream:egress") {
		t.Fatal("the pcs rule was not replaced")
	}
	g := newGatewayEnv(t, cfg, envOptions{}, testenv.RDPEcho)
	un := g.originNet()
	un.Map("pc.cuttle.test", "10.20.0.5")
	un.Route("10.20.0.5:3389", netip.MustParseAddrPort(g.target.Addr))
	rec := g.recorder("10.8.0.7:3128", testenv.UpstreamOptions{Net: un})
	rec.SetMode("deny.cuttle.test", testenv.Status(http.StatusForbidden, ""))
	c := g.session(t, g.opts("10.8.0.2"))
	res, err := c.Channel(3389, 10*time.Second, "deny.cuttle.test")
	if err != nil || res.ErrorCode != rdgw.EProxyConnectFailed {
		t.Fatalf("upstream 403: %+v, %v", res, err)
	}
	checkDecision(t, g.waitChannels(1)[0], map[string]string{"action": "upstream", "upstream": "egress",
		"outcome": "upstream_status", "status": "502", "upstream_status": "403", "hresult": "0x800759DD"})
	res, err = c.Channel(3389, 10*time.Second, "pc.cuttle.test")
	if err != nil || res.ErrorCode != rdgw.SOK {
		t.Fatalf("upstream channel: %+v, %v", res, err)
	}
	if rs := rec.Requests(); len(rs) != 2 || string(rs[1].Head) != "CONNECT pc.cuttle.test:3389 HTTP/1.1\r\nHost: pc.cuttle.test:3389\r\n\r\n" {
		t.Errorf("upstream heads %+v", rs)
	}
	c.Send(rdgw.Data{Payload: x224})
	if got, _, err := c.ReadData(len(x224), 10*time.Second); err != nil || string(got) != string(x224) {
		t.Errorf("echo through the upstream: % x, %v", got, err)
	}
	c.Close()
	checkDecision(t, g.waitChannels(2)[1], map[string]string{"action": "upstream", "outcome": "ok", "up": "19", "down": "19"})
	onlyDials(t, g.net, "10.8.0.7:3128")
}

// rawGateway opens a TLS connection to the gateway for raw requests.
func (g *gwEnv) rawGateway(t *testing.T, peer string, protos ...string) (*tls.Conn, *bufio.Reader) {
	t.Helper()
	raw, err := g.dialGateway(peer)
	if err != nil {
		t.Fatal(err)
	}
	if protos == nil {
		protos = []string{"http/1.1"}
	}
	tc := tls.Client(raw, &tls.Config{ServerName: "rdg.cuttle.test", RootCAs: g.roots, NextProtos: protos})
	tc.SetDeadline(time.Now().Add(15 * time.Second))
	if err := tc.Handshake(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tc.Close() })
	return tc, bufio.NewReader(tc)
}

// roundTrip writes a raw request and reads its response with the body.
func roundTrip(t *testing.T, c net.Conn, br *bufio.Reader, req string) (*http.Response, string) {
	t.Helper()
	if _, err := io.WriteString(c, req); err != nil {
		t.Fatal(err)
	}
	res, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatalf("%q: %v", firstLine(req), err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	return res, string(b)
}

// authed runs NEGOTIATE and AUTHENTICATE on c and returns the
// authenticated request's head prefix for one more request with fields.
func authedRequest(t *testing.T, c net.Conn, br *bufio.Reader, method, connID, fields string) (*http.Response, string) {
	t.Helper()
	neg := base64.StdEncoding.EncodeToString(ntlm.NewNegotiate(0xE20882B7))
	head := method + " /remoteDesktopGateway/ HTTP/1.1\r\nHost: rdg.cuttle.test\r\nRDG-Connection-Id: " + connID + "\r\n"
	res, _ := roundTrip(t, c, br, head+"Content-Length: 0\r\nAuthorization: NTLM "+neg+"\r\n\r\n")
	tok, _ := strings.CutPrefix(res.Header.Get("WWW-Authenticate"), "NTLM ")
	b, _ := base64.StdEncoding.DecodeString(tok)
	ch, err := ntlm.ParseChallenge(b)
	if err != nil {
		t.Fatalf("challenge: %v (%d %q)", err, res.StatusCode, res.Header)
	}
	msg, _ := ntlm.NewAuthenticate(ch, "u", "d", "p", "w", time.Now(), nil)
	if _, err := io.WriteString(c, head+fields+"Authorization: NTLM "+base64.StdEncoding.EncodeToString(msg)+"\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	res, err = http.ReadResponse(br, &http.Request{Method: method})
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 200 {
		b, _ := io.ReadAll(res.Body)
		return res, string(b)
	}
	return res, ""
}

// closedAfter400 checks that c gets no more responses after a 400.
func closedAfter(t *testing.T, br *bufio.Reader) {
	t.Helper()
	if _, err := br.ReadByte(); err == nil {
		t.Error("connection still open after a closing answer")
	}
}

// TestRDGatewayPairing checks RG9 (design 0013 D5, D9): an IN with an
// unknown RDG-Connection-Id gets 400 and is closed while OUT keeps
// waiting; an IN from another source address gets 400; a second OUT with
// a live id gets 400; an OUT without IN for 60 s by the injected clock is
// closed with one setup_timeout. The source comparison is proven by
// mutation.
func TestRDGatewayPairing(t *testing.T) {
	clock := newFakeClock()
	g := newGatewayEnv(t, gatewayConfig, envOptions{gatewayClock: clock.Now}, testenv.RDPSilent)
	o := g.opts("")
	o.ConnID = tsgu.NewGUID()
	c, err := tsgu.OpenOut(o)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	// IN with an unknown id.
	tc, br := g.rawGateway(t, "")
	res, body := authedRequest(t, tc, br, rdgw.MethodIn, "{unknown}", "Content-Length: 0\r\n")
	if res.StatusCode != 400 || !res.Close || !strings.Contains(body, "IN for an unknown connection id") {
		t.Errorf("unknown id: %d %q close=%v", res.StatusCode, body, res.Close)
	}
	closedAfter(t, br)
	// IN from another source address, compared without the port.
	tc, br = g.rawGateway(t, "10.8.0.3")
	res, body = authedRequest(t, tc, br, rdgw.MethodIn, o.ConnID, "Content-Length: 0\r\n")
	if res.StatusCode != 400 || !strings.Contains(body, "IN from another source") {
		t.Errorf("other source: %d %q", res.StatusCode, body)
	}
	closedAfter(t, br)
	// A second OUT with the live id.
	tc, br = g.rawGateway(t, "")
	res, body = authedRequest(t, tc, br, rdgw.MethodOut, o.ConnID, "")
	if res.StatusCode != 400 || !strings.Contains(body, "connection id of a live session") {
		t.Errorf("second OUT: %d %q", res.StatusCode, body)
	}
	// An id longer than 128 bytes, or with a byte outside printable
	// ASCII that HTTP still allows in a field value.
	for _, id := range []string{"{" + strings.Repeat("A", 128) + "}", "{A\x80B}"} {
		tc, br = g.rawGateway(t, "")
		res, body = authedRequest(t, tc, br, rdgw.MethodOut, id, "")
		if res.StatusCode != 400 || !res.Close || !strings.Contains(body, "invalid connection id") {
			t.Errorf("id %q: %d %q", id, res.StatusCode, body)
		}
	}
	if n := g.gauge(stats.RDGatewaySessionErrorsTotal, "reason", "pairing"); n != 5 {
		t.Errorf("pairing errors %d", n)
	}
	// OUT kept waiting: its IN still completes the session.
	if c.OutClosed() {
		t.Fatal("OUT closed by the refused INs")
	}
	if err := c.OpenIn(); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := c.Setup("PC"); err != nil {
		t.Fatal(err)
	}
	c.Close()
	waitFor(t, "sessions_active 0", func() bool { return g.gauge(stats.RDGatewaySessionsActive) == 0 })

	// An OUT without IN ends after SetupLimit of the injected clock.
	c2, err := tsgu.OpenOut(g.opts(""))
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	clock.Advance(rdgw.SetupLimit - time.Second)
	time.Sleep(50 * time.Millisecond)
	if c2.OutClosed() {
		t.Fatal("OUT closed before the setup limit")
	}
	clock.Advance(time.Second)
	waitFor(t, "OUT closed by the setup timer", c2.OutClosed)
	if n := g.gauge(stats.RDGatewaySessionErrorsTotal, "reason", "setup_timeout"); n != 1 {
		t.Errorf("setup_timeout errors %d", n)
	}
	warnings := 0
	for _, l := range strings.Split(g.logs.String(), "\n") {
		if strings.Contains(l, `msg="rd gateway session error"`) && strings.Contains(l, "reason=setup_timeout") {
			warnings++
		}
	}
	if got := warnings; got != 1 {
		t.Errorf("%d setup_timeout warnings:\n%s", got, g.logs.String())
	}
}

// TestRDGatewayProtocol checks RG10 (design 0013 D4, D5, D6, D8): a
// keepalive before tunnel create is accepted; an unknown packet type, a
// channel create before authorize, and an oversized packet end the
// session as protocol errors; SPNEGO gets the NTLM-only 401, Basic the
// first-row 401; other paths get 404, GET and OPTIONS 405; ALPN settles
// on http/1.1; and an OUT with Upgrade: websocket but no
// Sec-WebSocket-Key gets 401 and then 200, never 101 (amended by M6.5,
// design 0013 WS1).
func TestRDGatewayProtocol(t *testing.T) {
	g := newGatewayEnv(t, gatewayConfig, envOptions{}, testenv.RDPSilent)
	protocolErrors := 0
	for name, bad := range map[string]func(c *tsgu.Client){
		"unknown type": func(c *tsgu.Client) {
			c.Send(rdgw.Unknown{T: rdgw.TypeServiceMessage, Body: []byte{0, 0, 0, 0}})
		},
		"channel create before authorize": func(c *tsgu.Client) {
			c.Send(rdgw.ChannelCreate{Port: 3389, Protocol: 3, Resources: []string{"pc.cuttle.test"}})
		},
		"oversized packet": func(c *tsgu.Client) {
			b := make([]byte, 8)
			b[0] = byte(rdgw.TypeData)
			b[4], b[5], b[6] = 0x0a, 0x00, 0x01 // 65,546 bytes
			c.SendRaw(b)
		},
	} {
		t.Run(strings.ReplaceAll(name, " ", "_"), func(t *testing.T) {
			c, err := tsgu.Dial(g.opts(""))
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			c.Send(rdgw.HandshakeRequest{VerMajor: 1})
			if _, err := tsgu.Expect[rdgw.HandshakeResponse](c, 10*time.Second); err != nil {
				t.Fatal(err)
			}
			// A keepalive in tunnel is client activity, not an error.
			c.Send(rdgw.Keepalive{})
			c.Send(rdgw.TunnelCreate{})
			if _, err := tsgu.Expect[rdgw.TunnelResponse](c, 10*time.Second); err != nil {
				t.Fatal(err)
			}
			bad(c)
			protocolErrors++
			waitFor(t, "session ended", c.OutClosed)
			if n := g.gauge(stats.RDGatewaySessionErrorsTotal, "reason", "protocol"); n != int64(protocolErrors) {
				t.Errorf("protocol errors %d, want %d", n, protocolErrors)
			}
		})
	}
	logs := g.logs.String()
	for _, d := range []string{`detail="packet type 0x0b in state authorize"`, `detail="packet type 0x08 in state authorize"`,
		`detail="type 0x0a with length 65546"`} {
		if !strings.Contains(logs, d) {
			t.Errorf("no session error with %s:\n%s", d, logs)
		}
	}

	tc, br := g.rawGateway(t, "")
	head := "RDG_OUT_DATA /remoteDesktopGateway/ HTTP/1.1\r\nHost: rdg.cuttle.test\r\nRDG-Connection-Id: {x}\r\n"
	spnego := base64.StdEncoding.EncodeToString([]byte{0x60, 0x28, 0x06, 0x06, 0x2b, 0x06, 0x01, 0x05, 0x05, 0x02})
	res, _ := roundTrip(t, tc, br, head+"Authorization: Negotiate "+spnego+"\r\n\r\n")
	if res.StatusCode != 401 || strings.Join(res.Header.Values("WWW-Authenticate"), "|") != "NTLM" {
		t.Errorf("SPNEGO: %d %q", res.StatusCode, res.Header.Values("WWW-Authenticate"))
	}
	// A CHALLENGE that a Basic request follows is dropped (design 0013
	// D6, first row): the AUTHENTICATE after it fails as no_challenge.
	neg := base64.StdEncoding.EncodeToString(ntlm.NewNegotiate(0xE20882B7))
	res, _ = roundTrip(t, tc, br, head+"Authorization: NTLM "+neg+"\r\n\r\n")
	tok, _ := strings.CutPrefix(res.Header.Get("WWW-Authenticate"), "NTLM ")
	chal, _ := base64.StdEncoding.DecodeString(tok)
	ch, err := ntlm.ParseChallenge(chal)
	if err != nil {
		t.Fatal(err)
	}
	res, _ = roundTrip(t, tc, br, head+"Authorization: Basic dXNlcjpwYXNz\r\n\r\n")
	if res.StatusCode != 401 || strings.Join(res.Header.Values("WWW-Authenticate"), "|") != "Negotiate|NTLM" {
		t.Errorf("Basic: %d %q", res.StatusCode, res.Header.Values("WWW-Authenticate"))
	}
	msg, _ := ntlm.NewAuthenticate(ch, "u", "d", "p", "w", time.Now(), nil)
	res, _ = roundTrip(t, tc, br, head+"Authorization: NTLM "+base64.StdEncoding.EncodeToString(msg)+"\r\n\r\n")
	if res.StatusCode != 401 || !strings.Contains(g.logs.String(), `msg="rd gateway auth failed" client=127.0.0.1:`) ||
		!strings.Contains(g.logs.String(), "reason=no_challenge") {
		t.Errorf("AUTHENTICATE after a dropped challenge: %d", res.StatusCode)
	}
	// A malformed AUTHENTICATE under the scheme that holds the challenge.
	res, _ = roundTrip(t, tc, br, head+"Authorization: NTLM "+neg+"\r\n\r\n")
	res, _ = roundTrip(t, tc, br, head+"Authorization: NTLM "+base64.StdEncoding.EncodeToString(msg[:40])+"\r\n\r\n")
	if res.StatusCode != 401 || !strings.Contains(g.logs.String(), "reason=malformed") {
		t.Errorf("malformed AUTHENTICATE: %d", res.StatusCode)
	}
	if n := g.gauge(stats.RDGatewayAuthTotal, "result", "failed"); n != 2 {
		t.Errorf("failed authentications %d", n)
	}
	if res.Header.Get("Content-Type") != "text/plain; charset=utf-8" || res.Header.Get("Cache-Control") != "no-store" || res.ContentLength <= 0 {
		t.Errorf("401 fields %q", res.Header)
	}
	for _, c := range []struct {
		req    string
		status int
	}{
		{"RDG_OUT_DATA /other HTTP/1.1\r\nHost: rdg.cuttle.test\r\n\r\n", 404},
		{"GET /remoteDesktopGateway/ HTTP/1.1\r\nHost: rdg.cuttle.test\r\n\r\n", 405},
		{"OPTIONS /remoteDesktopGateway/ HTTP/1.1\r\nHost: rdg.cuttle.test\r\nOrigin: https://web.example\r\nAccess-Control-Request-Method: RDG_OUT_DATA\r\n\r\n", 405},
		{"OPTIONS * HTTP/1.1\r\nHost: rdg.cuttle.test\r\n\r\n", 404},
	} {
		if res, _ := roundTrip(t, tc, br, c.req); res.StatusCode != c.status || res.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%q: %d, want %d", firstLine(c.req), res.StatusCode, c.status)
		}
	}
	// h2 and http/1.1 offered: http/1.1.
	tc, _ = g.rawGateway(t, "", "h2", "http/1.1")
	if p := tc.ConnectionState().NegotiatedProtocol; p != "http/1.1" {
		t.Errorf("ALPN %q", p)
	}
	// An OUT with an upgrade that lacks its key continues in the
	// two-connection form.
	o := g.opts("")
	o.UpgradeFields = "Connection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\n"
	c, err := tsgu.Dial(o)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.OutSteps[0].Status != 401 || !strings.HasPrefix(c.OutHead, "HTTP/1.1 200 OK\r\n") {
		t.Errorf("upgrade: %+v %q", c.OutSteps, c.OutHead)
	}
	if _, _, _, err := c.Setup("PC"); err != nil {
		t.Errorf("upgrade session: %v", err)
	}
	if !strings.Contains(g.logs.String(), "msg=\"rd gateway request\"") || !strings.Contains(g.logs.String(), "upgrade=websocket") {
		t.Error("no debug request line with upgrade=websocket")
	}
}
