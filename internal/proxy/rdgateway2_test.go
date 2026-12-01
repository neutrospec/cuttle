package proxy

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/config"
	"github.com/neutrospec/cuttle/internal/ntlm"
	"github.com/neutrospec/cuttle/internal/rdgw"
	"github.com/neutrospec/cuttle/internal/stats"
	"github.com/neutrospec/cuttle/internal/testenv"
	"github.com/neutrospec/cuttle/internal/testenv/tsgu"
)

// openChannel opens a session for peer with a channel to pc.cuttle.test
// on port.
func (g *gwEnv) openChannel(t *testing.T, o tsgu.Options, port uint16) *tsgu.Client {
	t.Helper()
	c := g.session(t, o)
	if res, err := c.Channel(port, 10*time.Second, "pc.cuttle.test"); err != nil || res.ErrorCode != rdgw.SOK {
		t.Fatalf("channel: %+v, %v", res, err)
	}
	return c
}

// stillNoKeepalive checks for a while that no keepalive arrived since
// count.
func stillNoKeepalive(t *testing.T, c *tsgu.Client, count int64, what string) {
	t.Helper()
	time.Sleep(60 * time.Millisecond)
	if n := c.Keepalives(); n != count {
		t.Errorf("%s: %d keepalives, want %d", what, n, count)
	}
}

// TestRDGatewayKeepalive checks RG11 (design 0013 D9). With keepalive
// "1s" and the injected clock: no keepalive before the channel opened, one
// per second of silence after it, none while target data flows, and none
// with "0s". With idle_timeout "2s" on the real clock: a session whose
// client is silent ends although server keepalives flow, and one whose
// client sends keepalives, or answers the server's, stays.
func TestRDGatewayKeepalive(t *testing.T) {
	t.Run("keepalives", func(t *testing.T) {
		clock := newFakeClock()
		cfg := strings.Replace(gatewayConfig, `listen = "127.0.0.1:18443"`, "listen = \"127.0.0.1:18443\"\nkeepalive = \"1s\"", 1)
		g := newGatewayEnv(t, cfg, envOptions{gatewayClock: clock.Now}, testenv.RDPSilent)
		c := g.session(t, g.opts(""))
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

		// Target data resets the interval: none while it flows.
		g.target.SetMode(testenv.RDPEcho)
		e := g.openChannel(t, g.opts(""), 3389)
		for range 4 {
			clock.Advance(600 * time.Millisecond)
			e.Send(rdgw.Data{Payload: []byte("ping")})
			if _, _, err := e.ReadData(4, 10*time.Second); err != nil {
				t.Fatal(err)
			}
		}
		if n := e.Keepalives(); n != 0 {
			t.Errorf("%d keepalives while target data flowed", n)
		}

		// keepalive "0s": none.
		if err := g.p.Reload(mustParse(t, strings.Replace(cfg, `keepalive = "1s"`, `keepalive = "0s"`, 1))); err != nil {
			t.Fatal(err)
		}
		z := g.openChannel(t, g.opts(""), 3389)
		for range 3 {
			clock.Advance(time.Second)
		}
		stillNoKeepalive(t, z, 0, "keepalive 0s")
	})

	t.Run("idle", func(t *testing.T) {
		cfg := strings.Replace(gatewayConfig, `listen = "127.0.0.1:18443"`, "listen = \"127.0.0.1:18443\"\nkeepalive = \"1s\"", 1)
		cfg = strings.Replace(cfg, `connect_timeout = "300ms"`, "connect_timeout = \"300ms\"\nidle_timeout = \"2s\"", 1)
		g := newGatewayEnv(t, cfg, envOptions{}, testenv.RDPSilent)
		quiet := g.openChannel(t, g.opts(""), 3389)
		opened := time.Now()
		sender := g.openChannel(t, g.opts(""), 3389)
		stop := sender.SendKeepalives(500 * time.Millisecond)
		defer stop()
		ao := g.opts("")
		ao.AnswerKeepalives = true
		answerer := g.openChannel(t, ao, 3389)
		waitFor(t, "the quiet session's end", quiet.OutClosed)
		if d := time.Since(opened); d < 1500*time.Millisecond || d > 4*time.Second {
			t.Errorf("quiet session ended after %v, want about 2 s", d)
		}
		if quiet.Keepalives() == 0 {
			t.Error("no server keepalive before the idle end")
		}
		time.Sleep(2500 * time.Millisecond)
		if sender.OutClosed() || answerer.OutClosed() {
			t.Errorf("active sessions ended: sender %v, answerer %v", sender.OutClosed(), answerer.OutClosed())
		}
		if answerer.Keepalives() == 0 {
			t.Error("the answering client got no keepalive")
		}
	})
}

// TestRDGatewayPrivacy checks RG12 (design 0013 D15): the user, domain,
// workstation, RDG-User-Id, RDG-Correlation-Id, and client machine name
// that a client sends, in a successful and in a failed attempt, appear
// nowhere in the log at debug, in the status the proxy reports, or in the
// statistics rows. Proven by mutation.
func TestRDGatewayPrivacy(t *testing.T) {
	rec := stats.NewRecorder(nil, nil, 1000)
	g := newGatewayEnv(t, gatewayConfig, envOptions{stats: rec}, testenv.RDPEcho)
	userID := base64.StdEncoding.EncodeToString([]byte("zq-userid-7731"))
	secrets := []string{"zq-user-7731", "ZQDOM7731", "ZQWS7731", "zq-userid-7731", userID, "ZQCORR7731", "ZQPC7731"}
	o := g.opts("10.8.0.2")
	o.User, o.Domain, o.Workstation = "zq-user-7731", "ZQDOM7731", "ZQWS7731"
	o.Headers = map[string]string{"RDG-User-Id": userID, "RDG-Correlation-Id": "{ZQCORR7731}", "User-Agent": "MS-RDGateway/1.0 ZQWS7731"}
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
	// What status can report while the session is open.
	status, _ := json.Marshal([]any{g.p.Tunnels(), g.p.RDGateway()})

	// A failed attempt: an AUTHENTICATE with the same names on a
	// connection that holds no CHALLENGE, under each scheme.
	ch, _, _ := ntlm.NewChallenge(ntlm.Negotiate{Flags: 0xE20882B7}, ntlm.ChallengeOptions{NetBIOSName: "X", DNSName: "x", Now: time.Now()})
	msg, _ := ntlm.NewAuthenticate(ch, "zq-user-7731", "ZQDOM7731", "secret", "ZQWS7731", time.Now(), nil)
	tc, br := g.rawGateway(t, "10.8.0.2")
	for _, scheme := range []string{"NTLM", "Negotiate"} {
		res, _ := roundTrip(t, tc, br, "RDG_OUT_DATA /remoteDesktopGateway/ HTTP/1.1\r\nHost: rdg.cuttle.test\r\nRDG-Connection-Id: {ZQCORR7731}\r\n"+
			"RDG-User-Id: "+userID+"\r\nRDG-Correlation-Id: {ZQCORR7731}\r\nAuthorization: "+scheme+" "+base64.StdEncoding.EncodeToString(msg)+"\r\n\r\n")
		if res.StatusCode != 401 {
			t.Errorf("AUTHENTICATE without a challenge under %s: %d", scheme, res.StatusCode)
		}
	}
	if n := g.gauge(stats.RDGatewayAuthTotal, "result", "failed"); n != 2 {
		t.Errorf("failed authentications %d", n)
	}
	c.Close()
	g.waitChannels(1)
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

// TestRDGatewayReload checks RG14 (design 0013 D12, Failure behavior): a
// reload that changes ports applies to the next channel while an open
// channel continues; one that removes [rd_gateway] turns the gateway off,
// makes the listener refuse new connections, and lists rd_gateway.listen
// in restart_required; shutdown ends an open session with outcome
// shutdown on its channel line within the drain.
func TestRDGatewayReload(t *testing.T) {
	g := newGatewayEnv(t, gatewayConfig, envOptions{}, testenv.RDPEcho)
	start := g.p.Config()
	open := g.openChannel(t, g.opts("10.8.0.2"), 3389)
	changed := strings.Replace(gatewayConfig, `listen = "127.0.0.1:18443"`, "listen = \"127.0.0.1:18443\"\nports = [3390]", 1)
	if err := g.p.Reload(mustParse(t, changed)); err != nil {
		t.Fatal(err)
	}
	open.Send(rdgw.Data{Payload: []byte("still")})
	if got, _, err := open.ReadData(5, 10*time.Second); err != nil || string(got) != "still" {
		t.Errorf("open channel after the reload: %q, %v", got, err)
	}
	next := g.session(t, g.opts("10.8.0.2"))
	if res, _ := next.Channel(3389, 10*time.Second, "pc.cuttle.test"); res.ErrorCode != rdgw.EProxyAccessDenied {
		t.Errorf("3389 after the reload: %+v", res)
	}
	if res, _ := next.Channel(3390, 10*time.Second, "pc.cuttle.test"); res.ErrorCode != rdgw.SOK {
		t.Errorf("3390 after the reload: %+v", res)
	}
	next.Close()

	// Removing the table.
	off := strings.Replace(changed, "[rd_gateway]\nnames = [\"rdg.cuttle.test\"]\nlisten = \"127.0.0.1:18443\"\nports = [3390]\n", "", 1)
	offCfg := mustParse(t, off)
	if offCfg.RDGateway != nil {
		t.Fatal("the table was not removed")
	}
	if err := g.p.Reload(offCfg); err != nil {
		t.Fatal(err)
	}
	if rr := config.RestartRequired(start, offCfg); !slices.Contains(rr, "rd_gateway.listen") {
		t.Errorf("restart_required %v", rr)
	}
	if st := g.p.RDGateway(); st.State != rdgw.StateOff || st.Listener.State != ListenerBound {
		t.Errorf("status after removal %+v", st)
	}
	raw, err := g.dialGateway("")
	if err != nil {
		t.Fatal(err)
	}
	tc := tls.Client(raw, &tls.Config{ServerName: "rdg.cuttle.test", RootCAs: g.roots})
	tc.SetDeadline(time.Now().Add(5 * time.Second))
	if err := tc.Handshake(); err == nil {
		t.Error("TLS handshake on the listener of a removed RD Gateway")
	}
	raw.Close()
	if !strings.Contains(g.logs.String(), "rd gateway removed; restart to close its listener") {
		t.Error("no warning for the refused connection")
	}
	// The open session keeps its channel until shutdown, which ends it
	// with outcome shutdown.
	open.Send(rdgw.Data{Payload: []byte("again")})
	if got, _, err := open.ReadData(5, 10*time.Second); err != nil || string(got) != "again" {
		t.Errorf("open channel after the removal: %q, %v", got, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	began := time.Now()
	g.p.Shutdown(ctx)
	if d := time.Since(began); d > 3*time.Second {
		t.Errorf("shutdown took %v", d)
	}
	lines := channelLines(g.logs.decisions())
	var first map[string]string
	for _, l := range lines {
		if l["session"] != "" && l["outcome"] == "shutdown" {
			first = l
		}
	}
	if first == nil {
		t.Fatalf("no channel line with outcome shutdown: %v", lines)
	}
	checkDecision(t, first, map[string]string{"target": "pc.cuttle.test:3389", "status": "200", "up": "10", "down": "10"})
	if g.gauge(stats.RDGatewaySessionsActive) != 0 {
		t.Error("sessions active after shutdown")
	}
}

// dialRaw connects to the gateway listener as peer and waits until the
// listener accepted the connection.
func (g *gwEnv) dialRaw(t *testing.T, peer string) net.Conn {
	t.Helper()
	before := g.gw.peers.accepted.Load()
	c, err := g.dialGateway(peer)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	waitFor(t, "accept", func() bool { return g.gw.peers.accepted.Load() > before })
	return c
}

// tlsClosed checks that a TLS handshake on c fails because the gateway
// closed it.
func tlsClosed(t *testing.T, c net.Conn, what string) {
	t.Helper()
	tc := tls.Client(c, &tls.Config{ServerName: "rdg.cuttle.test", InsecureSkipVerify: true})
	tc.SetDeadline(time.Now().Add(5 * time.Second))
	err := tc.Handshake()
	var ne net.Error
	if err == nil || (errors.As(err, &ne) && ne.Timeout()) {
		t.Errorf("%s: handshake %v, want the connection closed", what, err)
	}
}

// TestRDGatewayListenerSources checks RG15 (design 0013 D4, D15): on an
// RD Gateway listener that reports remote peers, a peer outside
// proxy.remote.sources is closed on accept before a TLS byte is read or
// written, counted with reason source, and warned about within the
// budget; an admitted peer gets the TLS handshake; connections over
// max_connections_per_source and max_connections are closed with reason
// limit. The source check is proven by mutation.
func TestRDGatewayListenerSources(t *testing.T) {
	cfg := strings.Replace(gatewayConfig, `connect_timeout = "300ms"`, "connect_timeout = \"300ms\"\nmax_connections = 16", 1)
	cfg = strings.Replace(cfg, "allow_direct = true", "allow_direct = true\nmax_connections_per_source = 2", 1)
	g := newGatewayEnv(t, cfg, envOptions{}, testenv.RDPSilent)
	io0 := g.gw.io
	reads, writes := io0.reads.Load(), io0.writes.Load()
	c := g.dialRaw(t, "192.0.2.99")
	tlsClosed(t, c, "outside the sources")
	if r, w := io0.reads.Load()-reads, io0.writes.Load()-writes; r != 0 || w != 0 {
		t.Errorf("the gateway read %d and wrote %d times on a refused source", r, w)
	}
	if n := g.gauge(stats.ConnectionsRejectedTotal, "reason", "source"); n != 1 {
		t.Errorf("rejected source %d", n)
	}
	waitFor(t, "rejected source warning", func() bool {
		return strings.Contains(g.logs.String(), `msg="rejected source" source=192.0.2.99`)
	})

	// Admitted: the TLS handshake completes, and the connections count
	// toward the caps.
	var open []*tls.Conn
	handshake := func(peer string) {
		t.Helper()
		tc := tls.Client(g.dialRaw(t, peer), &tls.Config{ServerName: "rdg.cuttle.test", RootCAs: g.roots})
		tc.SetDeadline(time.Now().Add(5 * time.Second))
		if err := tc.Handshake(); err != nil {
			t.Fatalf("admitted %s: %v", peer, err)
		}
		open = append(open, tc)
	}
	handshake("10.8.0.2")
	handshake("10.8.0.2")
	tlsClosed(t, g.dialRaw(t, "10.8.0.2"), "over max_connections_per_source")
	handshake("10.8.0.3")
	for len(open) < 16 {
		handshake("")
	}
	tlsClosed(t, g.dialRaw(t, ""), "over max_connections")
	if n := g.gauge(stats.ConnectionsRejectedTotal, "reason", "limit"); n != 2 {
		t.Errorf("rejected limit %d", n)
	}
	for _, tc := range open {
		tc.Close()
	}
	// A closed connection frees its slot.
	waitFor(t, "slots freed", func() bool { return g.gauge(stats.ConnectionsActive) == 0 })
	handshake("10.8.0.2")
}
