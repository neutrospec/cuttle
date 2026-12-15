package proxy

import (
	"bytes"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/rdgw"
	"github.com/neutrospec/cuttle/internal/stats"
	"github.com/neutrospec/cuttle/internal/testenv"
	"github.com/neutrospec/cuttle/internal/testenv/tsgu"
)

// edgeRDConfig is the edge instance of design 0013's configuration
// examples: a loopback forward to the gateway name, which the rule
// restricted sends to the gateway instance at 10.8.0.6:3128 with
// disclosure via.
const edgeRDConfig = `
name = "cuttle-edge"

[proxy]
default = "direct"

[admin]
listen = ""

[[upstream]]
name = "gateway"
address = "10.8.0.6:3128"
disclosure = "via"
connect_timeout = "300ms"

[[forward]]
name = "rdg"
listen = "127.0.0.1:18443"
target = "rdg.cuttle.test:443"

[[rule]]
name = "restricted"
domains = ["cuttle.test"]
action = "upstream:gateway"
`

// newRDChain starts the edge instance of edgeCfg and the gateway instance
// of gwCfg, which serves the edge as remote client 10.8.0.2 and reaches
// the mock RDP target as pc.cuttle.test at 10.20.0.5:3389 (design 0013
// Acceptance criteria).
func newRDChain(t *testing.T, edgeCfg, gwCfg string, mode testenv.RDPMode) (*env, *gwEnv) {
	t.Helper()
	return newRDChainWith(t, edgeCfg, gwCfg, mode, envOptions{}, envOptions{})
}

// newRDChainWith is newRDChain with the options of each instance, such
// as their statistics recorders; the gateway's remote client is always
// 10.8.0.2.
func newRDChainWith(t *testing.T, edgeCfg, gwCfg string, mode testenv.RDPMode, edgeOpt, gwOpt envOptions) (*env, *gwEnv) {
	t.Helper()
	edge := newEnvWith(t, edgeCfg, edgeOpt)
	gwOpt.remote = []string{"10.8.0.2"}
	ge := edge.peer(gwCfg, gwOpt)
	g := &gwEnv{env: ge, target: testenv.NewRDPTarget(t, mode)}
	ge.net.Map("pc.cuttle.test", "10.20.0.5")
	ge.net.Route("10.20.0.5:3389", netip.MustParseAddrPort(g.target.Addr))
	g.roots = gatewayRoots(t, ge.certDir)
	edge.net.Route("10.8.0.6:3128", ge.listenerAddr("10.8.0.2"))
	return edge, g
}

// chainOpts are client options for a client of the edge's forward rdg.
func chainOpts(edge *env, g *gwEnv) tsgu.Options {
	o := g.opts("")
	o.Dial = func() (net.Conn, error) { return edge.dialForward("rdg", ""), nil }
	return o
}

// checkNTLMSteps checks that a connection's authentication took the two
// 401 answers of design 0013 D6 before its 200.
func checkNTLMSteps(t *testing.T, which string, steps []tsgu.AuthStep, head string) {
	t.Helper()
	if len(steps) != 2 || steps[0].Status != 401 || steps[1].Status != 401 || len(steps[1].WWWAuthenticate) != 1 ||
		!strings.HasPrefix(steps[1].WWWAuthenticate[0], "Negotiate ") || !strings.HasPrefix(head, "HTTP/1.1 200 OK\r\n") {
		t.Errorf("%s authentication: %+v, head %q", which, steps, head)
	}
}

// TestRDGatewayChain checks RH3 of design 0013: client -> edge forward on
// loopback -> edge upstream gateway (via) -> gateway instance, which sees
// 10.8.0.2 -> rd-gateway rule -> RD Gateway -> channel decided for a
// remote client under a rule with allow_remote_private -> mock target.
// NTLM completes on each forwarded connection, the X.224 bytes arrive,
// and target bytes return; the edge logs two forward lines with the
// client's loopback address, and the gateway two rd-gateway lines and one
// channel line with the same session and the edge's address. The
// statistics (design 0005 S12, 0013 D13): the edge's row of the forward's
// connections carries the forward's name, and the gateway's rows, the
// tunnels of route rd-gateway and the channel, carry none.
func TestRDGatewayChain(t *testing.T) {
	clock := newFakeClock()
	edgeSt, _ := openStats(t, clock.Now, nil)
	gwSt, _ := openStats(t, clock.Now, nil)
	edge, g := newRDChainWith(t, edgeRDConfig, handoffConfig, testenv.RDPSend(100000),
		envOptions{stats: edgeSt.Recorder()}, envOptions{stats: gwSt.Recorder()})
	c := g.session(t, chainOpts(edge, g))
	checkNTLMSteps(t, "OUT", c.OutSteps, c.OutHead)
	checkNTLMSteps(t, "IN", c.InSteps, c.InHead)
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

	edgeLines := edge.waitLines(2, "forward", "upstream")
	for _, d := range edgeLines {
		checkDecision(t, d, map[string]string{"forward": "rdg", "source": "local", "target": "rdg.cuttle.test:443", "rule": "restricted",
			"upstream": "gateway", "outcome": "ok", "status": "200"})
		if !strings.HasPrefix(d["client"], "127.0.0.1:") || d["up"] == "0" || d["down"] == "0" {
			t.Errorf("edge forward line %v", d)
		}
	}
	ch := g.waitChannels(1)[0]
	gwLines := g.waitLines(2, "connect", "rd-gateway")
	checkHandoffLines(t, gwLines, ch, "10.8.0.2:")
	checkDecision(t, ch, map[string]string{"source": "remote", "up": "19", "down": "100000"})

	bucket := stats.Bucket(clock.Now())
	up, down := lineBytes(edgeLines)
	want := []rowCounts{{bucket, stats.RowKey{Host: "rdg.cuttle.test", Action: "upstream", Upstream: "gateway", Rule: "restricted",
		Source: "local", Forward: "rdg"}, 2, 0, 0, up, down}}
	if got := countsOf(flushRows(t, edgeSt)); !slices.Equal(got, want) {
		t.Errorf("edge rows:\n got %+v\nwant %+v", got, want)
	}
	up, down = lineBytes(gwLines)
	want = []rowCounts{
		{bucket, stats.RowKey{Host: "pc.cuttle.test", Action: "direct", Rule: "pcs", Source: "remote"}, 1, 0, 0, 19, 100000},
		{bucket, stats.RowKey{Host: "rdg.cuttle.test", Action: "rd-gateway", Rule: "rdg", Source: "remote"}, 2, 0, 0, up, down},
	}
	if got := countsOf(flushRows(t, gwSt)); !slices.Equal(got, want) {
		t.Errorf("gateway rows:\n got %+v\nwant %+v", got, want)
	}
	// The edge dialed only the gateway, and the gateway only the target.
	onlyDials(t, edge.net, "10.8.0.6:3128")
	onlyDials(t, g.net, "10.20.0.5:3389")
}

// TestRDGatewayChainIdle checks RH4 of design 0013 (D9): the RH3 chain
// with idle_timeout "2s" on both instances, keepalive "500ms", a silent
// target, and a client that sends a keepalive every 500 ms on IN keeps
// its session after 5 s, and both forwarded connections still carry
// data; with keepalive "0s" the edge closes the OUT connection after
// about 2 s and the session ends.
func TestRDGatewayChainIdle(t *testing.T) {
	edgeCfg := strings.Replace(edgeRDConfig, `default = "direct"`, "default = \"direct\"\nidle_timeout = \"2s\"", 1)
	gwCfg := strings.Replace(handoffConfig, `connect_timeout = "300ms"`, "connect_timeout = \"300ms\"\nidle_timeout = \"2s\"", 1)
	t.Run("keepalives", func(t *testing.T) {
		cfg := strings.Replace(gwCfg, `names = ["rdg.cuttle.test"]`, "names = [\"rdg.cuttle.test\"]\nkeepalive = \"500ms\"", 1)
		edge, g := newRDChain(t, edgeCfg, cfg, testenv.RDPSilent)
		c := g.session(t, chainOpts(edge, g))
		if res, err := c.Channel(3389, 10*time.Second, "pc.cuttle.test"); err != nil || res.ErrorCode != rdgw.SOK {
			t.Fatalf("channel: %+v, %v", res, err)
		}
		stop := c.SendKeepalives(500 * time.Millisecond)
		defer stop()
		time.Sleep(5 * time.Second)
		if c.OutClosed() {
			t.Fatal("the session ended within 5 s")
		}
		// OUT still carries the server's keepalives, and IN the client's
		// data.
		before := c.Keepalives()
		waitFor(t, "a server keepalive after 5 s", func() bool { return c.Keepalives() > before })
		if err := c.Send(rdgw.Data{Payload: x224}); err != nil {
			t.Fatal(err)
		}
		if got := g.target.WaitReceived(0, len(x224), 10*time.Second); !bytes.Equal(got, x224) {
			t.Errorf("target received % x after 5 s", got)
		}
		if n := g.gauge(stats.RDGatewaySessionsActive); n != 1 {
			t.Errorf("sessions active %d", n)
		}
	})
	t.Run("no keepalives", func(t *testing.T) {
		cfg := strings.Replace(gwCfg, `names = ["rdg.cuttle.test"]`, "names = [\"rdg.cuttle.test\"]\nkeepalive = \"0s\"", 1)
		edge, g := newRDChain(t, edgeCfg, cfg, testenv.RDPSilent)
		c := g.session(t, chainOpts(edge, g))
		if res, err := c.Channel(3389, 10*time.Second, "pc.cuttle.test"); err != nil || res.ErrorCode != rdgw.SOK {
			t.Fatalf("channel: %+v, %v", res, err)
		}
		opened := time.Now()
		stop := c.SendKeepalives(500 * time.Millisecond)
		defer stop()
		waitFor(t, "the end of OUT", c.OutClosed)
		if d := time.Since(opened); d < 1500*time.Millisecond || d > 4*time.Second {
			t.Errorf("OUT closed after %v, want about 2 s", d)
		}
		checkDecision(t, g.waitChannels(1)[0], map[string]string{"outcome": "ok"})
		waitFor(t, "sessions 0", func() bool { return g.gauge(stats.RDGatewaySessionsActive) == 0 })
		if n := c.Keepalives(); n != 0 {
			t.Errorf("%d server keepalives with keepalive 0s", n)
		}
	})
}

// TestRDGatewayChainRefusal checks RH5 of design 0013: through the chain,
// a refused channel reaches the client as 0x800759DA; with the gateway
// upstream blackholed, the forward closes the client connection without a
// byte and the edge logs outcome=timeout.
func TestRDGatewayChainRefusal(t *testing.T) {
	edge, g := newRDChain(t, edgeRDConfig, handoffConfig, testenv.RDPSilent)
	g.net.Map("x.blocked.cuttle.test", "203.0.113.99")
	c := g.session(t, chainOpts(edge, g))
	if res, err := c.Channel(3389, 10*time.Second, "x.blocked.cuttle.test"); err != nil || res.ErrorCode != rdgw.EProxyAccessDenied {
		t.Errorf("blocked channel: %+v, %v", res, err)
	}
	checkDecision(t, g.waitChannels(1)[0], map[string]string{"rule": "blocked", "action": "block", "outcome": "blocked",
		"status": "403", "hresult": "0x800759DA", "source": "remote"})
	// The remote default refuses a target that no rule names.
	if res, err := c.Channel(3389, 10*time.Second, "10.20.0.5"); err != nil || res.ErrorCode != rdgw.EProxyAccessDenied {
		t.Errorf("remote-default channel: %+v, %v", res, err)
	}
	checkDecision(t, g.waitChannels(2)[1], map[string]string{"rule": "remote-default", "outcome": "blocked", "hresult": "0x800759DA"})
	c.Close()
	if g.target.Conns() != 0 {
		t.Errorf("the target was dialed %d times", g.target.Conns())
	}

	edge.net.Blackhole("10.8.0.6")
	closedNoByte(t, edge.dialForward("rdg", ""))
	var timedOut []map[string]string
	waitFor(t, "the edge's timeout line", func() bool {
		timedOut = nil
		for _, d := range edge.logs.decisions() {
			if d["outcome"] == "timeout" {
				timedOut = append(timedOut, d)
			}
		}
		return len(timedOut) > 0
	})
	if len(timedOut) != 1 {
		t.Fatalf("timeout lines %v", timedOut)
	}
	checkDecision(t, timedOut[0], map[string]string{"kind": "forward", "forward": "rdg", "upstream": "gateway", "client": timedOut[0]["client"]})
	if !strings.HasPrefix(timedOut[0]["client"], "127.0.0.1:") {
		t.Errorf("timeout line %v", timedOut[0])
	}
}

// lineBytes sums the up and down fields of decision lines.
func lineBytes(ds []map[string]string) (up, down int64) {
	for _, d := range ds {
		var u, dn int64
		fmt.Sscan(d["up"], &u)
		fmt.Sscan(d["down"], &dn)
		up, down = up+u, down+dn
	}
	return up, down
}
