package rdgw

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"reflect"
	"testing"
	"testing/iotest"
)

// TestTSGUPackets checks RG2 (design 0013 D8): every packet encodes and
// decodes in both directions, also when read one byte at a time; strings
// count their terminating zero; a packet over 65,545 bytes, one shorter
// than its header, and a data packet whose length disagrees with its
// header are refused; other types come back as Unknown.
func TestTSGUPackets(t *testing.T) {
	packets := []Packet{
		HandshakeRequest{VerMajor: 1, VerMinor: 0, ClientVersion: 0, ExtendedAuth: 2},
		HandshakeResponse{ErrorCode: SOK, VerMajor: 1, VerMinor: 0, ServerVersion: 0, ExtendedAuth: 0},
		TunnelCreate{Caps: 0x3f, FieldsPresent: 0},
		TunnelCreate{Caps: 0x3f, FieldsPresent: TunnelCreateFieldPAACookie, PAACookie: []byte("cookie")},
		TunnelResponse{StatusCode: SOK, FieldsPresent: TunnelResponseFieldTunnelID | TunnelResponseFieldCaps, TunnelID: 7, Caps: CapIdleTimeout},
		TunnelResponse{StatusCode: SOK, FieldsPresent: TunnelResponseFieldTunnelID | TunnelResponseFieldCaps | TunnelResponseFieldSOHRequest | TunnelResponseFieldConsentMsg,
			TunnelID: 1, Caps: 3, SOHNonce: bytes.Repeat([]byte{9}, 20), SOHCert: "cert", ConsentMessage: "Consent ✓"},
		TunnelAuth{FieldsPresent: 0, ClientName: "CLIENT-PC"},
		TunnelAuth{FieldsPresent: TunnelAuthFieldSOH, ClientName: "", SOH: []byte{1, 2, 3}},
		TunnelAuthResponse{ErrorCode: SOK, FieldsPresent: TunnelAuthResponseFieldRedirFlags | TunnelAuthResponseFieldIdleTimeout, RedirFlags: RedirAllowAll},
		TunnelAuthResponse{FieldsPresent: 7, RedirFlags: 1, IdleTimeout: 30, SOHResponse: []byte{4}},
		ChannelCreate{Port: 3389, Protocol: 3, Resources: []string{"pc.cuttle.test", "second"}, AltResources: []string{"alt"}},
		ChannelResponse{ErrorCode: SOK, FieldsPresent: ChannelResponseFieldChannelID, ChannelID: 1},
		ChannelResponse{ErrorCode: EProxyAccessDenied},
		ChannelResponse{FieldsPresent: 7, ChannelID: 2, UDPPort: 3391, AuthnCookie: []byte("udp")},
		Data{Payload: []byte("x.224 bytes")},
		Data{Payload: bytes.Repeat([]byte{0xee}, MaxDataPayload)},
		Keepalive{},
		CloseChannel{Status: SOK},
		CloseChannelResponse{Status: SOK},
		Unknown{T: TypeServiceMessage, Body: []byte{1, 2}},
	}
	var stream bytes.Buffer
	for _, p := range packets {
		b, err := Encode(p)
		if err != nil {
			t.Fatalf("%T: %v", p, err)
		}
		if typ, n := binary.LittleEndian.Uint16(b), binary.LittleEndian.Uint32(b[4:]); typ != p.Type() || int(n) != len(b) || binary.LittleEndian.Uint16(b[2:]) != 0 {
			t.Errorf("%T header: type %#x, length %d of %d", p, typ, n, len(b))
		}
		got, err := DecodePacket(b)
		if err != nil || !samePacket(got, p) {
			t.Errorf("%T: decoded %#v, %v", p, got, err)
		}
		stream.Write(b)
	}
	// One stream read a byte at a time, as packets split across chunks.
	r := iotest.OneByteReader(bytes.NewReader(stream.Bytes()))
	for _, p := range packets {
		got, err := ReadPacket(r)
		if err != nil || !samePacket(got, p) {
			t.Fatalf("stream %T: %#v, %v", p, got, err)
		}
	}
	if _, err := ReadPacket(r); err != io.EOF {
		t.Errorf("after the last packet: %v", err)
	}

	// Strings count their terminating zero: "ab" is 6 bytes.
	b, _ := Encode(TunnelAuth{ClientName: "ab"})
	if n := binary.LittleEndian.Uint16(b[10:]); n != 6 || !bytes.Equal(b[12:], []byte{'a', 0, 'b', 0, 0, 0}) {
		t.Errorf("string count %d, bytes % x", n, b[12:])
	}
	// The data packet of the largest payload is MaxPacket bytes.
	if b, _ := Encode(Data{Payload: make([]byte, MaxDataPayload)}); len(b) != MaxPacket || MaxPacket != 65545 {
		t.Errorf("largest data packet %d bytes", len(b))
	}
	if _, err := Encode(Data{Payload: make([]byte, MaxDataPayload+1)}); !errors.Is(err, ErrPacket) {
		t.Errorf("oversized payload: %v", err)
	}
	// A string without its terminating zero still decodes.
	raw := []byte{0, 0, 'x', 0}
	if p, err := decode(TypeTunnelAuth, raw[:0:0]); err == nil {
		t.Errorf("empty tunnel auth body decoded: %#v", p)
	}
	if p, err := decode(TypeTunnelAuth, append([]byte{0, 0, 2, 0}, 'x', 0)); err != nil || p.(TunnelAuth).ClientName != "x" {
		t.Errorf("string without zero: %#v, %v", p, err)
	}

	header := func(typ uint16, n uint32) []byte {
		h := make([]byte, 8)
		binary.LittleEndian.PutUint16(h, typ)
		binary.LittleEndian.PutUint32(h[4:], n)
		return h
	}
	for name, b := range map[string][]byte{
		"over 65545 bytes":           header(TypeData, MaxPacket+1),
		"shorter than its header":    header(TypeKeepalive, 7),
		"data length disagrees":      append(header(TypeData, 13), 5, 0, 'a', 'b', 'c'),
		"data length beyond the end": append(header(TypeData, 11), 9, 0, 'a'),
		"truncated handshake":        append(header(TypeHandshakeRequest, 10), 1, 0),
		"truncated channel create":   append(header(TypeChannelCreate, 16), 1, 0, 0x3d, 0x0d, 3, 0, 9, 0),
	} {
		if _, err := ReadPacket(bytes.NewReader(append(b, make([]byte, 64)...))); !errors.Is(err, ErrPacket) {
			t.Errorf("%s: %v, want ErrPacket", name, err)
		}
	}
	// A body cut short by the end of the stream.
	if _, err := ReadPacket(bytes.NewReader(append(header(TypeCloseChannel, 12), 0, 0))); err != io.ErrUnexpectedEOF {
		t.Errorf("cut body: %v", err)
	}
	// A longer close packet, as some servers send, keeps its status.
	if p, err := DecodePacket(append(header(TypeCloseChannel, 16), 5, 0, 0, 0, 1, 0, 0, 0)); err != nil || p.(CloseChannel).Status != 5 {
		t.Errorf("long close: %#v, %v", p, err)
	}
}

// samePacket compares packets, treating nil and empty slices alike.
func samePacket(a, b Packet) bool {
	ea, err1 := Encode(a)
	eb, err2 := Encode(b)
	return err1 == nil && err2 == nil && bytes.Equal(ea, eb) && reflect.TypeOf(a) == reflect.TypeOf(b)
}
