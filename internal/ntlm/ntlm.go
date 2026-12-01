// Package ntlm builds and parses the NTLM messages of HTTP authentication
// (MS-NLMP 2.2) for the RD Gateway (design 0013 D6, D17). The server side
// answers a NEGOTIATE with a CHALLENGE built like a Windows server's and
// parses the AUTHENTICATE without verifying it: the RD Gateway accepts any
// credentials. The client side builds NEGOTIATE and NTLMv2 AUTHENTICATE
// messages, for the test client and a later opener. The package performs
// no I/O and keeps no state.
package ntlm

import (
	"bytes"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/rc4"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf16"

	"golang.org/x/crypto/md4"
)

// Negotiate flags (MS-NLMP 2.2.2.5).
const (
	FlagUnicode                 uint32 = 0x00000001
	FlagOEM                     uint32 = 0x00000002
	FlagRequestTarget           uint32 = 0x00000004
	FlagSign                    uint32 = 0x00000010
	FlagSeal                    uint32 = 0x00000020
	FlagDatagram                uint32 = 0x00000040
	FlagLMKey                   uint32 = 0x00000080
	FlagNTLM                    uint32 = 0x00000200
	FlagAnonymous               uint32 = 0x00000800
	FlagOEMDomainSupplied       uint32 = 0x00001000
	FlagOEMWorkstationSupplied  uint32 = 0x00002000
	FlagAlwaysSign              uint32 = 0x00008000
	FlagTargetTypeDomain        uint32 = 0x00010000
	FlagTargetTypeServer        uint32 = 0x00020000
	FlagExtendedSessionSecurity uint32 = 0x00080000
	FlagIdentify                uint32 = 0x00100000
	FlagRequestNonNTSessionKey  uint32 = 0x00400000
	FlagTargetInfo              uint32 = 0x00800000
	FlagVersion                 uint32 = 0x02000000
	Flag128                     uint32 = 0x20000000
	FlagKeyExch                 uint32 = 0x40000000
	Flag56                      uint32 = 0x80000000
)

// challengeAlways are the flags of every CHALLENGE, and challengeEcho the
// flags it carries only when the NEGOTIATE asked for them (design 0013
// D6). Every other bit, NEGOTIATE_IDENTIFY, NEGOTIATE_DATAGRAM,
// NEGOTIATE_LM_KEY, the OEM flags, and the reserved bits included, is
// never set.
const (
	challengeAlways = FlagUnicode | FlagRequestTarget | FlagNTLM | FlagAlwaysSign | FlagTargetTypeServer | FlagTargetInfo
	challengeEcho   = FlagExtendedSessionSecurity | FlagVersion | Flag128 | Flag56 | FlagKeyExch | FlagSign | FlagSeal
)

// AV pair identifiers of TargetInfo (MS-NLMP 2.2.2.1).
const (
	AvEOL             uint16 = 0
	AvNbComputerName  uint16 = 1
	AvNbDomainName    uint16 = 2
	AvDNSComputerName uint16 = 3
	AvDNSDomainName   uint16 = 4
	AvDNSTreeName     uint16 = 5
	AvFlags           uint16 = 6
	AvTimestamp       uint16 = 7
)

// Message types (MS-NLMP 2.2.1).
const (
	TypeNegotiate    uint32 = 1
	TypeChallenge    uint32 = 2
	TypeAuthenticate uint32 = 3
)

// The version field of messages that negotiate it: Windows 10.0 with NTLM
// revision 15 (design 0013 D6). The build number stays 0.
var version = [8]byte{10, 0, 0, 0, 0, 0, 0, 15}

var signature = []byte("NTLMSSP\x00")

// ErrMalformed is wrapped by every parse error.
var ErrMalformed = errors.New("malformed NTLM message")

func malformed(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrMalformed, fmt.Sprintf(format, args...))
}

// MessageType returns the type of an NTLM message: TypeNegotiate,
// TypeChallenge, TypeAuthenticate, or another value. It fails when b is
// not an NTLM message at all.
func MessageType(b []byte) (uint32, error) {
	if len(b) < 12 || !bytes.Equal(b[:8], signature) {
		return 0, malformed("no NTLMSSP signature")
	}
	return binary.LittleEndian.Uint32(b[8:12]), nil
}

// Negotiate is a parsed NEGOTIATE message; only its flags matter here.
type Negotiate struct{ Flags uint32 }

// Challenge is a CHALLENGE message.
type Challenge struct {
	Flags           uint32
	ServerChallenge [8]byte
	// TargetName is the server's target name as sent.
	TargetName string
	// TargetInfo is the AV pair list, ending with MsvAvEOL.
	TargetInfo []byte
}

// Authenticate is a parsed AUTHENTICATE message. Nothing in it is
// verified, and its contents are personal data: they stay in memory and
// are never logged (design 0013 D6, D15).
type Authenticate struct {
	Flags                     uint32
	User, Domain, Workstation string
	LMResponse, NTResponse    []byte
}

// ChallengeOptions are the server's names, clock, and randomness.
type ChallengeOptions struct {
	// NetBIOSName fills MsvAvNbComputerName, MsvAvNbDomainName, and the
	// target name; DNSName fills both DNS pairs.
	NetBIOSName, DNSName string
	Now                  time.Time
	// Rand supplies the server challenge; nil means crypto/rand.
	Rand io.Reader
}

// NetBIOSName returns the NetBIOS name for an instance name: upper case,
// cut to 15 characters, such as CUTTLE-GATEWAY (design 0013 D6). An empty
// name gives CUTTLE, so that the names in TargetInfo are never empty.
func NetBIOSName(name string) string {
	n := strings.ToUpper(name)
	if len(n) > 15 {
		n = n[:15]
	}
	if n == "" {
		n = "CUTTLE"
	}
	return n
}

// ParseNegotiate parses a NEGOTIATE message.
func ParseNegotiate(b []byte) (Negotiate, error) {
	t, err := MessageType(b)
	if err != nil {
		return Negotiate{}, err
	}
	if t != TypeNegotiate {
		return Negotiate{}, malformed("message type %d, not NEGOTIATE", t)
	}
	if len(b) < 16 {
		return Negotiate{}, malformed("NEGOTIATE of %d bytes", len(b))
	}
	return Negotiate{Flags: binary.LittleEndian.Uint32(b[12:16])}, nil
}

// ChallengeFlags returns the flags of the CHALLENGE for a NEGOTIATE with
// flags n: the flags of every CHALLENGE, and those of signing, sealing,
// key strength, key exchange, extended session security, and the version
// that the NEGOTIATE asked for (design 0013 D6). For FreeRDP's 0xE20882B7
// it returns 0xE28A8235.
func ChallengeFlags(n uint32) uint32 { return challengeAlways | (n & challengeEcho) }

// NewChallenge builds the CHALLENGE for n like a Windows server's: the
// flags of ChallengeFlags, a random server challenge, the NetBIOS name as
// target name, and a TargetInfo with both NetBIOS names, both DNS names, a
// timestamp, and the end marker (design 0013 D6). It returns the message
// and its encoding.
func NewChallenge(n Negotiate, o ChallengeOptions) (Challenge, []byte, error) {
	r := o.Rand
	if r == nil {
		r = rand.Reader
	}
	c := Challenge{Flags: ChallengeFlags(n.Flags), TargetName: o.NetBIOSName}
	if _, err := io.ReadFull(r, c.ServerChallenge[:]); err != nil {
		return Challenge{}, nil, err
	}
	nb := utf16le(o.NetBIOSName)
	dns := utf16le(o.DNSName)
	var ti []byte
	ti = appendAV(ti, AvNbDomainName, nb)
	ti = appendAV(ti, AvNbComputerName, nb)
	ti = appendAV(ti, AvDNSDomainName, dns)
	ti = appendAV(ti, AvDNSComputerName, dns)
	var ts [8]byte
	binary.LittleEndian.PutUint64(ts[:], Filetime(o.Now))
	ti = appendAV(ti, AvTimestamp, ts[:])
	ti = appendAV(ti, AvEOL, nil)
	c.TargetInfo = ti

	const header = 56
	b := make([]byte, header, header+len(nb)+len(ti))
	copy(b, signature)
	binary.LittleEndian.PutUint32(b[8:], TypeChallenge)
	putFields(b[12:], len(nb), header)
	binary.LittleEndian.PutUint32(b[20:], c.Flags)
	copy(b[24:32], c.ServerChallenge[:])
	putFields(b[40:], len(ti), header+len(nb))
	if c.Flags&FlagVersion != 0 {
		copy(b[48:56], version[:])
	}
	b = append(b, nb...)
	b = append(b, ti...)
	return c, b, nil
}

// ParseChallenge parses a CHALLENGE message, for a client.
func ParseChallenge(b []byte) (Challenge, error) {
	t, err := MessageType(b)
	if err != nil {
		return Challenge{}, err
	}
	if t != TypeChallenge {
		return Challenge{}, malformed("message type %d, not CHALLENGE", t)
	}
	if len(b) < 48 {
		return Challenge{}, malformed("CHALLENGE of %d bytes", len(b))
	}
	c := Challenge{Flags: binary.LittleEndian.Uint32(b[20:24])}
	copy(c.ServerChallenge[:], b[24:32])
	name, err := field(b, 12, "target name")
	if err != nil {
		return Challenge{}, err
	}
	c.TargetName = decodeString(name, c.Flags)
	ti, err := field(b, 40, "target info")
	if err != nil {
		return Challenge{}, err
	}
	if _, err := ParseAVPairs(ti); err != nil {
		return Challenge{}, err
	}
	c.TargetInfo = bytes.Clone(ti)
	return c, nil
}

// ParseAuthenticate parses an AUTHENTICATE message: its flags, the user,
// domain, and workstation names, and the LM and NT responses. Every
// payload field must lie inside the message; the LM response may be empty
// or zeros, and the MIC, the version, and the session key are ignored
// (design 0013 D6).
func ParseAuthenticate(b []byte) (Authenticate, error) {
	t, err := MessageType(b)
	if err != nil {
		return Authenticate{}, err
	}
	if t != TypeAuthenticate {
		return Authenticate{}, malformed("message type %d, not AUTHENTICATE", t)
	}
	if len(b) < 64 {
		return Authenticate{}, malformed("AUTHENTICATE of %d bytes", len(b))
	}
	a := Authenticate{Flags: binary.LittleEndian.Uint32(b[60:64])}
	var fields [6][]byte
	for i, name := range []string{"LM response", "NT response", "domain", "user", "workstation", "session key"} {
		if fields[i], err = field(b, 12+8*i, name); err != nil {
			return Authenticate{}, err
		}
	}
	a.LMResponse, a.NTResponse = bytes.Clone(fields[0]), bytes.Clone(fields[1])
	if a.Flags&FlagUnicode != 0 {
		for _, f := range fields[2:5] {
			if len(f)%2 != 0 {
				return Authenticate{}, malformed("odd length of a Unicode name")
			}
		}
	}
	a.Domain = decodeString(fields[2], a.Flags)
	a.User = decodeString(fields[3], a.Flags)
	a.Workstation = decodeString(fields[4], a.Flags)
	return a, nil
}

// AVPair is one entry of TargetInfo.
type AVPair struct {
	ID    uint16
	Value []byte
}

// ParseAVPairs parses a TargetInfo list. It must end with MsvAvEOL, and
// every pair must lie inside it.
func ParseAVPairs(b []byte) ([]AVPair, error) {
	var out []AVPair
	for {
		if len(b) < 4 {
			return nil, malformed("target info without its end marker")
		}
		id, n := binary.LittleEndian.Uint16(b), int(binary.LittleEndian.Uint16(b[2:]))
		b = b[4:]
		if n > len(b) {
			return nil, malformed("target info pair beyond its end")
		}
		out = append(out, AVPair{ID: id, Value: b[:n]})
		b = b[n:]
		if id == AvEOL {
			return out, nil
		}
	}
}

// field returns the payload that the 8-byte field descriptor at off of b
// names, refusing one that lies outside b.
func field(b []byte, off int, name string) ([]byte, error) {
	n := int(binary.LittleEndian.Uint16(b[off:]))
	at := int64(binary.LittleEndian.Uint32(b[off+4:]))
	if n == 0 {
		return nil, nil
	}
	if at > int64(len(b)) || int64(n) > int64(len(b))-at {
		return nil, malformed("%s outside the message", name)
	}
	return b[at : at+int64(n)], nil
}

func putFields(b []byte, n, at int) {
	binary.LittleEndian.PutUint16(b, uint16(n))
	binary.LittleEndian.PutUint16(b[2:], uint16(n))
	binary.LittleEndian.PutUint32(b[4:], uint32(at))
}

func appendAV(b []byte, id uint16, v []byte) []byte {
	b = binary.LittleEndian.AppendUint16(b, id)
	b = binary.LittleEndian.AppendUint16(b, uint16(len(v)))
	return append(b, v...)
}

// decodeString decodes a name in the encoding that flags select: UTF-16LE
// with NEGOTIATE_UNICODE, and otherwise the OEM bytes as they are.
func decodeString(b []byte, flags uint32) string {
	if flags&FlagUnicode == 0 {
		return string(b)
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}

func utf16le(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, 2*len(u))
	for i, v := range u {
		binary.LittleEndian.PutUint16(b[2*i:], v)
	}
	return b
}

// Filetime returns t as a Windows FILETIME: 100-nanosecond intervals since
// 1601-01-01 UTC.
func Filetime(t time.Time) uint64 {
	const epochDelta = 116444736000000000 // 1601-01-01 to 1970-01-01 in 100 ns
	return uint64(t.UnixNano()/100) + epochDelta
}

// NTHash returns MD4 of the UTF-16LE password, the NT one-way function of
// MS-NLMP 3.3.1.
func NTHash(password string) [16]byte {
	h := md4.New()
	h.Write(utf16le(password))
	var out [16]byte
	copy(out[:], h.Sum(nil))
	return out
}

// NewNegotiate builds a NEGOTIATE message with flags and no domain or
// workstation; with NEGOTIATE_VERSION it carries the version field.
func NewNegotiate(flags uint32) []byte {
	b := make([]byte, 32, 40)
	copy(b, signature)
	binary.LittleEndian.PutUint32(b[8:], TypeNegotiate)
	binary.LittleEndian.PutUint32(b[12:], flags)
	putFields(b[16:], 0, 32)
	putFields(b[24:], 0, 32)
	if flags&FlagVersion != 0 {
		b = append(b, version[:]...)
		putFields(b[16:], 0, 40)
		putFields(b[24:], 0, 40)
	}
	return b
}

// NewAuthenticate builds the NTLMv2 AUTHENTICATE that answers c for the
// account (MS-NLMP 3.1.5.1.2): the NT response with the server's
// TargetInfo and its timestamp, or now when it has none, a zero LM
// response when the timestamp came from the server and an LMv2 response
// otherwise, and with NEGOTIATE_KEY_EXCH an encrypted random session key.
// An empty user and password give an anonymous message. The MIC field is
// zero: TargetInfo does not announce one.
func NewAuthenticate(c Challenge, user, domain, password, workstation string, now time.Time, rnd io.Reader) ([]byte, error) {
	if rnd == nil {
		rnd = rand.Reader
	}
	flags := c.Flags &^ (FlagTargetTypeServer | FlagTargetTypeDomain | FlagTargetInfo)
	flags |= FlagUnicode
	var lm, nt, key []byte
	if user == "" && password == "" {
		flags |= FlagAnonymous
		lm = []byte{0}
	} else {
		var cc [8]byte
		if _, err := io.ReadFull(rnd, cc[:]); err != nil {
			return nil, err
		}
		ts, fromServer := timestampOf(c.TargetInfo)
		if !fromServer {
			ts = Filetime(now)
		}
		hash := NTHash(password)
		r := v2Responses(hash, user, domain, c.ServerChallenge, cc, ts, c.TargetInfo)
		nt = r.nt
		lm = r.lm
		if fromServer {
			lm = make([]byte, 24)
		}
		if flags&FlagKeyExch != 0 {
			exported := make([]byte, 16)
			if _, err := io.ReadFull(rnd, exported); err != nil {
				return nil, err
			}
			ciph, err := rc4.NewCipher(r.sessionBaseKey[:])
			if err != nil {
				return nil, err
			}
			key = make([]byte, 16)
			ciph.XORKeyStream(key, exported)
		}
	}
	d, u, w := utf16le(domain), utf16le(user), utf16le(workstation)
	const header = 88 // fields, flags, version, and MIC
	b := make([]byte, header)
	copy(b, signature)
	binary.LittleEndian.PutUint32(b[8:], TypeAuthenticate)
	at := header
	for i, p := range [][]byte{lm, nt, d, u, w, key} {
		putFields(b[12+8*i:], len(p), at)
		at += len(p)
	}
	binary.LittleEndian.PutUint32(b[60:], flags)
	if flags&FlagVersion != 0 {
		copy(b[64:72], version[:])
	}
	for _, p := range [][]byte{lm, nt, d, u, w, key} {
		b = append(b, p...)
	}
	return b, nil
}

// timestampOf returns the MsvAvTimestamp of a TargetInfo, if any.
func timestampOf(ti []byte) (uint64, bool) {
	pairs, err := ParseAVPairs(ti)
	if err != nil {
		return 0, false
	}
	for _, p := range pairs {
		if p.ID == AvTimestamp && len(p.Value) == 8 {
			return binary.LittleEndian.Uint64(p.Value), true
		}
	}
	return 0, false
}

// v2 holds the NTLMv2 results of MS-NLMP 3.3.2.
type v2 struct {
	responseKeyNT  [16]byte
	ntProof        [16]byte
	nt, lm         []byte
	sessionBaseKey [16]byte
}

// v2Responses computes the NTLMv2 responses of MS-NLMP 3.3.2 for the NT
// hash of the password, the user and domain as sent, the server and client
// challenges, the timestamp, and the server's TargetInfo.
func v2Responses(hash [16]byte, user, domain string, server, client [8]byte, ts uint64, targetInfo []byte) v2 {
	var r v2
	copy(r.responseKeyNT[:], hmacMD5(hash[:], utf16le(strings.ToUpper(user)+domain)))
	temp := []byte{1, 1, 0, 0, 0, 0, 0, 0}
	temp = binary.LittleEndian.AppendUint64(temp, ts)
	temp = append(temp, client[:]...)
	temp = append(temp, 0, 0, 0, 0)
	temp = append(temp, targetInfo...)
	temp = append(temp, 0, 0, 0, 0)
	copy(r.ntProof[:], hmacMD5(r.responseKeyNT[:], server[:], temp))
	r.nt = append(r.ntProof[:len(r.ntProof):len(r.ntProof)], temp...)
	r.lm = append(hmacMD5(r.responseKeyNT[:], server[:], client[:]), client[:]...)
	copy(r.sessionBaseKey[:], hmacMD5(r.responseKeyNT[:], r.ntProof[:]))
	return r
}

func hmacMD5(key []byte, data ...[]byte) []byte {
	h := hmac.New(md5.New, key)
	for _, d := range data {
		h.Write(d)
	}
	return h.Sum(nil)
}
