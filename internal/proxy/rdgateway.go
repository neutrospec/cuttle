package proxy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/neutrospec/cuttle/internal/authority"
	"github.com/neutrospec/cuttle/internal/netx"
	"github.com/neutrospec/cuttle/internal/policy"
	"github.com/neutrospec/cuttle/internal/rdgw"
	"github.com/neutrospec/cuttle/internal/stats"
)

// This file connects the RD Gateway of design 0013 to the proxy: its
// listener, whose connections pass the proxy's admission; the handoff of
// CONNECT tunnels and forward connections that a rule decided rd-gateway;
// and the opener that decides and dials each channel with the exchange,
// decision line, accounting, and shutdown tracking that tunnels use (D3,
// D4, D10, D11, D17).

// GatewayDeps are the RD Gateway's dependencies (design 0013 D4, D7).
type GatewayDeps struct {
	// CertDir is the certificate store's directory, $XDG_DATA_HOME/
	// cuttle/rd-gateway; without one the RD Gateway is unavailable.
	CertDir string
	// Listen is rd_gateway.listen at startup, the zero value without a
	// listener. Listener is the bound listener, or nil to retry with
	// Deps.Bind every RetryInterval, with Err the bind error (design 0003
	// D9).
	Listen   netip.AddrPort
	Listener net.Listener
	Err      error
	// Clock, Rand, and Tick replace the gateway's clock, randomness, and
	// timer resolution in tests; nil and 0 mean the defaults.
	Clock func() time.Time
	Rand  io.Reader
	Tick  time.Duration
}

// gatewayListener is the RD Gateway's own listener, whose state lmu
// guards.
type gatewayListener struct {
	listen netip.AddrPort
	st     *listenerState
}

func newGatewayListener(d GatewayDeps, now time.Time) *gatewayListener {
	if !d.Listen.IsValid() {
		return nil
	}
	st := &listenerState{addr: d.Listen.String(), state: ListenerBound, since: now, ln: d.Listener}
	if d.Listener == nil {
		st.state = ListenerRetrying
		if d.Err != nil {
			st.err = d.Err.Error()
		}
	}
	return &gatewayListener{listen: d.Listen, st: st}
}

// serveGatewayLocked serves the RD Gateway's listener through the proxy's
// admission: each connection is classified and limited on accept, before
// TLS starts (design 0013 D4). The caller holds lmu.
func (p *Proxy) serveGatewayLocked(l net.Listener) {
	p.serving.Add(1)
	go func() {
		defer p.serving.Done()
		err := p.gw.Serve(&admitListener{Listener: l, p: p})
		select {
		case <-p.done:
			return
		default:
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
			p.log.Warn("rd gateway listener stopped", "address", l.Addr().String(), "error", err.Error())
		}
	}()
}

// admitListener applies the proxy's admission to each connection of the
// RD Gateway's listener: the source check, the caps, and the warning
// budget, before a byte is read or written (design 0003 D10, D12, 0013
// D4).
type admitListener struct {
	net.Listener
	p *Proxy
}

func (l *admitListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if tc := l.p.admit(c, l.p.snap.Load().cfg); tc != nil {
			return &gatewayConn{trackedConn: tc}, nil
		}
	}
}

// gatewayConn is an admitted connection that tells the RD Gateway its
// source class and client address.
type gatewayConn struct{ *trackedConn }

func (c *gatewayConn) Meta() rdgw.ConnMeta {
	return rdgw.ConnMeta{Source: c.source, Client: remoteAddr(c.trackedConn.Conn)}
}

// RDGatewayStatus is the RD Gateway with its listener for status displays
// (design 0013 D13). The listener's address is empty and its state
// ListenerNone without one.
type RDGatewayStatus struct {
	rdgw.Status
	Listener ListenerStatus
}

// ListenerNone is the state of an RD Gateway without a listener.
const ListenerNone = "none"

// RDGateway returns the RD Gateway's state and its listener's.
func (p *Proxy) RDGateway() RDGatewayStatus {
	st := RDGatewayStatus{Status: p.gw.Status(), Listener: ListenerStatus{State: ListenerNone}}
	p.lmu.Lock()
	defer p.lmu.Unlock()
	if g := p.gwl; g != nil {
		st.Listener = ListenerStatus{Address: g.st.addr, State: g.st.state, Error: g.st.err, Since: g.st.since}
	}
	return st
}

// connectRDGateway hands a CONNECT tunnel decided rd-gateway to this
// instance's RD Gateway (design 0013 D3): after the loop check, the exact
// 200, then the client connection with any bytes it pipelined, on which
// the RD Gateway runs the TLS handshake. Nothing is dialed. While the RD
// Gateway is unavailable the CONNECT gets 503 destination_unavailable
// with outcome unavailable (design 0013 D7).
func (p *Proxy) connectRDGateway(w http.ResponseWriter, r *http.Request, ex *exchange) {
	if !p.gw.Available() {
		p.replyGatewayUnavailable(w, ex)
		return
	}
	// ServeHTTP has refused a request without a classified connection.
	tc := r.Context().Value(connKey{}).(*trackedConn)
	client, brw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		p.reply(w, ex, http.StatusInternalServerError, "proxy_internal_error", "hijack failed", "internal error", OutcomeInternal)
		return
	}
	var pipelined []byte
	if n := brw.Reader.Buffered(); n > 0 {
		b, _ := brw.Reader.Peek(n)
		pipelined = bytes.Clone(b)
	}
	if _, err := io.WriteString(client, connectEstablished); err != nil {
		client.Close()
		ex.outcome = OutcomeClientClosed
		p.finish(ex)
		return
	}
	ex.status = http.StatusOK
	p.handoff(ex, client, pipelined, rdgw.ConnMeta{Source: tc.source, Client: remoteAddr(tc.Conn)}, stats.TunnelsActive, nil)
}

// replyGatewayUnavailable answers a decision of rd-gateway while the RD
// Gateway takes no connection: 503 destination_unavailable, outcome
// unavailable (design 0013 D7, Failure behavior). A forward's connection
// gets nothing; its status stays on the decision line.
func (p *Proxy) replyGatewayUnavailable(w http.ResponseWriter, ex *exchange) {
	p.reply(w, ex, http.StatusServiceUnavailable, netx.ErrUnavailable, "RD Gateway unavailable",
		"RD Gateway unavailable ("+ex.target+")", OutcomeUnavailable)
}

// handoff passes client, a CONNECT tunnel after its 200 or a forward's
// connection, to the RD Gateway with the bytes already read from it, and
// tracks it for status and shutdown like a tunnel. The decision line is
// written when the RD Gateway closes the connection, with the bytes of
// the TLS stream, route rd-gateway, and the session that the connection
// joined (design 0013 D3, D13). active is the gauge that counts the
// connection meanwhile, or "" for none; after, when set, runs once the
// line is written.
func (p *Proxy) handoff(ex *exchange, client net.Conn, buffered []byte, meta rdgw.ConnMeta, active string, after func()) {
	h := &handoffTunnel{client: client, ex: ex}
	if !p.track(h) {
		client.Close()
		ex.outcome = OutcomeShutdown
		p.finish(ex)
		if after != nil {
			after()
		}
		return
	}
	if active != "" {
		p.live.Add(1, active)
	}
	p.rec.Open(ex)
	// Shutdown waits for the line, as for a handler's.
	p.handlers.enter()
	// The bytes already read are part of the TLS stream.
	p.addBytes(ex, "up", len(buffered))
	p.gw.Handoff(&handoffConn{Conn: client, h: h, p: p}, buffered, meta, func(session string) {
		if active != "" {
			p.live.Add(-1, active)
		}
		p.untrack(h)
		ex.session = session
		ex.outcome = OutcomeOK
		if h.wasShutdown.Load() {
			ex.outcome = OutcomeShutdown
		}
		p.finish(ex)
		if after != nil {
			after()
		}
		p.handlers.leave()
	})
}

// handoffTunnel is a connection handed to the RD Gateway, tracked for
// status and shutdown (design 0013 D3, Failure behavior).
type handoffTunnel struct {
	client      net.Conn
	ex          *exchange
	session     atomic.Pointer[string]
	wasShutdown atomic.Bool
}

// status lists the connection with its kind, connect or forward, route
// rd-gateway, and the session it joined, once it joined one.
func (h *handoffTunnel) status() TunnelStatus {
	st := trackedStatus(h.ex, h.ex.kind.String())
	if s := h.session.Load(); s != nil {
		st.Session = *s
	}
	return st
}

// shutdown closes the connection, which ends its gateway session; the
// RD Gateway then closes it in turn, which writes its line with outcome
// shutdown.
func (h *handoffTunnel) shutdown() {
	h.wasShutdown.Store(true)
	h.client.Close()
}

func (h *handoffTunnel) markShutdown() { h.wasShutdown.Store(true) }

// handoffConn is the handed-over connection as the RD Gateway sees it: it
// counts the bytes of the TLS stream, read up and written down, as each
// read or write completes (design 0002 D7), and learns the session the
// connection joins (rdgw.SessionJoiner).
type handoffConn struct {
	net.Conn
	h *handoffTunnel
	p *Proxy
}

func (c *handoffConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.p.addBytes(c.h.ex, "up", n)
	return n, err
}

func (c *handoffConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	c.p.addBytes(c.h.ex, "down", n)
	return n, err
}

// JoinSession records the session that the connection joined.
func (c *handoffConn) JoinSession(id string) { c.h.session.Store(&id) }

// channelOpener decides and dials channels for the RD Gateway (design
// 0013 D10, D11, D17).
type channelOpener struct{ p *Proxy }

// Open decides the target of a channel as a CONNECT to it from a client
// of the session's class, with kind channel, and opens the stream: a
// direct dial, or an upstream CONNECT with the synthetic head. A refusal
// or failure writes the decision line with the status a CONNECT would
// have received and returns the HRESULT of design 0013 D11; an open
// channel writes its line when the session ends it.
func (o channelOpener) Open(ctx context.Context, s *rdgw.Session, host string, port uint16) (rdgw.Channel, uint32) {
	p := o.p
	p.handlers.enter()
	defer p.handlers.leave()
	ex := &exchange{
		id:      newID(),
		start:   time.Now(),
		client:  s.Client.String(),
		source:  s.Source,
		kind:    policy.KindChannel,
		snap:    p.snap.Load(),
		session: s.ID,
		goneCtx: ctx,
		hresult: rdgw.EProxyConnectFailed,
	}
	ctx = netx.WithDecisionID(ctx, ex.id)
	// A channel has no response in which a CONNECT's answer would go; its
	// status stays on the decision line, and the client gets the HRESULT.
	w := &discardResponse{}
	t, err := authority.FromHostPort(host, port)
	if err != nil {
		// No lookup and no dial (design 0013 D10).
		p.badRequest(w, ex, err)
		return nil, ex.hresult
	}
	if !p.decide(ctx, ex, t) {
		return nil, ex.hresult
	}
	var ch *channel
	switch ex.d.Action {
	case policy.ActionBlock:
		p.block(w, ex)
	case policy.ActionDirect:
		server, info, err := ex.snap.dialer.Dial(ctx, ex.d, ex.lookupStart)
		if err != nil {
			p.dialFailure(w, ex, err)
			break
		}
		p.useConn(ex, server, info, true)
		ch = p.newChannel(ex, server, nil)
	case policy.ActionUpstream:
		u := ex.snap.upstreams[ex.d.Upstream]
		p.tunnelUpstream(ctx, w, ex, u, syntheticHead(ex.target, ex.snap.cfg.Name, u.cfg.Disclosure),
			func(server net.Conn, early []byte) { ch = p.newChannel(ex, server, early) })
	case policy.ActionRDGateway:
		// It would loop into this endpoint: refused, outcome blocked,
		// 0x800759DA (design 0013 D10, D11, OI-0006 BB-R4).
		p.reply(w, ex, http.StatusForbidden, "http_request_denied", "rd-gateway is not a route for a channel",
			"a channel cannot be handed to the RD Gateway ("+ex.target+")", OutcomeBlocked)
	default:
		p.reply(w, ex, http.StatusInternalServerError, "proxy_internal_error", "unknown route", "internal error", OutcomeInternal)
	}
	if ch == nil {
		return nil, ex.hresult
	}
	return ch, rdgw.SOK
}

// channelHRESULT maps a channel's outcome to the HRESULT of its channel
// response (design 0013 D11).
func channelHRESULT(outcome string) uint32 {
	switch outcome {
	case OutcomeOK:
		return rdgw.SOK
	case OutcomeBlocked, OutcomeProhibited:
		return rdgw.EProxyAccessDenied
	case OutcomeInternal:
		return rdgw.EProxyInternalError
	}
	return rdgw.EProxyConnectFailed
}

// newChannel tracks an opened channel for status and shutdown and starts
// its statistics; nil once shutdown has started, after the line.
func (p *Proxy) newChannel(ex *exchange, server net.Conn, early []byte) *channel {
	ex.status = http.StatusOK
	c := &channel{Conn: server, p: p, ex: ex, early: early}
	if !p.track(c) {
		server.Close()
		ex.outcome = OutcomeShutdown
		p.finish(ex)
		return nil
	}
	p.rec.Open(ex)
	return c
}

// channel is an open channel: the connection to the target, with the
// bytes an upstream sent after its answer read first, and its exchange.
type channel struct {
	net.Conn
	p     *Proxy
	ex    *exchange
	early []byte

	closeOnce   sync.Once
	endOnce     sync.Once
	wasShutdown atomic.Bool
}

func (c *channel) Read(b []byte) (int, error) {
	if len(c.early) > 0 {
		n := copy(b, c.early)
		c.early = c.early[n:]
		return n, nil
	}
	return c.Conn.Read(b)
}

func (c *channel) Close() error {
	var err error
	c.closeOnce.Do(func() { err = c.Conn.Close() })
	return err
}

// Count records payload bytes as each write completes (design 0013 D10).
func (c *channel) Count(direction string, n int) { c.p.addBytes(c.ex, direction, n) }

// End writes the channel's decision line once; a channel that shutdown
// closed ends with outcome shutdown.
func (c *channel) End(outcome string) {
	c.endOnce.Do(func() {
		c.Close()
		c.p.untrack(c)
		if c.wasShutdown.Load() {
			outcome = OutcomeShutdown
		}
		c.ex.outcome = outcome
		c.p.finish(c.ex)
	})
}

func (c *channel) shutdown() {
	c.wasShutdown.Store(true)
	c.Close()
}

func (c *channel) markShutdown() { c.wasShutdown.Store(true) }

// status lists the channel with kind channel and its session.
func (c *channel) status() TunnelStatus { return trackedStatus(c.ex, c.ex.kind.String()) }
