package iface_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/iface"
	"github.com/neutrospec/cuttle/internal/logx"
	"github.com/neutrospec/cuttle/internal/stats"
	"github.com/neutrospec/cuttle/internal/testenv"
)

func addrs(list ...string) []netip.Addr {
	out := make([]netip.Addr, len(list))
	for i, a := range list {
		out[i] = netip.MustParseAddr(a)
	}
	return out
}

// TestInterfaceState checks matching and the online predicate (design 0008
// D3, D4, I2).
func TestInterfaceState(t *testing.T) {
	ethA := testenv.Row(7, "en7", 0x0a, "198.18.0.7")
	byMAC := iface.Def{Name: "eth-a", MAC: testenv.TestMAC(0x0a)}
	byDevice := iface.Def{Name: "eth-a", Device: "en7"}
	both := iface.Def{Name: "eth-a", MAC: testenv.TestMAC(0x0a), Device: "en7"}
	row := func(change func(*iface.Link)) iface.Link {
		l := testenv.Row(7, "en7", 0x0a, "198.18.0.7")
		change(&l)
		return l
	}
	lo := iface.Link{Index: 1, Device: "lo0", Up: true, Loopback: true, Addrs: addrs("127.0.0.1"), Default4: iface.RouteScoped}
	for _, c := range []struct {
		name     string
		def      iface.Def
		table    []iface.Link
		reason   string // "" for online
		families iface.Families
		primary  iface.Families
		devices  string
		otherMAC bool
	}{
		{name: "mac match", def: byMAC, table: []iface.Link{lo, ethA}, families: iface.IPv4},
		{name: "device match", def: byDevice, table: []iface.Link{ethA}, families: iface.IPv4},
		{name: "both keys", def: both, table: []iface.Link{ethA}, families: iface.IPv4},
		{name: "device with another MAC", def: both, table: []iface.Link{testenv.Row(7, "en7", 0x0b, "198.18.0.7")},
			reason: iface.ReasonAbsent, otherMAC: true},
		{name: "no row", def: byMAC, table: []iface.Link{lo}, reason: iface.ReasonAbsent},
		{name: "loopback never matches", def: iface.Def{Name: "lo", Device: "lo0"}, table: []iface.Link{lo}, reason: iface.ReasonAbsent},
		{name: "two rows with one MAC", def: byMAC, table: []iface.Link{ethA, testenv.Row(9, "vlan0", 0x0a, "198.18.0.9")},
			reason: iface.ReasonAmbiguous, devices: "en7,vlan0"},
		{name: "kind mismatch", def: iface.Def{Name: "wifi", Device: "en7", Kind: iface.KindWifi}, table: []iface.Link{ethA},
			reason: iface.ReasonKindMismatch},
		{name: "kind agrees", def: iface.Def{Name: "eth-a", Device: "en7", Kind: iface.KindWired}, table: []iface.Link{ethA},
			families: iface.IPv4},
		{name: "admin down", def: byMAC, table: []iface.Link{row(func(l *iface.Link) { l.Up = false })}, reason: iface.ReasonAdminDown},
		{name: "link down", def: byMAC, table: []iface.Link{row(func(l *iface.Link) { l.Media = iface.MediaInactive })},
			reason: iface.ReasonLinkDown},
		{name: "media not reported", def: byMAC, table: []iface.Link{row(func(l *iface.Link) { l.Media = iface.MediaUnknown })},
			families: iface.IPv4},
		{name: "only link-local", def: byMAC, table: []iface.Link{row(func(l *iface.Link) { l.Addrs = addrs("169.254.1.2", "fe80::1") })},
			reason: iface.ReasonNoAddress},
		{name: "no default route", def: byMAC, table: []iface.Link{row(func(l *iface.Link) { l.Default4 = iface.RouteNone })},
			reason: iface.ReasonNoRoute},
		{name: "ipv4 only", def: byMAC, table: []iface.Link{row(func(l *iface.Link) {
			l.Addrs = addrs("198.18.0.7", "2001:db8::7")
		})}, families: iface.IPv4},
		{name: "ipv6 only", def: byMAC, table: []iface.Link{row(func(l *iface.Link) {
			l.Addrs, l.Default4, l.Default6 = addrs("fe80::7", "2001:db8::7"), iface.RouteNone, iface.RouteScoped
		})}, families: iface.IPv6},
		{name: "both families", def: byMAC, table: []iface.Link{row(func(l *iface.Link) {
			l.Addrs, l.Default6 = addrs("198.18.0.7", "2001:db8::7"), iface.RouteScoped
		})}, families: iface.IPv4 | iface.IPv6},
		{name: "primary for ipv4 only", def: byMAC, table: []iface.Link{row(func(l *iface.Link) {
			l.Addrs, l.Default4, l.Default6 = addrs("198.18.0.7", "2001:db8::7"), iface.RoutePrimary, iface.RouteScoped
		})}, families: iface.IPv4 | iface.IPv6, primary: iface.IPv4},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := iface.Evaluate(c.def, c.table, true)
			if m.Online != (c.reason == "") || m.Reason != c.reason {
				t.Errorf("online %v reason %q, want reason %q", m.Online, m.Reason, c.reason)
			}
			if m.Families != c.families || m.Primary != c.primary {
				t.Errorf("families %q primary %q, want %q %q", m.Families, m.Primary, c.families, c.primary)
			}
			if got := strings.Join(m.Devices, ","); got != c.devices {
				t.Errorf("devices %q, want %q", got, c.devices)
			}
			if m.OtherMAC != c.otherMAC {
				t.Errorf("other MAC %v", m.OtherMAC)
			}
		})
	}
	if m := iface.Evaluate(byMAC, []iface.Link{ethA}, false); m.Online || m.Reason != iface.ReasonUnknown {
		t.Errorf("unreadable table: %+v", m)
	}
}

// routeMsg builds a routing message with an rt_msghdr of 92 bytes, or a
// short one.
func routeMsg(typ byte, flags uint32, size int) []byte {
	b := make([]byte, size)
	if size >= 2 {
		binary.NativeEndian.PutUint16(b, uint16(size))
	}
	if size >= 3 {
		b[2] = 5 // RTM_VERSION
	}
	if size >= 4 {
		b[3] = typ
	}
	if size >= 12 {
		binary.NativeEndian.PutUint32(b[8:], flags)
	}
	return b
}

// TestRouteNotice checks the routing socket classifier against fixtures
// (design 0008 D5, I17).
func TestRouteNotice(t *testing.T) {
	const (
		rtmAdd, rtmDelete, rtmChange, rtmGet = 1, 2, 3, 4
		rtmNewAddr, rtmDelAddr, rtmIfInfo    = 0xc, 0xd, 0xe
		rtfUp, rtfGateway, rtfHost, rtfLL    = 0x1, 0x2, 0x4, 0x400
		rtfIfscope                           = 0x1000000
	)
	for _, c := range []struct {
		name string
		msg  []byte
		want bool
	}{
		{"RTM_NEWADDR", routeMsg(rtmNewAddr, 0, 20), true},
		{"RTM_DELADDR", routeMsg(rtmDelAddr, 0, 20), true},
		{"RTM_IFINFO", routeMsg(rtmIfInfo, 0, 112), true},
		{"default route RTM_ADD", routeMsg(rtmAdd, rtfUp|rtfGateway|rtfIfscope, 140), true},
		{"default route RTM_DELETE", routeMsg(rtmDelete, rtfUp|rtfGateway, 140), true},
		{"RTM_CHANGE", routeMsg(rtmChange, rtfUp|rtfGateway, 140), true},
		{"RTM_ADD with RTF_LLINFO", routeMsg(rtmAdd, rtfUp|rtfHost|rtfLL, 140), false},
		{"RTM_ADD with RTF_HOST", routeMsg(rtmAdd, rtfUp|rtfHost, 140), false},
		{"RTM_DELETE with RTF_LLINFO", routeMsg(rtmDelete, rtfUp|rtfLL, 140), false},
		{"RTM_DELETE with RTF_HOST", routeMsg(rtmDelete, rtfUp|rtfHost|rtfGateway, 140), false},
		{"RTM_GET", routeMsg(rtmGet, rtfUp|rtfGateway, 140), false},
		{"shorter than the type", routeMsg(0, 0, 2), true},
		{"RTM_ADD shorter than rt_msghdr", routeMsg(rtmAdd, 0, 40), true},
		{"empty", nil, true},
	} {
		if got := iface.RouteNotice(c.msg); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func kernelMsg(vendor, class, subclass uint32, size int) []byte {
	b := make([]byte, size)
	if size >= 24 {
		binary.NativeEndian.PutUint32(b, uint32(size))
		binary.NativeEndian.PutUint32(b[4:], vendor)
		binary.NativeEndian.PutUint32(b[8:], class)
		binary.NativeEndian.PutUint32(b[12:], subclass)
		binary.NativeEndian.PutUint32(b[20:], 1) // event code
	}
	return b
}

// TestKernelNotice checks the kernel event classifier against fixtures
// (design 0008 D5, I17).
func TestKernelNotice(t *testing.T) {
	for _, c := range []struct {
		name string
		msg  []byte
		want bool
	}{
		{"data link", kernelMsg(1, 1, 2, 48), true},
		{"ipv4", kernelMsg(1, 1, 1, 48), true},
		{"ipv6", kernelMsg(1, 1, 6, 48), true},
		{"another subclass", kernelMsg(1, 1, 3, 48), false},
		{"another class", kernelMsg(1, 2, 2, 48), false},
		{"another vendor", kernelMsg(2, 1, 2, 48), false},
		{"shorter than the header", kernelMsg(1, 1, 2, 10), true},
	} {
		if got := iface.KernelNotice(c.msg); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// defs3 are the test definitions eth-a, eth-b, and wifi.
func defs3() []iface.Def {
	return []iface.Def{
		{Name: "eth-a", MAC: testenv.TestMAC(0x0a)},
		{Name: "eth-b", MAC: testenv.TestMAC(0x0b)},
		{Name: "wifi", Device: "en0", Kind: iface.KindWifi},
	}
}

func rows3() []iface.Link {
	wifi := testenv.Row(4, "en0", 0x01, "198.18.0.4")
	wifi.Kind = iface.KindWifi
	return []iface.Link{testenv.Row(7, "en7", 0x0a, "198.18.0.7"), testenv.Row(8, "en8", 0x0b, "198.18.0.8"), wifi}
}

// TestInterfaceAttribution checks that an unbound connection's local
// address names the definition whose interface holds it, or other when
// none or several do (design 0008 D15, I14).
func TestInterfaceAttribution(t *testing.T) {
	rows := rows3()
	// A phone that hands out the same address as eth-b, and an unmatched
	// row.
	twin := testenv.Row(9, "en9", 0x1a, "198.18.0.8")
	stray := testenv.Row(10, "en10", 0x1b, "198.18.0.10")
	src := testenv.NewInterfaces(append(rows, twin, stray)...)
	m := iface.NewMonitor(iface.Options{Source: src, Timers: &testenv.Timers{}})
	defs := append(defs3(), iface.Def{Name: "phone-a", MAC: testenv.TestMAC(0x1a)})
	if err := m.Configure(defs, 30*time.Second, 5*time.Minute); err != nil {
		t.Fatal(err)
	}
	defer m.Stop()
	for addr, want := range map[string]string{
		"198.18.0.7":  "eth-a",
		"198.18.0.4":  "wifi",
		"198.18.0.8":  "other", // held by eth-b and phone-a
		"198.18.0.10": "other", // a row no definition matches
		"127.0.0.1":   "other",
	} {
		if got := m.Attribute(netip.MustParseAddr(addr)); got != want {
			t.Errorf("%s: %q, want %q", addr, got, want)
		}
	}
}

// recordingSource wraps the fake source and records the order of Watch
// and Read calls.
type recordingSource struct {
	*testenv.Interfaces
	mu    sync.Mutex
	calls []string
}

func (r *recordingSource) Read() ([]iface.Link, error) {
	r.mu.Lock()
	r.calls = append(r.calls, "read")
	r.mu.Unlock()
	return r.Interfaces.Read()
}

func (r *recordingSource) Watch(ctx context.Context) <-chan struct{} {
	r.mu.Lock()
	r.calls = append(r.calls, "watch")
	r.mu.Unlock()
	return r.Interfaces.Watch(ctx)
}

// TestMonitor checks the monitor's re-reads with the fake source and an
// injected timer (design 0008 D5, I16). The darwin source's sockets are
// checked in system_darwin_test.go.
func TestMonitor(t *testing.T) {
	src := &recordingSource{Interfaces: testenv.NewInterfaces(rows3()...)}
	timers := &testenv.Timers{}
	var selfChanged int
	var mu sync.Mutex
	var logs bytes.Buffer
	m := iface.NewMonitor(iface.Options{
		Source: src, Timers: timers, Live: stats.NewLive(),
		Logger:      logx.NewLogger(&syncWriter{w: &logs, mu: &mu}, slog.LevelDebug),
		SelfChanged: func() { mu.Lock(); selfChanged++; mu.Unlock() },
	})
	defer m.Stop()

	// A configuration without definitions makes no Watch call.
	if err := m.Configure(nil, 30*time.Second, 5*time.Minute); err != nil {
		t.Fatal(err)
	}
	if src.WatchCalls() != 0 || src.Reads() != 0 {
		t.Fatalf("without definitions: %d Watch calls, %d reads", src.WatchCalls(), src.Reads())
	}

	// The first definition calls Watch before the first Read, so no change
	// falls between them (TASK-0008 K-R4).
	if err := m.Configure(defs3(), 30*time.Second, 5*time.Minute); err != nil {
		t.Fatal(err)
	}
	src.mu.Lock()
	order := strings.Join(src.calls, ",")
	src.mu.Unlock()
	if order != "watch,read" {
		t.Fatalf("start order %q, want watch,read", order)
	}
	selfAfter := func() int { mu.Lock(); defer mu.Unlock(); return selfChanged }
	if selfAfter() != 1 {
		t.Fatalf("SelfChanged after the first read: %d", selfAfter())
	}

	// 20 notices within 100 ms share one re-read when the timer reaches
	// 200 ms after the first.
	start := time.Now()
	for range 20 {
		if !src.Notice() {
			t.Fatal("no active Watch call")
		}
	}
	if el := time.Since(start); el > 100*time.Millisecond {
		t.Logf("20 notices took %v", el)
	}
	if !timers.WaitPending(2, time.Second) { // the debounce and the safety timer
		t.Fatalf("no debounce timer: %d pending", timers.Pending())
	}
	timers.Advance(iface.Debounce - time.Millisecond)
	if n := src.Reads(); n != 1 {
		t.Fatalf("reads before 200 ms: %d", n)
	}
	timers.Advance(time.Millisecond)
	if n := src.Reads(); n != 2 {
		t.Fatalf("reads at 200 ms: %d, want 2", n)
	}
	if selfAfter() != 2 {
		t.Errorf("SelfChanged after the re-read: %d", selfAfter())
	}

	// A notice sent for a socket read error is a notice like any other.
	src.Notice()
	timers.WaitPending(2, time.Second)
	timers.Advance(iface.Debounce)
	if n := src.Reads(); n != 3 {
		t.Fatalf("reads after a read-error notice: %d, want 3", n)
	}

	// The safety re-read: one per 30 s.
	timers.Advance(iface.SafetyInterval)
	if n := src.Reads(); n != 4 {
		t.Fatalf("reads after 30 s: %d, want 4", n)
	}
	if selfAfter() != 4 {
		t.Errorf("SelfChanged after four successful reads: %d", selfAfter())
	}

	// A failed re-read calls no SelfChanged and keeps the table.
	src.FailRead(errors.New("injected read failure"))
	src.Notice()
	timers.WaitPending(2, time.Second)
	timers.Advance(iface.Debounce)
	if n := src.Reads(); n != 5 || selfAfter() != 4 {
		t.Fatalf("failed re-read: reads %d SelfChanged %d", n, selfAfter())
	}
	if st := m.PlanState("eth-a"); !st.Online {
		t.Errorf("a failed re-read lost the table: %+v", st)
	}
	src.FailRead(nil)

	// Removing the last definition ends the Watch call's context.
	if err := m.Configure(nil, 30*time.Second, 5*time.Minute); err != nil {
		t.Fatal(err)
	}
	if !src.WaitWatchEnded(time.Second) || src.ActiveWatches() != 0 {
		t.Fatalf("Watch context still active after the last definition was removed")
	}
	if src.Notice() {
		t.Errorf("a notice reached a stopped monitor")
	}

	// A source is required for definitions.
	none := iface.NewMonitor(iface.Options{})
	if err := none.Configure(defs3(), time.Second, 5*time.Minute); !errors.Is(err, iface.ErrNoSource) {
		t.Errorf("definitions without a source: %v", err)
	}
}

type syncWriter struct {
	w  *bytes.Buffer
	mu *sync.Mutex
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

// rtMessage builds a routing table dump entry: rt_msghdr and its
// sockaddrs, each padded to 4 bytes.
func rtMessage(index uint16, flags uint32, version byte, sockaddrs ...[]byte) []byte {
	var addrs uint32
	body := []byte{}
	for i, sa := range sockaddrs {
		if sa == nil {
			continue
		}
		addrs |= 1 << i
		step := (len(sa) + 3) &^ 3
		if len(sa) == 0 {
			step = 4
		}
		padded := make([]byte, step)
		copy(padded, sa)
		body = append(body, padded...)
	}
	b := make([]byte, 92, 92+len(body))
	binary.NativeEndian.PutUint16(b[0:], uint16(92+len(body)))
	b[2], b[3] = version, 4 // RTM_GET
	binary.NativeEndian.PutUint16(b[4:], index)
	binary.NativeEndian.PutUint32(b[8:], flags)
	binary.NativeEndian.PutUint32(b[12:], addrs)
	return append(b, body...)
}

func sin(a string) []byte {
	b := make([]byte, 16)
	b[0], b[1] = 16, 2
	ip := netip.MustParseAddr(a).As4()
	copy(b[4:], ip[:])
	return b
}

func sin6(a string) []byte {
	b := make([]byte, 28)
	b[0], b[1] = 28, 30
	ip := netip.MustParseAddr(a).As16()
	copy(b[8:], ip[:])
	return b
}

// TestDefaultRoutes checks the routing table parser against fixtures
// (design 0008 D5, D16).
func TestDefaultRoutes(t *testing.T) {
	const up, gw, host, scoped = 0x1, 0x2, 0x4, 0x1000000
	link := []byte{20, 18, 7, 0, 6, 0, 0, 0, 'e', 'n', '7', 0, 0, 0, 0, 0, 0, 0, 0, 0}
	var rib []byte
	for _, m := range [][]byte{
		rtMessage(4, up|gw|scoped, 5, sin("0.0.0.0"), sin("198.18.0.1"), []byte{}),
		rtMessage(7, up|gw|scoped, 5, sin("0.0.0.0"), sin("198.18.0.1"), []byte{}),
		rtMessage(7, up|gw, 5, sin("0.0.0.0"), sin("198.18.0.1"), []byte{}),
		rtMessage(20, up|gw|scoped, 5, sin6("::"), link, []byte{}),
		rtMessage(9, up|gw, 5, sin("10.0.0.0"), sin("198.18.0.1"), []byte{8, 2, 0, 0, 255, 0, 0, 0}),
		rtMessage(10, up|gw|host, 5, sin("0.0.0.0"), sin("198.18.0.1"), []byte{}),
		rtMessage(11, gw, 5, sin("0.0.0.0"), sin("198.18.0.1"), []byte{}),
		rtMessage(12, up, 5, sin("0.0.0.0"), link, []byte{}),
		rtMessage(13, up|gw, 4, sin("0.0.0.0"), sin("198.18.0.1"), []byte{}),
		rtMessage(14, up|gw, 5, sin6("2001:db8::"), link, []byte{0}),
		rtMessage(15, up|gw, 5, sin("0.0.0.0"), sin("198.18.0.1"), nil),
		// A zero destination with a mask that is not /0, here 0.0.0.0/1,
		// is no default route.
		rtMessage(17, up|gw, 5, sin("0.0.0.0"), sin("198.18.0.1"), []byte{8, 2, 0, 0, 128, 0, 0, 0}),
		rtMessage(18, up|gw, 5, sin6("::"), link, []byte{9, 30, 0, 0, 0, 0, 0, 0, 128}),
	} {
		rib = append(rib, m...)
	}
	// A truncated last message ends the parse.
	rib = append(rib, rtMessage(16, up|gw, 5, sin("0.0.0.0"), sin("198.18.0.1"), []byte{})[:60]...)
	d4, d6 := iface.DefaultRoutes(rib)
	want4 := map[int]iface.Route{4: iface.RouteScoped, 7: iface.RoutePrimary, 15: iface.RoutePrimary}
	want6 := map[int]iface.Route{20: iface.RouteScoped}
	if fmt.Sprint(d4) != fmt.Sprint(want4) || fmt.Sprint(d6) != fmt.Sprint(want6) {
		t.Errorf("defaults %v %v, want %v %v", d4, d6, want4, want6)
	}
}

// testClock is an injected clock for demotion.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// demotionMonitor returns a monitor over rows3 with a captured log and an
// injected clock.
func demotionMonitor(t *testing.T, demotion time.Duration) (*iface.Monitor, *testClock, *stats.Live, func() string) {
	t.Helper()
	clock := &testClock{t: time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)}
	var mu sync.Mutex
	var logs bytes.Buffer
	live := stats.NewLive()
	m := iface.NewMonitor(iface.Options{
		Source: testenv.NewInterfaces(rows3()...), Timers: &testenv.Timers{}, Live: live, Clock: clock.now,
		Logger: logx.NewLogger(&syncWriter{w: &logs, mu: &mu}, slog.LevelDebug),
	})
	if err := m.Configure(defs3(), demotion, 5*time.Minute); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Stop)
	return m, clock, live, func() string { mu.Lock(); defer mu.Unlock(); return logs.String() }
}

// demote reports a dial in which name timed out and wifi connected.
func demote(m *iface.Monitor, name string) {
	m.Report([]iface.Tried{{Interface: name, Result: iface.ResultTimeout}, {Interface: "wifi", Result: iface.ResultConnected}}, "wifi", "")
}

// TestDemotionRules checks that interface_demotion = "0s" disables
// demotion, and that a changed definition starts without the demotion of
// the old one while an unchanged one keeps it (design 0008 D9, D14;
// TASK-0009 N-R4 MC, MD).
func TestDemotionRules(t *testing.T) {
	t.Run("0s disables demotion", func(t *testing.T) {
		m, _, live, logs := demotionMonitor(t, 0)
		demote(m, "eth-a")
		if m.PlanState("eth-a").Demoted || strings.Contains(logs(), "interface demoted") ||
			live.Get(stats.InterfaceState, "interface", "eth-a", "state", iface.StateDemoted) != 0 {
			t.Errorf("interface_demotion = 0s demoted eth-a:\n%s", logs())
		}
	})

	t.Run("a changed definition starts afresh", func(t *testing.T) {
		m, _, _, logs := demotionMonitor(t, 30*time.Second)
		demote(m, "eth-a")
		demote(m, "eth-b")
		changed := defs3()
		changed[0] = iface.Def{Name: "eth-a", Device: "en7"} // the same row, found by device now
		if err := m.Configure(changed, 30*time.Second, 5*time.Minute); err != nil {
			t.Fatal(err)
		}
		if st := m.PlanState("eth-a"); !st.Online || st.Demoted {
			t.Errorf("changed eth-a kept its demotion: %+v", st)
		}
		if !m.PlanState("eth-b").Demoted {
			t.Errorf("unchanged eth-b lost its demotion")
		}
		if n := strings.Count(logs(), `msg="interface state" interface=eth-a`); n != 2 {
			t.Errorf("%d state lines for eth-a, want 2 (start and the changed definition)", n)
		}
	})
}

// recheckEnv is a monitor over rows3 with its source, timer, clock,
// counters, and captured log, for the recheck schedule (design 0012 D7,
// D9).
type recheckEnv struct {
	t      *testing.T
	m      *iface.Monitor
	src    *testenv.Interfaces
	timers *testenv.Timers
	clock  *testClock
	live   *stats.Live
	logs   func() string
	start  time.Time
	// ended counts the calls of the recheck hook.
	mu    sync.Mutex
	ended []string
}

func newRecheckEnv(t *testing.T, demotion, max time.Duration) *recheckEnv {
	t.Helper()
	r := &recheckEnv{t: t, src: testenv.NewInterfaces(rows3()...), timers: &testenv.Timers{}, live: stats.NewLive(),
		clock: &testClock{t: time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)}}
	r.start = r.clock.now()
	var mu sync.Mutex
	var logs bytes.Buffer
	r.m = iface.NewMonitor(iface.Options{
		Source: r.src, Timers: r.timers, Live: r.live, Clock: r.clock.now,
		Logger: logx.NewLogger(&syncWriter{w: &logs, mu: &mu}, slog.LevelDebug),
	})
	r.logs = func() string { mu.Lock(); defer mu.Unlock(); return logs.String() }
	r.m.SetRecheckHook(func(name, result string, recorded bool) {
		r.mu.Lock()
		r.ended = append(r.ended, fmt.Sprintf("%s %s %v", name, result, recorded))
		r.mu.Unlock()
	})
	if err := r.m.Configure(defs3(), demotion, max); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.m.Stop)
	return r
}

// at sets the clock to start plus d.
func (r *recheckEnv) at(d time.Duration) {
	r.clock.mu.Lock()
	r.clock.t = r.start.Add(d)
	r.clock.mu.Unlock()
}

// status returns eth-a's status.
func (r *recheckEnv) status(name string) iface.Status {
	for _, s := range r.m.Status() {
		if s.Name == name {
			return s
		}
	}
	r.t.Fatalf("no status for %s", name)
	return iface.Status{}
}

// schedule returns name's due offset from start, interval, and failed
// count, or "not demoted".
func (r *recheckEnv) schedule(name string) string {
	s := r.status(name)
	if s.State != iface.StateDemoted {
		return "not demoted (" + s.State + ")"
	}
	return fmt.Sprintf("due %v every %v failed %d", s.RecheckAt.Sub(r.start), s.RecheckInterval, s.RechecksFailed)
}

func (r *recheckEnv) wantSchedule(name, want string) {
	r.t.Helper()
	if got := r.schedule(name); got != want {
		r.t.Errorf("%s: %s, want %s", name, got, want)
	}
}

// begin calls BeginRecheck and fails the test unless ok matches.
func (r *recheckEnv) begin(name string, want bool) iface.RecheckToken {
	r.t.Helper()
	tok, index, ok := r.m.BeginRecheck(name)
	if ok != want {
		r.t.Fatalf("BeginRecheck(%s) at %v: %v, want %v (%s)", name, r.clock.now().Sub(r.start), ok, want, r.schedule(name))
	}
	if ok && index != r.m.PlanState(name).Index {
		r.t.Errorf("BeginRecheck index %d, row index %d", index, r.m.PlanState(name).Index)
	}
	return tok
}

// reread runs a notice and its debounced re-read.
func (r *recheckEnv) reread() {
	r.t.Helper()
	before := r.src.Reads()
	if !r.src.Notice() {
		r.t.Fatal("no active Watch call")
	}
	if !r.timers.WaitPending(2, 2*time.Second) {
		r.t.Fatalf("no debounce timer: %d pending", r.timers.Pending())
	}
	r.timers.Advance(iface.Debounce)
	if got := r.src.Reads(); got != before+1 {
		r.t.Fatalf("reads %d, want %d", got, before+1)
	}
}

func (r *recheckEnv) count(name, result string) int64 {
	return r.live.Get(stats.InterfaceRechecksTotal, "interface", name, "result", result)
}

// TestDemotionRecheck checks criterion K1 of design 0012: the recheck
// schedule of a demotion that never expires, BeginRecheck's conditions,
// the ends and their reset, row changes, the cap, and stale tokens
// (design 0012 D7-D9), with the injected clock.
func TestDemotionRecheck(t *testing.T) {
	t.Run("schedule", func(t *testing.T) {
		r := newRecheckEnv(t, 30*time.Second, 5*time.Minute)
		demote(r.m, "eth-a")
		r.wantSchedule("eth-a", "due 30s every 30s failed 0")
		if l := r.logs(); !strings.Contains(l, `msg="interface demoted" interface=eth-a device=en7 reason=timeout recheck_in=30s`) {
			t.Errorf("demoted line:\n%s", l)
		}
		// Before the due time: not due, and no recheck.
		r.at(30*time.Second - time.Millisecond)
		if st := r.m.PlanState("eth-a"); !st.Demoted || st.Due {
			t.Errorf("before 30 s: %+v", st)
		}
		r.begin("eth-a", false)
		// Long after the due time the demotion is still there: no expiry.
		r.at(10 * time.Hour)
		if st := r.m.PlanState("eth-a"); !st.Demoted || !st.Due {
			t.Errorf("after 10 h: %+v", st)
		}
		r.at(30 * time.Second)
		if st := r.m.PlanState("eth-a"); !st.Demoted || !st.Due {
			t.Errorf("at 30 s: %+v", st)
		}
		// Failed rechecks ending at 30 s, 1 m 30 s, 3 m 30 s, 7 m 30 s,
		// and 12 m 30 s make it due 1, 2, 4, 5, and 5 min later.
		for i, c := range []struct{ end, due, every string }{
			{"30s", "1m30s", "1m0s"},
			{"1m30s", "3m30s", "2m0s"},
			{"3m30s", "7m30s", "4m0s"},
			{"7m30s", "12m30s", "5m0s"},
			{"12m30s", "17m30s", "5m0s"},
		} {
			end, _ := time.ParseDuration(c.end)
			r.at(end)
			tok := r.begin("eth-a", true)
			r.begin("eth-a", false) // one at a time
			r.m.EndRecheck(tok, iface.RecheckFailed, iface.ResultTimeout, "7c02")
			r.wantSchedule("eth-a", fmt.Sprintf("due %s every %s failed %d", c.due, c.every, i+1))
			due, _ := time.ParseDuration(c.due)
			r.at(due - time.Millisecond)
			r.begin("eth-a", false)
		}
		if n := r.count("eth-a", iface.RecheckFailed); n != 5 {
			t.Errorf("interface_rechecks_total failed %d, want 5", n)
		}
		for _, next := range []string{"1m0s", "2m0s", "4m0s", "5m0s"} {
			want := `msg="interface recheck" interface=eth-a device=en7 result=failed reason=timeout next_in=` + next + ` id=7c02`
			if !strings.Contains(r.logs(), want) {
				t.Errorf("no line %q:\n%s", want, r.logs())
			}
		}
		// An inconclusive recheck keeps the interval.
		r.at(17*time.Minute + 30*time.Second)
		tok := r.begin("eth-a", true)
		r.m.EndRecheck(tok, iface.RecheckInconclusive, iface.ResultRefused, "7c03")
		r.wantSchedule("eth-a", "due 22m30s every 5m0s failed 5")
		if !strings.Contains(r.logs(), `msg="interface recheck" interface=eth-a device=en7 result=inconclusive reason=refused next_in=5m0s id=7c03`) {
			t.Errorf("inconclusive line:\n%s", r.logs())
		}
		// The interface_state gauge stays demoted through every recheck.
		if g := r.live.Get(stats.InterfaceState, "interface", "eth-a", "state", iface.StateDemoted); g != 1 {
			t.Errorf("demoted gauge %d", g)
		}
		// A trigger while demoted changes nothing.
		r.at(22*time.Minute + 30*time.Second)
		demote(r.m, "eth-a")
		r.wantSchedule("eth-a", "due 22m30s every 5m0s failed 5")
		if n := strings.Count(r.logs(), `msg="interface demoted" interface=eth-a`); n != 1 {
			t.Errorf("%d demoted lines", n)
		}
	})

	t.Run("ends reset the schedule", func(t *testing.T) {
		r := newRecheckEnv(t, 30*time.Second, 5*time.Minute)
		demote(r.m, "eth-a")
		r.at(30 * time.Second)
		tok := r.begin("eth-a", true)
		r.m.EndRecheck(tok, iface.RecheckFailed, iface.ResultTimeout, "")
		r.at(90 * time.Second)
		tok = r.begin("eth-a", true)
		r.m.EndRecheck(tok, iface.RecheckConnected, "", "7c04")
		if st := r.m.PlanState("eth-a"); st.Demoted || st.Due {
			t.Errorf("after a connected recheck: %+v", st)
		}
		if !strings.Contains(r.logs(), `msg="interface restored" interface=eth-a cause=rechecked demoted_for=1m30s id=7c04`) {
			t.Errorf("restored line:\n%s", r.logs())
		}
		if r.count("eth-a", iface.RecheckConnected) != 1 {
			t.Errorf("connected count %d", r.count("eth-a", iface.RecheckConnected))
		}
		// The next demotion starts at the base again.
		r.at(2 * time.Minute)
		demote(r.m, "eth-a")
		r.wantSchedule("eth-a", "due 2m30s every 30s failed 0")
		r.at(2*time.Minute + 30*time.Second)
		tok = r.begin("eth-a", true)
		r.m.EndRecheck(tok, iface.RecheckFailed, iface.ResultTimeout, "")
		r.wantSchedule("eth-a", "due 3m30s every 1m0s failed 1")
		// A connection through eth-a in a plan ends it with cause
		// connected and the dial's id.
		r.at(3 * time.Minute)
		r.m.Report([]iface.Tried{{Interface: "eth-a", Result: iface.ResultConnected}}, "eth-a", "7c05")
		if !strings.Contains(r.logs(), `msg="interface restored" interface=eth-a cause=connected demoted_for=1m0s id=7c05`) {
			t.Errorf("connected line:\n%s", r.logs())
		}
		r.at(4 * time.Minute)
		demote(r.m, "eth-a")
		r.wantSchedule("eth-a", "due 4m30s every 30s failed 0")
		for _, gone := range []string{"cause=expired", "cause=state_changed"} {
			if strings.Contains(r.logs(), gone) {
				t.Errorf("%s logged:\n%s", gone, r.logs())
			}
		}
	})

	t.Run("row changes make it due", func(t *testing.T) {
		for _, c := range []struct {
			name   string
			change func(*iface.Link)
		}{
			{"index", func(l *iface.Link) { l.Index = 17 }},
			{"families", func(l *iface.Link) {
				l.Addrs = append(l.Addrs, netip.MustParseAddr("2001:db8::7"))
				l.Default6 = iface.RouteScoped
			}},
			{"usable addresses", func(l *iface.Link) { l.Addrs = addrs("198.18.0.17") }},
		} {
			t.Run(c.name, func(t *testing.T) {
				r := newRecheckEnv(t, 30*time.Second, 5*time.Minute)
				demote(r.m, "eth-a")
				r.at(30 * time.Second)
				tok := r.begin("eth-a", true)
				r.m.EndRecheck(tok, iface.RecheckFailed, iface.ResultTimeout, "")
				r.wantSchedule("eth-a", "due 1m30s every 1m0s failed 1")
				r.at(40 * time.Second)
				r.src.Update("en7", c.change)
				r.reread()
				r.wantSchedule("eth-a", "due 40s every 30s failed 1")
				if st := r.m.PlanState("eth-a"); !st.Demoted || !st.Due {
					t.Errorf("after the change: %+v", st)
				}
				if strings.Contains(r.logs(), "interface restored") {
					t.Errorf("a row change ended the demotion:\n%s", r.logs())
				}
			})
		}
		t.Run("reason", func(t *testing.T) {
			r := newRecheckEnv(t, 30*time.Second, 5*time.Minute)
			demote(r.m, "eth-a")
			r.at(30 * time.Second)
			tok := r.begin("eth-a", true)
			r.m.EndRecheck(tok, iface.RecheckFailed, iface.ResultTimeout, "")
			// Offline: never due, and no recheck; status shows offline
			// with an empty recheck_at.
			r.at(2 * time.Minute)
			r.src.Update("en7", func(l *iface.Link) { l.Media = iface.MediaInactive })
			r.reread()
			if st := r.m.PlanState("eth-a"); st.Online || st.Demoted || st.Due {
				t.Errorf("offline: %+v", st)
			}
			r.begin("eth-a", false)
			if s := r.status("eth-a"); s.State != iface.StateOffline || !s.RecheckAt.IsZero() || s.Reason != iface.ReasonLinkDown {
				t.Errorf("offline status %+v", s)
			}
			// Back online: still demoted, due at once, base interval.
			r.at(3 * time.Minute)
			r.src.Update("en7", func(l *iface.Link) { l.Media = iface.MediaActive })
			r.reread()
			r.wantSchedule("eth-a", "due 3m0s every 30s failed 1")
			if g := r.live.Get(stats.InterfaceState, "interface", "eth-a", "state", iface.StateDemoted); g != 1 {
				t.Errorf("demoted gauge %d after coming back", g)
			}
		})
		t.Run("same row", func(t *testing.T) {
			r := newRecheckEnv(t, 30*time.Second, 5*time.Minute)
			demote(r.m, "eth-a")
			r.at(10 * time.Second)
			// The same addresses in another order are the same row.
			r.src.Update("en7", func(l *iface.Link) { l.Addrs = addrs("fe80::7", "198.18.0.7") })
			r.reread()
			r.wantSchedule("eth-a", "due 30s every 30s failed 0")
		})
	})

	t.Run("cap below the base", func(t *testing.T) {
		r := newRecheckEnv(t, 30*time.Second, 10*time.Second)
		demote(r.m, "eth-a")
		for i, end := range []time.Duration{30 * time.Second, time.Minute, 90 * time.Second} {
			r.at(end)
			tok := r.begin("eth-a", true)
			r.m.EndRecheck(tok, iface.RecheckFailed, iface.ResultUnreachable, "")
			r.wantSchedule("eth-a", fmt.Sprintf("due %v every 30s failed %d", end+30*time.Second, i+1))
		}
	})

	t.Run("canceled is release-only", func(t *testing.T) {
		// OI-0006 AV-R2: a canceled recheck records nothing and leaves the
		// interface due.
		r := newRecheckEnv(t, 30*time.Second, 5*time.Minute)
		demote(r.m, "eth-a")
		r.at(30 * time.Second)
		tok := r.begin("eth-a", true)
		r.at(31 * time.Second)
		r.m.EndRecheck(tok, iface.RecheckCanceled, "", "7c06")
		r.wantSchedule("eth-a", "due 30s every 30s failed 0")
		for _, res := range []string{iface.RecheckFailed, iface.RecheckInconclusive, iface.RecheckConnected} {
			if n := r.count("eth-a", res); n != 0 {
				t.Errorf("%s counted %d", res, n)
			}
		}
		if strings.Contains(r.logs(), "interface recheck") {
			t.Errorf("a canceled recheck wrote a line:\n%s", r.logs())
		}
		r.begin("eth-a", true)
	})

	t.Run("stale tokens", func(t *testing.T) {
		stale := func(t *testing.T, r *recheckEnv, tok iface.RecheckToken, want string) {
			t.Helper()
			r.m.EndRecheck(tok, iface.RecheckFailed, iface.ResultTimeout, "7c07")
			r.wantSchedule("eth-a", want)
			if n := r.count("eth-a", iface.RecheckFailed); n != 0 {
				t.Errorf("a stale result counted %d", n)
			}
			if strings.Contains(r.logs(), "interface recheck") {
				t.Errorf("a stale result wrote a line:\n%s", r.logs())
			}
			r.mu.Lock()
			last := r.ended[len(r.ended)-1]
			r.mu.Unlock()
			if last != "eth-a failed false" {
				t.Errorf("hook %q", last)
			}
		}
		t.Run("row change", func(t *testing.T) {
			r := newRecheckEnv(t, 30*time.Second, 5*time.Minute)
			demote(r.m, "eth-a")
			r.at(30 * time.Second)
			tok := r.begin("eth-a", true)
			r.at(31 * time.Second)
			r.src.Update("en7", func(l *iface.Link) { l.Index = 17 })
			r.reread()
			// Due at once, but the stale recheck still holds the
			// reservation until it ends.
			r.begin("eth-a", false)
			stale(t, r, tok, "due 31s every 30s failed 0")
			r.begin("eth-a", true)
		})
		t.Run("connected end and a new demotion", func(t *testing.T) {
			r := newRecheckEnv(t, 30*time.Second, 5*time.Minute)
			demote(r.m, "eth-a")
			r.at(30 * time.Second)
			tok := r.begin("eth-a", true)
			r.m.Report([]iface.Tried{{Interface: "eth-a", Result: iface.ResultConnected}}, "eth-a", "")
			r.at(40 * time.Second)
			demote(r.m, "eth-a")
			stale(t, r, tok, "due 1m10s every 30s failed 0")
		})
		t.Run("reload that changed kind", func(t *testing.T) {
			r := newRecheckEnv(t, 30*time.Second, 5*time.Minute)
			demote(r.m, "eth-a")
			r.at(30 * time.Second)
			tok := r.begin("eth-a", true)
			changed := defs3()
			changed[0].Kind = iface.KindWired // rows3's en7 is wired, so it stays online
			if err := r.m.Configure(changed, 30*time.Second, 5*time.Minute); err != nil {
				t.Fatal(err)
			}
			if s := r.status("eth-a"); s.State != iface.StateOnline || s.RechecksFailed != 0 {
				t.Errorf("after the reload: %+v", s)
			}
			// The new entry is demoted and due while the old entry's
			// recheck is still in flight: it gets no second recheck until
			// that one ends (design 0012 D8, "in the whole process").
			demote(r.m, "eth-a")
			r.at(time.Minute)
			if st := r.m.PlanState("eth-a"); !st.Demoted || !st.Due {
				t.Fatalf("new entry not due: %+v", st)
			}
			r.begin("eth-a", false)
			r.m.EndRecheck(tok, iface.RecheckFailed, iface.ResultTimeout, "7c07")
			if n := r.count("eth-a", iface.RecheckFailed); n != 0 || strings.Contains(r.logs(), "interface recheck") {
				t.Errorf("a stale result counted %d:\n%s", n, r.logs())
			}
			r.wantSchedule("eth-a", "due 1m0s every 30s failed 0")
			r.begin("eth-a", true)
		})
	})

	t.Run("reload", func(t *testing.T) {
		r := newRecheckEnv(t, 30*time.Second, 5*time.Minute)
		demote(r.m, "eth-a")
		for _, end := range []time.Duration{30 * time.Second, 90 * time.Second, 210 * time.Second} {
			r.at(end)
			tok := r.begin("eth-a", true)
			r.m.EndRecheck(tok, iface.RecheckFailed, iface.ResultTimeout, "")
		}
		r.wantSchedule("eth-a", "due 7m30s every 4m0s failed 3")
		// An unchanged definition keeps its demotion, interval, due time,
		// and failed count.
		r.at(4 * time.Minute)
		if err := r.m.Configure(defs3(), 30*time.Second, 5*time.Minute); err != nil {
			t.Fatal(err)
		}
		r.wantSchedule("eth-a", "due 7m30s every 4m0s failed 3")
		// A lowered cap clamps the interval and the due time.
		if err := r.m.Configure(defs3(), 30*time.Second, 2*time.Minute); err != nil {
			t.Fatal(err)
		}
		r.wantSchedule("eth-a", "due 6m0s every 2m0s failed 3")
		// "0s" ends every demotion with cause disabled.
		demote(r.m, "eth-b")
		if err := r.m.Configure(defs3(), 0, 2*time.Minute); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"eth-a", "eth-b"} {
			if st := r.m.PlanState(name); st.Demoted || st.Due {
				t.Errorf("%s after 0s: %+v", name, st)
			}
			want := `msg="interface restored" interface=` + name + ` cause=disabled demoted_for=`
			if !strings.Contains(r.logs(), want) {
				t.Errorf("no line %q:\n%s", want, r.logs())
			}
		}
		if strings.Contains(r.logs(), "cause=disabled demoted_for=4m0s id=") {
			t.Errorf("a disabled end carries an id:\n%s", r.logs())
		}
		demote(r.m, "eth-a")
		if r.m.PlanState("eth-a").Demoted {
			t.Errorf("demoted with 0s")
		}
	})

	t.Run("context follows the run", func(t *testing.T) {
		// OI-0006 AV-R2: after every definition is removed and added
		// back, Context is the new run's, not the canceled one.
		r := newRecheckEnv(t, 30*time.Second, 5*time.Minute)
		first := r.m.Context()
		if first.Err() != nil {
			t.Fatalf("running monitor's context: %v", first.Err())
		}
		if err := r.m.Configure(nil, 30*time.Second, 5*time.Minute); err != nil {
			t.Fatal(err)
		}
		if first.Err() == nil || r.m.Context().Err() == nil {
			t.Errorf("the run's context outlived the last definition")
		}
		if err := r.m.Configure(defs3(), 30*time.Second, 5*time.Minute); err != nil {
			t.Fatal(err)
		}
		if r.m.Context().Err() != nil {
			t.Errorf("the new run's context is canceled")
		}
		r.m.Stop()
		if r.m.Context().Err() == nil {
			t.Errorf("Stop left the context running")
		}
		r.begin("eth-a", false)
	})
}

// TestPlanRechecks checks the conditions of design 0012 D8 on a plan:
// a dial carried by a bound group rechecks the demoted interfaces that
// were due, come before the carrier in the order before demotion, hold
// the connected address in their group, and did not run.
func TestPlanRechecks(t *testing.T) {
	ap := netip.MustParseAddrPort
	states := map[string]iface.PlanState{
		"eth-a": {Online: true, Families: iface.IPv4, Index: 7, Demoted: true, Due: true},
		"eth-b": {Online: true, Families: iface.IPv4 | iface.IPv6, Index: 8},
		"wifi":  {Online: true, Families: iface.IPv4, Index: 4, Demoted: true},
	}
	state := func(name string) iface.PlanState { return states[name] }
	list := []string{"eth-a", "eth-b", "wifi"}
	pub := func(a string) iface.PlanAddr { return iface.PlanAddr{Addr: ap(a)} }
	v4 := iface.BuildPlan(list, state, []iface.PlanAddr{pub("203.0.113.10:443")})
	if !v4.Due["eth-a"] || v4.Due["wifi"] || v4.Due["eth-b"] {
		t.Fatalf("due %v", v4.Due)
	}
	carriedB := []iface.Tried{{Interface: "eth-b", Result: iface.ResultConnected}}
	for _, c := range []struct {
		name    string
		plan    iface.Plan
		tried   []iface.Tried
		carried string
		addr    string
		want    string
	}{
		{"carried after a due interface", v4, carriedB, "eth-b", "203.0.113.10:443", "eth-a"},
		{"group 0 carried", iface.BuildPlan(list, state, []iface.PlanAddr{{Addr: ap("10.20.0.5:443"), Unbound: true}, pub("203.0.113.10:443")}),
			nil, "", "10.20.0.5:443", ""},
		{"failed dial", v4, []iface.Tried{{Interface: "eth-b", Result: iface.ResultTimeout}}, "", "203.0.113.10:443", ""},
		{"another address than the group holds", v4, carriedB, "eth-b", "203.0.113.11:443", ""},
		{"family the due interface lacks", iface.BuildPlan(list, state, []iface.PlanAddr{pub("[2001:db8::10]:443"), pub("203.0.113.13:443")}),
			carriedB, "eth-b", "[2001:db8::10]:443", ""},
		{"carrier first in the order before demotion", iface.BuildPlan(list, state, []iface.PlanAddr{{Addr: ap("10.20.0.6:443"), Unbound: true, RouteIndex: 8}}),
			carriedB, "eth-b", "10.20.0.6:443", ""},
		{"the due interface ran", v4, []iface.Tried{{Interface: "eth-b", Result: iface.ResultTimeout}, {Interface: "wifi", Result: iface.ResultTimeout},
			{Interface: "eth-a", Result: iface.ResultTimeout}}, "", "203.0.113.10:443", ""},
	} {
		got := strings.Join(c.plan.Rechecks(c.tried, c.carried, ap(c.addr)), ",")
		if got != c.want {
			t.Errorf("%s: rechecks %q, want %q (order %v, due %v)", c.name, got, c.want, c.plan.Order, c.plan.Due)
		}
	}
	// A demoted interface that is due and ran without connecting before
	// a later demoted one carried the dial starts none.
	states["wifi"] = iface.PlanState{Online: true, Families: iface.IPv4, Index: 4, Demoted: true, Due: true}
	both := iface.BuildPlan([]string{"eth-a", "wifi", "eth-b"}, state, []iface.PlanAddr{pub("203.0.113.10:443")})
	tried := []iface.Tried{{Interface: "eth-b", Result: iface.ResultTimeout}, {Interface: "eth-a", Result: iface.ResultUnreachable},
		{Interface: "wifi", Result: iface.ResultConnected}}
	if got := both.Rechecks(tried, "wifi", ap("203.0.113.10:443")); len(got) != 0 {
		t.Errorf("rechecks after eth-a ran: %v", got)
	}
}
