// Package tsgu is the in-tree MS-TSGU test client of design 0013
// Interfaces. It lives apart from package testenv, whose helpers the
// configuration tests use, so that those tests do not import the RD
// Gateway, which imports the configuration package. Neither is linked into
// cmd/cuttle (design 0007 E2).
package tsgu

import (
	"bufio"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/neutrospec/cuttle/internal/ntlm"
	"github.com/neutrospec/cuttle/internal/rdgw"
)

// The in-tree MS-TSGU client of design 0013 Interfaces: OUT and IN with
// NTLM under either scheme, an IN body chunked or with Content-Length, an
// option to resend RDG_OUT_DATA on OUT after its 200, every packet,
// keepalives on a timer and, as an option, an answer to each server
// keepalive, and both closes, with hooks to send malformed or out-of-state
// packets; and the WebSocket form on one connection (design 0013 D5),
// with packets split into frames or coalesced, control frames on demand or
// between fragments, and raw frames for malformed cases (websocket.go). It
// shares design 0013's reading of the specification, so it is no
// independent client; check H1 is (design 0013 Device checks).

// IN body forms of Options.
const (
	// INChunked resends RDG_IN_DATA with a chunked body, as FreeRDP does.
	INChunked = "chunked"
	// INLength resends it with Content-Length: 1073741824.
	INLength = "length"
	// INInline sends the body with the authenticated request itself,
	// chunked, without a resend.
	INInline = "inline"
)

// Options configure a test client.
type Options struct {
	// Dial opens one TCP connection to the gateway; each of OUT and IN
	// calls it once.
	Dial func() (net.Conn, error)
	// ServerName and Roots verify the gateway's certificate; NextProtos
	// defaults to http/1.1.
	ServerName string
	Roots      *x509.CertPool
	NextProtos []string
	// Scheme is "Negotiate" or "NTLM"; the default is Negotiate.
	Scheme string
	// The credentials; any are accepted.
	User, Domain, Password, Workstation string
	// NegotiateFlags defaults to FreeRDP's 0xE20882B7.
	NegotiateFlags uint32
	// ConnID is RDG-Connection-Id; the default is a random GUID.
	ConnID string
	// Headers are extra request fields, such as RDG-User-Id.
	Headers map[string]string
	// INBody is INChunked (the default), INLength, or INInline.
	INBody string
	// ResendOut resends RDG_OUT_DATA on OUT after its 200, as MS-TSGU
	// describes (design 0013 D5).
	ResendOut bool
	// UpgradeFields are further fields of the OUT requests of the
	// two-connection form, such as an opening handshake that the gateway
	// declines (design 0013 D5).
	UpgradeFields string
	// INFields are further fields of the IN requests before the resend.
	INFields string
	// WebSocket asks for the upgrade on OUT with a complete opening
	// handshake and runs the session on that one connection (design 0013
	// D5); WSKey is its Sec-WebSocket-Key, RFC 6455's sample nonce by
	// default, and WSFields are further fields of the upgrade requests,
	// such as Sec-WebSocket-Protocol.
	WebSocket bool
	WSKey     string
	WSFields  string
	// WSFrameSize, above 0, splits what Send and SendRaw write into a
	// binary frame and continuations of at most that many bytes.
	WSFrameSize int
	// IDInQuery sends the connection id as the ConId query parameter
	// instead of RDG-Connection-Id, and Query adds parameters to the
	// request target, such as "CorId=x&UsrId=y".
	IDInQuery bool
	Query     string
	// AnswerKeepalives answers each server keepalive with one on IN, as
	// FreeRDP does.
	AnswerKeepalives bool
}

// AuthStep is one HTTP exchange of the authentication: the response's
// status and WWW-Authenticate values.
type AuthStep struct {
	Status          int
	WWWAuthenticate []string
	Body            string
}

// Client is one client session: its OUT and IN connections.
type Client struct {
	opt      Options
	connID   string
	Out, In  net.Conn
	outBR    *bufio.Reader
	inBR     *bufio.Reader
	OutSteps []AuthStep
	InSteps  []AuthStep
	// OutHead and Seed are the OUT 200's head as received and the bytes
	// that followed it, or the 101's head and no seed in the WebSocket
	// form; InHead is the IN 200's head.
	OutHead string
	Seed    []byte
	InHead  string

	// ws is the WebSocket form's state (websocket.go).
	ws *wsState

	wmu     sync.Mutex
	inFrame string // INChunked or INLength framing of the IN body

	pkts      chan rdgw.Packet
	readErr   atomic.Pointer[error]
	readDone  chan struct{}
	answerKA  atomic.Bool
	keepalive atomic.Int64 // server keepalives received
	// outGate is held while OUT is paused (PauseOut).
	outGate  sync.Mutex
	stopKA   chan struct{}
	stopOnce sync.Once
}

// NewGUID returns a random GUID in braces, as RDG-Connection-Id carries
// it.
func NewGUID() string {
	var b [16]byte
	rand.Read(b[:])
	h := hex.EncodeToString(b[:])
	return "{" + strings.ToUpper(h[0:8]+"-"+h[8:12]+"-"+h[12:16]+"-"+h[16:20]+"-"+h[20:32]) + "}"
}

func (o *Options) defaults() {
	if o.Scheme == "" {
		o.Scheme = "Negotiate"
	}
	if o.NegotiateFlags == 0 {
		o.NegotiateFlags = 0xE20882B7
	}
	if o.INBody == "" {
		o.INBody = INChunked
	}
	if o.ConnID == "" {
		o.ConnID = NewGUID()
	}
	if o.NextProtos == nil {
		o.NextProtos = []string{"http/1.1"}
	}
	if o.WSKey == "" {
		o.WSKey = "dGhlIHNhbXBsZSBub25jZQ=="
	}
}

// Dial opens OUT and then IN, authenticated, or in the WebSocket form only
// the upgraded OUT, and starts reading server packets.
func Dial(opt Options) (*Client, error) {
	c, err := OpenOut(opt)
	if err != nil {
		return nil, err
	}
	if opt.WebSocket {
		return c, nil
	}
	if err := c.OpenIn(); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// OpenOut opens and authenticates OUT, reads its 200 and the seed, resends
// the request if asked to, and starts reading server packets.
func OpenOut(opt Options) (*Client, error) {
	opt.defaults()
	c := &Client{opt: opt, connID: opt.ConnID, pkts: make(chan rdgw.Packet, 4096), readDone: make(chan struct{}),
		stopKA: make(chan struct{})}
	c.answerKA.Store(opt.AnswerKeepalives)
	conn, err := c.tlsDial()
	if err != nil {
		return nil, err
	}
	c.Out = conn
	c.outBR = bufio.NewReader(conn)
	extra := opt.UpgradeFields
	if opt.WebSocket {
		extra = UpgradeFields(opt.WSKey) + opt.WSFields
	}
	steps, head, err := Authenticate(conn, c.outBR, rdgw.MethodOut, &opt, extra, "")
	c.OutSteps = steps
	if err != nil {
		conn.Close()
		return c, err
	}
	c.OutHead = head
	if opt.WebSocket {
		c.ws = newWSState()
		conn.SetDeadline(time.Time{})
		go c.readWS()
		return c, nil
	}
	c.Seed = make([]byte, 10)
	if _, err := io.ReadFull(c.outBR, c.Seed); err != nil {
		conn.Close()
		return c, fmt.Errorf("seed: %w", err)
	}
	if opt.ResendOut {
		if _, err := io.WriteString(conn, requestHead(rdgw.MethodOut, &opt, "Content-Length: 0\r\n", "")); err != nil {
			conn.Close()
			return c, err
		}
	}
	conn.SetDeadline(time.Time{})
	go c.readOut()
	return c, nil
}

// OpenIn opens and authenticates IN for the session and starts its body.
func (c *Client) OpenIn() error {
	conn, err := c.tlsDial()
	if err != nil {
		return err
	}
	c.In = conn
	c.inBR = bufio.NewReader(conn)
	last := ""
	if c.opt.INBody == INInline {
		last = "Transfer-Encoding: chunked\r\n"
	}
	if last != "" {
		last += c.opt.INFields
	}
	steps, head, err := Authenticate(conn, c.inBR, rdgw.MethodIn, &c.opt, "Content-Length: 0\r\n"+c.opt.INFields, last)
	conn.SetDeadline(time.Time{})
	c.InSteps = steps
	if err != nil {
		conn.Close()
		return err
	}
	c.InHead = head
	switch c.opt.INBody {
	case INInline:
		c.inFrame = INChunked
	case INLength:
		c.inFrame = INLength
		_, err = io.WriteString(conn, requestHead(rdgw.MethodIn, &c.opt, "Content-Length: 1073741824\r\n", ""))
	default:
		c.inFrame = INChunked
		_, err = io.WriteString(conn, requestHead(rdgw.MethodIn, &c.opt, "Transfer-Encoding: chunked\r\n", ""))
	}
	return err
}

func (c *Client) tlsDial() (*tls.Conn, error) {
	raw, err := c.opt.Dial()
	if err != nil {
		return nil, err
	}
	// Until the session starts; OpenOut and OpenIn clear it.
	raw.SetDeadline(time.Now().Add(30 * time.Second))
	tc := tls.Client(raw, &tls.Config{ServerName: c.opt.ServerName, RootCAs: c.opt.Roots, NextProtos: c.opt.NextProtos})
	if err := tc.Handshake(); err != nil {
		raw.Close()
		return nil, err
	}
	return tc, nil
}

// requestHead writes a transport request head with the session's fields.
// Fields that repeat Connection replace the default Keep-Alive.
func requestHead(method string, o *Options, fields, auth string) string {
	var b strings.Builder
	target := rdgw.Path
	var query []string
	if o.IDInQuery {
		query = append(query, "ConId="+url.QueryEscape(o.ConnID))
	}
	if o.Query != "" {
		query = append(query, o.Query)
	}
	if len(query) > 0 {
		target += "?" + strings.Join(query, "&")
	}
	b.WriteString(method + " " + target + " HTTP/1.1\r\n")
	b.WriteString("Host: " + o.ServerName + "\r\n")
	b.WriteString("Accept: */*\r\nCache-Control: no-cache\r\nPragma: no-cache\r\n")
	if !strings.Contains(strings.ToLower(fields), "connection:") {
		b.WriteString("Connection: Keep-Alive\r\n")
	}
	if !o.IDInQuery {
		b.WriteString("RDG-Connection-Id: " + o.ConnID + "\r\n")
	}
	for k, v := range o.Headers {
		b.WriteString(k + ": " + v + "\r\n")
	}
	if auth != "" {
		b.WriteString("Authorization: " + auth + "\r\n")
	}
	b.WriteString(fields)
	b.WriteString("\r\n")
	return b.String()
}

// Authenticate runs the NTLM exchange of design 0013 D6 on conn: the
// request without Authorization, then the NEGOTIATE, then the
// AUTHENTICATE, each with fields, except that a non-empty lastFields
// replaces them on the last one. It returns each 401 step and the final
// head, which must be a 200, or a 101 for the OUT of the WebSocket form.
func Authenticate(conn net.Conn, br *bufio.Reader, method string, o *Options, fields, lastFields string) ([]AuthStep, string, error) {
	o.defaults()
	want := 200
	if o.WebSocket && method == rdgw.MethodOut {
		want = 101
	}
	var steps []AuthStep
	step := func(auth, flds string) (AuthStep, string, error) {
		if _, err := io.WriteString(conn, requestHead(method, o, flds, auth)); err != nil {
			return AuthStep{}, "", err
		}
		head, status, fs, err := readHead(br)
		if err != nil {
			return AuthStep{}, "", err
		}
		s := AuthStep{Status: status}
		length := -1
		for _, f := range fs {
			switch strings.ToLower(f.Name) {
			case "www-authenticate":
				s.WWWAuthenticate = append(s.WWWAuthenticate, f.Value)
			case "content-length":
				length, _ = strconv.Atoi(f.Value)
			}
		}
		if status != 200 && length > 0 {
			body := make([]byte, length)
			if _, err := io.ReadFull(br, body); err != nil {
				return s, string(head), err
			}
			s.Body = string(body)
		}
		return s, string(head), nil
	}
	s, _, err := step("", fields)
	if err != nil {
		return steps, "", err
	}
	steps = append(steps, s)
	if s.Status != 401 {
		return steps, "", fmt.Errorf("first request: %d", s.Status)
	}
	s, _, err = step(o.Scheme+" "+base64.StdEncoding.EncodeToString(ntlm.NewNegotiate(o.NegotiateFlags)), fields)
	if err != nil {
		return steps, "", err
	}
	steps = append(steps, s)
	var chal []byte
	for _, v := range s.WWWAuthenticate {
		if sch, tok, ok := strings.Cut(v, " "); ok && sch == o.Scheme {
			chal, _ = base64.StdEncoding.DecodeString(tok)
		}
	}
	if s.Status != 401 || chal == nil {
		return steps, "", fmt.Errorf("NEGOTIATE: %d %q", s.Status, s.WWWAuthenticate)
	}
	ch, err := ntlm.ParseChallenge(chal)
	if err != nil {
		return steps, "", err
	}
	msg, err := ntlm.NewAuthenticate(ch, o.User, o.Domain, o.Password, o.Workstation, time.Now(), nil)
	if err != nil {
		return steps, "", err
	}
	if lastFields == "" {
		lastFields = fields
	}
	s, head, err := step(o.Scheme+" "+base64.StdEncoding.EncodeToString(msg), lastFields)
	if err != nil {
		return steps, "", err
	}
	if s.Status != want {
		steps = append(steps, s)
		return steps, head, fmt.Errorf("AUTHENTICATE: %d", s.Status)
	}
	return steps, head, nil
}

// readOut reads server packets from OUT until it fails.
func (c *Client) readOut() {
	defer close(c.readDone)
	for {
		// The gate only waits while PauseOut holds it.
		c.outGate.Lock()
		c.outGate.Unlock()
		p, err := rdgw.ReadPacket(c.outBR)
		if err != nil {
			c.readErr.Store(&err)
			return
		}
		if _, ok := p.(rdgw.Keepalive); ok {
			c.keepalive.Add(1)
			if c.answerKA.Load() {
				c.Send(rdgw.Keepalive{})
			}
		}
		c.pkts <- p
	}
}

// ErrNoPacket is what Next returns when no packet arrived in time.
var ErrNoPacket = errors.New("no packet")

// Next returns the next server packet, ErrNoPacket after timeout, or the
// error that ended OUT.
func (c *Client) Next(timeout time.Duration) (rdgw.Packet, error) {
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case p := <-c.pkts:
		return p, nil
	case <-t.C:
		return nil, ErrNoPacket
	case <-c.readDone:
		select {
		case p := <-c.pkts:
			return p, nil
		default:
		}
		return nil, *c.readErr.Load()
	}
}

// NextControl returns the next server packet that is not a keepalive.
func (c *Client) NextControl(timeout time.Duration) (rdgw.Packet, error) {
	deadline := time.Now().Add(timeout)
	for {
		p, err := c.Next(time.Until(deadline))
		if err != nil {
			return nil, err
		}
		if _, ok := p.(rdgw.Keepalive); !ok {
			return p, nil
		}
	}
}

// PauseOut stops reading OUT after the packet being read, as a client
// that stops reading would, so that the gateway's writes on OUT block
// once the socket buffers are full; ResumeOut reads again.
func (c *Client) PauseOut() { c.outGate.Lock() }

// ResumeOut reads OUT again after PauseOut.
func (c *Client) ResumeOut() { c.outGate.Unlock() }

// Keepalives returns how many server keepalives arrived.
func (c *Client) Keepalives() int64 { return c.keepalive.Load() }

// SetAnswerKeepalives turns the answers to server keepalives on or off.
func (c *Client) SetAnswerKeepalives(on bool) { c.answerKA.Store(on) }

// OutClosed reports whether OUT has ended.
func (c *Client) OutClosed() bool {
	select {
	case <-c.readDone:
		return true
	default:
		return false
	}
}

// Send writes one packet on IN.
func (c *Client) Send(p rdgw.Packet) error {
	b, err := rdgw.Encode(p)
	if err != nil {
		return err
	}
	return c.SendRaw(b)
}

// SendRaw writes bytes on IN as they are, framed as one chunk when the
// body is chunked, so that a test can send malformed packets; in the
// WebSocket form it writes them as one binary frame, or as fragments of
// Options.WSFrameSize.
func (c *Client) SendRaw(b []byte) error {
	if c.ws != nil {
		if c.opt.WSFrameSize > 0 {
			return c.WriteFrames(Fragment(b, c.opt.WSFrameSize)...)
		}
		return c.WriteFrames(Frame{Op: rdgw.OpBinary, Fin: true, Payload: b})
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.In == nil {
		return errors.New("no IN connection")
	}
	if c.inFrame == INChunked {
		_, err := fmt.Fprintf(c.In, "%x\r\n%s\r\n", len(b), b)
		return err
	}
	_, err := c.In.Write(b)
	return err
}

// EndBody ends a chunked IN body with its last chunk.
func (c *Client) EndBody() error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err := io.WriteString(c.In, "0\r\n\r\n")
	return err
}

// SendKeepalives sends a keepalive on IN every interval until Close or
// the returned stop.
func (c *Client) SendKeepalives(every time.Duration) (stop func()) {
	done := make(chan struct{})
	var once sync.Once
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-c.stopKA:
				return
			case <-t.C:
				if c.Send(rdgw.Keepalive{}) != nil {
					return
				}
			}
		}
	}()
	return func() { once.Do(func() { close(done) }) }
}

// Expect returns the next control packet and fails unless it has type T.
func Expect[T rdgw.Packet](c *Client, timeout time.Duration) (T, error) {
	var zero T
	p, err := c.NextControl(timeout)
	if err != nil {
		return zero, err
	}
	v, ok := p.(T)
	if !ok {
		return zero, fmt.Errorf("got %T %+v, want %T", p, p, zero)
	}
	return v, nil
}

// Setup runs the handshake, tunnel create, and tunnel authorize, and
// returns their answers.
func (c *Client) Setup(machine string) (rdgw.HandshakeResponse, rdgw.TunnelResponse, rdgw.TunnelAuthResponse, error) {
	var hs rdgw.HandshakeResponse
	var tr rdgw.TunnelResponse
	var ar rdgw.TunnelAuthResponse
	if err := c.Send(rdgw.HandshakeRequest{VerMajor: 1, VerMinor: 0, ExtendedAuth: 0}); err != nil {
		return hs, tr, ar, err
	}
	hs, err := Expect[rdgw.HandshakeResponse](c, 10*time.Second)
	if err != nil {
		return hs, tr, ar, fmt.Errorf("handshake: %w", err)
	}
	if err := c.Send(rdgw.TunnelCreate{Caps: 0x3f}); err != nil {
		return hs, tr, ar, err
	}
	if tr, err = Expect[rdgw.TunnelResponse](c, 10*time.Second); err != nil {
		return hs, tr, ar, fmt.Errorf("tunnel create: %w", err)
	}
	if err := c.Send(rdgw.TunnelAuth{ClientName: machine}); err != nil {
		return hs, tr, ar, err
	}
	if ar, err = Expect[rdgw.TunnelAuthResponse](c, 10*time.Second); err != nil {
		return hs, tr, ar, fmt.Errorf("tunnel authorize: %w", err)
	}
	return hs, tr, ar, nil
}

// Channel sends a channel create for the resource names and port and
// returns the response, waiting up to timeout for the gateway's dial.
func (c *Client) Channel(port uint16, timeout time.Duration, names ...string) (rdgw.ChannelResponse, error) {
	if err := c.Send(rdgw.ChannelCreate{Port: port, Protocol: 3, Resources: names}); err != nil {
		return rdgw.ChannelResponse{}, err
	}
	return Expect[rdgw.ChannelResponse](c, timeout)
}

// ReadData collects the payload of data packets until n bytes arrived,
// skipping keepalives, and returns the payload sizes seen.
func (c *Client) ReadData(n int, timeout time.Duration) ([]byte, []int, error) {
	deadline := time.Now().Add(timeout)
	var got []byte
	var sizes []int
	for len(got) < n {
		p, err := c.Next(time.Until(deadline))
		if err != nil {
			return got, sizes, err
		}
		switch p := p.(type) {
		case rdgw.Data:
			got = append(got, p.Payload...)
			sizes = append(sizes, len(p.Payload))
		case rdgw.Keepalive:
		default:
			return got, sizes, fmt.Errorf("got %T while reading data", p)
		}
	}
	return got, sizes, nil
}

// Close closes both connections, without a WebSocket close.
func (c *Client) Close() {
	c.stopOnce.Do(func() { close(c.stopKA) })
	if c.Out != nil {
		c.Out.Close()
	}
	if c.In != nil {
		c.In.Close()
	}
}

// field is one header field as received.
type field struct{ Name, Value string }

// readHead reads one response head exactly as received and parses its
// status code and fields.
func readHead(br *bufio.Reader) (head []byte, status int, fields []field, err error) {
	var lines []string
	for {
		line, err := br.ReadString('\n')
		head = append(head, line...)
		if err != nil {
			return nil, 0, nil, err
		}
		if len(head) > 1<<20 {
			return nil, 0, nil, errors.New("head too large")
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return nil, 0, nil, errors.New("empty head")
	}
	if f := strings.Fields(lines[0]); len(f) >= 2 && strings.HasPrefix(f[0], "HTTP/") {
		status, _ = strconv.Atoi(f[1])
	}
	for _, l := range lines[1:] {
		name, value, _ := strings.Cut(l, ":")
		fields = append(fields, field{Name: name, Value: strings.Trim(value, " \t")})
	}
	return head, status, fields, nil
}
