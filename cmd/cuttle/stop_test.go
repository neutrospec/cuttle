package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/control"
	"github.com/neutrospec/cuttle/internal/paths"
	"github.com/neutrospec/cuttle/internal/proxy"
	"github.com/neutrospec/cuttle/internal/sysx"
	"github.com/neutrospec/cuttle/internal/testenv"
)

// TestDrainBudget checks the drain budgets of design 0011 D8 (H10): 5 s,
// 1 s, and 1 s for darwin SIGTERM and SIGINT, any stop request, and
// Windows SIGINT, and 2.5 s, 0.5 s, and 1 s for Windows SIGTERM, which
// closing the console window sends.
func TestDrainBudget(t *testing.T) {
	full := budget{exchanges: 5 * time.Second, handlers: time.Second, stats: time.Second}
	short := budget{exchanges: 2500 * time.Millisecond, handlers: 500 * time.Millisecond, stats: time.Second}
	for _, c := range []struct {
		goos  string
		cause stopCause
		want  budget
	}{
		{"darwin", causeTerminate, full},
		{"darwin", causeInterrupt, full},
		{"darwin", causeStopRequest, full},
		{"windows", causeInterrupt, full},
		{"windows", causeStopRequest, full},
		{"windows", causeTerminate, short},
	} {
		if got := drainBudget(c.goos, c.cause); got != c.want {
			t.Errorf("drainBudget(%s, %d) = %+v, want %+v", c.goos, c.cause, got, c.want)
		}
	}
	if d := full.exchanges + full.handlers + full.stats; d != 7*time.Second {
		t.Errorf("full budget %v", d)
	}
	if d := short.exchanges + short.handlers + short.stats; d != 4*time.Second {
		t.Errorf("console-close budget %v", d)
	}
	if signalCause(syscall.SIGINT) != causeInterrupt || signalCause(os.Interrupt) != causeInterrupt || signalCause(syscall.SIGTERM) != causeTerminate {
		t.Error("signalCause")
	}
}

// TestSelfDeps checks the own-address readers that serve passes to the
// proxy (OI-0006 AJ-R1): the fresh reader of remote direct dials is the
// system's fresh read, not its 10 s cache; the cache and the invalidation
// come from the same reader; and an injected reader answers both reads.
func TestSelfDeps(t *testing.T) {
	var cached, fresh, invalidated atomic.Int64
	var interval time.Duration
	read := func(d time.Duration) (func() []netip.Addr, func() ([]netip.Addr, error), func()) {
		interval = d
		return func() []netip.Addr { cached.Add(1); return []netip.Addr{netip.MustParseAddr("192.0.2.1")} },
			func() ([]netip.Addr, error) { fresh.Add(1); return []netip.Addr{netip.MustParseAddr("192.0.2.2")}, nil },
			func() { invalidated.Add(1) }
	}
	var d proxy.Deps
	selfDeps(&d, nil, read)
	if interval != 10*time.Second {
		t.Errorf("cache interval %v", interval)
	}
	if got, err := d.SelfAddrsFresh(); err != nil || len(got) != 1 || got[0].String() != "192.0.2.2" || fresh.Load() != 1 || cached.Load() != 0 {
		t.Errorf("fresh read %v %v: %d fresh, %d cached reads", got, err, fresh.Load(), cached.Load())
	}
	if got := d.SelfAddrs(); len(got) != 1 || got[0].String() != "192.0.2.1" || cached.Load() != 1 || fresh.Load() != 1 {
		t.Errorf("cached read %v: %d fresh, %d cached reads", got, fresh.Load(), cached.Load())
	}
	d.SelfChanged()
	if invalidated.Load() != 1 {
		t.Error("SelfChanged does not invalidate the cache")
	}

	injected := func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("198.51.100.7")} }
	d = proxy.Deps{}
	selfDeps(&d, injected, read)
	if got, err := d.SelfAddrsFresh(); err != nil || len(got) != 1 || got[0].String() != "198.51.100.7" {
		t.Errorf("injected fresh read %v %v", got, err)
	}
	if got := d.SelfAddrs(); len(got) != 1 || got[0].String() != "198.51.100.7" {
		t.Errorf("injected cached read %v", got)
	}
	if d.SelfChanged == nil {
		t.Error("no SelfChanged with an injected reader")
	}
	if fresh.Load() != 1 || cached.Load() != 1 {
		t.Errorf("the system reader was read with an injected one: %d fresh, %d cached", fresh.Load(), cached.Load())
	}
}

// TestCrashOutputWarning checks serve's crash output step (design 0011 D5,
// D6): it sets crash.log beside the log before the configuration is
// written or loaded, and a refused file, such as one with an untrusted
// owner, logs one warning and leaves serve running without crash output.
func TestCrashOutputWarning(t *testing.T) {
	orig := crashOutput
	t.Cleanup(func() { crashOutput = orig })
	for _, refuse := range []bool{false, true} {
		lookup, vars := tempEnv(t)
		cfg := filepath.Join(vars["XDG_CONFIG_HOME"], "cuttle", "config.toml")
		want := filepath.Join(vars["XDG_STATE_HOME"], "cuttle", "crash.log")
		var got []string
		refusal := fmt.Errorf("open %s: %w", want, sysx.ErrUntrustedOwner)
		crashOutput = func(path string) error {
			got = append(got, path)
			if _, err := os.Stat(cfg); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("crash output set after the configuration was written: %v", err)
			}
			if refuse {
				return refusal
			}
			return nil
		}
		s, err := prepareServe(lookup, "", io.Discard)
		if err != nil {
			t.Fatalf("refuse %v: %v", refuse, err)
		}
		s.close()
		if len(got) != 1 || got[0] != want {
			t.Errorf("crash output set for %v, want %s once", got, want)
		}
		log, _ := os.ReadFile(s.paths.Log.Path)
		n := strings.Count(string(log), `level=WARN msg="crash output unavailable; running without it"`)
		switch {
		case refuse && (n != 1 || !strings.Contains(string(log), "path="+want) || !strings.Contains(string(log), sysx.ErrUntrustedOwner.Error())):
			t.Errorf("refused crash file: %d warnings:\n%s", n, log)
		case !refuse && n != 0:
			t.Errorf("warning without a refusal:\n%s", log)
		}
	}
}

// callLog records the order of calls from several goroutines.
type callLog struct {
	mu    sync.Mutex
	calls []string
}

func (c *callLog) add(s string) {
	c.mu.Lock()
	c.calls = append(c.calls, s)
	c.mu.Unlock()
}

func (c *callLog) get() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.calls)
}

// wait returns the calls once there are n of them, or after a second: the
// server calls Stop after it has sent the answer, so the client may return
// first.
func (c *callLog) wait(n int) []string {
	deadline := time.Now().Add(time.Second)
	for len(c.get()) < n && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	return c.get()
}

// stopFake is a control service in the test process that records the
// order of the calls it receives.
type stopFake struct {
	pid   int
	calls *callLog
	n     atomic.Int64
}

func (f *stopFake) Status() control.Status {
	f.n.Add(1)
	f.calls.add("status")
	return control.Status{PID: f.pid}
}

func (f *stopFake) Reload() (control.ReloadResult, bool) {
	f.n.Add(1)
	f.calls.add("reload")
	return control.ReloadResult{}, true
}

func (f *stopFake) Stop() {
	f.n.Add(1)
	f.calls.add("stop")
}

// fakeWatch is a ProcessWatch with a fixed answer.
type fakeWatch struct {
	err    error
	waited *time.Duration
	closed *int
}

func (w fakeWatch) Wait(d time.Duration) error { *w.waited = d; return w.err }
func (w fakeWatch) Close() error               { *w.closed++; return nil }

// TestStopCommandSteps checks cuttle stop's steps against a control
// socket served in the test process (design 0011 D8): it reads the PID,
// watches it before it sends the request, prints stopped after the watch
// reports the exit, and exits 1 when the answer names another PID, when
// the timeout passes, or when the watch cannot open, in which case it
// sends no stop request; bad flags exit 2. The watch is injected, so the
// test process is never watched.
func TestStopCommandSteps(t *testing.T) {
	if testing.Short() {
		t.Skip("opens sockets")
	}
	orig := watchProcess
	t.Cleanup(func() { watchProcess = orig })
	lookup, _ := tempEnv(t)
	p, err := paths.Resolve(lookup)
	if err != nil {
		t.Fatal(err)
	}
	sock := p.Control.Path
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		t.Fatal(err)
	}
	serve := func(pid int) (*stopFake, *callLog) {
		t.Helper()
		calls := &callLog{}
		os.Remove(sock)
		l, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		f := &stopFake{pid: pid, calls: calls}
		srv := control.Serve(l, f, slog.New(slog.DiscardHandler))
		t.Cleanup(func() { srv.Close() })
		return f, calls
	}
	var waited time.Duration
	var closed int
	watch := func(calls *callLog, wantPID int, werr, openErr error) {
		watchProcess = func(pid int) (sysx.ProcessWatch, error) {
			calls.add(fmt.Sprintf("watch %d", pid))
			if pid != wantPID {
				t.Errorf("watched pid %d, want %d", pid, wantPID)
			}
			if openErr != nil {
				return nil, openErr
			}
			return fakeWatch{err: werr, waited: &waited, closed: &closed}, nil
		}
	}
	me := os.Getpid() // the fake's stop answer names the test process

	t.Run("stopped", func(t *testing.T) {
		_, calls := serve(me)
		watch(calls, me, nil, nil)
		closed = 0
		code, out, errOut := runCLI(lookup, "stop", "--timeout", "3s")
		if code != 0 || out != fmt.Sprintf("stopped (pid %d)\n", me) || errOut != "" {
			t.Errorf("exit %d, %q, %q", code, out, errOut)
		}
		if want, got := []string{"status", fmt.Sprintf("watch %d", me), "stop"}, calls.wait(3); !slices.Equal(got, want) {
			t.Errorf("calls %v, want %v", got, want)
		}
		if waited <= 0 || waited > 3*time.Second || closed != 1 {
			t.Errorf("waited %v, closed %d", waited, closed)
		}
	})
	t.Run("another pid answers", func(t *testing.T) {
		_, calls := serve(me + 1)
		watch(calls, me+1, nil, nil)
		code, out, errOut := runCLI(lookup, "stop")
		if code != 1 || out != "" || !strings.Contains(errOut, fmt.Sprintf("reached pid %d, not the watched pid %d", me, me+1)) || !strings.Contains(errOut, sock) {
			t.Errorf("exit %d, %q, %q", code, out, errOut)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		_, calls := serve(me)
		watch(calls, me, sysx.ErrStillRunning, nil)
		code, out, errOut := runCLI(lookup, "stop", "--timeout", "2s")
		if code != 1 || out != "" || errOut != fmt.Sprintf("cuttle: the service (pid %d) is still running after 2s\n", me) {
			t.Errorf("exit %d, %q, %q", code, out, errOut)
		}
		if got := calls.wait(3); len(got) != 3 || got[2] != "stop" {
			t.Errorf("calls %v", got)
		}
	})
	t.Run("watch fails", func(t *testing.T) {
		f, calls := serve(me)
		watch(calls, me, nil, errors.New("no such process"))
		code, _, errOut := runCLI(lookup, "stop")
		if code != 1 || !strings.Contains(errOut, fmt.Sprintf("cannot watch the running service (pid %d): no such process", me)) {
			t.Errorf("exit %d, %q", code, errOut)
		}
		time.Sleep(50 * time.Millisecond)
		if got := calls.get(); f.n.Load() != 1 || slices.Contains(got, "stop") {
			t.Errorf("calls %v", got)
		}
	})
	t.Run("usage", func(t *testing.T) {
		for _, args := range [][]string{{"stop", "--timeout", "0s"}, {"stop", "--timeout", "-1s"}, {"stop", "--timeout", "soon"}, {"stop", "extra"}} {
			if code, _, _ := runCLI(lookup, args...); code != exitUsage {
				t.Errorf("%v: exit %d", args, code)
			}
		}
	})
}

// TestShutdownBudgetWindows runs serve in the test process with the
// Windows drain budgets (design 0011 D8): SIGTERM, which closing the
// console window sends, ends a 4 s in-flight exchange with outcome
// shutdown after 2.5 s, while a stop request over the control socket gets
// the full budget and a 3 s exchange completes; serve gives the handlers
// 0.5 s and 1 s of those budgets (OI-0006 AM-R1).
func TestShutdownBudgetWindows(t *testing.T) {
	if testing.Short() {
		t.Skip("serves")
	}
	origin := testenv.NewOrigin(t, testenv.OriginOptions{})
	lookup, vars := tempEnv(t)
	dir := filepath.Join(vars["XDG_CONFIG_HOME"], "cuttle")
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "config.toml"), []byte(serveConfig([]string{"127.0.0.1:18080"}, "")), 0o600)
	handlers := make(chan time.Duration, 2)
	start := func() (*serveState, string, chan<- os.Signal, <-chan int) {
		t.Helper()
		s, err := prepareServe(lookup, "", io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.close)
		s.goos = sysx.Windows.GOOS
		// The handler part of the budget that serve passes (OI-0006
		// AM-R1).
		s.shutdownWithin = func(p *proxy.Proxy, ctx context.Context, d time.Duration) error {
			handlers <- d
			return p.ShutdownWithin(ctx, d)
		}
		bound := make(chan string, 1)
		listen := func(network, _ string) (net.Listener, error) {
			ln, err := net.Listen(network, "127.0.0.1:0")
			if err == nil {
				bound <- ln.Addr().String()
			}
			return ln, err
		}
		signals := make(chan os.Signal, 1)
		done := make(chan int, 1)
		go func() { done <- s.run(io.Discard, listen, signals) }()
		select {
		case addr := <-bound:
			return s, addr, signals, done
		case code := <-done:
			t.Fatalf("serve exited with %d", code)
		case <-time.After(10 * time.Second):
			t.Fatal("listener not bound")
		}
		return nil, "", nil, nil
	}
	slow := func(addr string, ms int) <-chan int {
		res := make(chan int, 1)
		go func() {
			r, err := proxyClient(t, addr).Get(fmt.Sprintf("http://%s/slow?ms=%d", origin.Addr, ms))
			if err != nil {
				res <- 0
				return
			}
			io.Copy(io.Discard, r.Body)
			r.Body.Close()
			res <- r.StatusCode
		}()
		uri := fmt.Sprintf("/slow?ms=%d", ms)
		deadline := time.Now().Add(10 * time.Second)
		for !slices.ContainsFunc(origin.Requests(), func(r testenv.Request) bool { return r.URI == uri }) {
			if time.Now().After(deadline) {
				t.Fatalf("%s did not reach the origin", uri)
			}
			time.Sleep(10 * time.Millisecond)
		}
		return res
	}

	s, addr, signals, done := start()
	res := slow(addr, 4000)
	begin := time.Now()
	signals <- syscall.SIGTERM
	if code := <-done; code != exitOK {
		t.Errorf("SIGTERM: exit %d", code)
	}
	if d := <-handlers; d != 500*time.Millisecond {
		t.Errorf("SIGTERM on Windows: handlers get %v, want 500ms", d)
	}
	if el := time.Since(begin); el < 2400*time.Millisecond || el > 3600*time.Millisecond {
		t.Errorf("SIGTERM on Windows stopped after %v, want about 2.5 s", el)
	}
	if code := <-res; code == http.StatusOK {
		t.Error("the 4 s exchange completed within the console-close budget")
	}
	log, _ := os.ReadFile(s.paths.Log.Path)
	if !strings.Contains(string(log), "msg=stopping signal=terminated") ||
		!strings.Contains(string(log), "kind=http target="+origin.Addr.String()+" rule=loopback action=direct upstream=\"\" interface=\"\" outcome=shutdown") {
		t.Errorf("log after SIGTERM:\n%s", log)
	}

	s, addr, _, done = start()
	res = slow(addr, 3000)
	begin = time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if pid, err := control.NewClient(s.paths.Control.Path).Stop(ctx); err != nil || pid != os.Getpid() {
		t.Fatalf("stop request: %d %v", pid, err)
	}
	if code := <-done; code != exitOK {
		t.Errorf("stop request: exit %d", code)
	}
	if d := <-handlers; d != time.Second {
		t.Errorf("stop request on Windows: handlers get %v, want 1s", d)
	}
	if code := <-res; code != http.StatusOK {
		t.Errorf("the 3 s exchange ended with %d under the full budget", code)
	}
	if el := time.Since(begin); el < 2*time.Second || el > 7*time.Second {
		t.Errorf("stop request stopped after %v", el)
	}
	log, _ = os.ReadFile(s.paths.Log.Path)
	if n := strings.Count(string(log), "msg=stopping cause=stop_request"); n != 1 {
		t.Errorf("%d stop request lines:\n%s", n, log)
	}
}

// TestStopCommand checks H8 of design 0011 with the built binary: neither
// the proxy listener nor the admin listener takes a stop request; cuttle
// stop, sent with an open tunnel and an in-flight 2 s plain-HTTP response,
// lets the response complete, closes the tunnel with outcome shutdown,
// logs stopping with cause stop_request and then stopped, the service
// exits 0 within 8 s, and cuttle stop prints stopped with the PID after
// the exit and exits 0. A second cuttle stop exits 1 naming the socket
// path, and with a 0755 socket directory it exits 1 before dialing.
func TestStopCommand(t *testing.T) {
	if testing.Short() {
		t.Skip("binary test")
	}
	origin := testenv.NewOrigin(t, testenv.OriginOptions{})
	sb := testenv.NewSandbox(t, testenv.BuildCuttle(t))
	addr := testenv.Port(sb.FreePort())
	adminAddr := testenv.Port(sb.FreePort())
	writeConfig(t, sb, strings.Replace(serveConfig([]string{addr}, ""), `[admin]
listen = ""`, fmt.Sprintf("[admin]\nlisten = %q", adminAddr), 1))
	proc := sb.Start(addr, "serve")
	waitLog(t, sb, `msg="admin UI listening" address=`+adminAddr)
	sock := filepath.Join(sb.RuntimeDir, "cuttle", "control.sock")

	// No other channel stops the instance (design 0011 D8): the stop
	// request reaches cuttle only on the control socket.
	for _, c := range []struct{ to, req string }{
		{addr, "POST /v1/stop HTTP/1.1\r\nHost: " + addr + "\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"},
		{addr, "POST http://" + addr + "/v1/stop HTTP/1.1\r\nHost: " + addr + "\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"},
		{adminAddr, "POST /v1/stop HTTP/1.1\r\nHost: " + adminAddr + "\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"},
		{adminAddr, "GET /v1/stop HTTP/1.1\r\nHost: " + adminAddr + "\r\nConnection: close\r\n\r\n"},
	} {
		conn, err := net.DialTimeout("tcp", c.to, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		conn.SetDeadline(time.Now().Add(10 * time.Second))
		io.WriteString(conn, c.req)
		res, err := http.ReadResponse(bufio.NewReader(conn), nil)
		conn.Close()
		// The proxy refuses its own address as an origin-form target (400),
		// and the admin UI has no such page (404).
		if err != nil || res.StatusCode < 400 {
			t.Errorf("%q to %s: %v %v", c.req, c.to, res, err)
		}
	}
	if _, exited := proc.Wait(300 * time.Millisecond); exited {
		t.Fatal("a request on another listener stopped cuttle")
	}
	if st := statusJSON(t, sb); st.PID != proc.PID() {
		t.Fatalf("status pid %d, want %d", st.PID, proc.PID())
	}
	if data, _ := os.ReadFile(sb.LogPath()); strings.Contains(string(data), "msg=stopping") {
		t.Fatalf("stopping after a request on another listener:\n%s", data)
	}

	// An open tunnel and an in-flight 2 s response.
	target := origin.Addr.String()
	tun, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer tun.Close()
	tun.SetDeadline(time.Now().Add(20 * time.Second))
	io.WriteString(tun, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n")
	tbr := bufio.NewReader(tun)
	if res, err := http.ReadResponse(tbr, &http.Request{Method: http.MethodConnect}); err != nil || res.StatusCode != 200 {
		t.Fatalf("CONNECT: %v %v", res, err)
	}
	type result struct {
		code int
		body string
		err  error
	}
	slow := make(chan result, 1)
	go func() {
		res, err := proxyClient(t, addr).Get("http://" + target + "/slow?ms=2000")
		if err != nil {
			slow <- result{err: err}
			return
		}
		b, err := io.ReadAll(res.Body)
		res.Body.Close()
		slow <- result{res.StatusCode, string(b), err}
	}()
	deadline := time.Now().Add(10 * time.Second)
	for !slices.ContainsFunc(origin.Requests(), func(r testenv.Request) bool { return r.URI == "/slow?ms=2000" }) {
		if time.Now().After(deadline) {
			t.Fatal("the slow request did not reach the origin")
		}
		time.Sleep(10 * time.Millisecond)
	}

	begin := time.Now()
	r := sb.Run(15*time.Second, "stop")
	took := time.Since(begin)
	if r.Code != 0 || r.Stdout != fmt.Sprintf("stopped (pid %d)\n", proc.PID()) || r.Stderr != "" {
		t.Fatalf("cuttle stop: exit %d, %q, %q", r.Code, r.Stdout, r.Stderr)
	}
	// stopped comes after the exit: the process has ended by now, and the
	// command waited for the drain of the in-flight response.
	code, exited := proc.Wait(time.Second)
	if !exited || code != 0 {
		t.Fatalf("service after cuttle stop: exit %d (exited %v)", code, exited)
	}
	if took < 1500*time.Millisecond || took > 8*time.Second {
		t.Errorf("cuttle stop returned after %v", took)
	}
	if res := <-slow; res.err != nil || res.code != 200 || res.body != "slow" {
		t.Errorf("in-flight response: %d %q %v", res.code, res.body, res.err)
	}
	if n, err := tbr.ReadByte(); err == nil {
		t.Errorf("tunnel still open: read %q", n)
	}
	log, _ := os.ReadFile(sb.LogPath())
	for _, want := range []string{
		"kind=connect target=" + target + " rule=loopback action=direct upstream=\"\" interface=\"\" outcome=shutdown status=200",
		"kind=http target=" + target + " rule=loopback action=direct upstream=\"\" interface=\"\" outcome=ok status=200",
	} {
		if !strings.Contains(string(log), want) {
			t.Errorf("log lacks %q:\n%s", want, log)
		}
	}
	lines := strings.Split(strings.TrimSpace(string(log)), "\n")
	stopping := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "msg=stopping cause=stop_request") })
	if stopping < 0 || !strings.Contains(lines[len(lines)-1], "msg=stopped") || strings.Count(string(log), "msg=stopping") != 1 {
		t.Errorf("stopping at line %d, last line %q:\n%s", stopping, lines[len(lines)-1], log)
	}

	// A second cuttle stop finds no instance.
	r = sb.Run(10*time.Second, "stop", "--timeout", "3s")
	if r.Code != 1 || !strings.Contains(r.Stderr, "cannot reach the running service at "+sock) || r.Stdout != "" {
		t.Errorf("second cuttle stop: exit %d, %q, %q", r.Code, r.Stdout, r.Stderr)
	}

	// A socket in a 0755 directory is refused before dialing: the listener
	// there receives nothing.
	if err := os.Chmod(filepath.Dir(sock), 0o755); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	calls := &callLog{}
	f := &stopFake{pid: os.Getpid(), calls: calls}
	srv := control.Serve(l, f, slog.New(slog.DiscardHandler))
	defer srv.Close()
	r = sb.Run(10*time.Second, "stop", "--timeout", "3s")
	if r.Code != 1 || !strings.Contains(r.Stderr, "refusing the control socket at "+sock) || !strings.Contains(r.Stderr, "mode 0755") {
		t.Errorf("0755 directory: exit %d, %q", r.Code, r.Stderr)
	}
	if f.n.Load() != 0 {
		t.Errorf("the socket in the 0755 directory received %v", calls.get())
	}
}
