package netx

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"time"
)

// The route query of design 0010 OS-9 on darwin: one RTM_GET message on a
// routing socket, and the classification of its reply. The message format
// and the classification are portable code over bytes, so that tests on
// every platform run them with canned replies (design 0011 D2); only the
// socket I/O is in routes_darwin.go.

// Routing socket constants (net/route.h, sys/socket.h, sys/errno.h). They
// equal syscall's darwin values; routes_darwin_test.go checks that.
const (
	rtmVersion   = 5         // RTM_VERSION
	rtmGet       = 0x4       // RTM_GET
	rtfGateway   = 0x2       // RTF_GATEWAY
	rtfHost      = 0x4       // RTF_HOST
	rtfLLInfo    = 0x400     // RTF_LLINFO
	rtfWasCloned = 0x20000   // RTF_WASCLONED
	rtfIfscope   = 0x1000000 // RTF_IFSCOPE
	rtaDst       = 0x1       // RTA_DST
	rtaGateway   = 0x2       // RTA_GATEWAY
	rtaNetmask   = 0x4       // RTA_NETMASK
	rtaxMax      = 8         // RTAX_MAX
	afInet       = 2         // AF_INET
	afInet6      = 30        // AF_INET6
	esrch        = 3         // ESRCH, no matching route

	// rtMsghdrSize is sizeof(struct rt_msghdr): rtm_msglen at 0,
	// rtm_version at 2, rtm_type at 3, rtm_index at 4, rtm_flags at 8,
	// rtm_addrs at 12, rtm_pid at 16, rtm_seq at 20, and rtm_errno at 24.
	rtMsghdrSize = 92
	// sockaddrInSize and sockaddrIn6Size are sizeof(struct sockaddr_in)
	// and sizeof(struct sockaddr_in6).
	sockaddrInSize  = 16
	sockaddrIn6Size = 28
	// sockaddrAlign is the alignment of the sockaddrs after rt_msghdr;
	// a zero-length sockaddr takes one unit (ROUNDUP32 in rtsock.c).
	sockaddrAlign = 4
)

// errNoRoute is a route query that found no matching route: ESRCH on
// darwin, which the kernel returns from the write of RTM_GET.
var errNoRoute = errors.New("no matching route")

// routeMsg returns the RTM_GET request for a, or, with def, for the
// unscoped default route of a's family: 0.0.0.0 or :: with a zero mask.
// It never sets RTF_IFSCOPE, so the kernel answers the unscoped lookup
// that an unbound dial makes. a carries no zone: route queries are made
// only for private addresses, which are never link-local.
func routeMsg(a netip.Addr, def bool, pid, seq int32) []byte {
	dst := a
	if def {
		dst = netip.IPv4Unspecified()
		if a.Is6() {
			dst = netip.IPv6Unspecified()
		}
	}
	addrs := uint32(rtaDst)
	body := sockaddrOf(dst)
	if def {
		addrs |= rtaNetmask
		body = append(body, sockaddrOf(dst)...)
	}
	msg := make([]byte, rtMsghdrSize+len(body))
	binary.NativeEndian.PutUint16(msg[0:2], uint16(len(msg)))
	msg[2], msg[3] = rtmVersion, rtmGet
	binary.NativeEndian.PutUint32(msg[12:16], addrs)
	binary.NativeEndian.PutUint32(msg[16:20], uint32(pid))
	binary.NativeEndian.PutUint32(msg[20:24], uint32(seq))
	copy(msg[rtMsghdrSize:], body)
	return msg
}

// sockaddrOf returns the sockaddr_in or sockaddr_in6 of a.
func sockaddrOf(a netip.Addr) []byte {
	if a.Is4() {
		b := make([]byte, sockaddrInSize)
		b[0], b[1] = sockaddrInSize, afInet
		a4 := a.As4()
		copy(b[4:8], a4[:])
		return b
	}
	b := make([]byte, sockaddrIn6Size)
	b[0], b[1] = sockaddrIn6Size, afInet6
	a16 := a.As16()
	copy(b[8:24], a16[:])
	return b
}

// routeConn is the routing socket of one query.
type routeConn interface {
	Write(b []byte) (int, error)
	Read(b []byte) (int, error)
	SetReadDeadline(t time.Time) error
}

// routeExchange sends the RTM_GET request for a, or with def for the
// default route of a's family, on c and returns its reply (design 0010
// OS-9). The kernel delivers every reply to every routing socket of the
// family, those of concurrent queries in the process included, so each
// request carries pid and a number from next, which no other request of
// the process uses, and only the RTM_GET reply with both is taken. A full
// receive buffer drops replies without a word, so a request whose reply
// has not come within resend is sent again with a new number, until
// deadline. noRoute reports the write error that means no matching route,
// ESRCH on darwin, which is errNoRoute.
func routeExchange(c routeConn, a netip.Addr, def bool, pid int32, next func() int32, deadline time.Time,
	resend time.Duration, buf []byte, noRoute func(error) bool) ([]byte, error) {
	for {
		seq := next()
		if _, err := c.Write(routeMsg(a, def, pid, seq)); err != nil {
			if noRoute(err) {
				return nil, errNoRoute
			}
			return nil, err
		}
		wait := time.Now().Add(resend)
		if wait.After(deadline) {
			wait = deadline
		}
		if err := c.SetReadDeadline(wait); err != nil {
			return nil, err
		}
		for {
			n, err := c.Read(buf)
			if errors.Is(err, os.ErrDeadlineExceeded) && time.Now().Before(deadline) {
				break // ask again
			}
			if err != nil {
				return nil, err
			}
			r, err := parseRouteReply(buf[:n])
			if err == nil && r.typ == rtmGet && r.pid == pid && r.seq == seq {
				return buf[:n], nil
			}
		}
	}
}

// routeReply is the part of an RTM_GET reply that the classification
// reads.
type routeReply struct {
	typ      byte
	flags    uint32
	index    int
	pid, seq int32
	errno    int32
	// zeroMask reports a reply without a netmask, or one whose netmask
	// has no bit set: a /0 route unless the reply is a host route.
	zeroMask bool
	// gateway is the next hop in a comparable form: its family, then its
	// address, with an IPv6 link-local address's embedded scope cleared
	// (see gatewayKey); nil when the reply has no gateway.
	gateway []byte
}

// errTruncated is a reply shorter than its header or its sockaddrs.
var errTruncated = errors.New("route reply truncated")

// parseRouteReply decodes one message read from a routing socket.
func parseRouteReply(msg []byte) (routeReply, error) {
	if len(msg) < rtMsghdrSize {
		return routeReply{}, errTruncated
	}
	n := int(binary.NativeEndian.Uint16(msg[0:2]))
	if n < rtMsghdrSize || n > len(msg) {
		return routeReply{}, errTruncated
	}
	msg = msg[:n]
	if msg[2] != rtmVersion {
		return routeReply{}, fmt.Errorf("route reply version %d, want %d", msg[2], rtmVersion)
	}
	r := routeReply{
		typ:      msg[3],
		index:    int(binary.NativeEndian.Uint16(msg[4:6])),
		flags:    binary.NativeEndian.Uint32(msg[8:12]),
		pid:      int32(binary.NativeEndian.Uint32(msg[16:20])),
		seq:      int32(binary.NativeEndian.Uint32(msg[20:24])),
		errno:    int32(binary.NativeEndian.Uint32(msg[24:28])),
		zeroMask: true,
	}
	addrs := binary.NativeEndian.Uint32(msg[12:16])
	b := msg[rtMsghdrSize:]
	for i := range rtaxMax {
		if addrs&(1<<i) == 0 {
			continue
		}
		if len(b) < 1 {
			return routeReply{}, errTruncated
		}
		salen := int(b[0])
		step := sockaddrAlign
		if salen > 0 {
			step = (salen + sockaddrAlign - 1) &^ (sockaddrAlign - 1)
		}
		if salen > len(b) || step > len(b) {
			return routeReply{}, errTruncated
		}
		sa := b[:salen]
		switch 1 << i {
		case rtaGateway:
			r.gateway = gatewayKey(sa)
		case rtaNetmask:
			// A mask's family byte is not meaningful; its bits follow
			// sa_len and sa_family.
			r.zeroMask = salen <= 2 || allZero(sa[2:])
		}
		b = b[step:]
	}
	return r, nil
}

// gatewayKey returns a gateway sockaddr in a form that compares equal for
// one next hop: the family byte, then the IPv4 or IPv6 address, or the
// rest of any other sockaddr, such as a link-layer one. For an IPv6
// link-local address the kernel may embed the interface index in bytes 2
// and 3 of the address (the KAME form, fe80:<index>::…), or carry it in
// sin6_scope_id; both are dropped, since the reply's rtm_index names the
// interface and is compared on its own.
func gatewayKey(sa []byte) []byte {
	if len(sa) < 2 {
		return nil
	}
	switch fam := sa[1]; {
	case fam == afInet && len(sa) >= 8:
		return append([]byte{fam}, sa[4:8]...)
	case fam == afInet6 && len(sa) >= 24:
		a := append([]byte{fam}, sa[8:24]...)
		if a[1] == 0xfe && a[2]&0xc0 == 0x80 { // fe80::/10
			a[3], a[4] = 0, 0
		}
		return a
	default:
		return append([]byte{}, sa[1:]...)
	}
}

func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

// routeOf queries the route to a through get and classifies it (design
// 0010 D6, OS-9). get sends one RTM_GET request, for a or with def for
// the default route of a's family, and returns its reply, or errNoRoute
// when the kernel found no route.
//
//   - No route for a is RouteNone.
//   - A reply without RTF_HOST whose mask is absent or zero is the
//     default route, scoped or not: RouteDefault.
//   - Any other reply with RTF_GATEWAY, such as a gateway clone of the
//     default route (RTF_HOST, RTF_GATEWAY, RTF_WASCLONED, often with
//     RTF_IFSCOPE), is compared with the unscoped default route of a's
//     family, which a second query reads: the same gateway address,
//     without its zone, and the same rtm_index is RouteDefault, because
//     its traffic leaves exactly as default-routed traffic does;
//     anything else, or no default route, is RouteSpecific.
//   - Every other reply, such as an on-link clone (RTF_LLINFO without
//     RTF_GATEWAY), an on-link subnet, or a host route, is RouteSpecific.
//
// Any other failure is an error, which leaves the address unbound.
func routeOf(a netip.Addr, get func(a netip.Addr, def bool) ([]byte, error)) (RouteInfo, error) {
	r, err := routeReplyOf(a, false, get)
	switch {
	case errors.Is(err, errNoRoute):
		return RouteInfo{Kind: RouteNone}, nil
	case err != nil:
		return RouteInfo{}, err
	}
	info := RouteInfo{Kind: RouteSpecific, Index: r.index}
	switch {
	case r.flags&rtfHost == 0 && r.zeroMask:
		info.Kind = RouteDefault
	case r.flags&rtfGateway != 0:
		d, err := routeReplyOf(a, true, get)
		switch {
		case errors.Is(err, errNoRoute):
			return info, nil
		case err != nil:
			return RouteInfo{}, err
		}
		isDefault := d.flags&rtfHost == 0 && d.zeroMask
		if isDefault && d.flags&rtfGateway != 0 && r.gateway != nil && d.index == r.index && bytes.Equal(d.gateway, r.gateway) {
			info.Kind = RouteDefault
		}
	}
	return info, nil
}

// routeReplyOf makes one query through get and decodes its reply; a reply
// that carries ESRCH is errNoRoute.
func routeReplyOf(a netip.Addr, def bool, get func(a netip.Addr, def bool) ([]byte, error)) (routeReply, error) {
	b, err := get(a, def)
	if err != nil {
		return routeReply{}, err
	}
	r, err := parseRouteReply(b)
	switch {
	case err != nil:
		return routeReply{}, err
	case r.errno == esrch:
		return routeReply{}, errNoRoute
	case r.errno != 0:
		return routeReply{}, fmt.Errorf("route query: error %d", r.errno)
	}
	return r, nil
}
