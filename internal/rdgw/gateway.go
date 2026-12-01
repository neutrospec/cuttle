// Package rdgw is cuttle's RD Gateway (design 0013 D4-D11, D17): the
// server role of MS-TSGU over its HTTP transport, in the two-connection
// and the WebSocket form. It terminates TLS with its own certificate,
// authenticates each HTTP connection with NTLM while accepting any
// credentials, pairs the OUT and IN connections of a client into a gateway
// session or upgrades its OUT to a WebSocket that carries the whole
// session, runs the packet state machine, and asks an Opener, which
// decides and dials, for each channel. It never serves CONNECT or plain
// HTTP.
package rdgw

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/neutrospec/cuttle/internal/config"
	"github.com/neutrospec/cuttle/internal/ntlm"
	"github.com/neutrospec/cuttle/internal/policy"
	"github.com/neutrospec/cuttle/internal/stats"
)

// Server settings of design 0013 D4, as on the proxy port.
const (
	readHeaderTimeout = 30 * time.Second
	idleTimeout       = 120 * time.Second
	maxHeaderBytes    = 64 << 10
	// Path is the only resource (design 0013 D4).
	Path = "/remoteDesktopGateway/"
	// The transport methods (design 0013 D5).
	MethodOut = "RDG_OUT_DATA"
	MethodIn  = "RDG_IN_DATA"
	// seedSize is the OUT seed that FreeRDP reads and Windows Server
	// sends (design 0013 D5).
	seedSize = 10
	// maxConnIDLen bounds RDG-Connection-Id.
	maxConnIDLen = 128
	// warnEvery limits the warnings of refused connections.
	warnEvery = time.Minute
	// defaultTick is the resolution of the session timers.
	defaultTick = 100 * time.Millisecond
)

// Gateway states for status displays (design 0013 D13).
const (
	StateOff         = "off"
	StateServing     = "serving"
	StateUnavailable = "unavailable"
)

// Session error reasons, counted in rd_gateway_session_errors_total
// (design 0013 D13).
const (
	ReasonPairing      = "pairing"
	ReasonProtocol     = "protocol"
	ReasonSetupTimeout = "setup_timeout"
)

// ErrShutdown is the cause of a session context that shutdown ended, and
// ErrSessionEnded of one that ended otherwise; an opener reads it to tell
// the outcome of a dial that the session's end canceled.
var (
	ErrShutdown     = errors.New("rd gateway shutdown")
	ErrSessionEnded = errors.New("rd gateway session ended")
)

// ConnMeta is what the accepting listener knows of a connection: its
// source class and client address (design 0003 D10, 0013 D4).
type ConnMeta struct {
	Source policy.SourceClass
	Client netip.AddrPort
}

// MetaConn is an accepted connection with its admission metadata; the
// proxy's listener wrapper, which applies the source check and the caps,
// returns them (design 0013 D4).
type MetaConn interface {
	net.Conn
	Meta() ConnMeta
}

// Auth is the result of HTTP authentication: the scheme, and the user,
// domain, and workstation as the client sent them. It stays in memory
// with the session and is never logged or reported (design 0013 D6, D15,
// D17).
type Auth struct{ Scheme, User, Domain, Workstation string }

// Channel is an open channel: the stream to the target and its record
// (design 0013 D10, D17).
type Channel interface {
	net.Conn
	// Count records payload bytes for the decision line, as each write
	// completes; direction is "up" or "down".
	Count(direction string, n int)
	// End writes the decision line once, with outcome unless shutdown
	// or the opener's own state overrides it.
	End(outcome string)
}

// Opener turns a channel create into a byte stream (design 0013 D10, D11,
// D17). It takes the session and the first resource name and port as the
// client sent them, so that a name that fails the target syntax still gets
// its decision line. On failure it returns a nil Channel and the HRESULT
// for the channel response, after writing the decision line. ctx ends with
// the session; its cause is ErrShutdown or ErrSessionEnded.
type Opener interface {
	Open(ctx context.Context, s *Session, host string, port uint16) (Channel, uint32)
}

// Deps are the gateway's dependencies.
type Deps struct {
	Opener Opener
	// Store is the certificate store; nil makes the gateway unavailable.
	Store *CertStore
	// Clock drives the session timers, the certificate's creation, and
	// the expiry warnings; nil means time.Now. Tests inject a clock.
	Clock func() time.Time
	// Rand supplies session ids, seeds, NTLM challenges, and new keys;
	// nil means crypto/rand.
	Rand io.Reader
	Log  *slog.Logger
	Live *stats.Live
	// Tick is how often the session timers look at the clock; 0 means
	// 100 ms.
	Tick time.Duration
}

// Status describes the RD Gateway for status displays (design 0013 D13).
type Status struct {
	State          string // StateOff, StateServing, or StateUnavailable
	Error          string
	Names          []string
	Certificate    *CertInfo
	SessionsActive int
}

// Gateway is one RD Gateway endpoint.
type Gateway struct {
	deps   Deps
	log    *slog.Logger
	live   *stats.Live
	srv    *http.Server
	tlsCfg *tls.Config
	cert   atomic.Pointer[tls.Certificate]

	mu       sync.Mutex
	cfg      *config.Config
	state    string
	err      string
	info     *CertInfo
	sessions map[string]*Session // by RDG-Connection-Id
	closing  bool
	// lastWarn limits the warnings of refused connections.
	lastWarn time.Time

	tunnelSeq atomic.Uint32
	wg        sync.WaitGroup

	// handoffs feeds the connections that the proxy hands over to the
	// server, which serves them once the first one arrives (design 0013
	// D3).
	handoffs     *handoffListener
	serveHandoff sync.Once
}

// New builds the gateway for cfg; without [rd_gateway] it is off until a
// reload adds the table. At start, as at each reload, it creates a
// certificate pair when the store holds none, and loads it (design 0013
// D7).
func New(cfg *config.Config, deps Deps) (*Gateway, error) {
	if deps.Opener == nil {
		return nil, errors.New("rdgw: Deps.Opener is required")
	}
	if deps.Clock == nil {
		deps.Clock = time.Now
	}
	if deps.Rand == nil {
		deps.Rand = rand.Reader
	}
	if deps.Log == nil {
		deps.Log = slog.New(slog.DiscardHandler)
	}
	if deps.Live == nil {
		deps.Live = stats.NewLive()
	}
	if deps.Tick <= 0 {
		deps.Tick = defaultTick
	}
	g := &Gateway{deps: deps, log: deps.Log, live: deps.Live, sessions: map[string]*Session{}, handoffs: newHandoffListener()}
	g.tlsCfg = &tls.Config{
		MinVersion: tls.VersionTLS12,
		NextProtos: []string{"http/1.1"},
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			if c := g.cert.Load(); c != nil {
				return c, nil
			}
			return nil, errors.New("rd gateway unavailable")
		},
	}
	g.srv = &http.Server{
		Handler:                      g,
		ReadHeaderTimeout:            readHeaderTimeout,
		IdleTimeout:                  idleTimeout,
		MaxHeaderBytes:               maxHeaderBytes,
		DisableGeneralOptionsHandler: true,
		ErrorLog:                     slog.NewLogLogger(deps.Log.Handler(), slog.LevelWarn),
		// HTTP/1.1 only: the custom methods and the hijacks need it.
		TLSNextProto: map[string]func(*http.Server, *tls.Conn, http.Handler){},
		ConnContext:  g.connContext,
	}
	g.apply(cfg)
	return g, nil
}

// Reload applies a reloaded configuration (design 0013 D12): adding or
// removing [rd_gateway] turns the gateway on or off at once, the
// certificate pair is loaded again, and every other key applies to the
// next session or channel; open sessions keep the settings they started
// with.
func (g *Gateway) Reload(cfg *config.Config) error {
	g.apply(cfg)
	return nil
}

// apply sets the configuration and loads the certificate pair, creating
// one when the store holds none.
func (g *Gateway) apply(cfg *config.Config) {
	gw := cfg.RDGateway
	if gw == nil {
		g.cert.Store(nil)
		g.set(cfg, StateOff, "", nil)
		return
	}
	pair, info, err := g.loadPair(gw.Names)
	if err != nil {
		g.cert.Store(nil)
		g.set(cfg, StateUnavailable, err.Error(), nil)
		g.log.Warn("rd gateway unavailable", "error", err.Error())
		return
	}
	g.cert.Store(pair)
	g.set(cfg, StateServing, "", info)
	if !info.CoversNames {
		g.log.Warn("rd gateway certificate does not cover names", "uncovered", strings.Join(info.Uncovered, ","),
			"fix", "cuttle rd-gateway renew, then install the new certificate on every client")
	}
	switch ExpiryState(info.NotAfter, g.deps.Clock()) {
	case "expired":
		g.log.Warn("rd gateway certificate expired", "not_after", info.NotAfter.Format(time.RFC3339),
			"fix", "cuttle rd-gateway renew, then install the new certificate on every client")
	case "expires soon":
		g.log.Warn("rd gateway certificate expires soon", "not_after", info.NotAfter.Format(time.RFC3339),
			"fix", "cuttle rd-gateway renew, then install the new certificate on every client")
	}
}

func (g *Gateway) set(cfg *config.Config, state, errText string, info *CertInfo) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg, g.state, g.err, g.info = cfg, state, errText, info
}

// loadPair creates a pair for names when the store holds none, and loads
// it.
func (g *Gateway) loadPair(names []string) (*tls.Certificate, *CertInfo, error) {
	s := g.deps.Store
	if s == nil || s.Dir == "" {
		return nil, nil, errors.New("no certificate directory")
	}
	exists, err := s.Exists()
	if err != nil {
		return nil, nil, err
	}
	if !exists {
		if err := s.Create(names, g.deps.Clock(), g.deps.Rand); err != nil {
			return nil, nil, fmt.Errorf("create the certificate: %w", err)
		}
		_, leaf, err := s.Load()
		if err != nil {
			return nil, nil, err
		}
		info := Describe(leaf, names)
		g.log.Info("rd gateway certificate created", "names", strings.Join(info.Names, ","), "sha256", info.SHA256,
			"not_after", info.NotAfter.Format(time.RFC3339), "export", "cuttle rd-gateway export --out cuttle-rd-gateway.crt")
	}
	pair, leaf, err := s.Load()
	if err != nil {
		return nil, nil, err
	}
	info := Describe(leaf, names)
	return &pair, &info, nil
}

// Status returns the gateway's state (design 0013 D13).
func (g *Gateway) Status() Status {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := Status{State: g.state, Error: g.err, Names: []string{}, SessionsActive: len(g.sessions)}
	if g.cfg != nil && g.cfg.RDGateway != nil {
		st.Names = append(st.Names, g.cfg.RDGateway.Names...)
	}
	if g.info != nil {
		info := *g.info
		st.Certificate = &info
	}
	return st
}

// Serve serves the connections of l, whose wrapper has already applied
// the source check and the connection caps (design 0013 D4). While the
// gateway is off or unavailable, each new connection is closed before TLS
// starts, with a warning at most once a minute.
func (g *Gateway) Serve(l net.Listener) error {
	return g.srv.Serve(&gatewayListener{Listener: l, g: g})
}

type gatewayListener struct {
	net.Listener
	g *Gateway
}

func (l *gatewayListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if l.g.refuse() {
			c.Close()
			continue
		}
		return tls.Server(c, l.g.tlsCfg), nil
	}
}

// refuse reports whether a new connection is refused: while shutting
// down, off, or unavailable. The last two are warned about at most once a
// minute (design 0013 D7, D12).
func (g *Gateway) refuse() bool {
	g.mu.Lock()
	state, errText, closing := g.state, g.err, g.closing
	due := false
	if state != StateServing && !closing {
		if now := g.deps.Clock(); g.lastWarn.IsZero() || now.Sub(g.lastWarn) >= warnEvery {
			g.lastWarn, due = now, true
		}
	}
	g.mu.Unlock()
	switch {
	case closing:
		return true
	case state == StateOff:
		if due {
			g.log.Warn("rd gateway removed; restart to close its listener")
		}
		return true
	case state == StateUnavailable:
		if due {
			g.log.Warn("rd gateway unavailable", "error", errText)
		}
		return true
	}
	return false
}

// Available reports whether the gateway takes a new connection now, for
// the proxy's handoffs: a CONNECT decided rd-gateway gets 503 and a
// forward's connection is closed while it is off, unavailable, or
// shutting down. Unavailable is warned about at most once a minute, with
// the refusals of the listener (design 0013 D7).
func (g *Gateway) Available() bool {
	g.mu.Lock()
	state, errText, closing := g.state, g.err, g.closing
	due := false
	if state == StateUnavailable && !closing {
		if now := g.deps.Clock(); g.lastWarn.IsZero() || now.Sub(g.lastWarn) >= warnEvery {
			g.lastWarn, due = now, true
		}
	}
	g.mu.Unlock()
	if due {
		g.log.Warn("rd gateway unavailable", "error", errText)
	}
	return state == StateServing && !closing
}

// SessionJoiner is implemented by a handed-over connection that wants to
// know the gateway session it joins as OUT or IN, as soon as it does, for
// status displays (design 0013 D13).
type SessionJoiner interface {
	JoinSession(id string)
}

// Handoff serves c, a CONNECT tunnel after its 200 or a forward's
// connection, as a connection of the gateway's own listener with the
// admission metadata meta; buffered are the bytes the proxy already read
// from it, which are served first (design 0013 D3). It returns at once,
// and calls done once, when the gateway closes c, with the id of the
// session that c joined, or "" when it joined none. While the gateway is
// off, unavailable, or shutting down, c is closed at once.
func (g *Gateway) Handoff(c net.Conn, buffered []byte, meta ConnMeta, done func(session string)) {
	hc := &handoffConn{Conn: c, pre: bytes.Clone(buffered), meta: meta, done: done}
	g.serveHandoff.Do(func() {
		g.wg.Add(1)
		go func() {
			defer g.wg.Done()
			g.srv.Serve(&gatewayListener{Listener: g.handoffs, g: g})
		}()
	})
	select {
	case g.handoffs.ch <- hc:
	case <-g.handoffs.closed:
		hc.Close()
	}
}

// handoffListener is the listener of the handed-over connections.
type handoffListener struct {
	ch     chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newHandoffListener() *handoffListener {
	return &handoffListener{ch: make(chan net.Conn), closed: make(chan struct{})}
}

func (l *handoffListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *handoffListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *handoffListener) Addr() net.Addr { return handoffAddr{} }

type handoffAddr struct{}

func (handoffAddr) Network() string { return "handoff" }
func (handoffAddr) String() string  { return "handoff" }

// handoffConn is a handed-over connection: the bytes the proxy read come
// first, Meta reports what the proxy's listener knew of it, and its first
// Close calls done with the session it joined.
type handoffConn struct {
	net.Conn
	pre  []byte
	meta ConnMeta
	done func(session string)

	mu      sync.Mutex
	session string
	once    sync.Once
}

func (c *handoffConn) Read(b []byte) (int, error) {
	if len(c.pre) > 0 {
		n := copy(b, c.pre)
		c.pre = c.pre[n:]
		return n, nil
	}
	return c.Conn.Read(b)
}

func (c *handoffConn) Meta() ConnMeta { return c.meta }

func (c *handoffConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(func() {
		if c.done != nil {
			c.mu.Lock()
			id := c.session
			c.mu.Unlock()
			c.done(id)
		}
	})
	return err
}

// join records the session that the connection joined.
func (c *handoffConn) join(id string) {
	c.mu.Lock()
	c.session = id
	c.mu.Unlock()
	if j, ok := c.Conn.(SessionJoiner); ok {
		j.JoinSession(id)
	}
}

// connInfo is the state of one HTTP connection: its admission metadata
// and the NTLM challenge it holds, since NTLM over HTTP authenticates the
// connection (design 0013 D6).
type connInfo struct {
	meta ConnMeta
	ok   bool // meta came from the listener wrapper
	// handoff is the handed-over connection, nil for one of the
	// listener.
	handoff *handoffConn

	mu        sync.Mutex
	challenge *ntlm.Challenge
	scheme    string
}

type connKey struct{}

func (g *Gateway) connContext(ctx context.Context, c net.Conn) context.Context {
	ci := &connInfo{}
	if tc, ok := c.(*tls.Conn); ok {
		c = tc.NetConn()
	}
	if mc, ok := c.(MetaConn); ok {
		ci.meta, ci.ok = mc.Meta(), true
	}
	ci.handoff, _ = c.(*handoffConn)
	return context.WithValue(ctx, connKey{}, ci)
}

// joined records on a handed-over connection the session it joined.
func (ci *connInfo) joined(id string) {
	if ci.handoff != nil {
		ci.handoff.join(id)
	}
}

func (ci *connInfo) hold(c *ntlm.Challenge, scheme string) {
	ci.mu.Lock()
	ci.challenge, ci.scheme = c, scheme
	ci.mu.Unlock()
}

// take returns the held challenge if it was sent under scheme, and drops
// it either way.
func (ci *connInfo) take(scheme string) *ntlm.Challenge {
	ci.mu.Lock()
	defer ci.mu.Unlock()
	c := ci.challenge
	if ci.scheme != scheme {
		c = nil
	}
	ci.challenge, ci.scheme = nil, ""
	return c
}

// Authorization kinds of the debug request line (design 0013 D13).
const (
	authNone         = "none"
	authNegotiate    = "negotiate"
	authAuthenticate = "authenticate"
	authSPNEGO       = "spnego"
	authOther        = "other"
)

// ServeHTTP serves one request before its transport starts.
func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ci, _ := r.Context().Value(connKey{}).(*connInfo)
	if ci == nil || !ci.ok {
		// Every connection comes through the listener wrapper, which
		// classifies it; without a class it is refused, never served.
		g.log.Warn("rd gateway request on a connection without a source class; refused", "client", r.RemoteAddr)
		g.reply(w, http.StatusInternalServerError, "internal error", true)
		return
	}
	cfg, state := g.current()
	if !g.admitted(ci.meta, cfg) {
		// A reload removed the source after the connection was accepted:
		// no answer, as on the proxy port (design 0003 D10).
		if c, _, err := http.NewResponseController(w).Hijack(); err == nil {
			c.Close()
			return
		}
		panic(http.ErrAbortHandler)
	}
	out, in := r.Method == MethodOut, r.Method == MethodIn
	switch {
	case r.URL.Path != Path:
		g.reply(w, http.StatusNotFound, "not found", false)
		return
	case !out && !in:
		w.Header().Set("Allow", MethodOut+", "+MethodIn)
		g.reply(w, http.StatusMethodNotAllowed, "method not allowed", false)
		return
	case state != StateServing:
		g.reply(w, http.StatusServiceUnavailable, "the RD Gateway is not serving", true)
		return
	}
	auth, ok := g.authenticate(w, r, ci, cfg)
	if !ok {
		return
	}
	if out {
		g.serveOut(w, r, ci, cfg, auth)
	} else {
		g.serveIn(w, r, ci)
	}
}

// current returns the configuration and state in effect.
func (g *Gateway) current() (*config.Config, string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg, g.state
}

// admitted reports whether a connection's source is still allowed: a
// loopback client always, a remote one while proxy.remote.sources holds
// it.
func (g *Gateway) admitted(m ConnMeta, cfg *config.Config) bool {
	if m.Source != policy.SourceRemote {
		return true
	}
	return slices.ContainsFunc(cfg.Proxy.Remote.Sources, func(p netip.Prefix) bool { return p.Contains(m.Client.Addr()) })
}

// reply writes a response of cuttle's own before a transport starts
// (design 0013 D4): a one-line body with its length, text/plain, and
// no-store; closing ends the connection after it.
func (g *Gateway) reply(w http.ResponseWriter, status int, text string, closing bool) {
	body := "cuttle: " + text + "\n"
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Length", strconv.Itoa(len(body)))
	if closing {
		h.Set("Connection", "close")
	}
	w.WriteHeader(status)
	io.WriteString(w, body)
}

// authenticate runs the NTLM exchange of design 0013 D6 on the request's
// connection. It answers the request itself and returns false until an
// AUTHENTICATE that answers the connection's CHALLENGE arrives; that one,
// whatever its credentials, returns the result and true.
func (g *Gateway) authenticate(w http.ResponseWriter, r *http.Request, ci *connInfo, cfg *config.Config) (Auth, bool) {
	scheme, token, kind := parseAuthorization(r.Header.Get("Authorization"))
	var neg ntlm.Negotiate
	var negErr error
	if kind == authNegotiate {
		neg, negErr = ntlm.ParseNegotiate(token)
	}
	flags := ""
	if kind == authNegotiate && negErr == nil {
		flags = fmt.Sprintf("0x%08x", neg.Flags)
	}
	upgrade := ""
	if hasToken(r.Header, "Upgrade", "websocket") {
		upgrade = "websocket"
	}
	g.log.Debug("rd gateway request", "client", ci.meta.Client.String(), "method", r.Method, "upgrade", upgrade,
		"auth", kind, "scheme", scheme, "flags", flags, "body", bodyFraming(r.ContentLength, r.TransferEncoding))
	switch kind {
	case authNone, authOther:
		ci.take("")
		g.challenge401(w, "")
		return Auth{}, false
	case authSPNEGO:
		// SPNEGO is not unwrapped: the client is invited to use NTLM.
		ci.take("")
		g.challenge401(w, "NTLM")
		return Auth{}, false
	case authNegotiate:
		if negErr != nil {
			g.authFailed(ci, scheme, "malformed")
			g.challenge401(w, "")
			return Auth{}, false
		}
		c, msg, err := ntlm.NewChallenge(neg, ntlm.ChallengeOptions{NetBIOSName: ntlm.NetBIOSName(cfg.Name),
			DNSName: dnsName(cfg.Name), Now: g.deps.Clock(), Rand: g.deps.Rand})
		if err != nil {
			g.reply(w, http.StatusInternalServerError, "internal error", true)
			return Auth{}, false
		}
		ci.hold(&c, scheme)
		w.Header().Set("WWW-Authenticate", scheme+" "+base64.StdEncoding.EncodeToString(msg))
		g.reply(w, http.StatusUnauthorized, "authentication required", false)
		return Auth{}, false
	}
	// An AUTHENTICATE, or a malformed message.
	held := ci.take(scheme)
	a, err := ntlm.ParseAuthenticate(token)
	switch {
	case err != nil:
		g.authFailed(ci, scheme, "malformed")
	case held == nil:
		g.authFailed(ci, scheme, "no_challenge")
	default:
		// Any credentials are accepted (design 0013 D6, Q1).
		g.live.Add(1, stats.RDGatewayAuthTotal, "result", "ok")
		return Auth{Scheme: scheme, User: a.User, Domain: a.Domain, Workstation: a.Workstation}, true
	}
	g.challenge401(w, "")
	return Auth{}, false
}

// authFailed counts and logs a failed AUTHENTICATE; the line names no
// credential (design 0013 D13, D15).
func (g *Gateway) authFailed(ci *connInfo, scheme, reason string) {
	g.live.Add(1, stats.RDGatewayAuthTotal, "result", "failed")
	g.log.Info("rd gateway auth failed", "client", ci.meta.Client.String(), "source", ci.meta.Source.String(),
		"scheme", scheme, "reason", reason)
}

// challenge401 answers 401 with both scheme names, or with only the one
// named.
func (g *Gateway) challenge401(w http.ResponseWriter, only string) {
	h := w.Header()
	if only != "" {
		h.Set("WWW-Authenticate", only)
	} else {
		h.Add("WWW-Authenticate", "Negotiate")
		h.Add("WWW-Authenticate", "NTLM")
	}
	g.reply(w, http.StatusUnauthorized, "authentication required", false)
}

// parseAuthorization splits an Authorization value into its scheme, in the
// canonical spelling for Negotiate and NTLM, the decoded token, and the
// kind of the debug line.
func parseAuthorization(v string) (scheme string, token []byte, kind string) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil, authNone
	}
	s, rest, _ := strings.Cut(v, " ")
	switch {
	case strings.EqualFold(s, "Negotiate"):
		scheme = "Negotiate"
	case strings.EqualFold(s, "NTLM"):
		scheme = "NTLM"
	default:
		return "other", nil, authOther
	}
	token, err := base64.StdEncoding.DecodeString(strings.TrimSpace(rest))
	if err != nil || len(token) == 0 {
		return scheme, nil, authAuthenticate // judged malformed
	}
	if scheme == "Negotiate" && token[0] == 0x60 {
		return scheme, token, authSPNEGO
	}
	if t, err := ntlm.MessageType(token); err == nil && t == ntlm.TypeNegotiate {
		return scheme, token, authNegotiate
	}
	return scheme, token, authAuthenticate
}

// dnsName is the DNS computer and domain name of the CHALLENGE: the
// instance name (design 0013 D6).
func dnsName(name string) string {
	if name == "" {
		return "cuttle"
	}
	return name
}

// connID returns a request's connection id: RDG-Connection-Id, or, when
// that field is absent, the ConId query parameter, which MS-TSGU 2.2.3.3
// lets a client send instead (design 0013 D5). It is never logged.
func connID(r *http.Request) string {
	if v := r.Header.Values("RDG-Connection-Id"); len(v) > 0 {
		return v[0]
	}
	return r.URL.Query().Get("ConId")
}

// validConnID reports a usable RDG-Connection-Id: present, at most 128
// bytes, printable ASCII (design 0013 D5).
func validConnID(id string) bool {
	if id == "" || len(id) > maxConnIDLen {
		return false
	}
	for i := 0; i < len(id); i++ {
		if id[i] < 0x20 || id[i] > 0x7e {
			return false
		}
	}
	return true
}

// pairingError counts, logs, and answers a pairing failure: 400, and the
// connection closes (design 0013 D5, D11).
func (g *Gateway) pairingError(w http.ResponseWriter, ci *connInfo, session, detail string) {
	g.sessionError(session, ci.meta, ReasonPairing, detail)
	g.reply(w, http.StatusBadRequest, "bad request: "+detail, true)
}

// sessionError counts and logs a session error with a fixed detail
// (design 0013 D13).
func (g *Gateway) sessionError(session string, m ConnMeta, reason, detail string) {
	g.live.Add(1, stats.RDGatewaySessionErrorsTotal, "reason", reason)
	g.log.Warn("rd gateway session error", "session", session, "client", m.Client.String(), "source", m.Source.String(),
		"reason", reason, "detail", detail)
}

// serveOut starts the OUT connection of a new session (design 0013 D5):
// the WebSocket form for a valid opening handshake, the two-connection
// form otherwise.
func (g *Gateway) serveOut(w http.ResponseWriter, r *http.Request, ci *connInfo, cfg *config.Config, auth Auth) {
	id := connID(r)
	if !validConnID(id) {
		detail := "invalid connection id"
		if id == "" {
			detail = "missing connection id"
		}
		g.pairingError(w, ci, "", detail)
		return
	}
	asked, key, declined := upgradeRequest(r.Header)
	websocket := asked && declined == ""
	s, err := g.newSession(id, ci.meta, cfg, auth, websocket)
	if err != nil {
		if errors.Is(err, errLiveID) {
			g.pairingError(w, ci, "", "connection id of a live session")
			return
		}
		g.reply(w, http.StatusServiceUnavailable, "the RD Gateway is not serving", true)
		return
	}
	ci.joined(s.ID)
	// The transport form of each session, for the device checks; the line
	// carries no field value (design 0013 D13, D15).
	attrs := []any{"session", s.ID, "client", ci.meta.Client.String(), "form", transportTwoConnection, "upgrade", upgradeNone}
	switch {
	case websocket:
		attrs[5], attrs[7] = transportWebSocket, upgradeAccepted
	case asked:
		attrs[7] = upgradeDeclined
		attrs = append(attrs, "detail", declined)
	}
	g.log.Debug("rd gateway transport", attrs...)
	c, brw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		s.end(endClosed, "")
		return
	}
	if websocket {
		s.attachWebSocket(c, brw.Reader, upgradeHead(key))
		return
	}
	seed := make([]byte, seedSize)
	io.ReadFull(g.deps.Rand, seed)
	head := "HTTP/1.1 200 OK\r\nContent-Type: application/octet-stream\r\n\r\n"
	s.attachOut(c, brw.Reader, append([]byte(head), seed...))
}

// serveIn attaches the IN connection to the session that waits for it,
// from the same source address as its OUT (design 0013 D5).
func (g *Gateway) serveIn(w http.ResponseWriter, r *http.Request, ci *connInfo) {
	id := connID(r)
	g.mu.Lock()
	s := g.sessions[id]
	g.mu.Unlock()
	if !validConnID(id) || s == nil {
		g.pairingError(w, ci, "", "IN for an unknown connection id")
		return
	}
	if s.Client.Addr() != ci.meta.Client.Addr() {
		g.pairingError(w, ci, s.ID, "IN from another source")
		return
	}
	if s.websocket {
		g.pairingError(w, ci, s.ID, "IN for a WebSocket session")
		return
	}
	if !s.reserveIn() {
		g.pairingError(w, ci, s.ID, "IN for a session that has one")
		return
	}
	ci.joined(s.ID)
	c, brw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		s.end(endClosed, "")
		return
	}
	if _, err := io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n"); err != nil {
		c.Close()
		s.end(endClosed, "")
		return
	}
	// An authenticated request that already carries a body is the resent
	// request; otherwise the client resends it now (design 0013 D5).
	var body io.Reader
	if requestHasBody(r.ContentLength, r.TransferEncoding) {
		body = bodyReader(brw.Reader, r.ContentLength, r.TransferEncoding)
	}
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		s.runIn(c, brw.Reader, body, ci.meta.Client.String())
	}()
}

var errLiveID = errors.New("connection id of a live session")

// newSession registers a session for a new OUT, in the WebSocket form
// when websocket is set.
func (g *Gateway) newSession(connID string, m ConnMeta, cfg *config.Config, auth Auth, websocket bool) (*Session, error) {
	var b [4]byte
	if _, err := io.ReadFull(g.deps.Rand, b[:]); err != nil {
		return nil, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closing || g.state != StateServing {
		return nil, errors.New("not serving")
	}
	if _, ok := g.sessions[connID]; ok {
		return nil, errLiveID
	}
	s := newSession(g, hex.EncodeToString(b[:]), connID, m, cfg, auth, websocket)
	g.sessions[connID] = s
	g.live.Add(1, stats.RDGatewaySessionsActive)
	return s, nil
}

// remove drops an ended session.
func (g *Gateway) remove(s *Session) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.sessions[s.connID] == s {
		delete(g.sessions, s.connID)
		g.live.Add(-1, stats.RDGatewaySessionsActive)
	}
}

// Shutdown stops serving: the server closes its listeners and every
// connection still authenticating, and every session ends with its
// channel's decision line, outcome shutdown (design 0006 D6 step 4, 0013
// Failure behavior). It waits for the sessions until ctx ends.
func (g *Gateway) Shutdown(ctx context.Context) error {
	g.mu.Lock()
	g.closing = true
	list := make([]*Session, 0, len(g.sessions))
	for _, s := range g.sessions {
		list = append(list, s)
	}
	g.mu.Unlock()
	g.handoffs.Close()
	g.srv.Close()
	for _, s := range list {
		s.end(endShutdown, "")
	}
	done := make(chan struct{})
	go func() { g.wg.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
