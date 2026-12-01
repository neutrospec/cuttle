package rdgw

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"unicode/utf16"
)

// Packet types of the MS-TSGU HTTP transport (MS-TSGU 2.2.5.3.3, design
// 0013 D8).
const (
	TypeHandshakeRequest     uint16 = 0x01
	TypeHandshakeResponse    uint16 = 0x02
	TypeExtendedAuth         uint16 = 0x03
	TypeTunnelCreate         uint16 = 0x04
	TypeTunnelResponse       uint16 = 0x05
	TypeTunnelAuth           uint16 = 0x06
	TypeTunnelAuthResponse   uint16 = 0x07
	TypeChannelCreate        uint16 = 0x08
	TypeChannelResponse      uint16 = 0x09
	TypeData                 uint16 = 0x0A
	TypeServiceMessage       uint16 = 0x0B
	TypeReauthMessage        uint16 = 0x0C
	TypeKeepalive            uint16 = 0x0D
	TypeCloseChannel         uint16 = 0x10
	TypeCloseChannelResponse uint16 = 0x11
)

// HRESULTs of channel responses, as FreeRDP's tsg.h defines them (design
// 0013 D11).
const (
	SOK                 uint32 = 0x00000000
	EProxyInternalError uint32 = 0x800759D8
	EProxyAccessDenied  uint32 = 0x800759DA // E_PROXY_RAP_ACCESSDENIED
	EProxyConnectFailed uint32 = 0x800759DD // E_PROXY_TS_CONNECTFAILED
)

// Field and capability bits.
const (
	// HTTP_CAPABILITY_IDLE_TIMEOUT, the only capability the server offers
	// (design 0013 D8).
	CapIdleTimeout uint32 = 0x2

	TunnelCreateFieldPAACookie uint16 = 0x1

	TunnelResponseFieldTunnelID   uint16 = 0x1
	TunnelResponseFieldCaps       uint16 = 0x2
	TunnelResponseFieldSOHRequest uint16 = 0x4
	TunnelResponseFieldConsentMsg uint16 = 0x10

	TunnelAuthFieldSOH uint16 = 0x1

	TunnelAuthResponseFieldRedirFlags  uint16 = 0x1
	TunnelAuthResponseFieldIdleTimeout uint16 = 0x2
	TunnelAuthResponseFieldSOHResponse uint16 = 0x4

	ChannelResponseFieldChannelID   uint16 = 0x1
	ChannelResponseFieldAuthnCookie uint16 = 0x2
	ChannelResponseFieldUDPPort     uint16 = 0x4

	// RedirAllowAll enables all device redirection (MS-TSGU 2.2.5.3.7).
	RedirAllowAll uint32 = 0x80000000
)

// Packet sizes (design 0013 D8).
const (
	headerSize = 8
	// MaxDataPayload is the largest payload of one data packet.
	MaxDataPayload = 65535
	// MaxPacket is the largest packet: a data packet with an 8-byte
	// header, a 2-byte length, and 65,535 data bytes.
	MaxPacket = headerSize + 2 + MaxDataPayload
)

// ErrPacket is wrapped by every packet decoding error.
var ErrPacket = errors.New("malformed packet")

func packetErr(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrPacket, fmt.Sprintf(format, args...))
}

// Packet is one MS-TSGU HTTP-transport packet, readable and writable from
// both sides (design 0013 D8, D17).
type Packet interface{ Type() uint16 }

// HandshakeRequest is HTTP_HANDSHAKE_REQUEST_PACKET.
type HandshakeRequest struct {
	VerMajor, VerMinor uint8
	ClientVersion      uint16
	ExtendedAuth       uint16
}

// HandshakeResponse is HTTP_HANDSHAKE_RESPONSE_PACKET.
type HandshakeResponse struct {
	ErrorCode          uint32
	VerMajor, VerMinor uint8
	ServerVersion      uint16
	ExtendedAuth       uint16
}

// TunnelCreate is HTTP_TUNNEL_PACKET; the PAA cookie follows the reserved
// field when its bit is present, as FreeRDP sends it.
type TunnelCreate struct {
	Caps          uint32
	FieldsPresent uint16
	PAACookie     []byte
}

// TunnelResponse is HTTP_TUNNEL_RESPONSE with its optional fields.
type TunnelResponse struct {
	ServerVersion uint16
	StatusCode    uint32
	FieldsPresent uint16
	TunnelID      uint32
	Caps          uint32
	// SOHNonce and SOHCert are the statement-of-health request, and
	// ConsentMessage the consent message; the server never sends them.
	SOHNonce       []byte
	SOHCert        string
	ConsentMessage string
}

// TunnelAuth is HTTP_TUNNEL_AUTH_PACKET.
type TunnelAuth struct {
	FieldsPresent uint16
	// ClientName is the client machine name, personal data that is never
	// logged (design 0013 D15).
	ClientName string
	SOH        []byte
}

// TunnelAuthResponse is HTTP_TUNNEL_AUTH_RESPONSE.
type TunnelAuthResponse struct {
	ErrorCode     uint32
	FieldsPresent uint16
	RedirFlags    uint32
	IdleTimeout   uint32
	SOHResponse   []byte
}

// ChannelCreate is HTTP_CHANNEL_PACKET.
type ChannelCreate struct {
	Port      uint16
	Protocol  uint16
	Resources []string
	// AltResources are the alternative resource names, which the server
	// ignores (design 0013 D8).
	AltResources []string
}

// ChannelResponse is HTTP_CHANNEL_RESPONSE.
type ChannelResponse struct {
	ErrorCode     uint32
	FieldsPresent uint16
	ChannelID     uint32
	UDPPort       uint16
	AuthnCookie   []byte
}

// Data is HTTP_DATA_PACKET.
type Data struct{ Payload []byte }

// Keepalive is the keepalive packet, a header alone.
type Keepalive struct{}

// CloseChannel is HTTP_CLOSE_PACKET.
type CloseChannel struct{ Status uint32 }

// CloseChannelResponse answers CloseChannel.
type CloseChannelResponse struct{ Status uint32 }

// Unknown is a packet of a type that the HTTP transport of design 0013 D8
// does not use, such as extended authentication or a service message.
type Unknown struct {
	T    uint16
	Body []byte
}

func (HandshakeRequest) Type() uint16     { return TypeHandshakeRequest }
func (HandshakeResponse) Type() uint16    { return TypeHandshakeResponse }
func (TunnelCreate) Type() uint16         { return TypeTunnelCreate }
func (TunnelResponse) Type() uint16       { return TypeTunnelResponse }
func (TunnelAuth) Type() uint16           { return TypeTunnelAuth }
func (TunnelAuthResponse) Type() uint16   { return TypeTunnelAuthResponse }
func (ChannelCreate) Type() uint16        { return TypeChannelCreate }
func (ChannelResponse) Type() uint16      { return TypeChannelResponse }
func (Data) Type() uint16                 { return TypeData }
func (Keepalive) Type() uint16            { return TypeKeepalive }
func (CloseChannel) Type() uint16         { return TypeCloseChannel }
func (CloseChannelResponse) Type() uint16 { return TypeCloseChannelResponse }
func (u Unknown) Type() uint16            { return u.T }

// ReadPacket reads one packet from r, which is read as a byte stream
// across any chunk boundaries. A packet shorter than its header, longer
// than MaxPacket, or whose body does not hold its fields is an error that
// wraps ErrPacket; a data packet's length must agree with its header. A
// type outside design 0013 D8 is returned as Unknown.
func ReadPacket(r io.Reader) (Packet, error) {
	var h [headerSize]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, err
	}
	typ := binary.LittleEndian.Uint16(h[:])
	n := binary.LittleEndian.Uint32(h[4:])
	if n < headerSize || n > MaxPacket {
		return nil, packetErr("type 0x%02x with length %d", typ, n)
	}
	body := make([]byte, n-headerSize)
	if _, err := io.ReadFull(r, body); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return decode(typ, body)
}

// DecodePacket decodes one whole packet, header included.
func DecodePacket(b []byte) (Packet, error) {
	if len(b) < headerSize {
		return nil, packetErr("%d bytes", len(b))
	}
	typ := binary.LittleEndian.Uint16(b)
	n := binary.LittleEndian.Uint32(b[4:])
	if n < headerSize || n > MaxPacket || int(n) != len(b) {
		return nil, packetErr("type 0x%02x with length %d in %d bytes", typ, n, len(b))
	}
	return decode(typ, b[headerSize:])
}

// WritePacket writes p in one Write call.
func WritePacket(w io.Writer, p Packet) error {
	b, err := Encode(p)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

// Encode returns the packet's bytes, header included.
func Encode(p Packet) ([]byte, error) {
	var e enc
	switch p := p.(type) {
	case HandshakeRequest:
		e.u8(p.VerMajor).u8(p.VerMinor).u16(p.ClientVersion).u16(p.ExtendedAuth)
	case HandshakeResponse:
		e.u32(p.ErrorCode).u8(p.VerMajor).u8(p.VerMinor).u16(p.ServerVersion).u16(p.ExtendedAuth)
	case TunnelCreate:
		e.u32(p.Caps).u16(p.FieldsPresent).u16(0)
		if p.FieldsPresent&TunnelCreateFieldPAACookie != 0 {
			e.blob(p.PAACookie)
		}
	case TunnelResponse:
		e.u16(p.ServerVersion).u32(p.StatusCode).u16(p.FieldsPresent).u16(0)
		if p.FieldsPresent&TunnelResponseFieldTunnelID != 0 {
			e.u32(p.TunnelID)
		}
		if p.FieldsPresent&TunnelResponseFieldCaps != 0 {
			e.u32(p.Caps)
		}
		if p.FieldsPresent&TunnelResponseFieldSOHRequest != 0 {
			if len(p.SOHNonce) != 20 {
				return nil, packetErr("statement-of-health nonce of %d bytes", len(p.SOHNonce))
			}
			e.raw(p.SOHNonce).str(p.SOHCert)
		}
		if p.FieldsPresent&TunnelResponseFieldConsentMsg != 0 {
			e.str(p.ConsentMessage)
		}
	case TunnelAuth:
		e.u16(p.FieldsPresent).str(p.ClientName)
		if p.FieldsPresent&TunnelAuthFieldSOH != 0 {
			e.blob(p.SOH)
		}
	case TunnelAuthResponse:
		e.u32(p.ErrorCode).u16(p.FieldsPresent).u16(0)
		if p.FieldsPresent&TunnelAuthResponseFieldRedirFlags != 0 {
			e.u32(p.RedirFlags)
		}
		if p.FieldsPresent&TunnelAuthResponseFieldIdleTimeout != 0 {
			e.u32(p.IdleTimeout)
		}
		if p.FieldsPresent&TunnelAuthResponseFieldSOHResponse != 0 {
			e.blob(p.SOHResponse)
		}
	case ChannelCreate:
		if len(p.Resources) > 255 || len(p.AltResources) > 255 {
			return nil, packetErr("too many resource names")
		}
		e.u8(uint8(len(p.Resources))).u8(uint8(len(p.AltResources))).u16(p.Port).u16(p.Protocol)
		for _, s := range p.Resources {
			e.str(s)
		}
		for _, s := range p.AltResources {
			e.str(s)
		}
	case ChannelResponse:
		e.u32(p.ErrorCode).u16(p.FieldsPresent).u16(0)
		if p.FieldsPresent&ChannelResponseFieldChannelID != 0 {
			e.u32(p.ChannelID)
		}
		if p.FieldsPresent&ChannelResponseFieldUDPPort != 0 {
			e.u16(p.UDPPort)
		}
		if p.FieldsPresent&ChannelResponseFieldAuthnCookie != 0 {
			e.blob(p.AuthnCookie)
		}
	case Data:
		if len(p.Payload) > MaxDataPayload {
			return nil, packetErr("data payload of %d bytes", len(p.Payload))
		}
		e.blob(p.Payload)
	case Keepalive:
	case CloseChannel:
		e.u32(p.Status)
	case CloseChannelResponse:
		e.u32(p.Status)
	case Unknown:
		e.raw(p.Body)
	default:
		return nil, packetErr("unknown packet %T", p)
	}
	if e.err != nil {
		return nil, e.err
	}
	n := headerSize + len(e.b)
	if n > MaxPacket {
		return nil, packetErr("packet of %d bytes", n)
	}
	out := make([]byte, headerSize, n)
	binary.LittleEndian.PutUint16(out, p.Type())
	binary.LittleEndian.PutUint32(out[4:], uint32(n))
	return append(out, e.b...), nil
}

// decode decodes a packet body. Fixed fields must be present; bytes after
// the last field are ignored, because a server's close packet may carry
// more than its status, except in a data packet, whose length must match.
func decode(typ uint16, body []byte) (Packet, error) {
	d := dec{b: body}
	var p Packet
	switch typ {
	case TypeHandshakeRequest:
		p = HandshakeRequest{VerMajor: d.u8(), VerMinor: d.u8(), ClientVersion: d.u16(), ExtendedAuth: d.u16()}
	case TypeHandshakeResponse:
		p = HandshakeResponse{ErrorCode: d.u32(), VerMajor: d.u8(), VerMinor: d.u8(), ServerVersion: d.u16(), ExtendedAuth: d.u16()}
	case TypeTunnelCreate:
		t := TunnelCreate{Caps: d.u32(), FieldsPresent: d.u16()}
		d.u16()
		if t.FieldsPresent&TunnelCreateFieldPAACookie != 0 {
			t.PAACookie = d.blob()
		}
		p = t
	case TypeTunnelResponse:
		t := TunnelResponse{ServerVersion: d.u16(), StatusCode: d.u32(), FieldsPresent: d.u16()}
		d.u16()
		if t.FieldsPresent&TunnelResponseFieldTunnelID != 0 {
			t.TunnelID = d.u32()
		}
		if t.FieldsPresent&TunnelResponseFieldCaps != 0 {
			t.Caps = d.u32()
		}
		if t.FieldsPresent&TunnelResponseFieldSOHRequest != 0 {
			t.SOHNonce = d.raw(20)
			t.SOHCert = d.str()
		}
		if t.FieldsPresent&TunnelResponseFieldConsentMsg != 0 {
			t.ConsentMessage = d.str()
		}
		p = t
	case TypeTunnelAuth:
		t := TunnelAuth{FieldsPresent: d.u16(), ClientName: d.str()}
		if t.FieldsPresent&TunnelAuthFieldSOH != 0 {
			t.SOH = d.blob()
		}
		p = t
	case TypeTunnelAuthResponse:
		t := TunnelAuthResponse{ErrorCode: d.u32(), FieldsPresent: d.u16()}
		d.u16()
		if t.FieldsPresent&TunnelAuthResponseFieldRedirFlags != 0 {
			t.RedirFlags = d.u32()
		}
		if t.FieldsPresent&TunnelAuthResponseFieldIdleTimeout != 0 {
			t.IdleTimeout = d.u32()
		}
		if t.FieldsPresent&TunnelAuthResponseFieldSOHResponse != 0 {
			t.SOHResponse = d.blob()
		}
		p = t
	case TypeChannelCreate:
		nr, na := d.u8(), d.u8()
		c := ChannelCreate{Port: d.u16(), Protocol: d.u16()}
		for range nr {
			c.Resources = append(c.Resources, d.str())
		}
		for range na {
			c.AltResources = append(c.AltResources, d.str())
		}
		p = c
	case TypeChannelResponse:
		c := ChannelResponse{ErrorCode: d.u32(), FieldsPresent: d.u16()}
		d.u16()
		if c.FieldsPresent&ChannelResponseFieldChannelID != 0 {
			c.ChannelID = d.u32()
		}
		if c.FieldsPresent&ChannelResponseFieldUDPPort != 0 {
			c.UDPPort = d.u16()
		}
		if c.FieldsPresent&ChannelResponseFieldAuthnCookie != 0 {
			c.AuthnCookie = d.blob()
		}
		p = c
	case TypeData:
		n := int(d.u16())
		if d.err == nil && n != len(d.b) {
			return nil, packetErr("data length %d in a body of %d bytes", n, len(body))
		}
		p = Data{Payload: d.raw(n)}
	case TypeKeepalive:
		p = Keepalive{}
	case TypeCloseChannel:
		p = CloseChannel{Status: d.u32()}
	case TypeCloseChannelResponse:
		p = CloseChannelResponse{Status: d.u32()}
	default:
		return Unknown{T: typ, Body: body}, nil
	}
	if d.err != nil {
		return nil, packetErr("type 0x%02x: %v", typ, d.err)
	}
	return p, nil
}

// enc appends little-endian fields.
type enc struct {
	b   []byte
	err error
}

func (e *enc) u8(v uint8) *enc   { e.b = append(e.b, v); return e }
func (e *enc) u16(v uint16) *enc { e.b = binary.LittleEndian.AppendUint16(e.b, v); return e }
func (e *enc) u32(v uint32) *enc { e.b = binary.LittleEndian.AppendUint32(e.b, v); return e }
func (e *enc) raw(v []byte) *enc { e.b = append(e.b, v...); return e }

// blob writes a 2-byte byte count and the bytes.
func (e *enc) blob(v []byte) *enc {
	if len(v) > 0xffff {
		e.err = packetErr("field of %d bytes", len(v))
		return e
	}
	return e.u16(uint16(len(v))).raw(v)
}

// str writes HTTP_UNICODE_STRING: a 2-byte byte count and UTF-16LE with
// the terminating zero, which the count includes (design 0013 D8).
func (e *enc) str(s string) *enc {
	u := append(utf16.Encode([]rune(s)), 0)
	b := make([]byte, 2*len(u))
	for i, v := range u {
		binary.LittleEndian.PutUint16(b[2*i:], v)
	}
	return e.blob(b)
}

// dec reads little-endian fields and records the first shortfall.
type dec struct {
	b   []byte
	err error
}

var errShort = errors.New("body too short")

func (d *dec) take(n int) []byte {
	if d.err != nil {
		return nil
	}
	if n > len(d.b) {
		d.err = errShort
		return nil
	}
	v := d.b[:n]
	d.b = d.b[n:]
	return v
}

func (d *dec) u8() uint8 {
	if v := d.take(1); v != nil {
		return v[0]
	}
	return 0
}

func (d *dec) u16() uint16 {
	if v := d.take(2); v != nil {
		return binary.LittleEndian.Uint16(v)
	}
	return 0
}

func (d *dec) u32() uint32 {
	if v := d.take(4); v != nil {
		return binary.LittleEndian.Uint32(v)
	}
	return 0
}

func (d *dec) raw(n int) []byte {
	v := d.take(n)
	if v == nil {
		return nil
	}
	return append([]byte(nil), v...)
}

func (d *dec) blob() []byte { return d.raw(int(d.u16())) }

// str reads HTTP_UNICODE_STRING; one terminating zero is dropped.
func (d *dec) str() string {
	b := d.blob()
	if d.err != nil {
		return ""
	}
	if len(b)%2 != 0 {
		d.err = errors.New("odd length of a Unicode string")
		return ""
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	if n := len(u); n > 0 && u[n-1] == 0 {
		u = u[:n-1]
	}
	return string(utf16.Decode(u))
}
