package proxy

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/iface"
	"github.com/neutrospec/cuttle/internal/stats"
	"github.com/neutrospec/cuttle/internal/testenv"
)

// recheckProxy is the [proxy] part of criterion K2 of design 0012.
const recheckProxy = `interfaces = ["eth-a", "eth-b"]
interface_attempt_timeout = "300ms"
connect_timeout = "2s"
interface_demotion = "1s"
interface_recheck_max = "4s"
`

// recheckEnd is one end of a recheck that the monitor's test hook saw.
type recheckEnd struct {
	name, result string
	recorded     bool
	at           time.Time
}

// rechecks records the ends of rechecks through the monitor's test hook
// (design 0012 Interfaces).
type rechecks struct {
	mu    sync.Mutex
	ended []recheckEnd
}

func watchRechecks(e *env) *rechecks {
	r := &rechecks{}
	e.p.ifm.SetRecheckHook(func(name, result string, recorded bool) {
		r.mu.Lock()
		r.ended = append(r.ended, recheckEnd{name, result, recorded, time.Now()})
		r.mu.Unlock()
	})
	return r
}

func (r *rechecks) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.ended)
}

// wait waits, at most 5 s, until n rechecks have ended and returns the
// nth.
func (r *rechecks) wait(t *testing.T, n int) recheckEnd {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		r.mu.Lock()
		if len(r.ended) >= n {
			end := r.ended[n-1]
			r.mu.Unlock()
			return end
		}
		r.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatalf("want %d ended rechecks, have %d", n, r.count())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// recheckTest is one instance of K2 with its fake clock and the ends of
// its rechecks; n counts the decisions that the test expects.
type recheckTest struct {
	*env
	t      *testing.T
	clock  *fakeClock
	rc     *rechecks
	src    *testenv.Interfaces
	timers *testenv.Timers
	n      int
}

func newRecheckTest(t *testing.T, proxyKeys, rest string, opt envOptions) *recheckTest {
	t.Helper()
	clock := newFakeClock()
	opt.clock = clock.Now
	e, src, timers := newIfaceEnv(t, ifaceConfig(proxyKeys, rest), opt)
	e.net.Map("other.cuttle.test", "203.0.113.10")
	return &recheckTest{env: e, t: t, clock: clock, rc: watchRechecks(e), src: src, timers: timers}
}

// connect sends a CONNECT as the client at peer and returns its decision
// line.
func (r *recheckTest) connect(peer, target string) map[string]string {
	r.t.Helper()
	if res := r.ask(peer, connectReq(target)); res.StatusCode != 200 {
		r.t.Fatalf("CONNECT %s: %d", target, res.StatusCode)
	}
	r.n++
	return r.lastDecision(r.n)
}

// get sends a plain-HTTP GET through a keep-alive client and returns its
// decision line.
func (r *recheckTest) get(c *http.Client, url string) map[string]string {
	r.t.Helper()
	pooledGet(r.t, c, url)
	r.n++
	return r.lastDecision(r.n)
}

// dials lists the recorded dials of one interface.
func (r *recheckTest) dials(name string) []testenv.Event {
	var out []testenv.Event
	for _, ev := range r.net.DialEvents() {
		if ev.Interface == name {
			out = append(out, ev)
		}
	}
	return out
}

// schedule returns eth-a's state, recheck interval, and failed count from
// the status.
func (r *recheckTest) schedule() string {
	for _, s := range r.p.InterfaceStatus() {
		if s.Name == "eth-a" {
			return fmt.Sprintf("%s every %v failed %d", s.State, s.RecheckInterval, s.RechecksFailed)
		}
	}
	return "absent"
}

func (r *recheckTest) wantSchedule(want string) {
	r.t.Helper()
	if got := r.schedule(); got != want {
		r.t.Errorf("eth-a: %s, want %s", got, want)
	}
}

// recheckLine checks that the log holds an interface recheck line with
// these fields and the decision's id.
func (r *recheckTest) recheckLine(fields string, d map[string]string) {
	r.t.Helper()
	want := `msg="interface recheck" interface=eth-a device=en7 ` + fields + ` id=` + d["id"]
	if d["id"] == "" || !strings.Contains(r.logs.String(), want) {
		r.t.Errorf("no line %q:\n%s", want, r.logs.String())
	}
}

func (r *recheckTest) counted(result string) int64 {
	return r.p.Live().Get(stats.InterfaceRechecksTotal, "interface", "eth-a", "result", result)
}

// demoteA demotes eth-a: it times out, or fails with errno when one is
// given, and eth-b carries a CONNECT.
func (r *recheckTest) demoteA(peer string, errno syscall.Errno) {
	r.t.Helper()
	b := testenv.Blackhole
	reason := "timeout"
	if errno != 0 {
		b, reason = testenv.Errno(errno), "unreachable"
	}
	r.net.OnInterface("eth-a", "", b)
	d := r.connect(peer, "origin.cuttle.test:443")
	checkDecision(r.t, d, map[string]string{"interface": "eth-b", "skipped": "eth-a:" + reason})
	if st := r.p.ifm.PlanState("eth-a"); !st.Demoted {
		r.t.Fatalf("eth-a not demoted: %+v", st)
	}
}

// noRecheckField checks that no decision line carries a recheck and that
// there is one line per request (design 0012 D10).
func (r *recheckTest) noRecheckField() {
	r.t.Helper()
	ds := r.logs.decisions()
	if len(ds) != r.n {
		r.t.Errorf("%d decision lines, want %d", len(ds), r.n)
	}
	for _, d := range ds {
		for k := range d {
			if strings.Contains(k, "recheck") {
				r.t.Errorf("decision line with %s: %v", k, d)
			}
		}
	}
}

// TestInterfaceRecheck checks criterion K2 of design 0012 (D7-D10): a
// recheck runs only after a request's own dial connected through a later
// interface, to the address that connected, at most once per interface,
// on the doubling schedule; it writes nothing, is never handed to the
// request, and restores the interface only when it connects.
func TestInterfaceRecheck(t *testing.T) {
	t.Run("schedule and results", func(t *testing.T) {
		r := newRecheckTest(t, recheckProxy, "", envOptions{})
		r.net.Map("third.cuttle.test", "203.0.113.11")
		r.net.Route("203.0.113.11:80", r.http.Addr)
		r.demoteA("", 0)
		r.wantSchedule("demoted every 1s failed 0")

		// (a) Before the due time, requests make no eth-a dial.
		r.net.Reset()
		r.clock.Advance(time.Second - time.Millisecond)
		d := r.connect("", "other.cuttle.test:443")
		checkSkipped(t, d, "eth-a:demoted")
		wantDials(t, r.net, "eth-b 203.0.113.10:443")
		if r.rc.count() != 0 {
			t.Fatalf("a recheck before the due time")
		}

		// (b) Due: the request connects through eth-b with no eth-a dial in
		// its plan, then exactly one eth-a dial to the address and port that
		// connected, which fails after the attempt timeout.
		r.clock.Advance(time.Millisecond)
		r.net.Reset()
		d = r.connect("", "other.cuttle.test:443")
		checkDecision(t, d, map[string]string{"interface": "eth-b", "skipped": "eth-a:demoted"})
		end := r.rc.wait(t, 1)
		ev := r.net.DialEvents()
		wantDials(t, r.net, "eth-b 203.0.113.10:443", "eth-a 203.0.113.10:443")
		if len(ev) == 2 {
			if ev[1].At.Before(ev[0].At) {
				t.Errorf("the recheck started before the request's dial")
			}
			if took := end.at.Sub(ev[1].At); took < 200*time.Millisecond || took > 400*time.Millisecond {
				t.Errorf("the recheck ended after %v, want 300 ± 100 ms", took)
			}
		}
		if end.name != "eth-a" || end.result != iface.RecheckFailed || !end.recorded {
			t.Errorf("recheck end %+v", end)
		}
		r.recheckLine("result=failed reason=timeout next_in=2s", d)
		if n := r.counted(iface.RecheckFailed); n != 1 {
			t.Errorf("interface_rechecks_total failed %d, want 1", n)
		}
		r.wantSchedule("demoted every 2s failed 1")

		// (c) The next recheck is due 2 s after the first ended, and the
		// following ones 4 s and 4 s after each other.
		for i, every := range []time.Duration{2 * time.Second, 4 * time.Second, 4 * time.Second} {
			r.net.Reset()
			r.clock.Advance(every - time.Millisecond)
			r.connect("", "other.cuttle.test:443")
			wantDials(t, r.net, "eth-b 203.0.113.10:443")
			r.net.Reset()
			r.clock.Advance(time.Millisecond)
			d = r.connect("", "other.cuttle.test:443")
			r.rc.wait(t, i+2)
			wantDials(t, r.net, "eth-b 203.0.113.10:443", "eth-a 203.0.113.10:443")
			r.recheckLine("result=failed reason=timeout next_in=4s", d)
		}
		r.wantSchedule("demoted every 4s failed 4")

		// (d) 20 concurrent requests while due make exactly one recheck.
		r.clock.Advance(4 * time.Second)
		r.net.Reset()
		var wg sync.WaitGroup
		errs := make(chan error, 20)
		for range 20 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs <- connectOnce(r.addr, "other.cuttle.test:443")
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		r.n += 20
		r.waitDecisions(r.n)
		r.rc.wait(t, 5)
		if got := len(r.dials("eth-a")); got != 1 {
			t.Errorf("20 concurrent requests made %d recheck dials, want 1", got)
		}

		// (e) With eth-a routing again, the next recheck connects. Its
		// connection writes nothing and is closed, eth-a is restored, the
		// idle connection pooled on eth-b closes, and the next request
		// dials eth-a first.
		c, _ := r.goClient()
		r.net.Reset()
		r.get(c, "http://plain.cuttle.test/echo")
		wantDials(t, r.net, "eth-b 203.0.113.10:80")
		r.net.ClearInterface("eth-a")
		r.clock.Advance(4 * time.Second)
		r.net.Reset()
		d = r.connect("", "other.cuttle.test:443")
		checkDecision(t, d, map[string]string{"interface": "eth-b", "skipped": "eth-a:demoted"})
		end = r.rc.wait(t, 6)
		if end.result != iface.RecheckConnected || !end.recorded {
			t.Errorf("recheck end %+v", end)
		}
		wantDials(t, r.net, "eth-b 203.0.113.10:443", "eth-a 203.0.113.10:443")
		if a := r.dials("eth-a"); len(a) == 1 && (!a[0].Connected() || a[0].Written() != 0 || !a[0].Closed()) {
			t.Errorf("recheck connection: connected %v, %d bytes written, closed %v", a[0].Connected(), a[0].Written(), a[0].Closed())
		}
		if !strings.Contains(r.logs.String(), `msg="interface restored" interface=eth-a cause=rechecked demoted_for=`) ||
			!strings.Contains(r.logs.String(), `cause=rechecked demoted_for=19s id=`+d["id"]) {
			t.Errorf("restored line:\n%s", r.logs.String())
		}
		if g := r.p.Live().Get(stats.InterfaceState, "interface", "eth-a", "state", iface.StateOnline); g != 1 {
			t.Errorf("eth-a online gauge %d", g)
		}
		if n := r.counted(iface.RecheckConnected); n != 1 {
			t.Errorf("connected count %d", n)
		}
		r.net.Reset()
		r.get(c, "http://plain.cuttle.test/echo")
		wantDials(t, r.net, "eth-a 203.0.113.10:80")

		// (f) A refused recheck is inconclusive: eth-a stays demoted and
		// the interval stays.
		r.demoteA("", 0)
		r.net.OnInterface("eth-a", "", testenv.Refuse)
		r.clock.Advance(time.Second)
		d = r.connect("", "other.cuttle.test:443")
		if end := r.rc.wait(t, 7); end.result != iface.RecheckInconclusive {
			t.Errorf("refused recheck %+v", end)
		}
		r.recheckLine("result=inconclusive reason=refused next_in=1s", d)
		r.wantSchedule("demoted every 1s failed 0")

		// (g) A row change while demoted and not due makes eth-a due at
		// once with the base interval; the next request still connects on
		// eth-b without an eth-a attempt and then rechecks it.
		r.net.OnInterface("eth-a", "", testenv.Blackhole)
		r.clock.Advance(time.Second)
		r.connect("", "other.cuttle.test:443")
		r.rc.wait(t, 8)
		r.wantSchedule("demoted every 2s failed 1")
		r.src.Update("en7", func(l *iface.Link) { l.Addrs = append(l.Addrs, netip.MustParseAddr("198.18.0.17")) })
		reread(t, r.src, r.timers)
		r.wantSchedule("demoted every 1s failed 1")
		if st := r.p.ifm.PlanState("eth-a"); !st.Due {
			t.Errorf("not due after the row change: %+v", st)
		}
		r.net.Reset()
		d = r.connect("", "other.cuttle.test:443")
		checkSkipped(t, d, "eth-a:demoted")
		r.rc.wait(t, 9)
		wantDials(t, r.net, "eth-b 203.0.113.10:443", "eth-a 203.0.113.10:443")
		r.recheckLine("result=failed reason=timeout next_in=2s", d)

		// With eth-a link_down no recheck starts, and coming back online
		// while demoted closes no idle connection.
		r.net.Reset()
		r.get(c, "http://third.cuttle.test/echo")
		wantDials(t, r.net, "eth-b 203.0.113.11:80")
		r.src.Update("en7", linkDown)
		reread(t, r.src, r.timers)
		r.clock.Advance(2 * time.Second)
		r.net.Reset()
		d = r.connect("", "other.cuttle.test:443")
		checkSkipped(t, d, "eth-a:link_down")
		wantDials(t, r.net, "eth-b 203.0.113.10:443")
		if st := r.p.ifm.PlanState("eth-a"); st.Online || st.Due {
			t.Errorf("offline eth-a: %+v", st)
		}
		r.src.Update("en7", func(l *iface.Link) { l.Media = iface.MediaActive })
		reread(t, r.src, r.timers)
		r.net.Reset()
		r.get(c, "http://third.cuttle.test/echo")
		wantDials(t, r.net) // the idle connection on eth-b is reused
		if r.rc.count() != 9 {
			t.Errorf("%d rechecks, want 9", r.rc.count())
		}
		r.noRecheckField()
	})

	t.Run("pinned list dials the demoted interface", func(t *testing.T) {
		// (h) A rule pinned to eth-a dials it in its plan while it is
		// demoted and due; no separate recheck runs.
		r := newRecheckTest(t, recheckProxy, `
[[rule]]
name = "pin"
hosts = ["pin.cuttle.test"]
action = "direct"
interfaces = ["eth-a"]
`, envOptions{})
		r.net.Map("pin.cuttle.test", "203.0.113.10")
		r.demoteA("", 0)
		r.clock.Advance(time.Second)
		r.net.ClearInterface("eth-a")
		r.net.Reset()
		d := r.connect("", "pin.cuttle.test:443")
		checkDecision(t, d, map[string]string{"interface": "eth-a", "rule": "pin"})
		wantDials(t, r.net, "eth-a 203.0.113.10:443")
		if !strings.Contains(r.logs.String(), `msg="interface restored" interface=eth-a cause=connected demoted_for=1s id=`+d["id"]) {
			t.Errorf("restored line:\n%s", r.logs.String())
		}
		if r.rc.count() != 0 || r.counted(iface.RecheckConnected) != 0 {
			t.Errorf("a separate recheck ran: %d", r.rc.count())
		}
	})

	t.Run("remote client", func(t *testing.T) {
		// (i) A remote client's request starts a recheck like a local one.
		r := newRecheckTest(t, recheckProxy, `
[proxy.remote]
sources = ["10.8.0.1/32"]
allow_direct = true
default = "direct"
`, envOptions{remote: []string{"10.8.0.1"}})
		r.demoteA("10.8.0.1", 0)
		r.clock.Advance(time.Second)
		r.net.Reset()
		d := r.connect("10.8.0.1", "other.cuttle.test:443")
		checkDecision(t, d, map[string]string{"source": "remote", "interface": "eth-b"})
		r.rc.wait(t, 1)
		wantDials(t, r.net, "eth-b 203.0.113.10:443", "eth-a 203.0.113.10:443")
		r.recheckLine("result=failed reason=timeout next_in=2s", d)
	})

	t.Run("upstream", func(t *testing.T) {
		// (j) On an upstream route the recheck dials the upstream's
		// address, writes nothing, and the upstream records no request
		// from it.
		r := newRecheckTest(t, recheckProxy, `
[[upstream]]
name = "up"
address = "203.0.113.20:3128"
disclosure = "none"
interfaces = ["eth-a", "eth-b"]

[[rule]]
name = "via-up"
hosts = ["u.cuttle.test"]
action = "upstream:up"
`, envOptions{})
		rec := r.recorder("203.0.113.20:3128", testenv.UpstreamOptions{}, "u.cuttle.test")
		r.demoteA("", 0)
		r.clock.Advance(time.Second)
		r.net.ClearInterface("eth-a")
		r.net.Reset()
		d := r.connect("", "u.cuttle.test:443")
		checkDecision(t, d, map[string]string{"upstream": "up", "interface": "eth-b"})
		if end := r.rc.wait(t, 1); end.result != iface.RecheckConnected {
			t.Errorf("recheck end %+v", end)
		}
		wantDials(t, r.net, "eth-b 203.0.113.20:3128", "eth-a 203.0.113.20:3128")
		if a := r.dials("eth-a"); len(a) == 1 && (!a[0].Connected() || a[0].Written() != 0 || !a[0].Closed()) {
			t.Errorf("recheck connection: connected %v, %d bytes written, closed %v", a[0].Connected(), a[0].Written(), a[0].Closed())
		}
		deadline := time.Now().Add(5 * time.Second)
		for rec.Connections() < 2 && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		if got := rec.Connections(); got != 2 {
			t.Errorf("upstream accepted %d connections, want the request's and the recheck's", got)
		}
		if reqs := rec.Requests(); len(reqs) != 1 {
			t.Errorf("upstream recorded %d requests, want 1: %+v", len(reqs), reqs)
		}
	})

	t.Run("conditions", func(t *testing.T) {
		// (k) While eth-a is due, no recheck starts for a dial that group
		// 0 carried, for a dial whose carrier came first in its order
		// before demotion, or for an IPv6 address that connected while
		// eth-a, online for IPv4 only, held the name's IPv4 address in its
		// group; the next IPv4 dial through eth-b rechecks eth-a with the
		// address that connected, not the first one it planned.
		rows := ifaceRows()
		rows[1].Addrs = append(rows[1].Addrs, netip.MustParseAddr("2001:db8::8"))
		rows[1].Default6 = iface.RouteScoped
		routes := testenv.NewRoutes()
		routes.Add("0.0.0.0/0", 4)
		routes.Add("10.20.0.0/16", 8) // through eth-b
		r := newRecheckTest(t, recheckProxy, `
[[rule]]
name = "mixed"
hosts = ["mixed.cuttle.test"]
action = "direct"
allow_private = true

[[rule]]
name = "routed"
hosts = ["routed.cuttle.test"]
action = "direct"
allow_private = true
interfaces = ["eth-a", "eth-b"]
bind_private = true
failover_private = true
`, envOptions{interfaces: testenv.NewInterfaces(rows...), routes: routes})
		r.net.Map("mixed.cuttle.test", "10.20.0.5", "203.0.113.10")
		r.net.Map("routed.cuttle.test", "10.20.0.6")
		r.net.Map("dual.cuttle.test", "2001:db8::10", "203.0.113.13")
		// 203.0.113.14 has no listener, so its dial is refused and the
		// group goes on to 203.0.113.12.
		r.net.Map("v4.cuttle.test", "203.0.113.14", "203.0.113.12")
		for _, a := range []string{"10.20.0.5:443", "10.20.0.6:443", "[2001:db8::10]:443", "203.0.113.13:443", "203.0.113.12:443"} {
			r.net.Route(a, r.https.Addr)
		}
		r.demoteA("", 0)
		r.clock.Advance(time.Second)
		r.net.Reset()
		d := r.connect("", "mixed.cuttle.test:443")
		checkDecision(t, d, map[string]string{"rule": "mixed"})
		d = r.connect("", "routed.cuttle.test:443")
		checkDecision(t, d, map[string]string{"rule": "routed", "interface": "eth-b"})
		checkSkipped(t, d, "")
		d = r.connect("", "dual.cuttle.test:443")
		checkDecision(t, d, map[string]string{"interface": "eth-b", "skipped": "eth-a:demoted"})
		wantDials(t, r.net, "- 10.20.0.5:443", "eth-b 10.20.0.6:443", "eth-b [2001:db8::10]:443")
		if r.rc.count() != 0 {
			t.Fatalf("%d rechecks for dials that do not qualify", r.rc.count())
		}
		if st := r.p.ifm.PlanState("eth-a"); !st.Due {
			t.Errorf("eth-a no longer due: %+v", st)
		}
		r.net.Reset()
		d = r.connect("", "v4.cuttle.test:443")
		r.rc.wait(t, 1)
		wantDials(t, r.net, "eth-b 203.0.113.14:443", "eth-b 203.0.113.12:443", "eth-a 203.0.113.12:443")
		r.recheckLine("result=failed reason=timeout next_in=2s", d)
	})

	t.Run("shutdown cancels", func(t *testing.T) {
		// (l) Shutdown while a recheck runs cancels it, and it records
		// nothing. The attempt timeout is long, so the cancel comes first.
		r := newRecheckTest(t, `interfaces = ["eth-a", "eth-b"]
interface_attempt_timeout = "3s"
connect_timeout = "5s"
interface_demotion = "1s"
`, "", envOptions{})
		r.demoteA("", syscall.ENETUNREACH)
		r.net.OnInterface("eth-a", "", testenv.Blackhole)
		r.clock.Advance(time.Second)
		r.connect("", "other.cuttle.test:443")
		deadline := time.Now().Add(5 * time.Second)
		for len(r.dials("eth-a")) < 2 && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		start := time.Now()
		r.p.Close()
		end := r.rc.wait(t, 1)
		if end.result != iface.RecheckCanceled || end.recorded || end.at.Sub(start) > 2*time.Second {
			t.Errorf("recheck end %+v after %v", end, end.at.Sub(start))
		}
		for _, res := range []string{iface.RecheckFailed, iface.RecheckInconclusive, iface.RecheckConnected} {
			if n := r.counted(res); n != 0 {
				t.Errorf("%s counted %d", res, n)
			}
		}
		if strings.Contains(r.logs.String(), "interface recheck") {
			t.Errorf("a canceled recheck wrote a line:\n%s", r.logs.String())
		}
	})

	t.Run("stale result", func(t *testing.T) {
		// (m) A row change while the recheck is in flight, which then fails
		// with ENXIO, leaves the interval at the base and the counter
		// unchanged; the next qualifying dial after it ended rechecks
		// again.
		r := newRecheckTest(t, recheckProxy, "", envOptions{})
		r.demoteA("", 0)
		release := make(chan struct{})
		r.net.OnInterface("eth-a", "", testenv.ErrnoAfter(release, syscall.ENXIO))
		r.clock.Advance(time.Second)
		r.connect("", "other.cuttle.test:443")
		deadline := time.Now().Add(5 * time.Second)
		for len(r.dials("eth-a")) < 2 && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		r.src.Update("en7", func(l *iface.Link) { l.Index = 17 })
		reread(t, r.src, r.timers)
		// A concurrent qualifying dial starts no second recheck while the
		// stale one runs.
		r.connect("", "other.cuttle.test:443")
		if got := len(r.dials("eth-a")); got != 2 {
			t.Errorf("%d eth-a dials while the stale recheck runs, want 2", got)
		}
		close(release)
		end := r.rc.wait(t, 1)
		if end.result != iface.RecheckFailed || end.recorded {
			t.Errorf("stale recheck end %+v", end)
		}
		r.wantSchedule("demoted every 1s failed 0")
		if n := r.counted(iface.RecheckFailed); n != 0 || strings.Contains(r.logs.String(), "interface recheck") {
			t.Errorf("a stale result counted %d:\n%s", n, r.logs.String())
		}
		r.net.OnInterface("eth-a", "", testenv.Blackhole)
		r.net.Reset()
		d := r.connect("", "other.cuttle.test:443")
		r.rc.wait(t, 2)
		wantDials(t, r.net, "eth-b 203.0.113.10:443", "eth-a 203.0.113.10:443")
		if ev := r.dials("eth-a"); len(ev) == 1 && ev[0].Index != 17 {
			t.Errorf("the recheck used index %d, not the new row's 17", ev[0].Index)
		}
		r.recheckLine("result=failed reason=timeout next_in=2s", d)
	})
}

// waitLog waits, at most 5 s, until the log holds want.
func waitLog(t *testing.T, e *env, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(e.logs.String(), want) {
		if time.Now().After(deadline) {
			t.Fatalf("no line %q:\n%s", want, e.logs.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// connectOnce sends a CONNECT to the proxy at addr and closes the tunnel
// as soon as its head arrives.
func connectOnce(addr, target string) error {
	c, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.WriteString(c, connectReq(target)); err != nil {
		return err
	}
	res, err := http.ReadResponse(bufio.NewReader(c), &http.Request{Method: http.MethodConnect})
	if err != nil {
		return err
	}
	if res.StatusCode != 200 {
		return fmt.Errorf("CONNECT %s: %d", target, res.StatusCode)
	}
	return nil
}

// reloadRechecks checks criterion K4 of design 0012 (D7, D9, OI-0006
// AV-R2) for TestReloadInterfaces: a reload keeps an unchanged
// definition's recheck schedule and drops a running recheck of a changed
// one; "0s" ends every demotion with cause disabled, closes the idle
// connections pooled meanwhile, and drops a running recheck; a lowered
// cap takes effect at once; and after every definition was removed and
// added back, rechecks run under the new run's context.
func reloadRechecks(t *testing.T) {
	cfg := ifaceConfig(recheckProxy, "")
	reload := func(t *testing.T, r *recheckTest, text string) {
		t.Helper()
		if err := r.p.Reload(mustParse(t, text)); err != nil {
			t.Fatal(err)
		}
	}
	status := func(r *recheckTest) iface.Status {
		for _, s := range r.p.InterfaceStatus() {
			if s.Name == "eth-a" {
				return s
			}
		}
		return iface.Status{}
	}
	// failTwice runs two failed rechecks, so eth-a is due 4 s later.
	failTwice := func(t *testing.T, r *recheckTest) {
		t.Helper()
		r.demoteA("", 0)
		for i, every := range []time.Duration{time.Second, 2 * time.Second} {
			r.clock.Advance(every)
			r.connect("", "other.cuttle.test:443")
			r.rc.wait(t, i+1)
		}
		r.wantSchedule("demoted every 4s failed 2")
	}

	t.Run("kept and changed definitions", func(t *testing.T) {
		r := newRecheckTest(t, recheckProxy, "", envOptions{})
		failTwice(t, r)
		before := status(r)
		reload(t, r, cfg)
		if after := status(r); after.State != iface.StateDemoted || !after.RecheckAt.Equal(before.RecheckAt) ||
			after.RecheckInterval != before.RecheckInterval || after.RechecksFailed != 2 || !after.Since.Equal(before.Since) {
			t.Errorf("a reload that kept eth-a changed it: %+v, before %+v", after, before)
		}
		// A recheck runs while a reload changes eth-a's mac; its result is
		// dropped and eth-a starts fresh.
		release := make(chan struct{})
		r.net.OnInterface("eth-a", "", testenv.ErrnoAfter(release, syscall.ENETUNREACH))
		r.clock.Advance(4 * time.Second)
		r.connect("", "other.cuttle.test:443")
		waitDials(t, r, "eth-a", 4)
		r.src.Update("en7", func(l *iface.Link) { l.MAC = testenv.TestMAC(0x2a) })
		reload(t, r, strings.Replace(cfg, `mac = "00:00:5e:00:53:0a"`, `mac = "00:00:5e:00:53:2a"`, 1))
		close(release)
		if end := r.rc.wait(t, 3); end.recorded {
			t.Errorf("the recheck of the old definition was recorded: %+v", end)
		}
		if s := status(r); s.State != iface.StateOnline || s.RechecksFailed != 0 || s.RecheckInterval != 0 {
			t.Errorf("changed eth-a: %+v", s)
		}
		if n := r.counted(iface.RecheckFailed); n != 2 {
			t.Errorf("failed count %d, want 2", n)
		}
	})

	t.Run("0s ends every demotion", func(t *testing.T) {
		r := newRecheckTest(t, recheckProxy, "", envOptions{})
		r.demoteA("", 0)
		c, _ := r.goClient()
		r.net.Reset()
		r.get(c, "http://plain.cuttle.test/echo")
		wantDials(t, r.net, "eth-b 203.0.113.10:80")
		release := make(chan struct{})
		r.net.OnInterface("eth-a", "", testenv.ErrnoAfter(release, syscall.ENETUNREACH))
		r.clock.Advance(time.Second)
		r.connect("", "other.cuttle.test:443")
		waitDials(t, r, "eth-a", 1)
		reload(t, r, strings.Replace(cfg, `interface_demotion = "1s"`, `interface_demotion = "0s"`, 1))
		if !strings.Contains(r.logs.String(), `msg="interface restored" interface=eth-a cause=disabled demoted_for=1s`+"\n") {
			t.Errorf("no disabled line without an id:\n%s", r.logs.String())
		}
		close(release)
		if end := r.rc.wait(t, 1); end.recorded {
			t.Errorf("the recheck was recorded: %+v", end)
		}
		if r.counted(iface.RecheckFailed) != 0 || strings.Contains(r.logs.String(), "interface recheck") {
			t.Errorf("the dropped recheck counted or logged:\n%s", r.logs.String())
		}
		r.net.ClearInterface("eth-a")
		r.net.Reset()
		r.get(c, "http://plain.cuttle.test/echo")
		wantDials(t, r.net, "eth-a 203.0.113.10:80")
	})

	t.Run("lowered cap", func(t *testing.T) {
		r := newRecheckTest(t, recheckProxy, "", envOptions{})
		failTwice(t, r)
		reload(t, r, strings.Replace(cfg, `interface_recheck_max = "4s"`, `interface_recheck_max = "2s"`, 1))
		s := status(r)
		if left := s.RecheckAt.Sub(r.clock.Now()); left > 2*time.Second || s.RecheckInterval != 2*time.Second {
			t.Errorf("after lowering the cap: due in %v every %v", left, s.RecheckInterval)
		}
		r.clock.Advance(2 * time.Second)
		r.net.Reset()
		r.connect("", "other.cuttle.test:443")
		r.rc.wait(t, 3)
		wantDials(t, r.net, "eth-b 203.0.113.10:443", "eth-a 203.0.113.10:443")
	})

	t.Run("definitions removed and added back", func(t *testing.T) {
		// OI-0006 AV-R2: the rechecks of the new run are not canceled.
		r := newRecheckTest(t, recheckProxy, "", envOptions{})
		reload(t, r, `
name = "cuttle-test"
[proxy]
default = "direct"
[admin]
listen = ""
`)
		reload(t, r, cfg)
		r.demoteA("", 0)
		r.clock.Advance(time.Second)
		d := r.connect("", "other.cuttle.test:443")
		if end := r.rc.wait(t, 1); end.result != iface.RecheckFailed || !end.recorded {
			t.Errorf("recheck after the definitions came back: %+v", end)
		}
		r.recheckLine("result=failed reason=timeout next_in=2s", d)
	})
}

// waitDials waits, at most 5 s, until the test network has recorded n
// dials through the interface.
func waitDials(t *testing.T, r *recheckTest, name string, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for len(r.dials(name)) < n {
		if time.Now().After(deadline) {
			t.Fatalf("%d dials through %s, want %d", len(r.dials(name)), name, n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
