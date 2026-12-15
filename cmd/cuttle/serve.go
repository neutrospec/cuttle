package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/neutrospec/cuttle/internal/config"
	"github.com/neutrospec/cuttle/internal/control"
	"github.com/neutrospec/cuttle/internal/iface"
	"github.com/neutrospec/cuttle/internal/logx"
	"github.com/neutrospec/cuttle/internal/netx"
	"github.com/neutrospec/cuttle/internal/paths"
	"github.com/neutrospec/cuttle/internal/proxy"
	"github.com/neutrospec/cuttle/internal/stats"
	"github.com/neutrospec/cuttle/internal/sysx"
)

// serveState is everything serve prepares before it binds a listener, and
// the running configuration's state for status and reload.
type serveState struct {
	paths   paths.Paths
	cfgPath string
	cfg     *config.Config
	logw    *logx.Writer
	log     *slog.Logger
	level   *slog.LevelVar

	// retryInterval overrides proxy.RetryInterval in tests.
	retryInterval time.Duration
	// network, selfAddrs, interfaces, routes, and timers replace the
	// system resolver and dialer, this host's addresses, the darwin
	// interface source, the route queries of bind_private, and the real
	// timers of its monitor in tests (design 0007 D3). An injected
	// selfAddrs also answers the fresh reads of remote direct dials
	// (design 0010 D7).
	network    netx.Network
	selfAddrs  func() []netip.Addr
	interfaces iface.Source
	routes     netx.Routes
	timers     iface.Timers
	// goos replaces runtime.GOOS in the choice of the drain budget, so
	// that tests run the Windows budgets (design 0011 D8).
	goos string
	// platform decides the validation of every load, the starter file,
	// whether the proxy gets an interface source, and the admin UI's
	// platform (design 0011 D9).
	platform sysx.Platform
	// stopRequests receives the control socket's stop request (design
	// 0011 D8).
	stopRequests chan struct{}
	// shutdownWithin replaces Proxy.ShutdownWithin in tests, which record
	// the handler part of the drain budget (OI-0006 AM-R1).
	shutdownWithin func(p *proxy.Proxy, ctx context.Context, handlers time.Duration) error
	// gatewayClock replaces the RD Gateway's clock in tests (design 0013
	// D7, D9); nil is the real clock.
	gatewayClock func() time.Time

	p         *proxy.Proxy
	startCfg  *config.Config // the configuration the listeners were bound with
	startedAt time.Time

	// stats is nil when the database is unavailable, with the reason in
	// statsErr (design 0005 D4); statsOnce guards closeStats.
	// statsInterval overrides the flush interval in tests.
	stats         *stats.Stats
	statsErr      string
	statsOnce     sync.Once
	statsInterval time.Duration

	// reloadMu serializes reloads; mu guards the fields below.
	reloadMu        sync.Mutex
	mu              sync.Mutex
	loadedAt        time.Time
	restartRequired []string
	lastReloadError string
	// admin is the admin listener's state (OI-0006 P-R2).
	admin control.Admin
}

func (s *serveState) close() {
	if s.logw != nil {
		s.logw.Close()
	}
}

// prepareServe runs the first-run steps of design 0006 D5 that come before
// binding: resolve paths, open the log, write the starter configuration if
// none exists, and load and validate the configuration. The caller sets the
// umask first.
func prepareServe(lookup env, cfgFlag string, stderr io.Writer) (*serveState, error) {
	return prepareServeFor(sysx.Host(), lookup, cfgFlag, stderr)
}

// prepareServeFor is prepareServe with platform pf's starter file and
// validation; the zero Platform is sysx.Host().
func prepareServeFor(pf sysx.Platform, lookup env, cfgFlag string, stderr io.Writer) (*serveState, error) {
	pf = pf.OrHost()
	p, err := paths.Resolve(lookup)
	if err != nil {
		return nil, err
	}
	s := &serveState{paths: p, cfgPath: cfgFlag, level: new(slog.LevelVar), goos: runtime.GOOS, platform: pf, stopRequests: make(chan struct{}, 1)}
	if s.cfgPath == "" {
		s.cfgPath = p.Config.Path
	}
	s.logw, err = logx.Open(p.Log.Path, logx.DefaultMaxBytes, logx.DefaultKeep)
	if err != nil {
		return nil, fmt.Errorf("open log: %w", err)
	}
	var out io.Writer = s.logw
	if isTerminal(stderr) {
		out = io.MultiWriter(s.logw, stderr)
	}
	s.log = logx.NewLogger(out, s.level)
	// Before the configuration loads, so that a panic or fatal error from
	// then on leaves its trace (design 0011 D6). A refused file leaves
	// cuttle without crash output (D5).
	if err := crashOutput(crashPath(p)); err != nil {
		s.log.Warn("crash output unavailable; running without it", "path", crashPath(p), "error", err.Error())
	}

	wrote, err := config.EnsureStarterFor(s.cfgPath, pf)
	if wrote && errors.Is(err, config.ErrNotSynced) {
		// The file is in place; only its directory entry may not be durable
		// yet (OI-0006 Z-R4).
		s.log.Warn("wrote starter configuration, but the directory could not be synced", "path", s.cfgPath, "error", err.Error())
		err = nil
	} else if wrote {
		s.log.Info("wrote starter configuration", "path", s.cfgPath)
	}
	if err != nil {
		s.close()
		return nil, fmt.Errorf("write starter configuration: %w", err)
	}
	if err := config.CheckFileSecurity(s.cfgPath); err != nil {
		s.log.Error("configuration refused", "error", err.Error())
		s.close()
		return nil, err
	}
	cfg, report, err := config.LoadFor(s.cfgPath, pf)
	if err != nil {
		if report != nil {
			for _, e := range report.Errors {
				s.log.Error("configuration error", "error", e.String())
			}
		} else {
			s.log.Error("configuration unreadable", "error", err.Error())
		}
		s.close()
		return nil, err
	}
	for _, w := range report.Warnings {
		s.log.Warn("configuration warning", "warning", w.String())
	}
	if lvl, err := logx.ParseLevel(cfg.Log.Level); err == nil {
		s.level.Set(lvl)
	}
	s.cfg, s.startCfg, s.loadedAt, s.restartRequired = cfg, cfg, time.Now(), []string{}
	return s, nil
}

func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

func cmdServe(p sysx.Platform, args []string, lookup env, stdout, stderr io.Writer) int {
	fl := newFlags("serve", stderr)
	cfgFlag := fl.String("config", "", "configuration file `PATH`")
	if fl.Parse(args) != nil || fl.NArg() != 0 {
		return exitUsage
	}
	sysx.Umask077()
	s, err := prepareServeFor(p, lookup, *cfgFlag, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "cuttle: %v\n", err)
		return exitFailure
	}
	defer s.close()
	return s.serve(stderr)
}

// serve opens the control socket and the statistics, binds the listeners,
// runs the proxy, and handles signals (design 0006 D5 steps 5-8 and D6).
func (s *serveState) serve(stderr io.Writer) int {
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	defer signal.Stop(signals)
	return s.run(stderr, net.Listen, signals)
}

// run is serve with the bind function and the signal channel passed in, so
// a test can serve a non-loopback listener address on a loopback port and
// stop the proxy without signalling the test process.
//
// A loopback listener that cannot bind stops startup with exit status 1. A
// non-loopback listener that cannot bind is logged and retried every
// proxy.RetryInterval while the other listeners serve (design 0003 D9).
func (s *serveState) run(stderr io.Writer, listen func(network, address string) (net.Listener, error), signals <-chan os.Signal) int {
	fail := func(msg string, err error) int {
		s.log.Error(msg, "error", err.Error())
		fmt.Fprintf(stderr, "cuttle: %s: %v\n", msg, err)
		return exitFailure
	}
	s.startedAt = time.Now()
	// The configuration the listeners bind with; a reload replaces s.cfg
	// under s.mu once the control socket serves.
	cfg := s.cfg

	// D5 step 5: the control socket. Another running instance stops
	// startup before the statistics open, so that a newer binary never
	// migrates the database under a running instance (OI-0006 BD-R1); any
	// other failure leaves cuttle running without the socket. An
	// XDG_RUNTIME_DIR that is set but cannot hold the socket is logged once
	// as a warning, like a socket directory that Listen refuses, and the
	// default socket is never taken instead. A fallback socket path over
	// the Unix limit is a configuration error of the environment, logged
	// once as an error (design 0006 D1).
	var ctl net.Listener
	var runtimeErr *paths.RuntimeDirError
	if err := s.paths.ControlError(); errors.As(err, &runtimeErr) {
		s.log.Warn("control socket unavailable; running without it", "path", s.paths.Control.Path, "error", err.Error())
	} else if err != nil {
		s.log.Error("control socket unavailable; running without it", "error", err.Error())
	} else {
		ctl, err = control.Listen(s.paths.Control.Path, s.log)
		switch {
		case errors.Is(err, control.ErrRunning):
			return fail("control socket", err)
		case err != nil:
			s.log.Warn("control socket unavailable; running without it", "path", s.paths.Control.Path, "error", err.Error())
			ctl = nil
		}
	}
	closeCtl := func() {
		if ctl != nil {
			ctl.Close()
		}
	}

	// D5 step 6: statistics; failure is not fatal.
	live := stats.NewLive()
	s.openStats(cfg, live)
	defer s.closeStats(statsFlushTimeout)

	// D5 step 7: the listeners.
	retryInterval := s.retryInterval
	if retryInterval <= 0 {
		retryInterval = proxy.RetryInterval
	}
	var listeners []net.Listener
	var retry []proxy.RetryListener
	closeAll := func() {
		for _, l := range listeners {
			l.Close()
		}
		closeCtl()
	}
	for i, addr := range cfg.Proxy.Listen {
		l, err := listen("tcp", addr.String())
		if err != nil {
			if addr.Addr().Unmap().IsLoopback() {
				closeAll()
				return fail("bind "+addr.String(), err)
			}
			s.log.Warn("listener retrying", "address", addr.String(), "error", err.Error(), "retry", retryInterval.String())
			retry = append(retry, proxy.RetryListener{Address: addr.String(), Err: err, Index: i})
			continue
		}
		listeners = append(listeners, l)
	}
	// The forward listeners follow the same rules (design 0013 D2).
	var forwards []proxy.ForwardListener
	for _, f := range cfg.Forwards {
		l, err := listen("tcp", f.Listen.String())
		if err != nil {
			if f.Listen.Addr().IsLoopback() {
				for _, fl := range forwards {
					if fl.Listener != nil {
						fl.Listener.Close()
					}
				}
				closeAll()
				return fail("bind forward "+f.Name+" "+f.Listen.String(), err)
			}
			s.log.Warn("listener retrying", "address", f.Listen.String(), "error", err.Error(), "retry", retryInterval.String(),
				"forward", f.Name)
			forwards = append(forwards, proxy.ForwardListener{Name: f.Name, Listen: f.Listen, Err: err})
			continue
		}
		forwards = append(forwards, proxy.ForwardListener{Name: f.Name, Listen: f.Listen, Listener: l})
	}
	closeForwards := func() {
		for _, fl := range forwards {
			if fl.Listener != nil {
				fl.Listener.Close()
			}
		}
	}
	// The RD Gateway's own listener follows them too (design 0013 D4).
	gateway := proxy.GatewayDeps{CertDir: s.paths.RDGateway.Path, Clock: s.gatewayClock}
	if addr := cfg.RDGatewayListen(); addr.IsValid() {
		gateway.Listen = addr
		l, err := listen("tcp", addr.String())
		switch {
		case err == nil:
			gateway.Listener = l
		case addr.Addr().IsLoopback():
			closeForwards()
			closeAll()
			return fail("bind rd_gateway.listen "+addr.String(), err)
		default:
			s.log.Warn("listener retrying", "address", addr.String(), "error", err.Error(), "retry", retryInterval.String(),
				"listener", "rd_gateway")
			gateway.Err = err
		}
	}
	closeForwards = func(close func()) func() {
		return func() {
			close()
			if gateway.Listener != nil {
				gateway.Listener.Close()
			}
		}
	}(closeForwards)
	var network netx.Network = netx.System{}
	if s.network != nil {
		network = s.network
	}
	deps := proxy.Deps{
		Network:       network,
		Interfaces:    interfaceSourceFor(s.platform, s.interfaces, s.log),
		Routes:        s.routeSource(),
		Timers:        s.timers,
		Listeners:     listeners,
		Retry:         retry,
		Forwards:      forwards,
		Gateway:       gateway,
		Bind:          listen,
		RetryInterval: retryInterval,
		Logger:        s.log,
		Live:          live,
		Stats:         s.statsRecorder(),
	}
	selfDeps(&deps, s.selfAddrs, netx.InterfaceAddrs)
	p, err := proxy.New(cfg, deps)
	if err != nil {
		closeForwards()
		closeAll()
		return fail("start", err)
	}
	s.p = p
	var ctlSrv *http.Server
	if ctl != nil {
		ctlSrv = control.Serve(ctl, s, s.log)
	}

	// D5 step 8.
	addrs := make([]string, len(listeners))
	for i, l := range listeners {
		addrs[i] = l.Addr().String()
	}
	retrying := make([]string, len(retry))
	for i, r := range retry {
		retrying[i] = r.Address
	}
	s.log.Info("started", "version", version, "go", runtime.Version(), "name", cfg.Name, "pid", os.Getpid(),
		"config", s.cfgPath, "log", s.paths.Log.Path, "control", s.paths.Control.Path,
		"listeners", strings.Join(addrs, ","), "retrying", strings.Join(retrying, ","))
	var adminSrv *http.Server
	if cfg.Admin.Listen.IsValid() {
		adminSrv = s.startAdmin(cfg.Admin.Listen, listen)
	} else {
		s.setAdmin(control.Admin{State: control.AdminDisabled, Since: time.Now()})
	}
	closeAdmin := func() {
		if adminSrv != nil {
			adminSrv.Close()
		}
	}

	served := make(chan error, 1)
	go func() { served <- p.Serve() }()
	for {
		select {
		case err := <-served:
			closeAdmin()
			if ctlSrv != nil {
				ctlSrv.Close()
			}
			if err != nil {
				return fail("serve", err)
			}
			return exitOK
		case sig := <-signals:
			if sig == syscall.SIGHUP {
				s.Reload()
				continue
			}
			s.log.Info("stopping", "signal", sig.String())
			return s.shutdown(drainBudget(s.goos, signalCause(sig)), p, served, signals, closeAdmin, ctlSrv)
		case <-s.stopRequests:
			s.log.Info("stopping", "cause", "stop_request")
			return s.shutdown(drainBudget(s.goos, causeStopRequest), p, served, signals, closeAdmin, ctlSrv)
		}
	}
}

// routeSource returns the route source of bind_private: the system's
// route queries (design 0010 OS-9), or the one a test injected. It is
// never nil, so a configuration with bind_private always starts.
func (s *serveState) routeSource() netx.Routes {
	if s.routes != nil {
		return s.routes
	}
	return netx.SystemRoutes{}
}

// shutdown runs the steps of design 0006 D6 within b (design 0011 D8) and
// returns exit status 0. Once it has started, by a signal or a stop
// request, a SIGTERM or SIGINT exits at once with status 1.
func (s *serveState) shutdown(b budget, p *proxy.Proxy, served <-chan error, signals <-chan os.Signal, closeAdmin func(), ctlSrv *http.Server) int {
	go func() {
		for sig := range signals {
			if sig != syscall.SIGHUP {
				s.log.Warn("second signal; exiting at once", "signal", sig.String())
				os.Exit(exitFailure)
			}
		}
	}()
	// D6 step 1: the admin and control listeners close with the proxy
	// listeners.
	closeAdmin()
	if ctlSrv != nil {
		ctlSrv.Close()
	}
	// D6 steps 2 to 4.
	shutdownWithin := (*proxy.Proxy).ShutdownWithin
	if s.shutdownWithin != nil {
		shutdownWithin = s.shutdownWithin
	}
	ctx, cancel := context.WithTimeout(context.Background(), b.exchanges)
	err := shutdownWithin(p, ctx, b.handlers)
	cancel()
	if err != nil && !errors.Is(err, context.DeadlineExceeded) {
		s.log.Warn("shutdown", "error", err.Error())
	}
	<-served
	// D6 step 5, after every handler has recorded its decision.
	s.closeStats(b.stats)
	// A reload that the control socket started before it closed writes its
	// lines before stopped.
	s.reloadMu.Lock()
	s.log.Info("stopped")
	s.reloadMu.Unlock()
	return exitOK
}

// Stop serves the control socket's POST /v1/stop: it hands the request to
// the serve loop, which starts the shutdown with the full budget (design
// 0011 D8). The control server calls it at most once.
func (s *serveState) Stop() {
	select {
	case s.stopRequests <- struct{}{}:
	default:
	}
}

// crashOutput sets the runtime's crash output file; tests replace it.
var crashOutput = sysx.CrashOutput

// crashPath is the crash output file beside the log, <state>/cuttle/
// crash.log (design 0011 D4, D6).
func crashPath(p paths.Paths) string { return filepath.Join(filepath.Dir(p.Log.Path), "crash.log") }

// interfaceSourceFor returns the interface source that serve gives the
// proxy: an injected one, from tests; the system's where platform p has
// interface selection; and none elsewhere, so that no monitor runs and the
// self address class refreshes every 10 s (design 0011 D9). Validation has
// then refused every definition, which the proxy could not start without
// a source. The zero Platform is sysx.Host().
func interfaceSourceFor(p sysx.Platform, injected iface.Source, log *slog.Logger) iface.Source {
	switch {
	case injected != nil:
		return injected
	case !p.OrHost().InterfaceSelection:
		return nil
	}
	return iface.System{Logger: log}
}

// selfDeps sets the readers of this host's own addresses in d (design 0003
// D11, 0010 D7; OI-0006 AJ-R1): from read, the cache that refreshes at
// most every 10 s for the address class, the fresh read that every remote
// direct dial makes, which must bypass that cache, and the invalidation
// after interface changes. An injected reader, from tests, answers both
// reads.
func selfDeps(d *proxy.Deps, injected func() []netip.Addr,
	read func(time.Duration) (func() []netip.Addr, func() ([]netip.Addr, error), func())) {
	d.SelfAddrs, d.SelfAddrsFresh, d.SelfChanged = read(10 * time.Second)
	if injected != nil {
		d.SelfAddrs = injected
		d.SelfAddrsFresh = func() ([]netip.Addr, error) { return injected(), nil }
	}
}

// Reload reads and validates the configuration file and applies it (design
// 0004 D6). It serves SIGHUP and the control socket's POST /v1/reload. On
// failure the running configuration stays, and the errors are logged and
// returned.
func (s *serveState) Reload() (control.ReloadResult, bool) {
	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()
	res := control.ReloadResult{RestartRequired: []string{}, Warnings: []string{}}
	refuse := func(errs []string) (control.ReloadResult, bool) {
		for _, e := range errs {
			s.log.Error("configuration error", "error", e)
		}
		s.log.Error("reload failed; keeping the running configuration", "config", s.cfgPath, "errors", len(errs))
		s.mu.Lock()
		s.lastReloadError = strings.Join(errs, "\n")
		s.mu.Unlock()
		res.Errors = errs
		return res, false
	}
	if err := config.CheckFileSecurity(s.cfgPath); err != nil {
		return refuse([]string{err.Error()})
	}
	cfg, report, err := config.LoadFor(s.cfgPath, s.platform)
	if err != nil {
		if report == nil {
			return refuse([]string{err.Error()})
		}
		errs := make([]string, len(report.Errors))
		for i, e := range report.Errors {
			errs[i] = e.String()
		}
		return refuse(errs)
	}
	if err := s.p.Reload(cfg); err != nil {
		return refuse([]string{err.Error()})
	}
	if lvl, err := logx.ParseLevel(cfg.Log.Level); err == nil {
		s.level.Set(lvl)
	}
	if s.stats != nil {
		s.stats.SetLimits(cfg.Stats.RetentionDays, cfg.Stats.MaxHostsPerHour)
	}
	for _, w := range report.Warnings {
		s.log.Warn("configuration warning", "warning", w.String())
		res.Warnings = append(res.Warnings, w.String())
	}
	res.RestartRequired = config.RestartRequired(s.startCfg, cfg)
	s.mu.Lock()
	s.cfg, s.loadedAt, s.restartRequired, s.lastReloadError = cfg, time.Now(), res.RestartRequired, ""
	s.mu.Unlock()
	s.log.Info("reloaded", "config", s.cfgPath, "sha256", cfg.SHA256, "name", cfg.Name,
		"restart_required", strings.Join(res.RestartRequired, ","))
	return res, true
}

// Status reports the running instance for GET /v1/status (design 0006 D4).
func (s *serveState) Status() control.Status {
	s.mu.Lock()
	cfg, loadedAt, rr, lastErr, adm := s.cfg, s.loadedAt, s.restartRequired, s.lastReloadError, s.admin
	s.mu.Unlock()
	now := time.Now()
	statsState, statsErr := s.statsState()
	// Reading the interface states first ends any expired demotion, so the
	// counters snapshot below shows the same state in interface_state.
	interfaces := s.p.InterfaceStatus()
	st := control.Status{
		Version:    version,
		Name:       cfg.Name,
		PID:        os.Getpid(),
		StartedAt:  s.startedAt.UTC(),
		Paths:      s.paths.WithPresence(),
		Listeners:  []control.Listener{},
		Admin:      adm,
		Upstreams:  []control.Upstream{},
		Interfaces: []control.Interface{},
		Forwards:   []control.Forward{},
		Config: control.Config{
			Path: s.cfgPath, SHA256: cfg.SHA256, LoadedAt: loadedAt.UTC(),
			RestartRequired: append([]string{}, rr...), LastReloadError: lastErr,
		},
		Counters: s.p.Live().Snapshot(),
		Tunnels:  []control.Tunnel{},
		Stats:    statsState,
		StatsErr: statsErr,
		Log:      control.Log{Path: s.paths.Log.Path, RotationFailures: s.logw.Failures()},
	}
	st.Admin.Since = st.Admin.Since.UTC()
	if s.stats != nil {
		if we := s.stats.LastWriteError(); we != nil {
			at := we.At.UTC()
			st.StatsWriteError, st.StatsWriteErrorAt = we.Msg, &at
		}
	}
	for _, l := range s.p.Listeners() {
		st.Listeners = append(st.Listeners, control.Listener{Address: l.Address, State: l.State, Error: l.Error, Since: l.Since.UTC()})
	}
	for _, u := range s.p.Upstreams() {
		st.Upstreams = append(st.Upstreams, control.Upstream{Name: u.Name, Address: u.Address, State: u.State, Since: u.Since.UTC(),
			DownS: u.DownFor.Round(time.Millisecond).Seconds(), FailedFast: u.FailedFast, LastError: u.LastError})
	}
	for _, i := range interfaces {
		ci := control.Interface{Name: i.Name, Device: i.Device, State: i.State, Reason: i.Reason,
			Families: i.Families.List(), Primary: i.Primary.List(), Since: i.Since.UTC()}
		if !i.RecheckAt.IsZero() {
			ci.RecheckAt = i.RecheckAt.UTC().Format(time.RFC3339Nano)
		}
		if i.RecheckInterval > 0 {
			ci.RecheckInterval = i.RecheckInterval.String()
		}
		ci.RechecksFailed = i.RechecksFailed
		st.Interfaces = append(st.Interfaces, ci)
	}
	for _, f := range s.p.Forwards() {
		st.Forwards = append(st.Forwards, control.Forward{Name: f.Name, Listen: f.Listen, Target: f.Target, State: f.State,
			Error: f.Error, Since: f.Since.UTC(), Active: f.Active})
	}
	for _, t := range s.p.Tunnels() {
		st.Tunnels = append(st.Tunnels, control.Tunnel{Target: t.Target, Kind: t.Kind, Forward: t.Forward, Session: t.Session,
			Action: t.Action, Upstream: t.Upstream, Source: t.Source, Interface: t.Interface,
			AgeS: int64(now.Sub(t.Started) / time.Second), Up: t.Up, Down: t.Down})
	}
	st.RDGateway = rdGatewayStatus(s.p.RDGateway())
	if n, ok := sysx.OpenFileLimit(); ok {
		st.RlimitNofile = n
	}
	return st
}

// rdGatewayStatus converts the proxy's RD Gateway state for the control
// socket (design 0013 D13).
func rdGatewayStatus(g proxy.RDGatewayStatus) control.RDGateway {
	out := control.RDGateway{State: g.State, Error: g.Error, Names: append([]string{}, g.Names...), SessionsActive: g.SessionsActive,
		Listener: control.RDGatewayListener{Address: g.Listener.Address, State: g.Listener.State, Error: g.Listener.Error}}
	if !g.Listener.Since.IsZero() {
		out.Listener.Since = g.Listener.Since.UTC()
	}
	if c := g.Certificate; c != nil {
		out.Certificate = &control.RDGatewayCertificate{SHA256: c.SHA256, Names: append([]string{}, c.Names...),
			NotBefore: c.NotBefore.UTC(), NotAfter: c.NotAfter.UTC(), CoversNames: c.CoversNames, Uncovered: c.Uncovered}
	}
	return out
}
