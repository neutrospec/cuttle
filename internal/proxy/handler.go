package proxy

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"
	"time"

	"github.com/neutrospec/cuttle/internal/authority"
	"github.com/neutrospec/cuttle/internal/logx"
	"github.com/neutrospec/cuttle/internal/netx"
	"github.com/neutrospec/cuttle/internal/policy"
	"github.com/neutrospec/cuttle/internal/rdgw"
	"github.com/neutrospec/cuttle/internal/stats"
)

// Outcomes logged and counted (design 0002 D6 and D7).
const (
	OutcomeOK             = "ok"
	OutcomeBadRequest     = "bad_request"
	OutcomeBlocked        = "blocked"
	OutcomeDNSError       = "dns_error"
	OutcomeProhibited     = "prohibited"
	OutcomeRefused        = "refused"
	OutcomeTimeout        = "timeout"
	OutcomeUpstreamStatus = "upstream_status"
	OutcomeUpstreamProto  = "upstream_protocol"
	OutcomeLoop           = "loop"
	OutcomeUnavailable    = "unavailable"
	OutcomeNoInterface    = "no_interface"
	OutcomeInternal       = "internal"
	OutcomeClientClosed   = "client_closed"
	OutcomeShutdown       = "shutdown"
)

// exchange is the state of one decision, from the request head to its
// decision line.
type exchange struct {
	id     string
	start  time.Time
	client string
	source policy.SourceClass
	// unclassified marks a request on a connection that the listener did
	// not classify; its decision line says source=unknown.
	unclassified bool
	kind         policy.Kind
	snap         *snapshot
	// forward is the name of the forward whose connection this is, for
	// kind forward (design 0013 D2, D13).
	forward string
	// session is the gateway session of a channel (design 0013 D13);
	// goneCtx is that session's context, whose cause tells a channel
	// that shutdown ended from one whose session closed; and hresult is
	// the HRESULT of the channel response, set when the line is written
	// (design 0013 D11).
	session string
	goneCtx context.Context
	hresult uint32

	target  string // normalized authority, empty when the target was refused
	http    authority.HTTPTarget
	d       policy.Decision
	decided bool
	// lookup is the decision log's lookup field when the decision made a
	// decision lookup, and lookupStart when that lookup started, where
	// the budget of a direct dial starts (design 0010 D3, D10).
	lookup      string
	lookupStart time.Time
	// ticket is the admission of a plain-HTTP request to its upstream, and
	// relayed records that a response from the next hop reached the client.
	ticket  *ticket
	relayed bool
	// out is the outbound connection of a plain-HTTP exchange, which counts
	// up (design 0002 D7).
	out atomic.Pointer[outConn]
	// writes counts socket writes in progress on the exchange's outbound
	// connection and on its client connection after a 101, so the decision
	// line of an upgraded connection waits for their counts.
	writes atomic.Int64

	outcome string
	status  int
	// upstreamStatus is the status the next hop answered with, when
	// cuttle's own status was mapped from it: a non-2xx CONNECT answer, or
	// a plain-HTTP 407 from an upstream or an origin (design 0002 D8).
	// Every decision with outcome upstream_status carries it.
	upstreamStatus int
	errType        string
	detail         string
	up             atomic.Int64
	down           atomic.Int64

	// ifname is the decision-log interface of the outbound connection the
	// exchange made or used, and skipped the interfaces its dial passed
	// over (design 0008 D15). ifname is set before any byte is counted.
	ifname  atomic.Pointer[string]
	skipped atomic.Pointer[string]
}

// goneOutcome is the outcome of a decision whose context ended before its
// route was established: a CONNECT or plain-HTTP client that left, a
// forward's connection that shutdown ended, since nothing is read from a
// forward's client before the relay, or a channel whose session ended, by
// shutdown or by its client (design 0013 D2, Failure behavior).
func (ex *exchange) goneOutcome() string {
	switch {
	case ex.kind == policy.KindForward:
		return OutcomeShutdown
	case ex.kind == policy.KindChannel && ex.goneCtx != nil && errors.Is(context.Cause(ex.goneCtx), rdgw.ErrShutdown):
		return OutcomeShutdown
	}
	return OutcomeClientClosed
}

// ifaceName returns the exchange's interface field.
func (ex *exchange) ifaceName() string {
	if s := ex.ifname.Load(); s != nil {
		return *s
	}
	return ""
}

func (ex *exchange) skippedField() string {
	if s := ex.skipped.Load(); s != nil {
		return *s
	}
	return ""
}

// useConn records the interface of the outbound connection the exchange
// uses and the skipped field of the dial that made it (design 0008 D15).
func (p *Proxy) useConn(ex *exchange, c net.Conn, info netx.Info, fresh bool) {
	name := p.connInterface(c, info)
	ex.ifname.Store(&name)
	skipped := ""
	if fresh {
		skipped = info.Skipped
	}
	ex.skipped.Store(&skipped)
}

// connInterface names the interface that carries a connection: empty
// without definitions and for a loopback or own destination, the
// configured name for a bound dial, and otherwise the definition whose
// interface holds the local address, or other (design 0008 D15).
func (p *Proxy) connInterface(c net.Conn, info netx.Info) string {
	if info.Local || !p.ifm.Defined() {
		return ""
	}
	if info.Interface != "" {
		return info.Interface
	}
	if ta, ok := c.LocalAddr().(*net.TCPAddr); ok {
		return p.ifm.Attribute(ta.AddrPort().Addr())
	}
	return "other"
}

type exchangeKey struct{}

func exchangeFrom(ctx context.Context) *exchange {
	ex, _ := ctx.Value(exchangeKey{}).(*exchange)
	return ex
}

func newID() string {
	var b [4]byte
	v := rand.Uint32()
	b[0], b[1], b[2], b[3] = byte(v>>24), byte(v>>16), byte(v>>8), byte(v)
	return hex.EncodeToString(b[:])
}

// ServeHTTP is the root handler: no ServeMux (design 0002 D2).
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.handlers.enter()
	defer p.handlers.leave()
	ex := &exchange{
		id:     newID(),
		start:  time.Now(),
		client: r.RemoteAddr,
		snap:   p.snap.Load(),
	}
	ex.kind = policy.KindHTTP
	if r.Method == http.MethodConnect {
		ex.kind = policy.KindConnect
	}
	tc, ok := r.Context().Value(connKey{}).(*trackedConn)
	if !ok {
		// Every served connection comes through listener.Accept, which
		// classifies its source. Without a class the request is refused,
		// never treated as local, and logged as an internal error.
		ex.unclassified = true
		p.log.Warn("request on a connection without a source class; refused", "client", r.RemoteAddr)
		p.reply(w, ex, http.StatusInternalServerError, "proxy_internal_error", "unknown source",
			"internal error: unknown source", OutcomeInternal)
		return
	}
	ex.source = tc.source
	// The decision id goes with every dial of the request, CONNECT, plain
	// HTTP, and upgrades, direct and upstream, for the recheck lines
	// (design 0012 D10); netx cannot read the exchange.
	r = r.WithContext(netx.WithDecisionID(r.Context(), ex.id))
	if _, ok := classify(tc.peer, ex.snap.cfg.Proxy.Remote.Sources); !ok {
		// A reload removed the source after the connection was accepted.
		// The request gets no response and the connection closes; tunnels
		// are never re-evaluated (design 0003 D10, 0004 D6).
		p.warnSource(tc.peer)
		if c, _, err := http.NewResponseController(w).Hijack(); err == nil {
			c.Close()
			return
		}
		panic(http.ErrAbortHandler)
	}
	if ex.kind == policy.KindConnect {
		p.serveConnect(w, r, ex)
		return
	}
	p.serveHTTP(w, r, ex)
}

// decide runs the policy and records the decision on the exchange. A name
// that reaches a rule with an address condition is looked up once,
// through the Network and bounded by proxy.connect_timeout; the result is
// kept with the decision for every later rule and for the dial (design
// 0010 D3, D5). It reports false when the client left during that
// lookup: the request then ends as client_closed without an answer.
func (p *Proxy) decide(ctx context.Context, ex *exchange, t authority.Authority) bool {
	ex.target = t.String()
	gone := false
	lookup := func() ([]netip.Addr, error) {
		ex.lookupStart = time.Now()
		lctx, cancel := context.WithTimeout(ctx, ex.snap.cfg.Proxy.ConnectTimeout)
		defer cancel()
		addrs, err := p.deps.Network.LookupNetIP(lctx, t.Host)
		gone = err != nil && ctx.Err() != nil
		return addrs, err
	}
	ex.d = ex.snap.policy.Decide(t, ex.kind, ex.source, lookup)
	ex.decided = true
	if ex.d.Looked {
		ex.lookup = netx.LookupResult(ex.d.LookupErr, gone)
		p.live.Add(1, stats.DecisionLookupsTotal, "result", ex.lookup)
	}
	if ex.lookup == netx.LookupCanceled {
		ex.outcome, ex.detail = ex.goneOutcome(), "client left during the lookup"
		switch ex.kind {
		case policy.KindForward:
			ex.detail = "shutdown during the lookup"
		case policy.KindChannel:
			ex.detail = "session ended during the lookup"
		}
		p.finish(ex)
		return false
	}
	return true
}

func (p *Proxy) serveConnect(w http.ResponseWriter, r *http.Request, ex *exchange) {
	t, err := authority.ParseConnect(r.RequestURI)
	if err != nil {
		p.badRequest(w, ex, err)
		return
	}
	if !p.decide(r.Context(), ex, t) || p.loopDetected(w, r, ex) {
		return
	}
	switch ex.d.Action {
	case policy.ActionBlock:
		p.block(w, ex)
	case policy.ActionDirect:
		p.connectDirect(w, r, ex)
	case policy.ActionRDGateway:
		p.connectRDGateway(w, r, ex)
	default:
		p.connectUpstream(w, r, ex, ex.snap.upstreams[ex.d.Upstream])
	}
}

func (p *Proxy) serveHTTP(w http.ResponseWriter, r *http.Request, ex *exchange) {
	t, err := authority.ParseHTTP(r.RequestURI)
	if err != nil {
		p.badRequest(w, ex, err)
		return
	}
	ex.http = t
	if !p.decide(r.Context(), ex, t.Authority) || p.loopDetected(w, r, ex) {
		return
	}
	switch ex.d.Action {
	case policy.ActionBlock:
		p.block(w, ex)
	case policy.ActionDirect:
		p.forward(w, r, ex, ex.snap.directFor(p, ex.d).rp[ex.source])
	case policy.ActionRDGateway:
		// The RD Gateway serves TLS on a tunnel (design 0013 D3).
		p.reply(w, ex, http.StatusBadRequest, "http_request_error", "",
			"the RD Gateway takes only CONNECT tunnels ("+ex.target+")", OutcomeBadRequest)
	default:
		u := ex.snap.upstreams[ex.d.Upstream]
		// The hold is checked here, as for CONNECT, so a held upstream
		// answers at once even when the transport holds a pooled
		// connection (design 0003 D4, D8).
		probe, held := u.hold.admit()
		if held != nil {
			p.replyHeld(w, ex, held)
			return
		}
		ex.ticket = &ticket{probe: probe}
		defer u.settle(ex)
		p.forward(w, r, ex, u.rp)
	}
}

// loopDetected answers 502 proxy_loop_detected when a Via member names this
// instance, unless the policy blocks the request (design 0002 D4 step 6,
// 0003 D2).
func (p *Proxy) loopDetected(w http.ResponseWriter, r *http.Request, ex *exchange) bool {
	if ex.d.Action == policy.ActionBlock || !viaNames(r.Header, ex.snap.cfg.Name) {
		return false
	}
	p.reply(w, ex, http.StatusBadGateway, "proxy_loop_detected", "Via names this instance",
		"loop detected ("+ex.target+")", OutcomeLoop)
	return true
}

func (p *Proxy) badRequest(w http.ResponseWriter, ex *exchange, err error) {
	reason := "invalid request target"
	var ae *authority.Error
	if errors.As(err, &ae) {
		reason = ae.Reason
	}
	p.reply(w, ex, http.StatusBadRequest, "http_request_error", reason, "bad request: "+reason, OutcomeBadRequest)
}

func (p *Proxy) block(w http.ResponseWriter, ex *exchange) {
	p.reply(w, ex, http.StatusForbidden, "http_request_denied", "blocked by rule "+ex.d.Rule,
		fmt.Sprintf("blocked by rule %q (%s)", ex.d.Rule, ex.target), OutcomeBlocked)
}

// dialFailure answers a failed direct dial (design 0002 D6). A dial
// abandoned because the client left is logged as client_closed and gets no
// response.
func (p *Proxy) dialFailure(w http.ResponseWriter, ex *exchange, err error) {
	var de *netx.DialError
	if !errors.As(err, &de) {
		p.reply(w, ex, http.StatusInternalServerError, "proxy_internal_error", "dial failed", "internal error", OutcomeInternal)
		return
	}
	ex.skipped.Store(&de.Skipped)
	if de.ClientGone {
		ex.outcome, ex.detail = ex.goneOutcome(), de.Detail
		p.finish(ex)
		return
	}
	switch de.Type {
	case netx.ErrUnavailable:
		p.replyNoInterface(w, ex, de, "")
	case netx.ErrDNS:
		p.reply(w, ex, http.StatusBadGateway, de.Type, de.Detail, "cannot resolve "+ex.target, OutcomeDNSError)
	case netx.ErrProhibited:
		p.reply(w, ex, http.StatusBadGateway, de.Type, de.Detail, "destination address prohibited ("+ex.target+")", OutcomeProhibited)
	case netx.ErrTimeout:
		p.reply(w, ex, http.StatusGatewayTimeout, de.Type, de.Detail, "connection to "+ex.target+" timed out", OutcomeTimeout)
	default:
		p.reply(w, ex, http.StatusBadGateway, netx.ErrRefused, de.Detail, "connection refused ("+ex.target+")", OutcomeRefused)
	}
}

// maxInterfaceDetails bounds the details of a no-usable-interface answer
// (design 0008 D10).
const maxInterfaceDetails = 200

// replyNoInterface answers a plan without a group: 503 with
// destination_unavailable. Local clients get each interface of the list
// with its reason in details; remote clients get no details, so an edge
// instance learns nothing of this machine's interfaces (design 0008 D10).
func (p *Proxy) replyNoInterface(w http.ResponseWriter, ex *exchange, de *netx.DialError, nextHop string) {
	details := ""
	if ex.source == policy.SourceLocal {
		details = "no usable interface (" + strings.Join(de.Unusable, ", ") + ")"
		for n := len(de.Unusable) - 1; len(details) > maxInterfaceDetails && n > 0; n-- {
			details = "no usable interface (" + strings.Join(de.Unusable[:n], ", ") + ", ...)"
		}
	}
	p.replyHop(w, ex, http.StatusServiceUnavailable, netx.ErrUnavailable, nextHop, details,
		"no usable interface for "+ex.target, OutcomeNoInterface)
}

// reply writes a response generated by cuttle (design 0002 D6) and logs the
// decision. Only the normalized authority, the rule name, and upstream
// names are reflected.
func (p *Proxy) reply(w http.ResponseWriter, ex *exchange, status int, errType, details, body, outcome string) {
	p.replyHop(w, ex, status, errType, "", details, body, outcome)
}

// replyHop is reply with a next-hop parameter naming the upstream, for
// upstream failures (design 0002 D6, 0003 D6).
func (p *Proxy) replyHop(w http.ResponseWriter, ex *exchange, status int, errType, nextHop, details, body, outcome string) {
	member := ex.snap.cfg.Name + "; error=" + errType
	if nextHop != "" {
		member += "; next-hop=" + sfString(nextHop)
	}
	if details != "" {
		member += "; details=" + sfString(details)
	}
	p.writeGenerated(w, status, member, body)
	ex.status, ex.outcome, ex.errType, ex.detail = status, outcome, errType, details
	p.finish(ex)
}

func (p *Proxy) writeGenerated(w http.ResponseWriter, status int, proxyStatus, body string) {
	if cw, ok := w.(*countingWriter); ok {
		cw.generated = true
	}
	h := w.Header()
	for k := range h {
		delete(h, k)
	}
	h.Set("Proxy-Status", proxyStatus)
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Connection", "close")
	w.WriteHeader(status)
	fmt.Fprintf(w, "cuttle: %s\n", body)
}

// sfString quotes s as a structured-field string (RFC 8941), dropping bytes
// it cannot carry.
func sfString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c >= 0x20 && c < 0x7f:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// finish counts the decision and writes its decision line (design 0002 D8).
// The line never contains paths, queries, header values, or bodies.
func (p *Proxy) finish(ex *exchange) {
	action := "none"
	if ex.decided {
		action = ex.d.Action.String()
	}
	p.live.Add(1, stats.DecisionsTotal, "kind", ex.kind.String(), "action", action)
	p.live.Add(1, stats.OutcomesTotal, "outcome", ex.outcome)
	if ex.decided && ex.d.Action == policy.ActionUpstream {
		p.live.Add(1, stats.UpstreamOutcomesTotal, "upstream", ex.d.Upstream, "outcome", ex.outcome)
	}
	// Statistics record decisions with a host; malformed requests and
	// refused targets have none (design 0005 D1). Forwards and channels
	// count as connects (design 0013 D13).
	if ex.decided {
		p.rec.Complete(ex, ex.kind != policy.KindHTTP, failedOutcomes[ex.outcome])
	}
	if !ex.decided {
		action = ""
	}
	attrs := []slog.Attr{
		slog.String("id", ex.id),
		slog.String("client", ex.client),
		slog.String("source", sourceLabel(ex)),
		slog.String("kind", ex.kind.String()),
	}
	if ex.forward != "" {
		attrs = append(attrs, slog.String("forward", ex.forward))
	}
	if ex.session != "" {
		attrs = append(attrs, slog.String("session", ex.session))
	}
	attrs = append(attrs,
		slog.String("target", ex.target),
		slog.String("rule", ex.d.Rule),
		slog.String("action", action),
		slog.String("upstream", ex.d.Upstream),
		slog.String("interface", p.decisionInterface(ex)),
	)
	if s := ex.skippedField(); s != "" {
		attrs = append(attrs, slog.String("skipped", s))
	}
	// Present only when they apply, so the lines of a configuration
	// without address rules do not change (design 0010 D10).
	if ex.lookup != "" {
		attrs = append(attrs, slog.String("lookup", ex.lookup))
	}
	if len(ex.d.Matched) > 0 {
		attrs = append(attrs, slog.String("resolved", ex.d.Matched[0].String()))
	}
	attrs = append(attrs,
		slog.String("outcome", ex.outcome),
		slog.Int("status", ex.status),
	)
	// A channel's line names the HRESULT the client got, unless S_OK or
	// none, when its session ended first (design 0013 D11, D13).
	if ex.kind == policy.KindChannel && ex.outcome != OutcomeOK && ex.outcome != OutcomeShutdown && ex.outcome != OutcomeClientClosed {
		ex.hresult = channelHRESULT(ex.outcome)
		attrs = append(attrs, slog.String("hresult", fmt.Sprintf("0x%08X", ex.hresult)))
	}
	if ex.upstreamStatus != 0 {
		attrs = append(attrs, slog.Int("upstream_status", ex.upstreamStatus))
	}
	attrs = append(attrs,
		slog.Int64("up", ex.up.Load()),
		slog.Int64("down", ex.down.Load()),
		slog.String("dur", logx.Duration(time.Since(ex.start))),
	)
	if ex.errType != "" {
		attrs = append(attrs, slog.String("error", ex.errType), slog.String("detail", ex.detail))
	}
	p.log.LogAttrs(context.Background(), slog.LevelInfo, "decision", attrs...)
}

// failedOutcomes are the outcomes that count as failures in the statistics
// (design 0005 D1).
var failedOutcomes = map[string]bool{
	OutcomeLoop: true, OutcomeDNSError: true, OutcomeProhibited: true, OutcomeRefused: true,
	OutcomeTimeout: true, OutcomeUnavailable: true, OutcomeNoInterface: true,
	OutcomeUpstreamStatus: true, OutcomeUpstreamProto: true, OutcomeInternal: true,
}

// StatsKey returns the exchange's statistics key (design 0005 D1). The
// decision fields are set before the recorder sees the exchange, and the
// interface before any byte is counted. A forward's connection carries
// the forward's name as the configuration in force at the accept named
// it, whatever its route and outcome; CONNECT tunnels, plain HTTP, and
// channels carry none (design 0013 D13).
func (ex *exchange) StatsKey() stats.RowKey {
	return stats.RowKey{
		Host:      ex.d.Target.Host,
		Action:    ex.d.Action.String(),
		Upstream:  ex.d.Upstream,
		Rule:      ex.d.Rule,
		Source:    ex.source.String(),
		Interface: ex.ifaceName(),
		Forward:   ex.forward,
	}
}

// StatsBytes returns the bytes counted so far.
func (ex *exchange) StatsBytes() (up, down int64) { return ex.up.Load(), ex.down.Load() }

// addBytes counts relayed bytes for the exchange and the live counters as
// each write completes.
func (p *Proxy) addBytes(ex *exchange, direction string, n int) {
	if n <= 0 {
		return
	}
	if direction == "up" {
		ex.up.Add(int64(n))
	} else {
		ex.down.Add(int64(n))
	}
	p.live.Add(int64(n), stats.BytesTotal, "action", ex.d.Action.String(), "direction", direction)
	if name := ex.ifaceName(); name != "" {
		p.live.Add(int64(n), stats.InterfaceBytesTotal, "interface", name, "direction", direction)
	}
}

// decisionInterface is the decision line's interface field: the
// interface of the connection the decision made or used. It is set only
// when a connection was made or used, so it stays empty for a block, a
// refused target, D10, and every failed dial (design 0008 D15).
func (p *Proxy) decisionInterface(ex *exchange) string { return ex.ifaceName() }

func sourceLabel(ex *exchange) string {
	if ex.unclassified {
		return "unknown"
	}
	return ex.source.String()
}
