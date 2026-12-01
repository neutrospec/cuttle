package proxy

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"sync/atomic"
	"time"

	"github.com/neutrospec/cuttle/internal/authority"
	"github.com/neutrospec/cuttle/internal/config"
	"github.com/neutrospec/cuttle/internal/netx"
	"github.com/neutrospec/cuttle/internal/policy"
	"github.com/neutrospec/cuttle/internal/rdgw"
	"github.com/neutrospec/cuttle/internal/stats"
)

// This file serves the [[forward]] entries (design 0013 D2): listeners
// whose every accepted connection becomes one byte stream to a fixed
// target, decided as a CONNECT to it with kind forward and relayed as a
// tunnel. (forward.go is the plain-HTTP forwarding of design 0002 D5.)

// forwardListener is the listener of one forward. Its address is the key
// to the entry of the configuration in effect, whose name and target apply
// to each new connection; the listener itself changes only at the next
// start (design 0013 D12).
type forwardListener struct {
	listen netip.AddrPort
	name   string // the entry's name at startup
	// st is the listener's state, guarded by Proxy.lmu.
	st *listenerState
	// active counts the open connections accepted on the listener.
	active atomic.Int64
	// removed limits the warning of a listener whose entry a reload
	// removed to once a minute.
	removed everyInterval
}

func forwardListeners(list []ForwardListener, now time.Time) []*forwardListener {
	out := make([]*forwardListener, len(list))
	for i, f := range list {
		st := &listenerState{addr: f.Listen.String(), state: ListenerBound, since: now, ln: f.Listener}
		if f.Listener == nil {
			st.state = ListenerRetrying
			if f.Err != nil {
				st.err = f.Err.Error()
			}
		}
		out[i] = &forwardListener{listen: f.Listen, name: f.Name, st: st, removed: everyInterval{interval: warnInterval}}
	}
	return out
}

// serveForwardLocked accepts the connections of a bound forward listener
// until it closes. The caller holds lmu.
func (p *Proxy) serveForwardLocked(f *forwardListener, l net.Listener) {
	p.serving.Add(1)
	go p.acceptForwards(f, l)
}

// closeForwardListeners closes every bound forward listener and the RD
// Gateway's, in step 1 of shutdown; a retried one stops at done (design
// 0013 Failure behavior).
func (p *Proxy) closeForwardListeners() {
	p.lmu.Lock()
	defer p.lmu.Unlock()
	for _, f := range p.fwds {
		if f.st.ln != nil {
			f.st.ln.Close()
		}
	}
	if p.gwl != nil && p.gwl.st.ln != nil {
		p.gwl.st.ln.Close()
	}
}

// Accept backoff after a temporary error, as net/http's Server uses.
const (
	acceptBackoffMin = 5 * time.Millisecond
	acceptBackoffMax = time.Second
)

// acceptForwards accepts the connections of one forward listener. Each is
// checked as on the proxy port before a byte is read (design 0013 D2):
// the source check and the connection limits of admit. A listener whose
// entry a reload removed closes each new connection at once and says so
// at most once a minute (design 0013 D12).
func (p *Proxy) acceptForwards(f *forwardListener, l net.Listener) {
	defer p.serving.Done()
	var delay time.Duration
	for {
		c, err := l.Accept()
		if err != nil {
			select {
			case <-p.done:
				return
			default:
			}
			if errors.Is(err, net.ErrClosed) {
				return
			}
			delay = min(max(2*delay, acceptBackoffMin), acceptBackoffMax)
			p.log.Warn("forward accept failed; retrying", "forward", f.name, "address", f.st.addr,
				"error", err.Error(), "retry", delay.String())
			select {
			case <-p.done:
				return
			case <-time.After(delay):
			}
			continue
		}
		delay = 0
		snap := p.snap.Load()
		fwd, ok := snap.cfg.ForwardAt(f.listen)
		if !ok {
			c.Close()
			if f.removed.due(p.now()) {
				p.log.Warn("forward removed; restart to close its listener", "forward", f.name, "address", f.st.addr)
			}
			continue
		}
		tc := p.admit(c, snap.cfg)
		if tc == nil {
			continue
		}
		// Entered before the handler starts, so that shutdown waits for its
		// decision line.
		p.handlers.enter()
		go p.serveForward(f, tc, fwd, snap)
	}
}

// serveForward decides and serves one forward connection (design 0013
// D2): the target is decided as a CONNECT to it from a client of the
// connection's class, with kind forward, and the connection gets its own
// outbound connection, never pooled or shared. Nothing is read from the
// client before the route is established, so bytes it sent meanwhile are
// relayed first. A refused decision or a failed dial closes the client
// connection without a byte; its decision line records the outcome and
// status that a CONNECT would have received.
//
// A connection decided rd-gateway is handed to the RD Gateway without a
// byte written, and stays open, counted as active, until the RD Gateway
// closes it (design 0013 D3).
func (p *Proxy) serveForward(f *forwardListener, c *trackedConn, fwd config.Forward, snap *snapshot) {
	f.active.Add(1)
	p.live.Add(1, stats.ForwardsActive)
	end := func() {
		f.active.Add(-1)
		p.live.Add(-1, stats.ForwardsActive)
		c.Close()
		p.handlers.leave()
	}
	handed := false
	defer func() {
		if !handed {
			end()
		}
	}()
	ex := &exchange{
		id:      newID(),
		start:   time.Now(),
		client:  c.RemoteAddr().String(),
		source:  c.source,
		kind:    policy.KindForward,
		snap:    snap,
		forward: fwd.Name,
	}
	// The decision id goes with every dial, for the recheck lines (design
	// 0012 D10).
	ctx := netx.WithDecisionID(p.fwdCtx, ex.id)
	// A forward has no response in which to report a failure (design 0013
	// D2): every answer that a CONNECT would get is discarded, and its
	// status stays on the decision line.
	w := &discardResponse{}
	t, err := authority.ParseConnect(fwd.Target)
	if err != nil {
		// Never reached: validation refuses such a target.
		p.reply(w, ex, http.StatusInternalServerError, "proxy_internal_error", "invalid forward target", "internal error", OutcomeInternal)
		return
	}
	if !p.decide(ctx, ex, t) {
		return
	}
	established := func(server net.Conn, early []byte) {
		ex.status = http.StatusOK
		p.runTunnel(&tunnel{client: c, server: server, ex: ex}, nil, early, "")
	}
	switch ex.d.Action {
	case policy.ActionBlock:
		p.block(w, ex)
	case policy.ActionDirect:
		server, info, err := ex.snap.dialer.Dial(ctx, ex.d, ex.lookupStart)
		if err != nil {
			p.dialFailure(w, ex, err)
			return
		}
		p.useConn(ex, server, info, true)
		established(server, nil)
	case policy.ActionRDGateway:
		if !p.gw.Available() {
			p.replyGatewayUnavailable(w, ex)
			return
		}
		ex.status = http.StatusOK
		handed = true
		p.handoff(ex, c, nil, rdgw.ConnMeta{Source: c.source, Client: remoteAddr(c.Conn)}, "", end)
	default:
		u := ex.snap.upstreams[ex.d.Upstream]
		p.tunnelUpstream(ctx, w, ex, u, syntheticHead(ex.target, ex.snap.cfg.Name, u.cfg.Disclosure), established)
	}
}

// discardResponse is the response writer of a forward's connection: the
// failure answers of the CONNECT path write to it, and nothing reaches
// the client (design 0013 D2).
type discardResponse struct{ h http.Header }

func (d *discardResponse) Header() http.Header {
	if d.h == nil {
		d.h = http.Header{}
	}
	return d.h
}

func (d *discardResponse) Write(b []byte) (int, error) { return len(b), nil }

func (d *discardResponse) WriteHeader(int) {}

// ForwardStatus is one forward listener for status displays (design 0013
// D13).
type ForwardStatus struct {
	Name   string
	Listen string
	Target string
	// State is ListenerBound, ListenerRetrying, or ListenerRemoved.
	State  string
	Error  string // the last bind error while retrying
	Since  time.Time
	Active int64 // open connections accepted on the listener
}

// Forwards returns the state of every forward listener the instance
// started with, in configuration order at startup, under the name and
// target of the entry in effect for its address. A listener whose entry a
// reload removed keeps its startup name and is removed; an entry that a
// reload added has no listener until the next start (design 0013 D12).
func (p *Proxy) Forwards() []ForwardStatus {
	cfg := p.snap.Load().cfg
	p.lmu.Lock()
	defer p.lmu.Unlock()
	out := make([]ForwardStatus, len(p.fwds))
	for i, f := range p.fwds {
		st := ForwardStatus{Name: f.name, Listen: f.st.addr, State: f.st.state, Error: f.st.err, Since: f.st.since,
			Active: f.active.Load()}
		if e, ok := cfg.ForwardAt(f.listen); ok {
			st.Name, st.Target = e.Name, e.Target
		} else {
			st.State = ListenerRemoved
		}
		out[i] = st
	}
	return out
}
