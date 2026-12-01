package ntlm

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"testing"
	"time"
)

// fixedRand returns the same byte for every read.
type fixedRand byte

func (f fixedRand) Read(b []byte) (int, error) {
	for i := range b {
		b[i] = byte(f)
	}
	return len(b), nil
}

func av(t *testing.T, ti []byte) map[uint16][]byte {
	t.Helper()
	pairs, err := ParseAVPairs(ti)
	if err != nil {
		t.Fatal(err)
	}
	m := map[uint16][]byte{}
	for i, p := range pairs {
		if _, dup := m[p.ID]; dup {
			t.Errorf("pair %d twice", p.ID)
		}
		m[p.ID] = p.Value
		if p.ID == AvEOL && i != len(pairs)-1 {
			t.Error("end marker before the last pair")
		}
	}
	return m
}

// TestNTLMChallenge checks RG1's CHALLENGE (design 0013 D6): FreeRDP's
// NEGOTIATE flags give exactly a Windows server's 0xE28A8235; signing,
// sealing, key strength, key exchange, extended session security, and the
// version are echoed only when asked for; NEGOTIATE_IDENTIFY,
// NEGOTIATE_DATAGRAM (OI-0006 AZ-R3), LM_KEY, OEM, and the reserved bits
// never; TargetInfo holds both NetBIOS names, both DNS names, a timestamp,
// and the end marker; and two challenges differ.
func TestNTLMChallenge(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	opt := ChallengeOptions{NetBIOSName: NetBIOSName("cuttle-gateway"), DNSName: "cuttle-gateway", Now: now}
	if opt.NetBIOSName != "CUTTLE-GATEWAY" {
		t.Fatalf("NetBIOS name %q", opt.NetBIOSName)
	}
	if got := NetBIOSName("a-very-long-instance-name"); got != "A-VERY-LONG-INS" {
		t.Errorf("long name: %q", got)
	}
	if got := ChallengeFlags(0xE20882B7); got != 0xE28A8235 {
		t.Errorf("FreeRDP flags: CHALLENGE %#08x, want 0xE28A8235", got)
	}
	never := FlagIdentify | FlagDatagram | FlagLMKey | FlagOEM | FlagOEMDomainSupplied | FlagOEMWorkstationSupplied |
		FlagAnonymous | FlagRequestNonNTSessionKey | FlagTargetTypeDomain
	reserved := uint32(0x00000008 | 0x00000100 | 0x00000400 | 0x00004000 | 0x00040000 | 0x00200000 | 0x01000000 |
		0x04000000 | 0x08000000 | 0x10000000)
	for _, n := range []uint32{0, 0xE20882B7, 0xFFFFFFFF, FlagDatagram | FlagUnicode | FlagNTLM, FlagIdentify | FlagLMKey | FlagOEM} {
		got := ChallengeFlags(n)
		if got&(never|reserved) != 0 {
			t.Errorf("NEGOTIATE %#08x: CHALLENGE %#08x sets %#08x", n, got, got&(never|reserved))
		}
		if want := challengeAlways; got&want != want {
			t.Errorf("NEGOTIATE %#08x: CHALLENGE %#08x lacks %#08x", n, got, want&^got)
		}
	}
	// A NEGOTIATE with NEGOTIATE_DATAGRAM set, which the CHALLENGE must not
	// echo (OI-0006 AZ-R3).
	if got := ChallengeFlags(0xE20882B7 | FlagDatagram); got != 0xE28A8235 {
		t.Errorf("FreeRDP flags with DATAGRAM: CHALLENGE %#08x, want 0xE28A8235", got)
	}
	// Without signing, sealing, and the version, those bits are clear.
	plain := uint32(FlagUnicode | FlagRequestTarget | FlagNTLM | FlagAlwaysSign | FlagExtendedSessionSecurity)
	if got := ChallengeFlags(plain); got&(FlagSign|FlagSeal|FlagVersion|FlagKeyExch|Flag128|Flag56) != 0 {
		t.Errorf("plain NEGOTIATE: CHALLENGE %#08x", got)
	}

	c, msg, err := NewChallenge(Negotiate{Flags: 0xE20882B7}, opt)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseChallenge(msg)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Flags != 0xE28A8235 || parsed.ServerChallenge != c.ServerChallenge || !bytes.Equal(parsed.TargetInfo, c.TargetInfo) {
		t.Errorf("parsed %+v, built %+v", parsed, c)
	}
	if parsed.TargetName != "CUTTLE-GATEWAY" {
		t.Errorf("target name %q", parsed.TargetName)
	}
	if !bytes.Equal(msg[48:56], []byte{10, 0, 0, 0, 0, 0, 0, 15}) {
		t.Errorf("version % x, want 10.0 revision 15", msg[48:56])
	}
	m := av(t, parsed.TargetInfo)
	for id, want := range map[uint16]string{AvNbComputerName: "CUTTLE-GATEWAY", AvNbDomainName: "CUTTLE-GATEWAY",
		AvDNSComputerName: "cuttle-gateway", AvDNSDomainName: "cuttle-gateway"} {
		if got := decodeString(m[id], FlagUnicode); got != want || len(m[id]) == 0 {
			t.Errorf("pair %d: %q, want %q", id, got, want)
		}
	}
	if ts := m[AvTimestamp]; len(ts) != 8 || binary.LittleEndian.Uint64(ts) != Filetime(now) {
		t.Errorf("timestamp % x", ts)
	}
	if e, ok := m[AvEOL]; !ok || len(e) != 0 {
		t.Error("no end marker")
	}

	// Without the version flag the version field is zero.
	_, msg, _ = NewChallenge(Negotiate{Flags: plain}, opt)
	if !bytes.Equal(msg[48:56], make([]byte, 8)) {
		t.Errorf("version without the flag: % x", msg[48:56])
	}

	c2, _, err := NewChallenge(Negotiate{Flags: 0xE20882B7}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if c2.ServerChallenge == c.ServerChallenge {
		t.Error("two challenges are equal")
	}
	c3, _, _ := NewChallenge(Negotiate{}, ChallengeOptions{NetBIOSName: "X", DNSName: "x", Now: now, Rand: fixedRand(7)})
	if c3.ServerChallenge != [8]byte{7, 7, 7, 7, 7, 7, 7, 7} {
		t.Errorf("injected randomness not used: % x", c3.ServerChallenge)
	}
}

// authMessage builds an AUTHENTICATE with the given LM and NT responses
// and Unicode names.
func authMessage(lm, nt []byte, domain, user, ws string) []byte {
	d, u, w := utf16le(domain), utf16le(user), utf16le(ws)
	b := make([]byte, 88)
	copy(b, signature)
	binary.LittleEndian.PutUint32(b[8:], TypeAuthenticate)
	at := 88
	for i, p := range [][]byte{lm, nt, d, u, w, nil} {
		putFields(b[12+8*i:], len(p), at)
		at += len(p)
	}
	binary.LittleEndian.PutUint32(b[60:], FlagUnicode|FlagNTLM)
	for _, p := range [][]byte{lm, nt, d, u, w} {
		b = append(b, p...)
	}
	return b
}

// TestNTLMParse checks RG1's parsing: AUTHENTICATE messages with an empty
// LM response and with 24 zero bytes parse, with the names as sent; one
// with a field outside the message, a short one, and one with another
// signature or type fail; NEGOTIATE messages parse their flags.
func TestNTLMParse(t *testing.T) {
	nt := bytes.Repeat([]byte{0xab}, 48)
	for name, lm := range map[string][]byte{"empty LM": nil, "zero LM": make([]byte, 24)} {
		a, err := ParseAuthenticate(authMessage(lm, nt, "PC1", "user", "WS"))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if a.User != "user" || a.Domain != "PC1" || a.Workstation != "WS" || !bytes.Equal(a.NTResponse, nt) || len(a.LMResponse) != len(lm) {
			t.Errorf("%s: %+v", name, a)
		}
	}
	// Anonymous: no NT response, no names.
	if a, err := ParseAuthenticate(authMessage([]byte{0}, nil, "", "", "")); err != nil || a.User != "" {
		t.Errorf("anonymous: %+v, %v", a, err)
	}
	good := authMessage(nil, nt, "PC1", "user", "WS")
	for name, mutate := range map[string]func([]byte) []byte{
		"NT response offset outside": func(b []byte) []byte {
			binary.LittleEndian.PutUint32(b[24:], uint32(len(b)))
			return b
		},
		"user length beyond the end": func(b []byte) []byte {
			binary.LittleEndian.PutUint16(b[36:], 0x7fff)
			return b
		},
		"huge offset": func(b []byte) []byte {
			binary.LittleEndian.PutUint32(b[48:], 0xffffffff)
			return b
		},
		"odd Unicode name":   func(b []byte) []byte { binary.LittleEndian.PutUint16(b[36:], 3); return b },
		"short":              func(b []byte) []byte { return b[:60] },
		"wrong signature":    func(b []byte) []byte { b[0] = 'X'; return b },
		"NEGOTIATE type":     func(b []byte) []byte { binary.LittleEndian.PutUint32(b[8:], TypeNegotiate); return b },
		"not even a message": func([]byte) []byte { return []byte("xx") },
	} {
		_, err := ParseAuthenticate(mutate(bytes.Clone(good)))
		if !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: %v, want ErrMalformed", name, err)
		}
	}

	n, err := ParseNegotiate(NewNegotiate(0xE20882B7))
	if err != nil || n.Flags != 0xE20882B7 {
		t.Errorf("NEGOTIATE: %+v, %v", n, err)
	}
	if len(NewNegotiate(0xE20882B7)) != 40 || len(NewNegotiate(FlagNTLM)) != 32 {
		t.Error("NEGOTIATE length")
	}
	for name, b := range map[string][]byte{
		"short":          NewNegotiate(0)[:14],
		"AUTHENTICATE":   good,
		"no signature":   []byte("NTLMSSQ\x00\x01\x00\x00\x00\x00\x00\x00\x00"),
		"SPNEGO wrapper": {0x60, 0x28, 0x06, 0x06},
	} {
		if _, err := ParseNegotiate(b); !errors.Is(err, ErrMalformed) {
			t.Errorf("NEGOTIATE %s: %v", name, err)
		}
	}
	if typ, err := MessageType(good); err != nil || typ != TypeAuthenticate {
		t.Errorf("MessageType: %d, %v", typ, err)
	}
	if _, err := ParseAVPairs([]byte{1, 0, 2, 0, 'a', 0}); !errors.Is(err, ErrMalformed) {
		t.Errorf("target info without EOL: %v", err)
	}
	if _, err := ParseAVPairs([]byte{1, 0, 9, 0, 'a', 0}); !errors.Is(err, ErrMalformed) {
		t.Errorf("target info pair beyond its end: %v", err)
	}
}

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestNTLMv2 checks the client's NTLMv2 computation against the test
// vectors of MS-NLMP 4.2.4, and that a built AUTHENTICATE parses with the
// names it carries and the server's timestamp.
func TestNTLMv2(t *testing.T) {
	var server, client [8]byte
	copy(server[:], unhex(t, "0123456789abcdef"))
	copy(client[:], unhex(t, "aaaaaaaaaaaaaaaa"))
	var ti []byte
	ti = appendAV(ti, AvNbDomainName, utf16le("Domain"))
	ti = appendAV(ti, AvNbComputerName, utf16le("Server"))
	ti = appendAV(ti, AvEOL, nil)
	r := v2Responses(NTHash("Password"), "User", "Domain", server, client, 0, ti)
	for name, c := range map[string]struct {
		got  []byte
		want string
	}{
		"NTOWFv2":          {r.responseKeyNT[:], "0c868a403bfd7a93a3001ef22ef02e3f"},
		"NTProofStr":       {r.ntProof[:], "68cd0ab851e51c96aabc927bebef6a1c"},
		"LMv2 response":    {r.lm, "86c35097ac9cec102554764a57cccc19aaaaaaaaaaaaaaaa"},
		"session base key": {r.sessionBaseKey[:], "8de40ccadbc14a82f15cb0ad0de95ca3"},
	} {
		if got := hex.EncodeToString(c.got); got != c.want {
			t.Errorf("%s %s, want %s", name, got, c.want)
		}
	}

	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	ch, _, err := NewChallenge(Negotiate{Flags: 0xE20882B7}, ChallengeOptions{NetBIOSName: "GW", DNSName: "gw", Now: now})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := NewAuthenticate(ch, "user", ".", "secret", "WS1", now.Add(time.Hour), nil)
	if err != nil {
		t.Fatal(err)
	}
	a, err := ParseAuthenticate(msg)
	if err != nil {
		t.Fatal(err)
	}
	if a.User != "user" || a.Domain != "." || a.Workstation != "WS1" || !bytes.Equal(a.LMResponse, make([]byte, 24)) {
		t.Errorf("parsed %+v", a)
	}
	// The blob carries the server's timestamp and TargetInfo.
	if got := binary.LittleEndian.Uint64(a.NTResponse[24:32]); got != Filetime(now) {
		t.Errorf("timestamp %d, want the server's %d", got, Filetime(now))
	}
	if !bytes.Contains(a.NTResponse, ch.TargetInfo) {
		t.Error("NT response without the server's TargetInfo")
	}
	anon, err := NewAuthenticate(ch, "", "", "", "", now, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a, err := ParseAuthenticate(anon); err != nil || a.Flags&FlagAnonymous == 0 || len(a.NTResponse) != 0 {
		t.Errorf("anonymous: %+v, %v", a, err)
	}
}
