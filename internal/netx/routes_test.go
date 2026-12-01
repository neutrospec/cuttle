package netx

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/iface"
)

// rtSA is one sockaddr of a canned routing message and its RTA_ bit.
type rtSA struct {
	bit uint32
	b   []byte
}

// rtReply builds a canned RTM_GET reply as darwin's kernel writes it:
// rt_msghdr with the flags, rtm_index, pid, seq, and errno, then the
// sockaddrs in RTAX order, each padded to 4 bytes, a zero-length one
// taking 4 bytes.
func rtReply(flags uint32, index int, errno int32, sas ...rtSA) []byte {
	var addrs uint32
	var body []byte
	for _, sa := range sas {
		addrs |= sa.bit
		step := sockaddrAlign
		if len(sa.b) > 0 {
			step = (len(sa.b) + sockaddrAlign - 1) &^ (sockaddrAlign - 1)
		}
		padded := make([]byte, step)
		copy(padded, sa.b)
		body = append(body, padded...)
	}
	msg := make([]byte, rtMsghdrSize+len(body))
	binary.NativeEndian.PutUint16(msg[0:2], uint16(len(msg)))
	msg[2], msg[3] = rtmVersion, rtmGet
	binary.NativeEndian.PutUint16(msg[4:6], uint16(index))
	binary.NativeEndian.PutUint32(msg[8:12], flags)
	binary.NativeEndian.PutUint32(msg[12:16], addrs)
	binary.NativeEndian.PutUint32(msg[16:20], 4242)
	binary.NativeEndian.PutUint32(msg[20:24], 1)
	binary.NativeEndian.PutUint32(msg[24:28], uint32(errno))
	copy(msg[rtMsghdrSize:], body)
	return msg
}

func dst(a string) rtSA { return rtSA{rtaDst, sockaddrOf(netip.MustParseAddr(a))} }
func gw(a string) rtSA  { return rtSA{rtaGateway, sockaddrOf(netip.MustParseAddr(a))} }

// gw6 is an IPv6 gateway with sin6_scope_id set, and gwEmbedded one in
// the kernel's embedded-scope form: the interface index in bytes 2 and 3
// of a link-local address, with sin6_scope_id 0.
func gw6(a string, scope uint32) rtSA {
	b := sockaddrOf(netip.MustParseAddr(a))
	binary.NativeEndian.PutUint32(b[24:28], scope)
	return rtSA{rtaGateway, b}
}

func gwEmbedded(a string, index uint16) rtSA {
	b := sockaddrOf(netip.MustParseAddr(a))
	binary.BigEndian.PutUint16(b[10:12], index)
	return rtSA{rtaGateway, b}
}

// gwLink is a link-layer gateway (sockaddr_dl) of interface index, as on
// an on-link clone or a subnet route.
func gwLink(index uint16) rtSA {
	b := make([]byte, 20)
	b[0], b[1] = 20, 18 // AF_LINK
	binary.NativeEndian.PutUint16(b[2:4], index)
	b[4], b[6] = 6, 6
	copy(b[8:14], []byte{0, 0, 0x5e, 0, 0x53, 0x0a})
	return rtSA{rtaGateway, b}
}

// mask returns a netmask sockaddr as the kernel compacts it: sa_len
// covers only the bytes up to the last nonzero one, and a zero mask has
// sa_len 0.
func mask(p string) rtSA {
	pr := netip.MustParsePrefix(p)
	full := sockaddrOf(pr.Addr())
	off := 4
	if pr.Addr().Is6() {
		off = 8
	}
	for i := 0; i < pr.Bits(); i++ {
		full[off+i/8] |= 0x80 >> (i % 8)
	}
	n := len(full)
	for n > off && full[n-1] == 0 {
		n--
	}
	if n == off {
		return rtSA{rtaNetmask, nil}
	}
	b := full[:n]
	b[0] = byte(n)
	return rtSA{rtaNetmask, b}
}

// zeroMaskFull is a zero netmask written at its full length.
func zeroMaskFull(a string) rtSA {
	b := sockaddrOf(netip.MustParseAddr(a))
	clear(b[2:])
	return rtSA{rtaNetmask, b}
}

const (
	upGatewayStatic = 0x1 | rtfGateway | 0x800 // RTF_UP, RTF_GATEWAY, RTF_STATIC
	gatewayClone    = 0x1 | rtfGateway | rtfHost | rtfWasCloned | rtfIfscope
	onLinkClone     = 0x1 | rtfHost | rtfLLInfo | rtfWasCloned | rtfIfscope
)

// cannedGet answers routeOf's queries with canned replies and counts them.
type cannedGet struct {
	addr, def []byte
	addrErr   error
	defErr    error
	calls     []string
}

func (c *cannedGet) get(a netip.Addr, def bool) ([]byte, error) {
	if def {
		c.calls = append(c.calls, "default")
		return c.def, c.defErr
	}
	c.calls = append(c.calls, a.String())
	return c.addr, c.addrErr
}

// TestRouteReply checks the classification of RTM_GET replies of design
// 0010 OS-9 with canned replies (R15), including gateway replies other
// than clones (OI-0006 AF-R1) and a link-local IPv6 gateway in the
// kernel's embedded-scope form (AF-R7).
func TestRouteReply(t *testing.T) {
	def4 := rtReply(upGatewayStatic, 7, 0, dst("0.0.0.0"), gw("192.0.2.1"), mask("0.0.0.0/0"))
	def6 := rtReply(upGatewayStatic, 7, 0, dst("::"), gw6("fe80::1", 7), mask("::/0"))
	errIO := errors.New("read failed")
	for _, c := range []struct {
		name    string
		a       string
		get     cannedGet
		want    RouteInfo
		wantErr bool
		calls   int
	}{
		{name: "IPv4 default, mask absent", a: "10.20.0.5",
			get: cannedGet{addr: rtReply(upGatewayStatic, 7, 0, dst("0.0.0.0"), gw("192.0.2.1"))}, want: RouteInfo{RouteDefault, 7}, calls: 1},
		{name: "IPv4 default, zero mask", a: "10.20.0.5", get: cannedGet{addr: def4}, want: RouteInfo{RouteDefault, 7}, calls: 1},
		{name: "IPv4 default, zero mask at full length, scoped", a: "10.20.0.5",
			get:  cannedGet{addr: rtReply(upGatewayStatic|rtfIfscope, 8, 0, dst("0.0.0.0"), gw("192.0.2.1"), zeroMaskFull("0.0.0.0"))},
			want: RouteInfo{RouteDefault, 8}, calls: 1},
		{name: "IPv6 default, mask absent", a: "fd00::5",
			get: cannedGet{addr: rtReply(upGatewayStatic, 7, 0, dst("::"), gw6("fe80::1", 7))}, want: RouteInfo{RouteDefault, 7}, calls: 1},
		{name: "IPv6 default, zero mask", a: "fd00::5", get: cannedGet{addr: def6}, want: RouteInfo{RouteDefault, 7}, calls: 1},
		{name: "IPv6 default, zero mask at full length", a: "fd00::5",
			get:  cannedGet{addr: rtReply(upGatewayStatic, 7, 0, dst("::"), gw6("fe80::1", 7), zeroMaskFull("::"))},
			want: RouteInfo{RouteDefault, 7}, calls: 1},
		{name: "on-link clone", a: "10.20.0.5",
			get: cannedGet{addr: rtReply(onLinkClone, 4, 0, dst("10.20.0.5"), gwLink(4)), def: def4}, want: RouteInfo{RouteSpecific, 4}, calls: 1},
		{name: "gateway clone of the default", a: "10.20.0.5",
			get: cannedGet{addr: rtReply(gatewayClone, 7, 0, dst("10.20.0.5"), gw("192.0.2.1")), def: def4}, want: RouteInfo{RouteDefault, 7}, calls: 2},
		{name: "gateway clone, another gateway", a: "10.20.0.5",
			get: cannedGet{addr: rtReply(gatewayClone, 7, 0, dst("10.20.0.5"), gw("192.0.2.254")), def: def4}, want: RouteInfo{RouteSpecific, 7}, calls: 2},
		{name: "gateway clone, another interface", a: "10.20.0.5",
			get: cannedGet{addr: rtReply(gatewayClone, 8, 0, dst("10.20.0.5"), gw("192.0.2.1")), def: def4}, want: RouteInfo{RouteSpecific, 8}, calls: 2},
		{name: "gateway clone, no default route", a: "10.20.0.5",
			get: cannedGet{addr: rtReply(gatewayClone, 7, 0, dst("10.20.0.5"), gw("192.0.2.1")), defErr: errNoRoute}, want: RouteInfo{RouteSpecific, 7}, calls: 2},
		{name: "gateway clone, default reply with ESRCH", a: "10.20.0.5",
			get:  cannedGet{addr: rtReply(gatewayClone, 7, 0, dst("10.20.0.5"), gw("192.0.2.1")), def: rtReply(0, 0, esrch, dst("0.0.0.0"))},
			want: RouteInfo{RouteSpecific, 7}, calls: 2},
		{name: "IPv6 gateway clone, embedded-scope link-local gateway", a: "fd00::5",
			get: cannedGet{addr: rtReply(gatewayClone, 7, 0, dst("fd00::5"), gwEmbedded("fe80::1", 7)), def: def6}, want: RouteInfo{RouteDefault, 7}, calls: 2},
		{name: "IPv6 gateway clone, another link-local gateway", a: "fd00::5",
			get: cannedGet{addr: rtReply(gatewayClone, 7, 0, dst("fd00::5"), gwEmbedded("fe80::2", 7)), def: def6}, want: RouteInfo{RouteSpecific, 7}, calls: 2},
		{name: "network route through another router", a: "10.20.0.5",
			get:  cannedGet{addr: rtReply(upGatewayStatic, 9, 0, dst("10.20.0.0"), gw("192.0.2.9"), mask("10.20.0.0/16")), def: def4},
			want: RouteInfo{RouteSpecific, 9}, calls: 2},
		{name: "network route through the default's next hop", a: "10.20.0.5",
			get:  cannedGet{addr: rtReply(upGatewayStatic, 7, 0, dst("10.20.0.0"), gw("192.0.2.1"), mask("10.20.0.0/16")), def: def4},
			want: RouteInfo{RouteDefault, 7}, calls: 2},
		{name: "network route through a VPN interface", a: "10.20.0.5",
			get:  cannedGet{addr: rtReply(upGatewayStatic, 21, 0, dst("10.20.0.0"), gw("10.8.0.1"), mask("10.20.0.0/16")), def: def4},
			want: RouteInfo{RouteSpecific, 21}, calls: 2},
		{name: "on-link subnet", a: "10.20.0.5",
			get: cannedGet{addr: rtReply(0x1|0x100, 4, 0, dst("10.20.0.0"), gwLink(4), mask("10.20.0.0/24")), def: def4}, want: RouteInfo{RouteSpecific, 4}, calls: 1},
		{name: "loopback host route", a: "127.0.0.1",
			get: cannedGet{addr: rtReply(0x1|rtfHost|0x200000, 1, 0, dst("127.0.0.1"), gw("127.0.0.1"))}, want: RouteInfo{RouteSpecific, 1}, calls: 1},
		{name: "no route, ESRCH from the write", a: "10.20.0.5", get: cannedGet{addrErr: errNoRoute}, want: RouteInfo{Kind: RouteNone}, calls: 1},
		{name: "no route, ESRCH in the reply", a: "10.20.0.5", get: cannedGet{addr: rtReply(0, 0, esrch, dst("10.20.0.5"))}, want: RouteInfo{Kind: RouteNone}, calls: 1},
		{name: "another error in the reply", a: "10.20.0.5", get: cannedGet{addr: rtReply(0, 0, 22, dst("10.20.0.5"))}, wantErr: true, calls: 1},
		{name: "a failed query", a: "10.20.0.5", get: cannedGet{addrErr: errIO}, wantErr: true, calls: 1},
		{name: "a failed default query", a: "10.20.0.5",
			get: cannedGet{addr: rtReply(gatewayClone, 7, 0, dst("10.20.0.5"), gw("192.0.2.1")), defErr: errIO}, wantErr: true, calls: 2},
		{name: "truncated header", a: "10.20.0.5", get: cannedGet{addr: def4[:50]}, wantErr: true, calls: 1},
		{name: "length beyond the message", a: "10.20.0.5", get: cannedGet{addr: def4[:len(def4)-4]}, wantErr: true, calls: 1},
		{name: "sockaddr beyond the message", a: "10.20.0.5", get: cannedGet{addr: func() []byte {
			m := rtReply(upGatewayStatic, 7, 0, dst("0.0.0.0"), gw("192.0.2.1"))
			m = m[:len(m)-8]
			binary.NativeEndian.PutUint16(m[0:2], uint16(len(m)))
			return m
		}()}, wantErr: true, calls: 1},
		{name: "a truncated default reply", a: "10.20.0.5",
			get: cannedGet{addr: rtReply(gatewayClone, 7, 0, dst("10.20.0.5"), gw("192.0.2.1")), def: def4[:rtMsghdrSize-1]}, wantErr: true, calls: 2},
		{name: "another version", a: "10.20.0.5", get: cannedGet{addr: func() []byte {
			m := rtReply(upGatewayStatic, 7, 0, dst("0.0.0.0"))
			m[2] = rtmVersion + 1
			return m
		}()}, wantErr: true, calls: 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := c.get
			got, err := routeOf(netip.MustParseAddr(c.a), g.get)
			if c.wantErr {
				if err == nil {
					t.Errorf("got %+v, want an error", got)
				}
			} else if err != nil || got != c.want {
				t.Errorf("got %+v, %v; want %+v", got, err, c.want)
			}
			if len(g.calls) != c.calls {
				t.Errorf("queries %q, want %d", g.calls, c.calls)
			}
		})
	}
}

// TestRouteMsg checks the RTM_GET request: the unscoped lookup of one
// address, or of the default route of its family with a zero mask, and
// never RTF_IFSCOPE or another message type (design 0010 OS-9).
func TestRouteMsg(t *testing.T) {
	for _, c := range []struct {
		a        string
		def      bool
		sa       int
		addrs    uint32
		addrByte []byte
	}{
		{"10.20.0.5", false, sockaddrInSize, rtaDst, []byte{10, 20, 0, 5}},
		{"10.20.0.5", true, sockaddrInSize, rtaDst | rtaNetmask, []byte{0, 0, 0, 0}},
		{"fd00::5", false, sockaddrIn6Size, rtaDst, netip.MustParseAddr("fd00::5").AsSlice()},
		{"fd00::5", true, sockaddrIn6Size, rtaDst | rtaNetmask, make([]byte, 16)},
	} {
		m := routeMsg(netip.MustParseAddr(c.a), c.def, 4242, 9)
		n := 1
		if c.def {
			n = 2
		}
		if len(m) != rtMsghdrSize+n*c.sa || int(binary.NativeEndian.Uint16(m[0:2])) != len(m) {
			t.Errorf("%s def=%v: length %d, header %d", c.a, c.def, len(m), binary.NativeEndian.Uint16(m[0:2]))
			continue
		}
		if m[2] != rtmVersion || m[3] != rtmGet || binary.NativeEndian.Uint32(m[8:12]) != 0 || binary.NativeEndian.Uint16(m[4:6]) != 0 {
			t.Errorf("%s def=%v: version %d type %d flags %#x index %d", c.a, c.def, m[2], m[3],
				binary.NativeEndian.Uint32(m[8:12]), binary.NativeEndian.Uint16(m[4:6]))
		}
		if got := binary.NativeEndian.Uint32(m[12:16]); got != c.addrs {
			t.Errorf("%s def=%v: addrs %#x, want %#x", c.a, c.def, got, c.addrs)
		}
		r, err := parseRouteReply(m)
		if err != nil || r.pid != 4242 || r.seq != 9 || r.typ != rtmGet {
			t.Errorf("%s def=%v: parsed %+v, %v", c.a, c.def, r, err)
		}
		off, fam := 4, byte(afInet)
		if c.sa == sockaddrIn6Size {
			off, fam = 8, afInet6
		}
		sa := m[rtMsghdrSize:]
		if sa[0] != byte(c.sa) || sa[1] != fam || string(sa[off:off+len(c.addrByte)]) != string(c.addrByte) {
			t.Errorf("%s def=%v: destination % x", c.a, c.def, sa[:c.sa])
		}
		if c.def && !allZero(m[rtMsghdrSize+c.sa+2:]) {
			t.Errorf("%s def=%v: mask % x is not zero", c.a, c.def, m[rtMsghdrSize+c.sa:])
		}
	}
}

// TestBindsPrivate checks which route answers place a private address of
// a rule with bind_private in the bound groups (design 0010 D6): the
// default route and no route do, a specific route and a failed query do
// not, and the Windows stub's error does, so that such an address is never
// dialed unbound there (design 0011 D2).
func TestBindsPrivate(t *testing.T) {
	stub, stubErr := unsupportedRoute(netip.MustParseAddr("10.20.0.5"))
	if !errors.Is(stubErr, ErrRoutesUnsupported) || stub != (RouteInfo{}) {
		t.Fatalf("stub: %+v, %v", stub, stubErr)
	}
	for _, c := range []struct {
		name string
		r    RouteInfo
		err  error
		want bool
	}{
		{"default route", RouteInfo{RouteDefault, 7}, nil, true},
		{"no route", RouteInfo{Kind: RouteNone}, nil, true},
		{"specific route", RouteInfo{RouteSpecific, 21}, nil, false},
		{"no answer", RouteInfo{}, nil, false},
		{"failed query", RouteInfo{RouteDefault, 7}, errors.New("read failed"), false},
		{"failed query past the deadline", RouteInfo{}, context.DeadlineExceeded, false},
		{"platform without route queries", stub, stubErr, true},
		{"platform without route queries, wrapped", RouteInfo{}, fmt.Errorf("query: %w", stubErr), true},
	} {
		if got := bindsPrivate(c.r, c.err); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// fakeRoutes answers route queries from a map of addresses to answers and
// records the queries.
type fakeRoutes struct {
	mu      sync.Mutex
	answers map[string]RouteInfo
	errs    map[string]error
	queries []string
}

func (f *fakeRoutes) Route(_ context.Context, a netip.Addr) (RouteInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, a.String())
	if err := f.errs[a.String()]; err != nil {
		return RouteInfo{}, err
	}
	return f.answers[a.String()], nil
}

// TestDialBindPrivate checks the dial plan of a rule with bind_private
// (design 0010 D6): one route query per allowed private address; the
// default-routed and route-less ones are bound like public addresses and
// never dialed unbound; the specific and failed ones, and loopback and
// self, stay in group 0; and without the key nothing is queried.
func TestDialBindPrivate(t *testing.T) {
	m := testMonitor(t, nil)
	routes := &fakeRoutes{
		answers: map[string]RouteInfo{
			"10.20.0.5": {RouteDefault, 7}, "10.20.0.6": {Kind: RouteNone}, "10.20.0.7": {RouteSpecific, 21},
			"fd00::5": {RouteDefault, 8},
		},
		errs: map[string]error{"10.20.0.8": errors.New("read failed"), "10.20.0.9": ErrRoutesUnsupported},
	}
	n := newBnet()
	n.names["office.example"] = []netip.Addr{
		netip.MustParseAddr("10.20.0.5"), netip.MustParseAddr("10.20.0.6"), netip.MustParseAddr("10.20.0.7"),
		netip.MustParseAddr("10.20.0.8"), netip.MustParseAddr("10.20.0.9"), netip.MustParseAddr("192.0.2.50"),
		netip.MustParseAddr("203.0.113.10"), netip.MustParseAddr("fd00::5"),
	}
	// Every attempt fails over, so the whole plan runs.
	for _, ifn := range []string{"", "eth-a", "eth-b"} {
		for _, a := range n.names["office.example"] {
			n.set(ifn, a.String(), PlatformErrno(ErrClassNetUnreachable))
		}
	}
	dl := &Dialer{Network: n, Timeout: 2 * time.Second, Stagger: 10 * time.Millisecond, AttemptTimeout: 500 * time.Millisecond,
		Interfaces: m, Routes: routes, SelfAddrs: func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("192.0.2.50")} }}
	d := decision(t, "office.example:443", "eth-a", "eth-b")
	d.AllowPrivate, d.AllowLoopback, d.BindPrivate = true, true, true
	if _, _, err := dl.Dial(context.Background(), d, time.Time{}); err == nil {
		t.Fatal("dial connected")
	}
	want := []string{
		" 10.20.0.7", " 10.20.0.8", " 192.0.2.50",
		"eth-a 10.20.0.5", "eth-a 10.20.0.6", "eth-a 10.20.0.9", "eth-a 203.0.113.10",
		"eth-b 10.20.0.5", "eth-b 10.20.0.6", "eth-b 10.20.0.9", "eth-b 203.0.113.10", "eth-b fd00::5",
	}
	if got := n.log(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("dials\n%q\nwant\n%q", got, want)
	}
	if got := strings.Join(routes.queries, ","); got != "10.20.0.5,10.20.0.6,10.20.0.7,10.20.0.8,10.20.0.9,fd00::5" {
		t.Errorf("route queries %q, want one per private address", got)
	}

	// Without the key, private addresses stay unbound and nothing is
	// queried.
	n.reset()
	routes.queries = nil
	d.BindPrivate = false
	dl.Dial(context.Background(), d, time.Time{})
	for _, dial := range n.log() {
		if strings.HasPrefix(dial, "eth-") && !strings.HasSuffix(dial, "203.0.113.10") {
			t.Errorf("without bind_private: bound dial %q", dial)
		}
	}
	if len(routes.queries) != 0 {
		t.Errorf("without bind_private: queries %q", routes.queries)
	}

	// With no listed interface online, a default-routed address gets the
	// no-usable-interface answer and never an unbound dial.
	off := testMonitor(t, func(rows []iface.Link) {
		for i := range rows {
			rows[i].Media = iface.MediaInactive
		}
	})
	n.reset()
	n.names["one.example"] = []netip.Addr{netip.MustParseAddr("10.20.0.5")}
	dl.Interfaces = off
	d = decision(t, "one.example:443", "eth-a", "eth-b")
	d.AllowPrivate, d.BindPrivate = true, true
	_, _, err := dl.Dial(context.Background(), d, time.Time{})
	var de *DialError
	if !errors.As(err, &de) || de.Type != ErrUnavailable || len(n.log()) != 0 {
		t.Errorf("all offline: %v, dials %q", err, n.log())
	}
}

// fakeRouteConn is a routing socket whose kernel a test scripts: kernel
// gets each request's sequence number and returns the messages that
// reach this socket in order, as other queries' replies, another
// process's, or none when a full buffer dropped them. Read waits for the
// read deadline when nothing is queued.
type fakeRouteConn struct {
	kernel   func(seq int32) [][]byte
	writeErr error
	queue    [][]byte
	seqs     []int32
	deadline time.Time
}

func (c *fakeRouteConn) Write(b []byte) (int, error) {
	if c.writeErr != nil {
		return 0, c.writeErr
	}
	r, err := parseRouteReply(b)
	if err != nil {
		return 0, err
	}
	c.seqs = append(c.seqs, r.seq)
	c.queue = append(c.queue, c.kernel(r.seq)...)
	return len(b), nil
}

func (c *fakeRouteConn) Read(b []byte) (int, error) {
	if len(c.queue) == 0 {
		time.Sleep(time.Until(c.deadline))
		return 0, os.ErrDeadlineExceeded
	}
	m := c.queue[0]
	c.queue = c.queue[1:]
	return copy(b, m), nil
}

func (c *fakeRouteConn) SetReadDeadline(t time.Time) error { c.deadline = t; return nil }

// replyFor is a canned RTM_GET reply of process pid with sequence seq.
func replyFor(pid, seq int32, index int) []byte {
	m := rtReply(upGatewayStatic, index, 0, dst("0.0.0.0"), gw("192.0.2.1"))
	binary.NativeEndian.PutUint32(m[16:20], uint32(pid))
	binary.NativeEndian.PutUint32(m[20:24], uint32(seq))
	return m
}

// TestRouteExchange checks how one query takes its reply on a routing
// socket that every reply of the family reaches (OI-0006 review of
// TASK-0034, F1): it skips another process's reply, a concurrent query's
// reply of this process, and any other message type; it asks again with
// a new number when its reply was dropped; it fails at its deadline when
// no reply comes; and ESRCH from the write is no route.
func TestRouteExchange(t *testing.T) {
	const pid = 4242
	var n int32
	next := func() int32 { n += 10; return n }
	noRoute := func(err error) bool { return errors.Is(err, errNoRoute) }
	// An RTM_ADD with this query's own pid and number.
	other := func(seq int32) []byte { m := replyFor(pid, seq, 9); m[3] = 0x1; return m }
	a := netip.MustParseAddr("10.20.0.5")

	// The first reply is dropped; foreign messages come before the reply
	// to the second request.
	c := &fakeRouteConn{kernel: func(seq int32) [][]byte {
		if seq == 10 {
			return [][]byte{replyFor(pid+1, seq, 3), replyFor(pid, seq+1, 4), other(seq)}
		}
		return [][]byte{replyFor(pid+1, seq, 3), replyFor(pid, seq-1, 4), other(seq), replyFor(pid, seq, 7)}
	}}
	got, err := routeExchange(c, a, false, pid, next, time.Now().Add(2*time.Second), 20*time.Millisecond, make([]byte, 2048), noRoute)
	if err != nil {
		t.Fatalf("dropped reply: %v", err)
	}
	r, _ := parseRouteReply(got)
	if r.seq != 20 || r.index != 7 || len(c.seqs) != 2 || c.seqs[0] == c.seqs[1] {
		t.Errorf("took seq %d index %d after requests %v; want seq 20 index 7 after two requests", r.seq, r.index, c.seqs)
	}

	// No reply at all: the query fails at its deadline, not before, after
	// asking again. The fake's Read sleeps in real time until each read
	// deadline, so how many requests fit depends on how late each sleep
	// wakes, and on Windows a wake can come a timer tick (about 15.6 ms)
	// late or more: on windows-11-arm only two requests fit in a 100 ms
	// deadline with a 20 ms resend (TASK-0056). The deadline is therefore
	// many resend intervals long, and the case asks for the second request,
	// which is what asking again takes.
	c = &fakeRouteConn{kernel: func(int32) [][]byte { return nil }}
	const deadline = 300 * time.Millisecond
	start := time.Now()
	_, err = routeExchange(c, a, false, pid, next, start.Add(deadline), 20*time.Millisecond, make([]byte, 2048), noRoute)
	elapsed := time.Since(start)
	if !errors.Is(err, os.ErrDeadlineExceeded) || elapsed < deadline || elapsed > time.Second || len(c.seqs) < 2 {
		t.Errorf("no reply: %v after %v and %d requests", err, elapsed, len(c.seqs))
	}

	// ESRCH from the write is no route; another write error is returned.
	c = &fakeRouteConn{writeErr: errNoRoute}
	if _, err := routeExchange(c, a, true, pid, next, time.Now().Add(time.Second), 20*time.Millisecond, make([]byte, 2048), noRoute); !errors.Is(err, errNoRoute) {
		t.Errorf("no route: %v", err)
	}
	errWrite := errors.New("write failed")
	c = &fakeRouteConn{writeErr: errWrite}
	if _, err := routeExchange(c, a, true, pid, next, time.Now().Add(time.Second), 20*time.Millisecond, make([]byte, 2048), noRoute); !errors.Is(err, errWrite) {
		t.Errorf("write error: %v", err)
	}
}
