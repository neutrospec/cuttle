package proxy

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/rdgw"
	"github.com/neutrospec/cuttle/internal/stats"
	"github.com/neutrospec/cuttle/internal/testenv"
	"github.com/neutrospec/cuttle/internal/testenv/tsgu"
)

// TestRDGatewayBlockedOut checks OI-0006 BB-R2's first half (design 0013
// D9): a client that stops reading OUT while the target sends cannot hold
// its session past proxy.idle_timeout, because server keepalives are
// written off the timer goroutine. Proven by mutation: a keepalive written
// by the timers themselves blocks them behind the stalled data packet,
// and the session never ends.
func TestRDGatewayBlockedOut(t *testing.T) {
	cfg := strings.Replace(gatewayConfig, `listen = "127.0.0.1:18443"`, "listen = \"127.0.0.1:18443\"\nkeepalive = \"500ms\"", 1)
	cfg = strings.Replace(cfg, `connect_timeout = "300ms"`, "connect_timeout = \"300ms\"\nidle_timeout = \"2s\"", 1)
	g := newGatewayEnv(t, cfg, envOptions{}, testenv.RDPSend(64<<20))
	c := g.openChannel(t, g.opts(""), 3389)
	c.PauseOut()
	defer c.ResumeOut()
	start := time.Now()
	// The target answers the first bytes with 64 MiB, far more than the
	// socket buffers of OUT hold.
	if err := c.Send(rdgw.Data{Payload: x224}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(8 * time.Second)
	for g.gauge(stats.RDGatewaySessionsActive) != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("the session with a stalled OUT is still open after %v", time.Since(start))
		}
		time.Sleep(10 * time.Millisecond)
	}
	if d := time.Since(start); d < 1500*time.Millisecond {
		t.Errorf("the session ended after %v, before the idle limit", d)
	}
	ch := g.waitChannels(1)[0]
	if ch["outcome"] != "ok" || ch["down"] == "0" || ch["down"] == "67108864" {
		t.Errorf("channel line %v", ch)
	}
}

// TestRDGatewayRequestSources checks OI-0006 BB-R2's second half (design
// 0003 D10, 0013 D4): every request on a kept-alive connection checks the
// source again, so that after a reload removes the source the next
// request gets no answer and the connection closes. Proven by mutation.
func TestRDGatewayRequestSources(t *testing.T) {
	g := newGatewayEnv(t, gatewayConfig, envOptions{}, testenv.RDPSilent)
	c, br := g.rawGateway(t, "10.8.0.2")
	head := "RDG_OUT_DATA /remoteDesktopGateway/ HTTP/1.1\r\nHost: rdg.cuttle.test\r\nRDG-Connection-Id: {A}\r\n\r\n"
	if res, _ := roundTrip(t, c, br, head); res.StatusCode != http.StatusUnauthorized || res.Close {
		t.Fatalf("first request: %d, close %v", res.StatusCode, res.Close)
	}
	if err := g.p.Reload(mustParse(t, strings.Replace(gatewayConfig, `sources = ["10.8.0.0/24"]`, `sources = ["10.9.0.0/24"]`, 1))); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Write([]byte(head)); err != nil {
		t.Fatal(err)
	}
	if res, err := http.ReadResponse(br, nil); err == nil {
		t.Errorf("request after the reload removed the source: %d", res.StatusCode)
	}
	// A local client on the same listener is unaffected.
	lc, lbr := g.rawGateway(t, "")
	if res, _ := roundTrip(t, lc, lbr, head); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("local request: %d", res.StatusCode)
	}
}

// TestRDGatewayListenerRetry checks OI-0006 BB-R6 (design 0003 D9, 0013
// D13): an RD Gateway listener that binds after retrying logs listener
// bound with the listener key once, naming the RD Gateway, and serves.
func TestRDGatewayListenerRetry(t *testing.T) {
	cfg := strings.Replace(gatewayConfig, `listen = "127.0.0.1:18443"`, `listen = "10.8.0.6:18443"`, 1)
	var attempts atomic.Int64
	var bound atomic.Pointer[string]
	bind := func(network, address string) (net.Listener, error) {
		if address != "10.8.0.6:18443" {
			return nil, errors.New("unexpected bind of " + address)
		}
		if attempts.Add(1) < 2 {
			return nil, &net.OpError{Op: "listen", Net: network, Err: syscall.EADDRNOTAVAIL}
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		a := ln.Addr().String()
		bound.Store(&a)
		return testenv.SourceListener(ln, netip.MustParseAddr("10.8.0.2")), nil
	}
	g := newGatewayEnv(t, cfg, envOptions{gatewayRetry: true, bind: bind, retryEvery: 50 * time.Millisecond}, testenv.RDPSilent)
	if st := g.p.RDGateway(); st.Listener.State != ListenerRetrying {
		t.Errorf("listener at start %+v", st.Listener)
	}
	waitForLog(t, g.logs, `msg="listener bound" address=10.8.0.6:18443`)
	var line string
	for _, l := range strings.Split(g.logs.String(), "\n") {
		if strings.Contains(l, `msg="listener bound"`) {
			line = l
		}
	}
	if n := len(regexp.MustCompile(` listener=`).FindAllString(line, -1)); n != 1 || !strings.Contains(line, " listener=rd_gateway") {
		t.Errorf("listener bound line %q", line)
	}
	if st := g.p.RDGateway(); st.Listener.State != ListenerBound {
		t.Errorf("listener after the retry %+v", st.Listener)
	}
	o := g.opts("")
	o.Dial = func() (net.Conn, error) { return net.DialTimeout("tcp", *bound.Load(), 5*time.Second) }
	g.openChannel(t, o, 3389).Close()
}

// TestRDGatewayRequestFraming checks OI-0006 BB-R1 (design 0013 D13):
// the debug request line names each request's body framing, none, length,
// or chunked, and the resent IN logs its own line with its framing.
func TestRDGatewayRequestFraming(t *testing.T) {
	g := newGatewayEnv(t, gatewayConfig, envOptions{}, testenv.RDPSilent)
	requests := func() []map[string]string {
		var out []map[string]string
		for _, l := range strings.Split(g.logs.String(), "\n") {
			if m := parseLogLine(l); m["msg"] == "rd gateway request" {
				out = append(out, m)
			}
		}
		return out
	}
	for _, in := range []string{tsgu.INChunked, tsgu.INLength, tsgu.INInline} {
		n := len(requests())
		o := g.opts("")
		o.INBody = in
		g.openChannel(t, o, 3389).Close()
		got := requests()[n:]
		want := []string{"none", "none", "none", "none", "none", "none", "chunked"}
		switch in {
		case tsgu.INLength:
			want[6] = "length"
		case tsgu.INInline:
			// The authenticated IN carries the body itself, with no resend.
			want = want[:6]
			want[5] = "chunked"
		}
		if len(got) != len(want) {
			t.Fatalf("%s: %d request lines, want %d: %v", in, len(got), len(want), got)
		}
		for i, m := range got {
			if m["body"] != want[i] {
				t.Errorf("%s: line %d body %q, want %q: %v", in, i, m["body"], want[i], m)
			}
		}
		if in != tsgu.INInline {
			if last := got[6]; last["resent"] != "true" || last["method"] != rdgw.MethodIn || last["auth"] != "" {
				t.Errorf("%s: resent IN line %v", in, last)
			}
		}
	}
	// A leg that declares a body length.
	n := len(requests())
	c, br := g.rawGateway(t, "")
	res, _ := roundTrip(t, c, br, "RDG_OUT_DATA /remoteDesktopGateway/ HTTP/1.1\r\nHost: rdg.cuttle.test\r\nContent-Length: 5\r\n\r\nhello")
	if res.StatusCode != http.StatusUnauthorized {
		t.Errorf("leg with a body: %d", res.StatusCode)
	}
	if got := requests()[n:]; len(got) != 1 || got[0]["body"] != "length" {
		t.Errorf("leg with a body: %v", got)
	}

	// A resent request with another method: its line names the method
	// read, and the session ends as a protocol error.
	o := g.opts("")
	o.ConnID = tsgu.NewGUID()
	out, err := tsgu.OpenOut(o)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	tc, tbr := g.rawGateway(t, "")
	if res, body := authedRequest(t, tc, tbr, rdgw.MethodIn, o.ConnID, "Content-Length: 0\r\n"); res.StatusCode != http.StatusOK {
		t.Fatalf("IN: %d %q", res.StatusCode, body)
	}
	n = len(requests())
	if _, err := tc.Write([]byte("RDG_OUT_DATA /remoteDesktopGateway/ HTTP/1.1\r\nHost: rdg.cuttle.test\r\nContent-Length: 0\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	waitForLog(t, g.logs, `detail="resent request is not RDG_IN_DATA"`)
	if got := requests()[n:]; len(got) != 1 || got[0]["method"] != rdgw.MethodOut || got[0]["resent"] != "true" || got[0]["body"] != "none" {
		t.Errorf("resent request with another method: %v", got)
	}
}
