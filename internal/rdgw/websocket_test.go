package rdgw

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
)

// TestWebSocketHandshake checks the opening handshake of design 0013 D5:
// the accept value of RFC 6455 §1.3, the exact 101 head, and which
// requests are upgraded, declined with their fixed reason, or not asking.
func TestWebSocketHandshake(t *testing.T) {
	if got := WebSocketAccept("dGhlIHNhbXBsZSBub25jZQ=="); got != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Errorf("accept %q", got)
	}
	if got := string(upgradeHead("dGhlIHNhbXBsZSBub25jZQ==")); got != "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\n"+
		"Connection: Upgrade\r\nSec-WebSocket-Accept: s3pPLMBiTxaQ9kYGzzhZRbK+xOo=\r\n\r\n" {
		t.Errorf("101 head %q", got)
	}
	const key = "dGhlIHNhbXBsZSBub25jZQ=="
	for _, v := range []struct {
		name   string
		fields map[string][]string
		asked  bool
		detail string
	}{
		{"none", map[string][]string{}, false, ""},
		{"valid", map[string][]string{"Upgrade": {"websocket"}, "Connection": {"keep-alive, Upgrade"}, "Sec-Websocket-Key": {key},
			"Sec-Websocket-Version": {"13"}, "Sec-Websocket-Protocol": {"binary"}}, true, ""},
		{"case and lists", map[string][]string{"Upgrade": {"h2c, WebSocket"}, "Connection": {"UPGRADE"}, "Sec-Websocket-Key": {key},
			"Sec-Websocket-Version": {"13"}}, true, ""},
		{"other upgrade", map[string][]string{"Upgrade": {"h2c"}, "Connection": {"Upgrade"}}, false, ""},
		{"no Connection token", map[string][]string{"Upgrade": {"websocket"}, "Connection": {"keep-alive"}, "Sec-Websocket-Key": {key},
			"Sec-Websocket-Version": {"13"}}, true, "no Connection: Upgrade"},
		{"no key", map[string][]string{"Upgrade": {"websocket"}, "Connection": {"Upgrade"}, "Sec-Websocket-Version": {"13"}}, true,
			"invalid Sec-WebSocket-Key"},
		{"two keys", map[string][]string{"Upgrade": {"websocket"}, "Connection": {"Upgrade"}, "Sec-Websocket-Key": {key, key},
			"Sec-Websocket-Version": {"13"}}, true, "invalid Sec-WebSocket-Key"},
		{"key of 15 bytes", map[string][]string{"Upgrade": {"websocket"}, "Connection": {"Upgrade"},
			"Sec-Websocket-Key": {"AAAAAAAAAAAAAAAAAAAA"}, "Sec-Websocket-Version": {"13"}}, true, "invalid Sec-WebSocket-Key"},
		{"version 8", map[string][]string{"Upgrade": {"websocket"}, "Connection": {"Upgrade"}, "Sec-Websocket-Key": {key},
			"Sec-Websocket-Version": {"8"}}, true, "Sec-WebSocket-Version not 13"},
	} {
		asked, k, detail := upgradeRequest(http.Header(v.fields))
		if asked != v.asked || detail != v.detail || (asked && detail == "") != (k == key) {
			t.Errorf("%s: asked %v, key %q, detail %q", v.name, asked, k, detail)
		}
	}
}

// clientFrame returns a masked client frame.
func clientFrame(fin bool, op byte, payload []byte) []byte {
	b0 := op
	if fin {
		b0 |= 0x80
	}
	var b []byte
	switch n := len(payload); {
	case n <= 125:
		b = append(b, b0, 0x80|byte(n))
	case n <= 0xFFFF:
		b = append(b, b0, 0x80|126)
		b = binary.BigEndian.AppendUint16(b, uint16(n))
	default:
		b = append(b, b0, 0x80|127)
		b = binary.BigEndian.AppendUint64(b, uint64(n))
	}
	key := [4]byte{0x37, 0xfa, 0x21, 0x3d}
	b = append(b, key[:]...)
	for i, x := range payload {
		b = append(b, x^key[i&3])
	}
	return b
}

// TestWebSocketReader checks the client frames of design 0013 D5: binary
// payloads read as one stream of packets across fragments, coalesced
// packets, and control frames between fragments, with pings and pongs
// handed to the session and a close ending the stream with its code; and
// each refused frame with its close code and fixed detail.
func TestWebSocketReader(t *testing.T) {
	ps := []Packet{HandshakeRequest{VerMajor: 1}, Keepalive{}, Data{Payload: bytes.Repeat([]byte{7}, 4000)}}
	var stream []byte
	for _, p := range ps {
		b, _ := Encode(p)
		stream = append(stream, b...)
	}
	var in []byte
	in = append(in, clientFrame(false, OpBinary, stream[:3])...)
	in = append(in, clientFrame(true, OpPing, []byte("hello"))...)
	in = append(in, clientFrame(false, OpContinuation, stream[3:9])...)
	in = append(in, clientFrame(true, OpPong, nil)...)
	in = append(in, clientFrame(true, OpContinuation, stream[9:300])...)
	in = append(in, clientFrame(true, OpBinary, stream[300:])...)
	in = append(in, clientFrame(true, OpBinary, nil)...)
	in = append(in, clientFrame(true, OpClose, []byte{0x0f, 0xa0, 'b', 'y', 'e'})...)
	var controls []string
	r := newWSReader(bufio.NewReader(bytes.NewReader(in)), func(op byte, p []byte) { controls = append(controls, opName(op)+":"+string(p)) })
	for i, want := range ps {
		p, err := ReadPacket(r)
		if err != nil {
			t.Fatalf("packet %d: %v", i, err)
		}
		if _, ok := want.(Data); ok {
			if d, ok := p.(Data); !ok || len(d.Payload) != len(want.(Data).Payload) {
				t.Errorf("packet %d: %T", i, p)
			}
		} else if p != want {
			t.Errorf("packet %d: %+v, want %+v", i, p, want)
		}
	}
	_, err := ReadPacket(r)
	var wc *wsClosed
	if !errors.As(err, &wc) || wc.code != 4000 || wc.reply != 4000 {
		t.Errorf("close: %v", err)
	}
	if got := len(controls); got != 2 || controls[0] != "ping:hello" || controls[1] != "pong:" {
		t.Errorf("control frames %q", controls)
	}

	unmasked := []byte{0x82, 0x01, 0x00}
	long := append([]byte{0x82, 0xff}, 0x80, 0, 0, 0, 0, 0, 0, 0)
	for _, v := range []struct {
		name   string
		in     []byte
		code   uint16
		detail string
	}{
		{"unmasked", unmasked, CloseProtocol, "unmasked WebSocket frame"},
		{"RSV1", func() []byte { b := clientFrame(true, OpBinary, []byte{1}); b[0] |= 0x40; return b }(), CloseProtocol, "WebSocket RSV bit set"},
		{"opcode 0xB", clientFrame(true, 0xB, nil), CloseProtocol, "WebSocket opcode 0xb"},
		{"text", clientFrame(true, OpText, []byte("x")), CloseUnsupported, "WebSocket text frame"},
		{"long ping", clientFrame(true, OpPing, make([]byte, 126)), CloseProtocol, "WebSocket control frame over 125 bytes"},
		{"ping without FIN", clientFrame(false, OpPing, nil), CloseProtocol, "fragmented WebSocket control frame"},
		{"continuation first", clientFrame(true, OpContinuation, []byte{1}), CloseProtocol, "WebSocket continuation without a message"},
		{"binary in a message", append(clientFrame(false, OpBinary, []byte{1}), clientFrame(true, OpBinary, []byte{2})...), CloseProtocol,
			"WebSocket message inside a fragmented one"},
		{"top bit", long, CloseProtocol, "WebSocket length with the top bit set"},
		{"close of one byte", clientFrame(true, OpClose, []byte{3}), CloseProtocol, "WebSocket close with a one-byte payload"},
		{"close code 1006", clientFrame(true, OpClose, []byte{0x03, 0xee}), CloseProtocol, "WebSocket close with an invalid code"},
	} {
		r := newWSReader(bufio.NewReader(bytes.NewReader(v.in)), nil)
		_, err := io.ReadAll(r)
		var we *wsError
		if !errors.As(err, &we) || we.code != v.code || we.detail != v.detail {
			t.Errorf("%s: %v", v.name, err)
		}
	}
	// A close without a code is answered with 1000; a connection that ends
	// inside a frame is an unexpected end.
	_, err = io.ReadAll(newWSReader(bufio.NewReader(bytes.NewReader(clientFrame(true, OpClose, nil))), nil))
	if !errors.As(err, &wc) || wc.code != 0 || wc.reply != CloseNormal {
		t.Errorf("close without a code: %v", err)
	}
	_, err = io.ReadAll(newWSReader(bufio.NewReader(bytes.NewReader(clientFrame(true, OpBinary, []byte("abc"))[:7])), nil))
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("cut frame: %v", err)
	}
}

// TestWebSocketWriter checks the server frames of design 0013 D5: one
// unmasked binary frame with FIN set per write, with the 7-bit, 16-bit,
// and 64-bit length forms.
func TestWebSocketWriter(t *testing.T) {
	for _, n := range []int{0, 125, 126, 65535, 65536} {
		a, b := net.Pipe()
		w := &wsConn{Conn: a}
		payload := bytes.Repeat([]byte{0x42}, n)
		go func() {
			w.Write(payload)
			a.Close()
		}()
		got, _ := io.ReadAll(b)
		var want []byte
		switch {
		case n <= 125:
			want = []byte{0x82, byte(n)}
		case n <= 65535:
			want = []byte{0x82, 126, byte(n >> 8), byte(n)}
		default:
			want = []byte{0x82, 127, 0, 0, 0, 0, 0, byte(n >> 16), byte(n >> 8), byte(n)}
		}
		if hdr := appendFrameHeader(nil, OpBinary, n); !bytes.Equal(hdr, want) || !bytes.Equal(got[:len(want)], want) ||
			!bytes.Equal(got[len(want):], payload) {
			t.Errorf("frame of %d bytes: header % x", n, got[:min(len(got), 10)])
		}
	}
}
