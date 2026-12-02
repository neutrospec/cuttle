package rdgw

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/neutrospec/cuttle/internal/config"
	"github.com/neutrospec/cuttle/internal/policy"
)

// Timers of design 0013 D8 and D9.
const (
	// SetupLimit is how long a session may take from its OUT 200 to the
	// data state, the channel dials excluded.
	SetupLimit = 60 * time.Second
	// ClosingWait is how long a session stays in closing.
	ClosingWait = 5 * time.Second
	// maxServerData is the read size of target bytes, and so the largest
	// payload of the data packets the server sends: 4,086 data bytes,
	// with the 8-byte header and the 2-byte length, make a whole data
	// packet of at most 4,096 bytes. In device check RD3, Windows App on
	// macOS stopped reading the gateway's stream after the first screen
	// update, when data packets of up to 32 KiB arrived, logged that its
	// gateway receive buffer had no space left for them, and reconnected.
	// rdpgw, an RD Gateway that Windows clients use, sends data packets
	// of at most 4,096 bytes too (design 0013 D10).
	maxServerData = 4086
	// closeWriteWait bounds how long the end of a WebSocket session waits
	// for a pending write before its close frame, and for the close
	// frame's own write (design 0013 D5).
	closeWriteWait = time.Second
)

type sessionState int

const (
	stateHandshake sessionState = iota
	stateTunnel
	stateAuthorize
	stateChannel
	stateData
	stateClosing
)

func (s sessionState) String() string {
	return [...]string{"handshake", "tunnel", "authorize", "channel", "data", "closing"}[s]
}

// endKind is why a session ended.
type endKind int

const (
	endClosed   endKind = iota // an HTTP connection or the IN body ended
	endNormal                  // the close exchange finished, or its wait ran out
	endIdle                    // proxy.idle_timeout without client or target activity
	endShutdown                // the instance stops
	endProtocol                // a protocol error
	endSetup                   // the setup timer
)

func (k endKind) String() string {
	return [...]string{"closed", "closed", "idle", "shutdown", ReasonProtocol, ReasonSetupTimeout}[k]
}

// closeCode is the WebSocket close code of a session that ends for k
// (design 0013 D5).
func (k endKind) closeCode() uint16 {
	switch k {
	case endProtocol:
		return CloseProtocol
	case endShutdown:
		return CloseGoingAway
	}
	return CloseNormal
}

// Session is a gateway session: the OUT and IN connections of one client,
// paired by RDG-Connection-Id, or its one WebSocket connection, with its
// authentication result and packet state (design 0013 D5, D8).
type Session struct {
	// ID is 8 hexadecimal digits, random per session; it names the
	// session in the decision log (design 0013 D13).
	ID string
	// Client is the OUT connection's peer, and Source its class, which
	// the session's channels are decided for (design 0013 D10).
	Client netip.AddrPort
	Source policy.SourceClass
	// Auth is the OUT connection's authentication result; memory only.
	Auth Auth

	g      *Gateway
	connID string
	// websocket marks a session in the WebSocket form, whose one
	// connection carries both directions and which takes no IN (design
	// 0013 D5).
	websocket bool
	// keepalive and idle are the settings the session started with
	// (design 0013 D9, D12).
	keepalive, idle time.Duration
	ctx             context.Context
	cancel          context.CancelCauseFunc

	mu         sync.Mutex
	state      sessionState
	out, in    net.Conn
	ws         *wsConn // out in the WebSocket form
	inReserved bool
	channel    Channel
	channels   uint32
	// The setup timer: the time used before setupFrom, and whether a
	// channel dial pauses it.
	setupUsed  time.Duration
	setupFrom  time.Time
	dialing    bool
	closingAt  time.Time
	lastActive time.Time // the last client packet or target byte
	lastServer time.Time // the last server packet
	ended      bool
	endOnce    sync.Once
	// closeCode, when set, replaces the end kind's WebSocket close code:
	// the client's own code, or 1003 for a text frame (design 0013 D5).
	closeCode uint16
	// kaPending marks a server keepalive being written, so that the
	// timers never wait on OUT: a client that stops reading it must not
	// keep the idle limit from ending the session.
	kaPending atomic.Bool

	// wmu serializes the packets written on OUT.
	wmu sync.Mutex
}

func newSession(g *Gateway, id, connID string, m ConnMeta, cfg *config.Config, auth Auth, websocket bool) *Session {
	now := g.deps.Clock()
	s := &Session{ID: id, Client: m.Client, Source: m.Source, Auth: auth, g: g, connID: connID, websocket: websocket,
		keepalive: cfg.RDGateway.Keepalive, idle: cfg.Proxy.IdleTimeout,
		setupFrom: now, lastActive: now, lastServer: now, inReserved: websocket}
	s.ctx, s.cancel = context.WithCancelCause(context.Background())
	return s
}

// meta returns the session's admission metadata, for log lines.
func (s *Session) meta() ConnMeta { return ConnMeta{Source: s.Source, Client: s.Client} }

// attachOut writes the OUT 200 with its seed and starts the session's
// timers and the reader that only notices that OUT closes: the client may
// resend its request there, which carries nothing the server needs
// (design 0013 D5).
func (s *Session) attachOut(c net.Conn, br *bufio.Reader, first []byte) {
	s.mu.Lock()
	s.out = c
	ended := s.ended
	s.mu.Unlock()
	if ended {
		c.Close()
		return
	}
	s.g.wg.Add(2)
	go func() {
		defer s.g.wg.Done()
		s.timers()
	}()
	go func() {
		defer s.g.wg.Done()
		io.Copy(io.Discard, br)
		s.end(endClosed, "")
	}()
	s.wmu.Lock()
	_, err := c.Write(first)
	s.wmu.Unlock()
	if err != nil {
		s.end(endClosed, "")
	}
}

// attachWebSocket writes the 101 head on the upgraded connection and
// starts the session's timers and the reader of the client's frames, which
// feeds the packet state machine (design 0013 D5). The head goes out
// before the reader starts, so that no pong can precede it.
func (s *Session) attachWebSocket(c net.Conn, br *bufio.Reader, head []byte) {
	ws := &wsConn{Conn: c}
	s.mu.Lock()
	s.out, s.ws = ws, ws
	ended := s.ended
	s.mu.Unlock()
	if ended {
		c.Close()
		return
	}
	s.wmu.Lock()
	_, err := c.Write(head)
	s.wmu.Unlock()
	if err != nil {
		s.end(endClosed, "")
		return
	}
	s.g.wg.Add(2)
	go func() {
		defer s.g.wg.Done()
		s.timers()
	}()
	go func() {
		defer s.g.wg.Done()
		s.readPackets(newWSReader(br, s.wsControl))
	}()
}

// wsControl answers a client ping with a pong that carries its payload;
// pings and pongs count as client activity (design 0013 D5, D9).
func (s *Session) wsControl(op byte, payload []byte) {
	now := s.g.deps.Clock()
	s.mu.Lock()
	if !s.ended {
		s.lastActive = now
	}
	s.mu.Unlock()
	s.g.log.Debug("rd gateway frame", "session", s.ID, "opcode", opName(op), "conn", "in")
	if op != OpPing {
		return
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.mu.Lock()
	ws, ended := s.ws, s.ended
	s.mu.Unlock()
	if ended || ws == nil {
		return
	}
	if _, err := ws.writeFrame(OpPong, payload); err == nil {
		s.g.log.Debug("rd gateway frame", "session", s.ID, "opcode", opName(OpPong), "conn", "out")
	}
}

// setCloseCode sets the code of the close that the session's end sends,
// before end is called, so that the close is the last frame whichever
// goroutine ends the session.
func (s *Session) setCloseCode(code uint16) {
	s.mu.Lock()
	if !s.ended {
		s.closeCode = code
	}
	s.mu.Unlock()
}

// closeWS sends the close frame of a WebSocket session that end has
// marked ended, so that no packet follows it, unless a write is still
// pending on the connection after closeWriteWait: a client that stops
// reading must not keep the session from ending (design 0013 D5).
func (s *Session) closeWS(ws *wsConn, code uint16) {
	if ws == nil {
		return
	}
	deadline := time.Now().Add(closeWriteWait)
	for !s.wmu.TryLock() {
		if time.Now().After(deadline) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	defer s.wmu.Unlock()
	ws.SetWriteDeadline(time.Now().Add(closeWriteWait))
	if _, err := ws.writeFrame(OpClose, closePayload(code)); err == nil {
		s.g.log.Debug("rd gateway frame", "session", s.ID, "opcode", opName(OpClose), "conn", "out", "code", int(code))
	}
}

// reserveIn claims the session's IN slot; only a session without one
// waits for its IN.
func (s *Session) reserveIn() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inReserved || s.ended || s.out == nil {
		return false
	}
	s.inReserved = true
	return true
}

// runIn reads the client's packets from the IN connection's resent
// request, or from body when the authenticated request carried it, until
// the session ends (design 0013 D5). client is the IN connection's peer,
// for the debug line of the resent request, which names its body framing
// (design 0013 D13).
func (s *Session) runIn(c net.Conn, br *bufio.Reader, body io.Reader, client string) {
	s.mu.Lock()
	s.in = c
	ended := s.ended
	s.mu.Unlock()
	if ended {
		c.Close()
		return
	}
	if body == nil {
		var err error
		var head resentHead
		body, head, err = readResent(br)
		if head.framing != "" {
			s.g.log.Debug("rd gateway request", "client", client, "method", head.method, "resent", true, "body", head.framing)
		}
		if err != nil {
			if errors.Is(err, errNotIn) {
				s.end(endProtocol, "resent request is not "+MethodIn)
			} else {
				s.end(endClosed, "")
			}
			return
		}
	}
	s.readPackets(body)
}

// readPackets runs the client's packets from r, the IN body or the
// WebSocket frames' payloads, through the state machine until the session
// ends (design 0013 D5, D8). A broken frame or packet ends it as a
// protocol error; a client close is answered with its code; any other
// end of r is a closed connection.
func (s *Session) readPackets(r io.Reader) {
	for {
		p, err := ReadPacket(r)
		if err != nil {
			var we *wsError
			var wc *wsClosed
			switch {
			case errors.Is(err, ErrPacket):
				s.end(endProtocol, packetDetail(err))
			case errors.As(err, &we):
				s.setCloseCode(we.code)
				s.end(endProtocol, we.detail)
			case errors.As(err, &wc):
				attrs := []any{"session", s.ID, "opcode", opName(OpClose), "conn", "in"}
				if wc.code != 0 {
					attrs = append(attrs, "code", int(wc.code))
				}
				s.g.log.Debug("rd gateway frame", attrs...)
				s.setCloseCode(wc.reply)
				s.end(endClosed, "")
			default:
				// The IN body or the connection ended.
				s.end(endClosed, "")
			}
			return
		}
		if !s.handle(p) {
			return
		}
	}
}

// packetDetail returns the fixed part of a packet error for the log.
func packetDetail(err error) string {
	return strings.TrimPrefix(err.Error(), ErrPacket.Error()+": ")
}

// handle runs one client packet through the state machine of design 0013
// D8 and reports whether the session goes on.
func (s *Session) handle(p Packet) bool {
	now := s.g.deps.Clock()
	s.mu.Lock()
	st := s.state
	if !s.ended {
		s.lastActive = now
	}
	s.mu.Unlock()
	if _, data := p.(Data); !data {
		attrs := []any{"session", s.ID, "type", fmt.Sprintf("0x%02x", p.Type()), "conn", "in", "state", st.String()}
		if c, ok := p.(ChannelCreate); ok {
			attrs = append(attrs, "resources", len(c.Resources), "alternatives", len(c.AltResources))
		}
		s.g.log.Debug("rd gateway packet", attrs...)
	}
	if _, ok := p.(Keepalive); ok && st != stateHandshake {
		// Client activity, never answered (design 0013 D9).
		return true
	}
	switch st {
	case stateHandshake:
		if _, ok := p.(HandshakeRequest); ok {
			return s.answer(HandshakeResponse{ErrorCode: SOK, VerMajor: 1, VerMinor: 0}, stateTunnel)
		}
	case stateTunnel:
		if _, ok := p.(TunnelCreate); ok {
			return s.answer(TunnelResponse{StatusCode: SOK, FieldsPresent: TunnelResponseFieldTunnelID | TunnelResponseFieldCaps,
				TunnelID: s.g.tunnelSeq.Add(1), Caps: CapIdleTimeout}, stateAuthorize)
		}
	case stateAuthorize:
		if _, ok := p.(TunnelAuth); ok {
			return s.answer(TunnelAuthResponse{ErrorCode: SOK, FieldsPresent: TunnelAuthResponseFieldRedirFlags | TunnelAuthResponseFieldIdleTimeout,
				RedirFlags: RedirAllowAll}, stateChannel)
		}
	case stateChannel:
		switch p := p.(type) {
		case ChannelCreate:
			return s.openChannel(p)
		case CloseChannel:
			// After a refused create or before any: no target to close.
			return s.answer(CloseChannelResponse{Status: SOK}, stateClosing)
		}
	case stateData:
		switch p := p.(type) {
		case Data:
			return s.toTarget(p.Payload)
		case CloseChannel:
			// closing first, so that the target reader does not take the
			// end of the target for a target close.
			s.setState(stateClosing)
			s.closeTarget()
			return s.answer(CloseChannelResponse{Status: SOK}, stateClosing)
		}
	case stateClosing:
		switch p.(type) {
		case CloseChannelResponse:
			s.end(endNormal, "")
			return false
		case CloseChannel:
			// It crossed the server's own close.
			s.send(CloseChannelResponse{Status: SOK})
			s.end(endNormal, "")
			return false
		case Data:
			return true
		}
	}
	s.end(endProtocol, fmt.Sprintf("packet type 0x%02x in state %s", p.Type(), st))
	return false
}

// answer sends a response and moves to next; the state changes first, so
// that the timers see it as the client does.
func (s *Session) answer(p Packet, next sessionState) bool {
	s.setState(next)
	if err := s.send(p); err != nil {
		s.end(endClosed, "")
		return false
	}
	return true
}

func (s *Session) setState(next sessionState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if next == stateClosing && s.state != stateClosing {
		s.closingAt = s.g.deps.Clock()
	}
	if next == stateData {
		s.lastServer = s.g.deps.Clock()
	}
	s.state = next
}

// send writes one server packet on OUT.
func (s *Session) send(p Packet) error {
	b, err := Encode(p)
	if err != nil {
		return err
	}
	if _, data := p.(Data); !data {
		s.g.log.Debug("rd gateway packet", "session", s.ID, "type", fmt.Sprintf("0x%02x", p.Type()), "conn", "out")
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.mu.Lock()
	out, ended := s.out, s.ended
	s.mu.Unlock()
	if ended || out == nil {
		return net.ErrClosed
	}
	if _, err := out.Write(b); err != nil {
		return err
	}
	s.mu.Lock()
	s.lastServer = s.g.deps.Clock()
	s.mu.Unlock()
	return nil
}

// openChannel asks the opener for the channel of a channel create and
// answers it: S_OK with a channel id once the stream is open, or the
// opener's HRESULT, after which the session stays in channel (design 0013
// D8, D10, D11). The setup timer pauses during the dial.
func (s *Session) openChannel(c ChannelCreate) bool {
	host := ""
	if len(c.Resources) > 0 {
		host = c.Resources[0]
	}
	now := s.g.deps.Clock()
	s.mu.Lock()
	s.setupUsed += now.Sub(s.setupFrom)
	s.dialing = true
	s.mu.Unlock()
	ch, hr := s.g.deps.Opener.Open(s.ctx, s, host, c.Port)
	s.mu.Lock()
	s.dialing = false
	s.setupFrom = s.g.deps.Clock()
	ended := s.ended
	if ch != nil && !ended {
		s.channel = ch
		s.channels++
	}
	id := s.channels
	s.mu.Unlock()
	if ended {
		if ch != nil {
			ch.Close()
			outcome := "client_closed"
			if errors.Is(context.Cause(s.ctx), ErrShutdown) {
				outcome = "shutdown"
			}
			ch.End(outcome)
		}
		return false
	}
	if ch == nil {
		if hr == SOK {
			hr = EProxyInternalError
		}
		return s.answer(ChannelResponse{ErrorCode: hr}, stateChannel)
	}
	if !s.answer(ChannelResponse{ErrorCode: SOK, FieldsPresent: ChannelResponseFieldChannelID, ChannelID: id}, stateData) {
		return false
	}
	s.g.wg.Add(1)
	go func() {
		defer s.g.wg.Done()
		s.fromTarget(ch)
	}()
	return true
}

// toTarget writes a data packet's payload to the target; a failed write
// is the target failing.
func (s *Session) toTarget(payload []byte) bool {
	s.mu.Lock()
	ch := s.channel
	s.mu.Unlock()
	if ch == nil {
		return true
	}
	n, err := ch.Write(payload)
	ch.Count("up", n)
	if err != nil {
		s.targetGone()
	}
	return true
}

// fromTarget sends the target's bytes as data packets of at most
// maxServerData payload, each read as one packet, in order, until the
// target closes or fails (design 0013 D8, D10).
func (s *Session) fromTarget(ch Channel) {
	buf := make([]byte, maxServerData)
	for {
		n, err := ch.Read(buf)
		if n > 0 {
			s.mu.Lock()
			s.lastActive = s.g.deps.Clock()
			s.mu.Unlock()
			if werr := s.send(Data{Payload: buf[:n]}); werr != nil {
				s.end(endClosed, "")
				return
			}
			ch.Count("down", n)
		}
		if err != nil {
			s.targetGone()
			return
		}
	}
}

// targetGone handles a target that closed or failed in data: the server
// sends its close with S_OK, closes the target connection, and waits in
// closing for the client's answer (design 0013 D8).
func (s *Session) targetGone() {
	s.mu.Lock()
	if s.ended || s.state != stateData {
		s.mu.Unlock()
		return
	}
	s.state, s.closingAt = stateClosing, s.g.deps.Clock()
	s.mu.Unlock()
	s.closeTarget()
	if err := s.send(CloseChannel{Status: SOK}); err != nil {
		s.end(endClosed, "")
	}
}

// closeTarget closes the target connection; the channel's decision line
// waits for the session's end.
func (s *Session) closeTarget() {
	s.mu.Lock()
	ch := s.channel
	s.mu.Unlock()
	if ch != nil {
		ch.Close()
	}
}

// timers runs the setup timer, the closing wait, the session idle limit,
// and the server keepalives by the gateway's clock (design 0013 D8, D9).
func (s *Session) timers() {
	t := time.NewTicker(s.g.deps.Tick)
	defer t.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-t.C:
		}
		now := s.g.deps.Clock()
		s.mu.Lock()
		st, dialing := s.state, s.dialing
		setup := s.setupUsed + now.Sub(s.setupFrom)
		idle := s.idle > 0 && !dialing && now.Sub(s.lastActive) >= s.idle
		keepalive := st == stateData && s.keepalive > 0 && now.Sub(s.lastServer) >= s.keepalive
		closed := st == stateClosing && now.Sub(s.closingAt) >= ClosingWait
		s.mu.Unlock()
		switch {
		case closed:
			s.end(endNormal, "")
		case st != stateData && st != stateClosing && !dialing && setup >= SetupLimit:
			s.end(endSetup, "no data state within "+SetupLimit.String())
		case idle:
			s.end(endIdle, "")
		case keepalive:
			if s.kaPending.CompareAndSwap(false, true) {
				s.g.wg.Add(1)
				go func() {
					defer s.g.wg.Done()
					defer s.kaPending.Store(false)
					if err := s.send(Keepalive{}); err != nil {
						s.end(endClosed, "")
					}
				}()
			}
		}
	}
}

// end ends the session once: it closes the target connection and both
// HTTP connections, writes the open channel's decision line, and counts
// and logs a protocol error or the setup timer (design 0013 D8, D13).
func (s *Session) end(k endKind, detail string) {
	s.endOnce.Do(func() {
		s.mu.Lock()
		s.ended = true
		out, in, ch, ws := s.out, s.in, s.channel, s.ws
		s.channel = nil
		code := k.closeCode()
		if s.closeCode != 0 {
			code = s.closeCode
		}
		s.mu.Unlock()
		cause := ErrSessionEnded
		if k == endShutdown {
			cause = ErrShutdown
		}
		s.cancel(cause)
		// A WebSocket session says why it ends before its connection
		// closes (design 0013 D5).
		s.closeWS(ws, code)
		if out != nil {
			out.Close()
		}
		if in != nil {
			in.Close()
		}
		if ch != nil {
			ch.Close()
			outcome := "ok"
			if k == endShutdown {
				outcome = "shutdown"
			}
			ch.End(outcome)
		}
		s.g.remove(s)
		switch k {
		case endProtocol:
			s.g.sessionError(s.ID, s.meta(), ReasonProtocol, detail)
		case endSetup:
			s.g.sessionError(s.ID, s.meta(), ReasonSetupTimeout, detail)
		}
		s.g.log.Debug("rd gateway session ended", "session", s.ID, "client", s.Client.String(), "reason", k.String())
	})
}

var errNotIn = errors.New("resent request is not " + MethodIn)

// resentHead is what the debug line of a resent request names: its
// method as read, at most maxLoggedMethod bytes of it, and its body
// framing (design 0013 D13).
type resentHead struct{ method, framing string }

// maxLoggedMethod bounds the method of a resent request in the debug line.
const maxLoggedMethod = 32

// readResent reads the head of the request that the client resends on IN
// after its 200, with the size limit of the server's heads, and returns
// its body: chunked as FreeRDP sends it, or delimited by Content-Length
// (design 0013 D5); and, once a head was parsed, its method and framing,
// also when the method is not RDG_IN_DATA.
func readResent(br *bufio.Reader) (io.Reader, resentHead, error) {
	var head []byte
	for {
		line, err := br.ReadSlice('\n')
		head = append(head, line...)
		if len(head) > maxHeaderBytes {
			return nil, resentHead{}, errNotIn
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil {
			return nil, resentHead{}, err
		}
		if l := len(line); l <= 2 && strings.TrimRight(string(line), "\r\n") == "" {
			if len(head) == l {
				// Blank lines before the request line are skipped.
				head = head[:0]
				continue
			}
			break
		}
	}
	req, err := http.ReadRequest(bufio.NewReader(bytes.NewReader(head)))
	if err != nil {
		return nil, resentHead{}, errNotIn
	}
	rh := resentHead{method: req.Method, framing: bodyFraming(req.ContentLength, req.TransferEncoding)}
	if len(rh.method) > maxLoggedMethod {
		rh.method = rh.method[:maxLoggedMethod]
	}
	if req.Method != MethodIn {
		return nil, rh, errNotIn
	}
	return bodyReader(br, req.ContentLength, req.TransferEncoding), rh, nil
}

// Body framings of the debug request line (design 0013 D13).
const (
	framingNone    = "none"
	framingLength  = "length"
	framingChunked = "chunked"
)

// bodyFraming names how a request delimits its body: chunked, by a
// Content-Length above 0, or none. A client whose unauthenticated
// requests declare a body that it never sends cannot complete NTLM, so
// the device checks record it (OI-0006 BB-R1).
func bodyFraming(length int64, te []string) string {
	switch {
	case isChunked(te):
		return framingChunked
	case length > 0:
		return framingLength
	}
	return framingNone
}

// requestHasBody reports a request that declares a body.
func requestHasBody(length int64, te []string) bool { return length != 0 || isChunked(te) }

func isChunked(te []string) bool {
	return len(te) > 0 && strings.EqualFold(te[len(te)-1], "chunked")
}

// bodyReader reads a request body from br with the request's framing:
// chunked, Content-Length, or, without either, to the end of the
// connection.
func bodyReader(br *bufio.Reader, length int64, te []string) io.Reader {
	switch {
	case isChunked(te):
		return httputil.NewChunkedReader(br)
	case length > 0:
		return io.LimitReader(br, length)
	}
	return br
}
