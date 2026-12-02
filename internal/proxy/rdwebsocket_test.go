package proxy

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/ntlm"
	"github.com/neutrospec/cuttle/internal/rdgw"
	"github.com/neutrospec/cuttle/internal/stats"
	"github.com/neutrospec/cuttle/internal/testenv"
	"github.com/neutrospec/cuttle/internal/testenv/tsgu"
)

// The WebSocket form of design 0013 D5, stage M6.5: criteria WS1-WS9.

// wsOpts returns client options for a WebSocket session at peer.
func (g *gwEnv) wsOpts(peer string) tsgu.Options {
	o := g.opts(peer)
	o.WebSocket = true
	return o
}

// wsHead is the exact 101 of design 0013 D5 for RFC 6455's sample key.
const wsHead = "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
	"Sec-WebSocket-Accept: s3pPLMBiTxaQ9kYGzzhZRbK+xOo=\r\n\r\n"

// waitClose waits until the gateway closed the WebSocket connection and
// returns the code of its close frame, failing when none arrived.
func waitClose(t *testing.T, c *tsgu.Client, what string) int {
	t.Helper()
	waitFor(t, what+": connection closed", c.OutClosed)
	code, ok := c.CloseCode()
	if !ok {
		t.Errorf("%s: no close frame before the connection closed", what)
	}
	return code
}

// checkOnePacketFrames checks that every data frame the gateway sent is
// one unmasked binary frame with FIN set that holds exactly one packet.
func checkOnePacketFrames(t *testing.T, c *tsgu.Client) {
	t.Helper()
	n := 0
	for _, f := range c.ServerFrames() {
		if f.Op == rdgw.OpClose || f.Op == rdgw.OpPong {
			continue
		}
		n++
		if f.Op != rdgw.OpBinary || !f.Fin || f.Masked || f.Packets != 1 || !f.Aligned {
			t.Errorf("server frame %+v", f)
		}
	}
	if n == 0 {
		t.Error("no server data frames")
	}
}

// TestRDGatewayWebSocket checks WS1 (design 0013 D5, D6, D8): a local
// session upgraded under each scheme gets the 401s of D6 on its one
// connection, then exactly the 101 with the RFC 6455 accept value and no
// subprotocol although the client offered binary; the D8 answers arrive in
// one unmasked binary frame each; a channel relays the X.224 request and
// 100,000 target bytes, written in one write, in order in packets of at
// most 4,096 bytes with at most 4,086 data bytes, one packet per frame; a
// client close channel closes the target; the channel line carries the
// session and the payload bytes; and one authentication counts per
// session. The session id comes from RDG-Connection-Id in one run and
// from ConId alone in another.
func TestRDGatewayWebSocket(t *testing.T) {
	g := newGatewayEnv(t, gatewayConfig, envOptions{}, testenv.RDPSend(100000))
	for i, v := range []struct {
		name    string
		scheme  string
		inQuery bool
	}{
		{"negotiate with the field", "Negotiate", false},
		{"NTLM with ConId", "NTLM", true},
	} {
		t.Run(strings.ReplaceAll(v.name, " ", "_"), func(t *testing.T) {
			authOK := g.gauge(stats.RDGatewayAuthTotal, "result", "ok")
			o := g.wsOpts("")
			o.Scheme, o.IDInQuery = v.scheme, v.inQuery
			o.WSFields = "Sec-WebSocket-Protocol: binary\r\n"
			c, err := tsgu.Dial(o)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			if c.In != nil {
				t.Fatal("an IN connection in the WebSocket form")
			}
			steps := c.OutSteps
			if len(steps) != 2 || steps[0].Status != 401 || strings.Join(steps[0].WWWAuthenticate, "|") != "Negotiate|NTLM" {
				t.Errorf("first 401: %+v", steps)
			} else if w := steps[1].WWWAuthenticate; steps[1].Status != 401 || len(w) != 1 || !strings.HasPrefix(w[0], v.scheme+" ") {
				t.Errorf("CHALLENGE under %s: %+v", v.scheme, steps[1])
			}
			if c.OutHead != wsHead {
				t.Errorf("101 head %q", c.OutHead)
			}
			hs, tr, ar, err := c.Setup("CLIENT-PC")
			if err != nil {
				t.Fatal(err)
			}
			if hs != (rdgw.HandshakeResponse{ErrorCode: rdgw.SOK, VerMajor: 1}) || tr.StatusCode != rdgw.SOK || tr.Caps != rdgw.CapIdleTimeout ||
				ar.ErrorCode != rdgw.SOK || ar.RedirFlags != rdgw.RedirAllowAll {
				t.Errorf("setup answers %+v %+v %+v", hs, tr, ar)
			}
			res, err := c.Channel(3389, 10*time.Second, "pc.cuttle.test")
			if err != nil || res.ErrorCode != rdgw.SOK || res.FieldsPresent != rdgw.ChannelResponseFieldChannelID || res.ChannelID != 1 {
				t.Fatalf("channel %+v, %v", res, err)
			}
			if err := c.Send(rdgw.Data{Payload: x224}); err != nil {
				t.Fatal(err)
			}
			if got := g.target.WaitReceived(i, len(x224), 10*time.Second); !bytes.Equal(got, x224) {
				t.Errorf("target received % x", got)
			}
			got, sizes, err := c.ReadData(100000, 10*time.Second)
			if err != nil || !bytes.Equal(got, testenv.TargetPattern(100000)) {
				t.Errorf("target bytes: %d, %v", len(got), err)
			}
			checkDataSizes(t, sizes)
			// Each frame holds one whole packet (checkOnePacketFrames).
			for _, f := range c.ServerFrames() {
				if f.Op == rdgw.OpBinary && f.Len > maxServerPacket {
					t.Errorf("server packet of %d bytes, want at most %d", f.Len, maxServerPacket)
				}
			}
			if err := c.Send(rdgw.CloseChannel{Status: rdgw.SOK}); err != nil {
				t.Fatal(err)
			}
			if p, err := tsgu.Expect[rdgw.CloseChannelResponse](c, 10*time.Second); err != nil || p.Status != rdgw.SOK {
				t.Errorf("close response %+v, %v", p, err)
			}
			waitFor(t, "target closed", func() bool { return g.target.Closed(i) })
			checkOnePacketFrames(t, c)
			c.Close()
			line := g.waitChannels(i + 1)[i]
			checkDecision(t, line, map[string]string{"source": "local", "target": "pc.cuttle.test:3389", "rule": "pcs",
				"action": "direct", "outcome": "ok", "status": "200", "up": "19", "down": "100000"})
			if !sessionIDRe.MatchString(line["session"]) {
				t.Errorf("channel line %v", line)
			}
			if n := g.gauge(stats.RDGatewayAuthTotal, "result", "ok") - authOK; n != 1 {
				t.Errorf("%d authentications for one WebSocket session", n)
			}
			waitFor(t, "sessions_active 0", func() bool { return g.gauge(stats.RDGatewaySessionsActive) == 0 })
		})
	}
}

// packetBytes encodes packets back to back.
func packetBytes(t *testing.T, ps ...rdgw.Packet) []byte {
	t.Helper()
	var b []byte
	for _, p := range ps {
		e, err := rdgw.Encode(p)
		if err != nil {
			t.Fatal(err)
		}
		b = append(b, e...)
	}
	return b
}

// TestRDGatewayWebSocketFrames checks WS2 (design 0013 D5): the client's
// binary payloads are one byte stream of packets, whatever the frames:
// packets split into continuations of 1, 7, and 4,096 bytes, packets
// coalesced into one frame, control frames between fragments, each ping
// answered with its payload, and one frame of 1,048,640 bytes.
func TestRDGatewayWebSocketFrames(t *testing.T) {
	g := newGatewayEnv(t, gatewayConfig, envOptions{}, testenv.RDPSend(100000))
	conn := 0
	for _, size := range []int{1, 7, 4096} {
		t.Run("fragments of "+strconv.Itoa(size), func(t *testing.T) {
			o := g.wsOpts("")
			o.WSFrameSize = size
			g.runSession(t, o, conn, 100000)
			conn++
		})
	}
	t.Run("coalesced", func(t *testing.T) {
		c, err := tsgu.Dial(g.wsOpts(""))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if err := c.SendRaw(packetBytes(t, rdgw.HandshakeRequest{VerMajor: 1}, rdgw.TunnelCreate{}, rdgw.TunnelAuth{ClientName: "PC"})); err != nil {
			t.Fatal(err)
		}
		if _, err := tsgu.Expect[rdgw.HandshakeResponse](c, 10*time.Second); err != nil {
			t.Fatal(err)
		}
		if _, err := tsgu.Expect[rdgw.TunnelResponse](c, 10*time.Second); err != nil {
			t.Fatal(err)
		}
		if _, err := tsgu.Expect[rdgw.TunnelAuthResponse](c, 10*time.Second); err != nil {
			t.Fatal(err)
		}
		if res, err := c.Channel(3389, 10*time.Second, "pc.cuttle.test"); err != nil || res.ErrorCode != rdgw.SOK {
			t.Fatalf("channel %+v, %v", res, err)
		}
		// The X.224 request, a keepalive, and more data in one frame.
		if err := c.SendRaw(packetBytes(t, rdgw.Data{Payload: x224[:10]}, rdgw.Keepalive{}, rdgw.Data{Payload: x224[10:]})); err != nil {
			t.Fatal(err)
		}
		if got := g.target.WaitReceived(conn, len(x224), 10*time.Second); !bytes.Equal(got, x224) {
			t.Errorf("target received % x", got)
		}
		conn++
	})
	t.Run("control frames between fragments", func(t *testing.T) {
		c := g.session(t, g.wsOpts(""))
		if res, err := c.Channel(3389, 10*time.Second, "pc.cuttle.test"); err != nil || res.ErrorCode != rdgw.SOK {
			t.Fatalf("channel %+v, %v", res, err)
		}
		long := bytes.Repeat([]byte{0x5a}, 125)
		b := packetBytes(t, rdgw.Data{Payload: x224})
		if err := c.WriteFrames(
			tsgu.Frame{Op: rdgw.OpBinary, Payload: b[:5]},
			tsgu.Frame{Op: rdgw.OpPing, Fin: true, Payload: []byte("first")},
			tsgu.Frame{Op: rdgw.OpContinuation, Payload: b[5:12]},
			tsgu.Frame{Op: rdgw.OpPong, Fin: true, Payload: []byte("unsolicited")},
			tsgu.Frame{Op: rdgw.OpPing, Fin: true, Payload: long},
			tsgu.Frame{Op: rdgw.OpContinuation, Fin: true, Payload: b[12:]},
		); err != nil {
			t.Fatal(err)
		}
		for _, want := range [][]byte{[]byte("first"), long} {
			if p, err := c.NextPong(10 * time.Second); err != nil || !bytes.Equal(p, want) {
				t.Errorf("pong %q, %v; want %q", p, err, want)
			}
		}
		if got := g.target.WaitReceived(conn, len(x224), 10*time.Second); !bytes.Equal(got, x224) {
			t.Errorf("target received % x", got)
		}
		conn++
	})
	t.Run("one frame of 1 MiB", func(t *testing.T) {
		c := g.session(t, g.wsOpts(""))
		if res, err := c.Channel(3389, 10*time.Second, "pc.cuttle.test"); err != nil || res.ErrorCode != rdgw.SOK {
			t.Fatalf("channel %+v, %v", res, err)
		}
		want := bytes.Repeat([]byte("0123456789"), 16*6553)
		var ps []rdgw.Packet
		for i := range 16 {
			ps = append(ps, rdgw.Data{Payload: want[i*65530 : (i+1)*65530]})
		}
		b := packetBytes(t, ps...)
		if len(b) != 1048640 {
			t.Fatalf("frame of %d bytes", len(b))
		}
		if err := c.SendRaw(b); err != nil {
			t.Fatal(err)
		}
		if got := g.target.WaitReceived(conn, len(want), 20*time.Second); !bytes.Equal(got, want) {
			t.Errorf("target received %d bytes", len(got))
		}
		conn++
	})
}

// TestRDGatewayWebSocketErrors checks WS3 (design 0013 D5): each frame
// that breaks RFC 6455, or MS-TSGU's binary use of it, ends the session as
// a protocol error with its fixed detail, after a close with 1002, or 1003
// for a text frame; so does an oversized packet split over two frames.
// The refusal of unmasked frames is proven by mutation.
func TestRDGatewayWebSocketErrors(t *testing.T) {
	g := newGatewayEnv(t, gatewayConfig, envOptions{}, testenv.RDPSilent)
	ka := packetBytes(t, rdgw.Keepalive{})
	big := []byte{byte(rdgw.TypeData), 0, 0, 0, 0x0a, 0x00, 0x01, 0x00} // 65,546 bytes
	for i, v := range []struct {
		name   string
		frames []tsgu.Frame
		code   int
		detail string
	}{
		{"unmasked", []tsgu.Frame{{Op: rdgw.OpBinary, Fin: true, Payload: ka, Unmasked: true}}, 1002, "unmasked WebSocket frame"},
		{"RSV1", []tsgu.Frame{{Op: rdgw.OpBinary, Fin: true, RSV: 0x40, Payload: ka}}, 1002, "WebSocket RSV bit set"},
		{"opcode 3", []tsgu.Frame{{Op: 0x3, Fin: true}}, 1002, "WebSocket opcode 0x3"},
		{"ping of 126 bytes", []tsgu.Frame{{Op: rdgw.OpPing, Fin: true, Payload: make([]byte, 126)}}, 1002, "WebSocket control frame over 125 bytes"},
		{"ping without FIN", []tsgu.Frame{{Op: rdgw.OpPing, Payload: []byte("x")}}, 1002, "fragmented WebSocket control frame"},
		{"continuation without a message", []tsgu.Frame{{Op: rdgw.OpContinuation, Fin: true, Payload: ka}}, 1002, "WebSocket continuation without a message"},
		{"binary inside a fragmented message", []tsgu.Frame{{Op: rdgw.OpBinary, Payload: ka[:4]}, {Op: rdgw.OpBinary, Fin: true, Payload: ka[4:]}}, 1002,
			"WebSocket message inside a fragmented one"},
		{"64-bit length with the top bit", []tsgu.Frame{{Op: rdgw.OpBinary, Fin: true, Length: 1 << 63}}, 1002, "WebSocket length with the top bit set"},
		{"close of one byte", []tsgu.Frame{{Op: rdgw.OpClose, Fin: true, Payload: []byte{0x03}}}, 1002, "WebSocket close with a one-byte payload"},
		{"close with code 1005", []tsgu.Frame{{Op: rdgw.OpClose, Fin: true, Payload: []byte{0x03, 0xed}}}, 1002, "WebSocket close with an invalid code"},
		{"text frame", []tsgu.Frame{{Op: rdgw.OpText, Fin: true, Payload: []byte("x")}}, 1003, "WebSocket text frame"},
		{"oversized packet over two frames", []tsgu.Frame{{Op: rdgw.OpBinary, Payload: big[:4]}, {Op: rdgw.OpContinuation, Fin: true, Payload: big[4:]}}, 1002,
			"type 0x0a with length 65546"},
	} {
		t.Run(strings.ReplaceAll(v.name, " ", "_"), func(t *testing.T) {
			c, err := tsgu.Dial(g.wsOpts(""))
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			c.Send(rdgw.HandshakeRequest{VerMajor: 1})
			if _, err := tsgu.Expect[rdgw.HandshakeResponse](c, 10*time.Second); err != nil {
				t.Fatal(err)
			}
			if err := c.WriteFrames(v.frames...); err != nil {
				t.Fatal(err)
			}
			if code := waitClose(t, c, v.name); code != v.code {
				t.Errorf("close code %d, want %d", code, v.code)
			}
			if n := g.gauge(stats.RDGatewaySessionErrorsTotal, "reason", "protocol"); n != int64(i+1) {
				t.Errorf("protocol errors %d, want %d", n, i+1)
			}
			if !strings.Contains(g.logs.String(), `reason=protocol detail="`+v.detail+`"`) {
				t.Errorf("no session error with detail %q:\n%s", v.detail, g.logs.String())
			}
		})
	}
}

// TestRDGatewayWebSocketClose checks WS4 (design 0013 D5, D8): a client
// close gets a close with the client's code, or 1000 without one, and ends
// the session, its channel's line with outcome ok; after a target close
// and the client's close channel response the gateway closes with 1000;
// shutdown closes with 1001 and outcome shutdown.
func TestRDGatewayWebSocketClose(t *testing.T) {
	g := newGatewayEnv(t, gatewayConfig, envOptions{}, testenv.RDPSilent)
	for i, v := range []struct{ send, want int }{{1000, 1000}, {4000, 4000}, {-1, 1000}} {
		c := g.openChannel(t, g.wsOpts(""), 3389)
		if err := c.CloseWS(v.send); err != nil {
			t.Fatal(err)
		}
		if code := waitClose(t, c, "client close"); code != v.want {
			t.Errorf("client close %d: answered %d, want %d", v.send, code, v.want)
		}
		checkDecision(t, g.waitChannels(i + 1)[i], map[string]string{"outcome": "ok", "status": "200"})
	}
	waitFor(t, "sessions 0", func() bool { return g.gauge(stats.RDGatewaySessionsActive) == 0 })

	g.target.SetMode(testenv.RDPClose)
	c := g.openChannel(t, g.wsOpts(""), 3389)
	c.Send(rdgw.Data{Payload: x224})
	if p, err := tsgu.Expect[rdgw.CloseChannel](c, 10*time.Second); err != nil || p.Status != rdgw.SOK {
		t.Fatalf("server close channel %+v, %v", p, err)
	}
	if c.OutClosed() {
		t.Fatal("connection closed before the close channel response")
	}
	c.Send(rdgw.CloseChannelResponse{Status: rdgw.SOK})
	if code := waitClose(t, c, "target close"); code != 1000 {
		t.Errorf("after the target closed: %d, want 1000", code)
	}
	checkDecision(t, g.waitChannels(4)[3], map[string]string{"outcome": "ok", "up": "19"})

	g.target.SetMode(testenv.RDPSilent)
	c = g.openChannel(t, g.wsOpts(""), 3389)
	g.p.Close()
	if code := waitClose(t, c, "shutdown"); code != 1001 {
		t.Errorf("at shutdown: %d, want 1001", code)
	}
	checkDecision(t, g.waitChannels(5)[4], map[string]string{"outcome": "shutdown"})
}

// TestRDGatewayWebSocketTimers checks WS5 (design 0013 D5, D9): server
// keepalives arrive in binary frames only after the channel opened, one
// per second of silence; an upgraded session without packets ends at the
// setup limit with a close of 1000; and the idle limit ends a quiet
// session although server keepalives flow, while client keepalives or
// pings keep a session open.
func TestRDGatewayWebSocketTimers(t *testing.T) {
	cfg := strings.Replace(gatewayConfig, `listen = "127.0.0.1:18443"`, "listen = \"127.0.0.1:18443\"\nkeepalive = \"1s\"", 1)
	t.Run("keepalives and setup", func(t *testing.T) {
		clock := newFakeClock()
		g := newGatewayEnv(t, cfg, envOptions{gatewayClock: clock.Now}, testenv.RDPSilent)
		c := g.session(t, g.wsOpts(""))
		for range 3 {
			clock.Advance(time.Second)
			stillNoKeepalive(t, c, 0, "before the channel")
		}
		if res, err := c.Channel(3389, 10*time.Second, "pc.cuttle.test"); err != nil || res.ErrorCode != rdgw.SOK {
			t.Fatalf("channel %+v, %v", res, err)
		}
		clock.Advance(900 * time.Millisecond)
		stillNoKeepalive(t, c, 0, "0.9 s after the channel")
		for i := int64(1); i <= 3; i++ {
			clock.Advance(time.Second)
			waitFor(t, "keepalive", func() bool { return c.Keepalives() >= i })
			stillNoKeepalive(t, c, i, "one per second")
		}
		checkOnePacketFrames(t, c)

		s, err := tsgu.Dial(g.wsOpts(""))
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		clock.Advance(rdgw.SetupLimit - time.Second)
		time.Sleep(50 * time.Millisecond)
		if s.OutClosed() {
			t.Fatal("closed before the setup limit")
		}
		clock.Advance(time.Second)
		if code := waitClose(t, s, "setup limit"); code != 1000 {
			t.Errorf("setup limit: close %d, want 1000", code)
		}
		if n := g.gauge(stats.RDGatewaySessionErrorsTotal, "reason", "setup_timeout"); n != 1 {
			t.Errorf("setup_timeout errors %d", n)
		}
	})
	t.Run("idle", func(t *testing.T) {
		idle := strings.Replace(cfg, `connect_timeout = "300ms"`, "connect_timeout = \"300ms\"\nidle_timeout = \"2s\"", 1)
		g := newGatewayEnv(t, idle, envOptions{}, testenv.RDPSilent)
		quiet := g.openChannel(t, g.wsOpts(""), 3389)
		opened := time.Now()
		sender := g.openChannel(t, g.wsOpts(""), 3389)
		defer sender.SendKeepalives(500 * time.Millisecond)()
		pinger := g.openChannel(t, g.wsOpts(""), 3389)
		defer pinger.SendPings(500 * time.Millisecond)()
		if code := waitClose(t, quiet, "quiet session"); code != 1000 {
			t.Errorf("idle end: close %d, want 1000", code)
		}
		if d := time.Since(opened); d < 1500*time.Millisecond || d > 4*time.Second {
			t.Errorf("quiet session ended after %v, want about 2 s", d)
		}
		if quiet.Keepalives() == 0 {
			t.Error("no server keepalive before the idle end")
		}
		time.Sleep(2500 * time.Millisecond)
		if sender.OutClosed() || pinger.OutClosed() {
			t.Errorf("active sessions ended: keepalives %v, pings %v", sender.OutClosed(), pinger.OutClosed())
		}
		if _, err := pinger.NextPong(time.Second); err != nil {
			t.Errorf("pings: %v", err)
		}
	})
}

// transportLines returns the rd gateway transport lines of the log.
func transportLines(g *gwEnv) []map[string]string {
	var out []map[string]string
	for _, l := range strings.Split(g.logs.String(), "\n") {
		if m := parseLogLine(l); m["msg"] == "rd gateway transport" {
			out = append(out, m)
		}
	}
	return out
}

// TestRDGatewayWebSocketRefusals checks WS6 (design 0013 D4, D5, D15): GET
// with a complete opening handshake gets 405 also on a connection that
// holds a challenge and with a valid AUTHENTICATE; an unauthenticated
// upgrade gets 401; an IN with the handshake is an IN; an IN for a
// WebSocket session and a second upgrade with a live id get 400; and a
// declined upgrade continues in the two-connection form, its transport
// line naming the reason (WS7). The refusals of GET and IN upgrades and
// the 101 only after authentication are proven by mutation.
func TestRDGatewayWebSocketRefusals(t *testing.T) {
	g := newGatewayEnv(t, gatewayConfig, envOptions{}, testenv.RDPSilent)
	const key = "dGhlIHNhbXBsZSBub25jZQ=="
	up := tsgu.UpgradeFields(key)
	tc, br := g.rawGateway(t, "")
	get := "GET /remoteDesktopGateway/ HTTP/1.1\r\nHost: rdg.cuttle.test\r\nRDG-Connection-Id: {G}\r\n" + up
	if res, _ := roundTrip(t, tc, br, get+"\r\n"); res.StatusCode != 405 {
		t.Errorf("GET upgrade: %d", res.StatusCode)
	}
	// A GET with a valid AUTHENTICATE for the challenge the connection
	// holds.
	neg := base64.StdEncoding.EncodeToString(ntlm.NewNegotiate(0xE20882B7))
	out := "RDG_OUT_DATA /remoteDesktopGateway/ HTTP/1.1\r\nHost: rdg.cuttle.test\r\nRDG-Connection-Id: {G}\r\n" + up
	res, _ := roundTrip(t, tc, br, out+"Authorization: NTLM "+neg+"\r\n\r\n")
	tok, _ := strings.CutPrefix(res.Header.Get("WWW-Authenticate"), "NTLM ")
	chal, _ := base64.StdEncoding.DecodeString(tok)
	ch, err := ntlm.ParseChallenge(chal)
	if err != nil {
		t.Fatalf("challenge: %v (%d)", err, res.StatusCode)
	}
	msg, _ := ntlm.NewAuthenticate(ch, "u", "d", "p", "w", time.Now(), nil)
	if res, _ := roundTrip(t, tc, br, get+"Authorization: NTLM "+base64.StdEncoding.EncodeToString(msg)+"\r\n\r\n"); res.StatusCode != 405 {
		t.Errorf("authenticated GET upgrade: %d", res.StatusCode)
	}
	// An upgrade without authentication.
	if res, _ := roundTrip(t, tc, br, out+"\r\n"); res.StatusCode != 401 {
		t.Errorf("unauthenticated upgrade: %d", res.StatusCode)
	}

	// An IN with the handshake is the IN of the two-connection form.
	o := g.opts("")
	o.INFields = up
	c, err := tsgu.Dial(o)
	if err != nil {
		t.Fatalf("IN with the handshake: %v", err)
	}
	if c.InHead != "HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n" {
		t.Errorf("IN head %q", c.InHead)
	}
	if _, _, _, err := c.Setup("PC"); err != nil {
		t.Errorf("session with an IN that asked for the upgrade: %v", err)
	}
	c.Close()

	// IN for a WebSocket session, and a second upgrade with its id.
	wo := g.wsOpts("")
	wo.ConnID = tsgu.NewGUID()
	ws, err := tsgu.Dial(wo)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	tc, br = g.rawGateway(t, "")
	res, body := authedRequest(t, tc, br, rdgw.MethodIn, wo.ConnID, "Content-Length: 0\r\n")
	if res.StatusCode != 400 || !res.Close || !strings.Contains(body, "IN for a WebSocket session") {
		t.Errorf("IN for a WebSocket session: %d %q", res.StatusCode, body)
	}
	closedAfter(t, br)
	tc, br = g.rawGateway(t, "")
	res, body = authedRequest(t, tc, br, rdgw.MethodOut, wo.ConnID, up)
	if res.StatusCode != 400 || !strings.Contains(body, "connection id of a live session") {
		t.Errorf("second upgrade: %d %q", res.StatusCode, body)
	}
	if _, _, _, err := ws.Setup("PC"); err != nil {
		t.Errorf("the WebSocket session after the refusals: %v", err)
	}

	// Declined upgrades continue in the two-connection form.
	key15 := base64.StdEncoding.EncodeToString(make([]byte, 15))
	seen := map[string]int{}
	for _, v := range []struct{ name, fields, detail string }{
		{"no Connection: Upgrade", "Upgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: " + key + "\r\n", "no Connection: Upgrade"},
		{"no key", "Connection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\n", "invalid Sec-WebSocket-Key"},
		{"key of 15 bytes", tsgu.UpgradeFields(key15), "invalid Sec-WebSocket-Key"},
		{"version 8", strings.Replace(up, "Version: 13", "Version: 8", 1), "Sec-WebSocket-Version not 13"},
	} {
		o := g.opts("")
		o.UpgradeFields = v.fields
		c, err := tsgu.Dial(o)
		if err != nil {
			t.Errorf("%s: %v", v.name, err)
			continue
		}
		if !strings.HasPrefix(c.OutHead, "HTTP/1.1 200 OK\r\n") || len(c.Seed) != 10 {
			t.Errorf("%s: OUT head %q, seed %d bytes", v.name, c.OutHead, len(c.Seed))
		}
		if _, _, _, err := c.Setup("PC"); err != nil {
			t.Errorf("%s: session %v", v.name, err)
		}
		c.Close()
		n := 0
		for _, l := range transportLines(g) {
			if l["form"] == "two-connection" && l["upgrade"] == "declined" && l["detail"] == v.detail {
				n++
			}
		}
		if seen[v.detail]++; n != seen[v.detail] {
			t.Errorf("%s: %d transport lines declined with %q, want %d", v.name, n, v.detail, seen[v.detail])
		}
	}
}

// logLines returns the parsed log lines with msg.
func logLines(g *gwEnv, msg string) []map[string]string {
	var out []map[string]string
	for _, l := range strings.Split(g.logs.String(), "\n") {
		if m := parseLogLine(l); m["msg"] == msg {
			out = append(out, m)
		}
	}
	return out
}

// hasLine reports a parsed line that has every field of want.
func hasLine(ls []map[string]string, want map[string]string) bool {
	for _, l := range ls {
		ok := true
		for k, v := range want {
			if l[k] != v {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// TestRDGatewayWebSocketLog checks WS7 (design 0013 D13, D15): the debug
// lines name the transport form, the WebSocket control frames in both
// directions, and the direction of each packet; and a client's
// Sec-WebSocket-Key, Sec-WebSocket-Protocol, Origin, ConId, CorId, UsrId,
// and the values of RG12, in a successful and in a failed attempt, appear
// nowhere in the log at debug, in status, or in the statistics rows.
// Proven by mutation.
func TestRDGatewayWebSocketLog(t *testing.T) {
	rec := stats.NewRecorder(nil, nil, 1000)
	g := newGatewayEnv(t, gatewayConfig, envOptions{stats: rec}, testenv.RDPEcho)
	key := base64.StdEncoding.EncodeToString([]byte("zq-wskey-7731xyz"))
	userID := base64.StdEncoding.EncodeToString([]byte("zq-userid-7731"))
	secrets := []string{"zq-user-7731", "ZQDOM7731", "ZQWS7731", "zq-userid-7731", userID, "ZQCORR7731", "ZQPC7731",
		key, "zq-wskey-7731xyz", "zq-proto-7731", "zq-origin-7731", "ZQCONID7731", "zq-corid-7731", "zq-usrid-7731"}
	o := g.wsOpts("10.8.0.2")
	o.User, o.Domain, o.Workstation = "zq-user-7731", "ZQDOM7731", "ZQWS7731"
	o.Headers = map[string]string{"RDG-User-Id": userID, "RDG-Correlation-Id": "{ZQCORR7731}", "User-Agent": "MS-RDGateway/1.0 ZQWS7731"}
	o.WSKey = key
	o.WSFields = "Sec-WebSocket-Protocol: zq-proto-7731\r\nOrigin: https://zq-origin-7731.example\r\n"
	o.IDInQuery, o.ConnID = true, "{ZQCONID7731}"
	o.Query = "CorId=zq-corid-7731&UsrId=zq-usrid-7731"
	c, err := tsgu.Dial(o)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, _, _, err := c.Setup("ZQPC7731"); err != nil {
		t.Fatal(err)
	}
	if res, err := c.Channel(3389, 10*time.Second, "pc.cuttle.test"); err != nil || res.ErrorCode != rdgw.SOK {
		t.Fatalf("channel %+v, %v", res, err)
	}
	c.Send(rdgw.Data{Payload: x224})
	if _, _, err := c.ReadData(len(x224), 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := c.Ping([]byte("zq")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.NextPong(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	status, _ := json.Marshal([]any{g.p.Tunnels(), g.p.RDGateway()})

	// A failed attempt: an AUTHENTICATE without a challenge on an upgrade
	// with the same values, under each scheme.
	ch, _, _ := ntlm.NewChallenge(ntlm.Negotiate{Flags: 0xE20882B7}, ntlm.ChallengeOptions{NetBIOSName: "X", DNSName: "x", Now: time.Now()})
	msg, _ := ntlm.NewAuthenticate(ch, "zq-user-7731", "ZQDOM7731", "secret", "ZQWS7731", time.Now(), nil)
	tc, br := g.rawGateway(t, "10.8.0.2")
	for _, scheme := range []string{"NTLM", "Negotiate"} {
		res, _ := roundTrip(t, tc, br, "RDG_OUT_DATA /remoteDesktopGateway/?ConId=%7BZQCONID7731%7D&CorId=zq-corid-7731 HTTP/1.1\r\n"+
			"Host: rdg.cuttle.test\r\nRDG-User-Id: "+userID+"\r\n"+tsgu.UpgradeFields(key)+o.WSFields+
			"Authorization: "+scheme+" "+base64.StdEncoding.EncodeToString(msg)+"\r\n\r\n")
		if res.StatusCode != 401 {
			t.Errorf("AUTHENTICATE without a challenge under %s: %d", scheme, res.StatusCode)
		}
	}
	if err := c.CloseWS(1000); err != nil {
		t.Fatal(err)
	}
	waitClose(t, c, "client close")
	line := g.waitChannels(1)[0]
	sid := line["session"]

	// A session without the handshake fields.
	plain, err := tsgu.Dial(g.opts(""))
	if err != nil {
		t.Fatal(err)
	}
	plain.Close()

	tl := transportLines(g)
	if !hasLine(tl, map[string]string{"session": sid, "form": "websocket", "upgrade": "accepted", "detail": ""}) {
		t.Errorf("no transport line for the WebSocket session %s: %v", sid, tl)
	}
	if !hasLine(tl, map[string]string{"form": "two-connection", "upgrade": "none", "detail": ""}) {
		t.Errorf("no transport line for the plain session: %v", tl)
	}
	fl := logLines(g, "rd gateway frame")
	for _, want := range []map[string]string{
		{"opcode": "ping", "conn": "in"}, {"opcode": "pong", "conn": "out"},
		{"opcode": "close", "conn": "in", "code": "1000"}, {"opcode": "close", "conn": "out", "code": "1000"},
	} {
		want["session"] = sid
		if !hasLine(fl, want) {
			t.Errorf("no frame line %v: %v", want, fl)
		}
	}
	pl := logLines(g, "rd gateway packet")
	for _, want := range []map[string]string{{"type": "0x01", "conn": "in"}, {"type": "0x02", "conn": "out"},
		{"type": "0x08", "conn": "in"}, {"type": "0x09", "conn": "out"}} {
		want["session"] = sid
		if !hasLine(pl, want) {
			t.Errorf("no packet line %v", want)
		}
	}

	rows, _ := json.Marshal(rec.Take())
	logs := g.logs.String()
	if !strings.Contains(logs, "level=DEBUG") || !strings.Contains(logs, `msg="rd gateway auth failed"`) || !strings.Contains(string(rows), "pc.cuttle.test") {
		t.Fatalf("the test saw no debug lines, auth failures, or rows:\n%s\n%s", logs, rows)
	}
	for _, s := range secrets {
		for where, text := range map[string]string{"log": logs, "status": string(status), "statistics": string(rows)} {
			if strings.Contains(strings.ToLower(text), strings.ToLower(s)) {
				t.Errorf("%q appears in the %s", s, where)
			}
		}
	}
}

// TestRDGatewayWebSocketHandoff checks the handoff part of WS8 (design
// 0013 D3, D5, D10): a remote CONNECT decided rd-gateway and upgraded runs
// a whole session over its one tunnel, which status lists with the
// session and which logs one rd-gateway line with the channel's session;
// a channel under the remote default is refused with 0x800759DA without a
// dial.
func TestRDGatewayWebSocketHandoff(t *testing.T) {
	g := newGatewayEnv(t, handoffConfig, envOptions{remote: []string{"10.8.0.2"}}, testenv.RDPSend(100000))
	o := g.wsOpts("")
	var conns []*establishedConn
	o.Dial = g.connectDial("10.8.0.2", "rdg.cuttle.test:443", false, &conns)
	c := g.session(t, o)
	if c.OutHead != wsHead {
		t.Errorf("101 head %q", c.OutHead)
	}
	if res, err := c.Channel(3389, 10*time.Second, "10.20.0.5"); err != nil || res.ErrorCode != rdgw.EProxyAccessDenied {
		t.Errorf("channel under the remote default: %+v, %v", res, err)
	}
	checkDecision(t, g.waitChannels(1)[0], map[string]string{"rule": "remote-default", "outcome": "blocked", "status": "403",
		"hresult": "0x800759DA", "source": "remote"})
	if g.target.Conns() != 0 {
		t.Errorf("the refused channel dialed the target %d times", g.target.Conns())
	}
	if res, err := c.Channel(3389, 10*time.Second, "pc.cuttle.test"); err != nil || res.ErrorCode != rdgw.SOK {
		t.Fatalf("channel: %+v, %v", res, err)
	}
	var handed []TunnelStatus
	for _, ts := range g.p.Tunnels() {
		if ts.Action == "rd-gateway" {
			handed = append(handed, ts)
		}
	}
	if len(handed) != 1 || handed[0].Session == "" || handed[0].Source != "remote" {
		t.Errorf("status of the handed-over tunnel %+v", handed)
	}
	if n := g.gauge(stats.TunnelsActive); n != 1 {
		t.Errorf("tunnels_active %d", n)
	}
	if err := c.Send(rdgw.Data{Payload: x224}); err != nil {
		t.Fatal(err)
	}
	if got := g.target.WaitReceived(0, len(x224), 10*time.Second); !bytes.Equal(got, x224) {
		t.Errorf("target received % x", got)
	}
	if got, _, err := c.ReadData(100000, 10*time.Second); err != nil || !bytes.Equal(got, testenv.TargetPattern(100000)) {
		t.Errorf("target bytes: %d, %v", len(got), err)
	}
	c.Close()
	ch := g.waitChannels(2)[1]
	handedLines := g.waitLines(1, "connect", "rd-gateway")
	if len(conns) != 1 || len(handedLines) != 1 {
		t.Fatalf("%d connections, %d handed-over lines", len(conns), len(handedLines))
	}
	checkDecision(t, handedLines[0], map[string]string{"rule": "rdg", "session": ch["session"], "outcome": "ok", "status": "200"})
	checkDecision(t, ch, map[string]string{"rule": "pcs", "outcome": "ok", "source": "remote", "up": "19", "down": "100000"})
	onlyDials(t, g.net, "10.20.0.5:3389")
	waitFor(t, "tunnels_active 0", func() bool { return g.gauge(stats.TunnelsActive) == 0 })
}

// TestRDGatewayWebSocketChain checks the chain part of WS8 (design 0013
// D2, D3, D5, D9): through the RH3 chain the WebSocket form authenticates
// once and relays both ways, with one forward line at the edge and one
// rd-gateway line at the gateway; with idle_timeout 2s on both instances
// and a client keepalive every 500 ms, the session lives on after 5 s
// with keepalive 500ms and also with 0s.
func TestRDGatewayWebSocketChain(t *testing.T) {
	t.Run("session", func(t *testing.T) {
		edge, g := newRDChain(t, edgeRDConfig, handoffConfig, testenv.RDPSend(100000))
		o := chainOpts(edge, g)
		o.WebSocket = true
		c := g.session(t, o)
		if len(c.OutSteps) != 2 || c.OutSteps[0].Status != 401 || c.OutSteps[1].Status != 401 || c.OutHead != wsHead {
			t.Errorf("authentication %+v, head %q", c.OutSteps, c.OutHead)
		}
		if res, err := c.Channel(3389, 10*time.Second, "pc.cuttle.test"); err != nil || res.ErrorCode != rdgw.SOK {
			t.Fatalf("channel: %+v, %v", res, err)
		}
		if err := c.Send(rdgw.Data{Payload: x224}); err != nil {
			t.Fatal(err)
		}
		if got := g.target.WaitReceived(0, len(x224), 10*time.Second); !bytes.Equal(got, x224) {
			t.Errorf("target received % x", got)
		}
		if got, _, err := c.ReadData(100000, 10*time.Second); err != nil || !bytes.Equal(got, testenv.TargetPattern(100000)) {
			t.Errorf("target bytes: %d, %v", len(got), err)
		}
		c.Close()
		ch := g.waitChannels(1)[0]
		fwd := edge.waitLines(1, "forward", "upstream")
		handed := g.waitLines(1, "connect", "rd-gateway")
		if len(fwd) != 1 || len(handed) != 1 {
			t.Fatalf("%d forward lines at the edge, %d rd-gateway lines at the gateway", len(fwd), len(handed))
		}
		checkDecision(t, fwd[0], map[string]string{"forward": "rdg", "upstream": "gateway", "outcome": "ok"})
		checkDecision(t, handed[0], map[string]string{"session": ch["session"], "outcome": "ok", "source": "remote"})
		checkDecision(t, ch, map[string]string{"source": "remote", "up": "19", "down": "100000"})
		if n := g.gauge(stats.RDGatewayAuthTotal, "result", "ok"); n != 1 {
			t.Errorf("auth ok %d, want 1", n)
		}
	})
	edgeCfg := strings.Replace(edgeRDConfig, `default = "direct"`, "default = \"direct\"\nidle_timeout = \"2s\"", 1)
	gwCfg := strings.Replace(handoffConfig, `connect_timeout = "300ms"`, "connect_timeout = \"300ms\"\nidle_timeout = \"2s\"", 1)
	for _, ka := range []string{"500ms", "0s"} {
		t.Run("idle with keepalive "+ka, func(t *testing.T) {
			cfg := strings.Replace(gwCfg, `names = ["rdg.cuttle.test"]`, "names = [\"rdg.cuttle.test\"]\nkeepalive = \""+ka+"\"", 1)
			edge, g := newRDChain(t, edgeCfg, cfg, testenv.RDPSilent)
			o := chainOpts(edge, g)
			o.WebSocket = true
			c := g.session(t, o)
			if res, err := c.Channel(3389, 10*time.Second, "pc.cuttle.test"); err != nil || res.ErrorCode != rdgw.SOK {
				t.Fatalf("channel: %+v, %v", res, err)
			}
			defer c.SendKeepalives(500 * time.Millisecond)()
			time.Sleep(5 * time.Second)
			if c.OutClosed() {
				t.Fatal("the session ended within 5 s")
			}
			if err := c.Send(rdgw.Data{Payload: x224}); err != nil {
				t.Fatal(err)
			}
			if got := g.target.WaitReceived(0, len(x224), 10*time.Second); !bytes.Equal(got, x224) {
				t.Errorf("target received % x after 5 s", got)
			}
			if ka == "0s" && c.Keepalives() != 0 {
				t.Errorf("%d server keepalives with keepalive 0s", c.Keepalives())
			}
		})
	}
}
