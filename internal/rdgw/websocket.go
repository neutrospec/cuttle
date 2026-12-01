package rdgw

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
)

// The WebSocket form of the HTTP transport (design 0013 D5): the server
// side of RFC 6455 that MS-TSGU needs, written here because
// golang.org/x/net/websocket refuses methods other than GET and is never
// linked into cmd/cuttle (design 0007 E2).

// WebSocket opcodes (RFC 6455 §5.2).
const (
	OpContinuation byte = 0x0
	OpText         byte = 0x1
	OpBinary       byte = 0x2
	OpClose        byte = 0x8
	OpPing         byte = 0x9
	OpPong         byte = 0xA
)

// WebSocket close codes the gateway sends (RFC 6455 §7.4.1, design 0013
// D5).
const (
	CloseNormal      uint16 = 1000
	CloseGoingAway   uint16 = 1001
	CloseProtocol    uint16 = 1002
	CloseUnsupported uint16 = 1003
)

const (
	// wsGUID is appended to the key for Sec-WebSocket-Accept (RFC 6455
	// §1.3).
	wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
	// maxControlPayload bounds a control frame's payload (RFC 6455
	// §5.5).
	maxControlPayload = 125
)

// Fields and values of the opening handshake.
const (
	transportWebSocket     = "websocket"
	transportTwoConnection = "two-connection"
	upgradeAccepted        = "accepted"
	upgradeDeclined        = "declined"
	upgradeNone            = "none"
)

// WebSocketAccept returns the Sec-WebSocket-Accept value for a key (RFC
// 6455 §4.2.2).
func WebSocketAccept(key string) string {
	h := sha1.Sum([]byte(key + wsGUID))
	return base64.StdEncoding.EncodeToString(h[:])
}

// upgradeRequest reads the opening-handshake fields of a request (design
// 0013 D5). asked reports that Upgrade lists websocket; key is the
// Sec-WebSocket-Key of a valid handshake, and detail the fixed reason of
// a declined one, empty when it is valid. Neither the key nor any other
// field value ever reaches a log line (design 0013 D15).
func upgradeRequest(h http.Header) (asked bool, key, detail string) {
	if !hasToken(h, "Upgrade", "websocket") {
		return false, "", ""
	}
	if !hasToken(h, "Connection", "upgrade") {
		return true, "", "no Connection: Upgrade"
	}
	keys := h.Values("Sec-WebSocket-Key")
	if len(keys) != 1 {
		return true, "", "invalid Sec-WebSocket-Key"
	}
	key = strings.TrimSpace(keys[0])
	if b, err := base64.StdEncoding.DecodeString(key); err != nil || len(b) != 16 {
		return true, "", "invalid Sec-WebSocket-Key"
	}
	if v := h.Values("Sec-WebSocket-Version"); len(v) != 1 || strings.TrimSpace(v[0]) != "13" {
		return true, "", "Sec-WebSocket-Version not 13"
	}
	return true, key, ""
}

// hasToken reports whether a comma-separated field lists token, without
// regard to case.
func hasToken(h http.Header, name, token string) bool {
	for _, v := range h.Values(name) {
		for t := range strings.SplitSeq(v, ",") {
			if strings.EqualFold(strings.TrimSpace(t), token) {
				return true
			}
		}
	}
	return false
}

// upgradeHead is the 101 that accepts the upgrade: no subprotocol and no
// extension is selected (design 0013 D5).
func upgradeHead(key string) []byte {
	return []byte("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + WebSocketAccept(key) + "\r\n\r\n")
}

// wsConn is the connection of a WebSocket session as the session writes
// it: each Write is one unmasked binary frame with FIN set, so that each
// server packet travels in a frame of its own (design 0013 D5). The
// session's write lock guards every write.
type wsConn struct{ net.Conn }

// Write sends b as one binary frame.
func (c *wsConn) Write(b []byte) (int, error) { return c.writeFrame(OpBinary, b) }

// writeFrame writes one unmasked frame with FIN set in one write, and
// returns how much of the payload went out.
func (c *wsConn) writeFrame(op byte, payload []byte) (int, error) {
	f := appendFrameHeader(make([]byte, 0, 10+len(payload)), op, len(payload))
	h := len(f)
	f = append(f, payload...)
	n, err := c.Conn.Write(f)
	return max(n-h, 0), err
}

// appendFrameHeader appends the header of an unmasked frame with FIN set.
func appendFrameHeader(b []byte, op byte, n int) []byte {
	b = append(b, 0x80|op)
	switch {
	case n <= 125:
		b = append(b, byte(n))
	case n <= 0xFFFF:
		b = append(b, 126)
		b = binary.BigEndian.AppendUint16(b, uint16(n))
	default:
		b = append(b, 127)
		b = binary.BigEndian.AppendUint64(b, uint64(n))
	}
	return b
}

// closePayload is the payload of a close frame with code.
func closePayload(code uint16) []byte { return binary.BigEndian.AppendUint16(nil, code) }

// wsError is a frame that breaks RFC 6455 or MS-TSGU's use of it: the
// session ends as a protocol error, and the client gets a close with code
// (design 0013 D5).
type wsError struct {
	code   uint16
	detail string
}

func (e *wsError) Error() string { return "websocket: " + e.detail }

func wsProtocolErr(format string, args ...any) error {
	return &wsError{code: CloseProtocol, detail: fmt.Sprintf(format, args...)}
}

// wsClosed is a close frame from the client; reply is the code the
// gateway answers with (design 0013 D5).
type wsClosed struct {
	code  uint16 // 0 when the close carried none
	reply uint16
}

func (e *wsClosed) Error() string { return fmt.Sprintf("websocket: client close %d", e.code) }

// validCloseCode reports a code that a close frame may carry (RFC 6455
// §7.4).
func validCloseCode(c uint16) bool {
	switch {
	case c >= 1000 && c <= 1003, c >= 1007 && c <= 1014:
		return true
	case c >= 3000 && c <= 4999:
		return true
	}
	return false
}

// wsReader reads the client's frames: the payloads of binary frames and
// their continuations as one byte stream, and control frames as they come,
// between data frames or between the fragments of a message (design 0013
// D5). Payloads are read as they arrive and never held whole. control is
// called for each ping and pong with its unmasked payload.
type wsReader struct {
	br      *bufio.Reader
	control func(op byte, payload []byte)

	remaining uint64 // payload bytes left in the current data frame
	mask      [4]byte
	maskPos   int
	inMessage bool // a fragmented message is open
}

func newWSReader(br *bufio.Reader, control func(op byte, payload []byte)) *wsReader {
	return &wsReader{br: br, control: control}
}

// Read returns payload bytes of data frames, handling control frames
// between them; it returns a *wsError for a broken frame, a *wsClosed for
// a client close, and the connection's error otherwise.
func (r *wsReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for r.remaining == 0 {
		if err := r.next(); err != nil {
			return 0, err
		}
	}
	if uint64(len(p)) > r.remaining {
		p = p[:r.remaining]
	}
	n, err := r.br.Read(p)
	for i := range n {
		p[i] ^= r.mask[(r.maskPos+i)&3]
	}
	r.maskPos = (r.maskPos + n) & 3
	r.remaining -= uint64(n)
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

// next reads one frame header; a data frame's payload is then read by
// Read, a control frame's here.
func (r *wsReader) next() error {
	var h [2]byte
	if _, err := io.ReadFull(r.br, h[:]); err != nil {
		return err
	}
	fin, rsv, op := h[0]&0x80 != 0, h[0]&0x70, h[0]&0x0F
	masked, n := h[1]&0x80 != 0, uint64(h[1]&0x7F)
	if rsv != 0 {
		return wsProtocolErr("WebSocket RSV bit set")
	}
	if !masked {
		return wsProtocolErr("unmasked WebSocket frame")
	}
	switch n {
	case 126:
		var b [2]byte
		if _, err := io.ReadFull(r.br, b[:]); err != nil {
			return unexpected(err)
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err := io.ReadFull(r.br, b[:]); err != nil {
			return unexpected(err)
		}
		n = binary.BigEndian.Uint64(b[:])
		if n>>63 != 0 {
			return wsProtocolErr("WebSocket length with the top bit set")
		}
	}
	var mask [4]byte
	if _, err := io.ReadFull(r.br, mask[:]); err != nil {
		return unexpected(err)
	}
	switch op {
	case OpBinary, OpContinuation:
		if op == OpBinary && r.inMessage {
			return wsProtocolErr("WebSocket message inside a fragmented one")
		}
		if op == OpContinuation && !r.inMessage {
			return wsProtocolErr("WebSocket continuation without a message")
		}
		r.inMessage = !fin
		r.remaining, r.mask, r.maskPos = n, mask, 0
		return nil
	case OpText:
		return &wsError{code: CloseUnsupported, detail: "WebSocket text frame"}
	case OpClose, OpPing, OpPong:
	default:
		return wsProtocolErr("WebSocket opcode 0x%x", op)
	}
	if !fin {
		return wsProtocolErr("fragmented WebSocket control frame")
	}
	if n > maxControlPayload {
		return wsProtocolErr("WebSocket control frame over 125 bytes")
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(r.br, payload); err != nil {
		return unexpected(err)
	}
	for i := range payload {
		payload[i] ^= mask[i&3]
	}
	if op == OpClose {
		switch {
		case len(payload) == 0:
			return &wsClosed{reply: CloseNormal}
		case len(payload) == 1:
			return wsProtocolErr("WebSocket close with a one-byte payload")
		}
		code := binary.BigEndian.Uint16(payload)
		if !validCloseCode(code) {
			return wsProtocolErr("WebSocket close with an invalid code")
		}
		return &wsClosed{code: code, reply: code}
	}
	if r.control != nil {
		r.control(op, payload)
	}
	return nil
}

func unexpected(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// opName names a control opcode for the debug frame line.
func opName(op byte) string {
	switch op {
	case OpPing:
		return "ping"
	case OpPong:
		return "pong"
	case OpClose:
		return "close"
	}
	return fmt.Sprintf("0x%x", op)
}
