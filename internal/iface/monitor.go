package iface

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/neutrospec/cuttle/internal/logx"
	"github.com/neutrospec/cuttle/internal/stats"
)

// Re-read timing (design 0008 D5).
const (
	// Debounce is the delay from the first notice after the last re-read
	// to the re-read that every notice in the window shares.
	Debounce = 200 * time.Millisecond
	// SafetyInterval is the period of the re-read that covers lost notices
	// and sockets that could not be opened.
	SafetyInterval = 30 * time.Second
)

// Interface states for status and the interface_state gauge (design 0008
// D15).
const (
	StateOnline  = "online"
	StateDemoted = "demoted"
	StateOffline = "offline"
)

var displayStates = [...]string{StateOnline, StateDemoted, StateOffline}

// Causes that end a demotion (design 0012 D7). A demotion never expires.
const (
	// CauseRechecked: a recheck through the interface connected.
	CauseRechecked = "rechecked"
	// CauseConnected: a connection through the interface succeeded in a
	// plan.
	CauseConnected = "connected"
	// CauseDisabled: a start or reload with interface_demotion = "0s".
	CauseDisabled = "disabled"
)

// Results of a recheck (design 0012 D8). RecheckCanceled is release-only:
// a recheck that shutdown or the end of the monitor's run canceled
// releases its reservation and records nothing, so the interface stays
// due (OI-0006 AV-R2).
const (
	RecheckConnected    = "connected"
	RecheckFailed       = "failed"
	RecheckInconclusive = "inconclusive"
	RecheckCanceled     = "canceled"
)

// DefaultRecheckMax is the default of proxy.interface_recheck_max, the
// longest interval between rechecks (design 0012 D9).
const DefaultRecheckMax = 5 * time.Minute

// Timers schedules the monitor's re-reads. RealTimers uses time.AfterFunc;
// tests inject a timer they advance (design 0007 D3).
type Timers interface {
	AfterFunc(d time.Duration, f func()) (stop func() bool)
}

// RealTimers schedules with time.AfterFunc.
type RealTimers struct{}

// AfterFunc calls f in its own goroutine after d.
func (RealTimers) AfterFunc(d time.Duration, f func()) func() bool {
	return time.AfterFunc(d, f).Stop
}

// Options are the monitor's dependencies.
type Options struct {
	// Source is the interface table; it may be nil only while no
	// definition exists.
	Source Source
	Logger *slog.Logger
	Live   *stats.Live
	// Clock times state changes, demotions, and recheck due times; nil
	// means time.Now.
	Clock  func() time.Time
	Timers Timers // nil means RealTimers
	// SelfChanged is called after each successful re-read, so the self
	// address class follows new addresses (design 0008 D5).
	SelfChanged func()
	// Reconnect is called, outside the monitor's lock, when an interface
	// comes online while it is not demoted and when its demotion ends,
	// with any cause, so the transports whose lists hold it close their
	// idle connections (design 0008 D12, 0012 D5).
	Reconnect func(name string)
}

// ErrNoSource refuses definitions without an interface source (design
// 0008 Interfaces).
var ErrNoSource = errors.New("interface definitions need an interface source")

// Monitor keeps the state of the configured interfaces: it reads the
// table at start, at every reload, after notices and bound-dial failures
// that show a stale table, and every SafetyInterval; it logs transitions,
// publishes the interface_state gauge, and keeps demotions and their
// recheck schedule (design 0008 D3-D5, D15, 0012 D7-D10). It runs only
// while definitions exist.
type Monitor struct {
	opt Options

	// readMu serializes re-reads, so their results apply in order.
	readMu sync.Mutex

	mu         sync.Mutex
	defs       []Def
	entries    map[string]*entry
	demotion   time.Duration // proxy.interface_demotion, the base interval
	recheckMax time.Duration // proxy.interface_recheck_max
	table      []Link
	readable   bool // the table was read successfully at least once
	failing    bool // in a run of failed re-reads
	running    bool
	// ctx is the current run's context, canceled when the run ends; the
	// rechecks of the run run under it (OI-0006 AV-R2).
	ctx      context.Context
	cancel   context.CancelFunc
	gen      int // changes when the monitor stops, so stale timers do nothing
	pending  bool
	stopDeb  func() bool
	stopSafe func() bool
	// rechecking holds the names of the interfaces whose one recheck is
	// in flight. It is kept by name, not per entry, so that a recheck
	// started before a reload replaced the definition's entry still holds
	// the reservation until it ends: at most one recheck per interface in
	// the whole process (design 0012 D8).
	rechecking map[string]bool
	// recheckHook is called after every EndRecheck, for tests.
	recheckHook func(name, result string, recorded bool)
}

// entry is the state of one definition.
type entry struct {
	def      Def
	m        Match
	since    time.Time // start of the displayed state
	identity string    // the D3 identity condition last logged

	// A demotion (design 0012 D7, D9) lasts from demotedAt until it ends
	// with a cause; it never expires. The interface is due for a recheck
	// from due on while it is online; interval is the current recheck
	// interval and failed counts the failed rechecks of this demotion.
	demoted   bool
	demotedAt time.Time
	interval  time.Duration
	due       time.Time
	failed    int
	// demGen changes at every demotion and at every end of one, rowGen
	// at every change of the matched row; recheck tokens compare them.
	demGen, rowGen uint64
}

// RecheckToken ties a recheck to the definition entry, the demotion, and
// the row it started under (design 0012 D8). The zero token is never
// valid.
type RecheckToken struct {
	e        *entry
	name     string
	dem, row uint64
}

// canceled is the context of a monitor that is not running.
var canceled = func() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}()

// NewMonitor returns a monitor without definitions.
func NewMonitor(opt Options) *Monitor {
	if opt.Logger == nil {
		opt.Logger = slog.New(slog.DiscardHandler)
	}
	if opt.Live == nil {
		opt.Live = stats.NewLive()
	}
	if opt.Clock == nil {
		opt.Clock = time.Now
	}
	if opt.Timers == nil {
		opt.Timers = RealTimers{}
	}
	return &Monitor{opt: opt, entries: map[string]*entry{}, rechecking: map[string]bool{}, ctx: canceled}
}

// Check reports whether Configure would accept defs.
func (m *Monitor) Check(defs []Def) error {
	if len(defs) > 0 && m.opt.Source == nil {
		return ErrNoSource
	}
	return nil
}

// Configure applies the definitions and the demotion timings of a
// configuration, at start and at every reload, before the new snapshot is
// used (design 0008 D14, 0012 D9). demotion is proxy.interface_demotion,
// the base recheck interval, and 0 disables demotion; recheckMax is
// proxy.interface_recheck_max. The first definition starts the monitor:
// Watch is called before the table is read, so no change falls between
// them. With definitions already in place the table is read again. A
// definition whose mac, device, and kind are unchanged keeps its state,
// since time, demotion, recheck interval, due time, and failed count; a
// reload clamps the interval to the effective cap and the due time to no
// later than now plus that interval. demotion 0 ends every demotion with
// cause disabled. Removing the last definition ends the run, its Watch
// call's context, and its rechecks.
func (m *Monitor) Configure(defs []Def, demotion, recheckMax time.Duration) error {
	if err := m.Check(defs); err != nil {
		return err
	}
	m.mu.Lock()
	if len(defs) == 0 {
		m.stopLocked()
		for name := range m.entries {
			m.deleteGaugesLocked(name)
		}
		m.defs, m.entries, m.demotion, m.recheckMax = nil, map[string]*entry{}, demotion, recheckMax
		// A later first definition starts from a fresh read, as at start.
		m.table, m.readable, m.failing = nil, false, false
		m.mu.Unlock()
		return nil
	}
	start := !m.running
	if start {
		ctx, cancel := context.WithCancel(context.Background())
		m.running, m.ctx, m.cancel = true, ctx, cancel
		ch := m.opt.Source.Watch(ctx)
		go func() {
			for range ch {
				m.notice()
			}
		}()
	}
	m.mu.Unlock()

	m.readMu.Lock()
	links, err := m.opt.Source.Read()
	m.mu.Lock()
	var after []func()
	m.applyReadLocked(links, err, start, &after)
	now := m.opt.Clock()
	m.demotion, m.recheckMax = demotion, recheckMax
	next := make(map[string]*entry, len(defs))
	for _, d := range defs {
		if e := m.entries[d.Name]; e != nil && e.def.Same(d) {
			e.def = d
			m.updateLocked(e, now, &after)
			if e.demoted {
				if demotion <= 0 {
					m.restoreLocked(e, now, CauseDisabled, "", &after)
				} else {
					m.clampLocked(e, now)
				}
			}
			next[d.Name] = e
			continue
		}
		e := &entry{def: d, since: now}
		e.m = Evaluate(d, m.table, m.readable)
		m.logStateLocked(e)
		m.identityLocked(e)
		next[d.Name] = e
	}
	for name := range m.entries {
		if next[name] == nil {
			m.deleteGaugesLocked(name)
		}
	}
	m.defs, m.entries = defs, next
	for _, e := range m.entries {
		m.publishLocked(e)
	}
	if start {
		m.armSafetyLocked()
	}
	m.mu.Unlock()
	m.readMu.Unlock()
	run(after)
	return nil
}

// Stop ends the run: its Watch call, its timers, and its rechecks. The
// proxy calls it at shutdown.
func (m *Monitor) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stopLocked()
}

func (m *Monitor) stopLocked() {
	if !m.running {
		return
	}
	m.cancel()
	m.running, m.cancel, m.pending = false, nil, false
	m.gen++
	if m.stopDeb != nil {
		m.stopDeb()
		m.stopDeb = nil
	}
	if m.stopSafe != nil {
		m.stopSafe()
		m.stopSafe = nil
	}
}

// Context returns the current run's context, which is canceled when the
// run ends: at shutdown, or when a reload removes the last definition. A
// monitor that is not running returns a canceled context. Rechecks run
// under it (design 0012 D8, OI-0006 AV-R2).
func (m *Monitor) Context() context.Context {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ctx
}

func run(fs []func()) {
	for _, f := range fs {
		f()
	}
}

// notice schedules a re-read Debounce after the first notice since the
// last re-read; later notices in the window share it.
func (m *Monitor) notice() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.scheduleLocked()
}

func (m *Monitor) scheduleLocked() {
	if !m.running || m.pending {
		return
	}
	m.pending = true
	gen := m.gen
	m.stopDeb = m.opt.Timers.AfterFunc(Debounce, func() {
		m.mu.Lock()
		if gen != m.gen {
			m.mu.Unlock()
			return
		}
		m.pending, m.stopDeb = false, nil
		m.mu.Unlock()
		m.reread(gen)
	})
}

func (m *Monitor) armSafetyLocked() {
	gen := m.gen
	m.stopSafe = m.opt.Timers.AfterFunc(SafetyInterval, func() {
		m.mu.Lock()
		if gen != m.gen {
			m.mu.Unlock()
			return
		}
		m.armSafetyLocked()
		m.mu.Unlock()
		m.reread(gen)
	})
}

// StaleTable schedules a re-read after a bound dial or a recheck failed
// with ENXIO, EADDRNOTAVAIL, or ENETDOWN, sharing the notice window
// (design 0008 D5, 0012 D8).
func (m *Monitor) StaleTable() { m.notice() }

// reread reads the table and applies it, unless the monitor stopped since
// the re-read was scheduled.
func (m *Monitor) reread(gen int) {
	m.readMu.Lock()
	defer m.readMu.Unlock()
	m.mu.Lock()
	if gen != m.gen {
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
	links, err := m.opt.Source.Read()
	m.mu.Lock()
	if gen != m.gen {
		m.mu.Unlock()
		return
	}
	var after []func()
	m.applyReadLocked(links, err, false, &after)
	now := m.opt.Clock()
	for _, d := range m.defs {
		m.updateLocked(m.entries[d.Name], now, &after)
	}
	m.mu.Unlock()
	run(after)
}

// applyReadLocked stores a successful read, or logs a failed one: at start
// one warning names the error, and later failures keep the previous table
// and log once per run of failures (design 0008 D5).
func (m *Monitor) applyReadLocked(links []Link, err error, start bool, after *[]func()) {
	if err != nil {
		if !m.failing {
			if start && !m.readable {
				m.opt.Logger.Warn("interface table unreadable", "error", err.Error())
			} else {
				m.opt.Logger.Warn("interface table re-read failed; keeping the previous table", "error", err.Error())
			}
		}
		m.failing = true
		return
	}
	if m.failing && m.readable {
		m.opt.Logger.Info("interface table readable again")
	}
	m.table, m.readable, m.failing = links, true, false
	if f := m.opt.SelfChanged; f != nil {
		*after = append(*after, f)
	}
}

// updateLocked evaluates one definition against the current table and
// handles its transitions. A change of the matched row of a demoted
// interface keeps the demotion, makes the interface due at once, and
// resets its interval to the base (design 0012 D7); coming online while
// demoted closes no idle connection (D5).
func (m *Monitor) updateLocked(e *entry, now time.Time, after *[]func()) {
	old := e.m
	e.m = Evaluate(e.def, m.table, m.readable)
	name := e.def.Name
	reconnect := false
	switch {
	case old.Online && !e.m.Online:
		device := e.m.Link.Device
		if device == "" {
			device = old.Link.Device
		}
		m.opt.Logger.Warn("interface offline", "interface", name, "device", device, "reason", e.m.Reason)
		e.since = now
	case !old.Online && e.m.Online:
		m.opt.Logger.Info("interface online", "interface", name, "device", e.m.Link.Device,
			"families", e.m.Families.String(), "offline_for", logx.Duration(now.Sub(e.since)))
		e.since = now
		reconnect = !e.demoted
	}
	m.identityLocked(e)
	if rowChanged(old, e.m) {
		e.rowGen++
		if e.demoted {
			e.interval, e.due = m.demotion, now
		}
	}
	m.publishLocked(e)
	if reconnect {
		m.reconnectLocked(e, after)
	}
}

// rowChanged reports a change of the matched row: its index, device,
// online state, reason, families, or usable addresses (design 0012 D7).
// The usable addresses count so that a new lease makes a demoted
// interface due.
func rowChanged(a, b Match) bool {
	return a.Online != b.Online || a.Reason != b.Reason || a.Families != b.Families ||
		a.Link.Index != b.Link.Index || a.Link.Device != b.Link.Device || !slices.Equal(usable(a.Link), usable(b.Link))
}

// usable returns the usable addresses of a row in a fixed order, so that a
// reordered read compares equal.
func usable(l Link) []netip.Addr {
	var out []netip.Addr
	for _, a := range l.Addrs {
		if Usable(a) {
			out = append(out, a.Unmap().WithZone(""))
		}
	}
	slices.SortFunc(out, func(x, y netip.Addr) int { return x.Compare(y) })
	return slices.Compact(out)
}

// logStateLocked writes the info line that gives a definition's state when
// it is first configured (design 0008 D15).
func (m *Monitor) logStateLocked(e *entry) {
	attrs := []any{"interface", e.def.Name, "device", e.m.Link.Device}
	if e.m.Online {
		attrs = append(attrs, "state", StateOnline, "families", e.m.Families.String())
	} else {
		attrs = append(attrs, "state", StateOffline, "reason", e.m.Reason)
	}
	m.opt.Logger.Info("interface state", attrs...)
}

// identityLocked writes a D3 identity warning once when its condition
// starts. Messages name definitions, BSD names, and kinds, never a MAC.
func (m *Monitor) identityLocked(e *entry) {
	var cond string
	var log func()
	name := e.def.Name
	switch {
	case e.m.Reason == ReasonAmbiguous:
		devices := strings.Join(e.m.Devices, ",")
		cond = "ambiguous:" + devices
		log = func() {
			m.opt.Logger.Warn("interface definition matches several devices", "interface", name, "devices", devices)
		}
	case e.m.Reason == ReasonKindMismatch:
		l := e.m.Link
		cond = "kind:" + l.Device + ":" + l.Kind.String()
		log = func() {
			m.opt.Logger.Warn("interface kind mismatch", "interface", name, "device", l.Device,
				"kind", l.Kind.String(), "expected", e.def.Kind.String())
		}
	case e.m.OtherMAC:
		cond = "mac:" + e.def.Device
		log = func() {
			m.opt.Logger.Warn("interface device has a different MAC", "interface", name, "device", e.def.Device)
		}
	}
	if cond != e.identity {
		e.identity = cond
		if log != nil {
			log()
		}
	}
}

// displayLocked returns the displayed state. A demotion has no expiry, so
// reading the state never changes it (design 0012 D7).
func displayLocked(e *entry) string {
	switch {
	case !e.m.Online:
		return StateOffline
	case e.demoted:
		return StateDemoted
	}
	return StateOnline
}

// dueLocked reports whether a demoted interface is online and its due
// time has come (design 0012 D7, D8).
func dueLocked(e *entry, now time.Time) bool {
	return e.demoted && e.m.Online && !now.Before(e.due)
}

// capLocked is the effective recheck cap: the larger of
// interface_recheck_max and interface_demotion (design 0012 D9).
func (m *Monitor) capLocked() time.Duration {
	c := m.recheckMax
	if c <= 0 {
		c = DefaultRecheckMax
	}
	return max(c, m.demotion)
}

// clampLocked applies a reload's cap to a kept demotion: the interval to
// the effective cap, and the due time to no later than now plus that
// interval, so a lowered cap takes effect at once (design 0012 D9).
func (m *Monitor) clampLocked(e *entry, now time.Time) {
	e.interval = min(e.interval, m.capLocked())
	if limit := now.Add(e.interval); e.due.After(limit) {
		e.due = limit
	}
}

// restoreLocked ends a demotion with cause: it resets the recheck
// schedule for the next demotion, makes a recheck in flight stale, logs
// the end with the dial's id when one is given, and closes the idle
// connections of the transports whose lists hold the interface (design
// 0012 D5, D7, D10).
func (m *Monitor) restoreLocked(e *entry, now time.Time, cause, id string, after *[]func()) {
	attrs := []any{"interface", e.def.Name, "cause", cause, "demoted_for", logx.Duration(now.Sub(e.demotedAt))}
	if id != "" {
		attrs = append(attrs, "id", id)
	}
	e.demoted, e.demotedAt, e.interval, e.due, e.failed = false, time.Time{}, 0, time.Time{}, 0
	e.demGen++
	if e.m.Online {
		e.since = now
	}
	m.opt.Logger.Info("interface restored", attrs...)
	m.publishLocked(e)
	m.reconnectLocked(e, after)
}

// reconnectLocked queues the Reconnect call for the interface.
func (m *Monitor) reconnectLocked(e *entry, after *[]func()) {
	if f := m.opt.Reconnect; f != nil {
		name := e.def.Name
		*after = append(*after, func() { f(name) })
	}
}

// publishLocked sets the interface_state gauge: 1 for the displayed state
// and 0 for the others.
func (m *Monitor) publishLocked(e *entry) {
	state := displayLocked(e)
	for _, s := range displayStates {
		v := int64(0)
		if s == state {
			v = 1
		}
		m.opt.Live.Set(v, stats.InterfaceState, "interface", e.def.Name, "state", s)
	}
}

func (m *Monitor) deleteGaugesLocked(name string) {
	for _, s := range displayStates {
		m.opt.Live.Delete(stats.InterfaceState, "interface", name, "state", s)
	}
}

// Defined reports whether any definition exists.
func (m *Monitor) Defined() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.defs) > 0
}

// PlanState returns what a plan needs to know about a listed interface.
func (m *Monitor) PlanState(name string) PlanState {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.entries[name]
	if e == nil {
		return PlanState{Reason: ReasonAbsent}
	}
	return PlanState{
		Online:   e.m.Online,
		Reason:   e.m.Reason,
		Families: e.m.Families,
		Index:    e.m.Link.Index,
		Demoted:  displayLocked(e) == StateDemoted,
		Due:      dueLocked(e, m.opt.Clock()),
	}
}

// Report records the outcome of a dial (design 0008 D9, 0012 D7): when a
// bound group connected, every interface that failed over before it is
// demoted, and a demotion of the carrying interface ends with cause
// connected. id is the decision id of the dial, for the restored line.
func (m *Monitor) Report(tried []Tried, carried, id string) {
	if carried == "" {
		return
	}
	m.mu.Lock()
	now := m.opt.Clock()
	var after []func()
	for _, t := range tried {
		e := m.entries[t.Interface]
		if e == nil {
			continue
		}
		switch t.Result {
		case ResultTimeout, ResultUnreachable:
			m.demoteLocked(e, now, t.Result)
		case ResultConnected:
			if e.demoted {
				m.restoreLocked(e, now, CauseConnected, id, &after)
			}
		}
	}
	m.mu.Unlock()
	run(after)
}

// demoteLocked puts an interface behind the others until a recheck or a
// connection shows that it carries traffic again; it becomes due one base
// interval later (design 0012 D7, D9). A trigger on an interface that is
// already demoted changes nothing, so concurrent dials that demote it
// write one line.
func (m *Monitor) demoteLocked(e *entry, now time.Time, reason string) {
	if m.demotion <= 0 || !e.m.Online || e.demoted {
		return
	}
	e.demoted, e.demotedAt, e.interval, e.due, e.failed = true, now, m.demotion, now.Add(m.demotion), 0
	e.demGen++
	e.since = now
	m.opt.Logger.Warn("interface demoted", "interface", e.def.Name, "device", e.m.Link.Device,
		"reason", reason, "recheck_in", m.demotion.String())
	m.publishLocked(e)
}

// BeginRecheck reserves the one recheck of a demoted, online, due
// interface and returns its token and its current index; ok is false when
// the interface is not demoted, not online, not due, or already being
// rechecked, also under an entry that a reload has since replaced, or the
// monitor is not running (design 0012 D8).
func (m *Monitor) BeginRecheck(name string) (t RecheckToken, index int, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.entries[name]
	if e == nil || !m.running || m.rechecking[name] || !dueLocked(e, m.opt.Clock()) {
		return RecheckToken{}, 0, false
	}
	m.rechecking[name] = true
	return RecheckToken{e: e, name: name, dem: e.demGen, row: e.rowGen}, e.m.Link.Index, true
}

// EndRecheck releases the reservation and records the result unless the
// token is stale: a reload replaced the definition's entry, the demotion
// ended or another began, the row changed since BeginRecheck, or the
// run ended. A stale result, and RecheckCanceled, change nothing, count
// nothing, and write no line, so the interface stays due. Connected ends
// the demotion with cause rechecked; failed doubles the interval up to
// the cap; inconclusive keeps it; either makes the interface due one
// interval after now. reason is the failure's reason for the log, and id
// the decision id of the dial that started the recheck (design 0012 D8,
// D9, D10).
func (m *Monitor) EndRecheck(t RecheckToken, result, reason, id string) {
	e := t.e
	if e == nil {
		return
	}
	m.mu.Lock()
	name := t.name
	delete(m.rechecking, name)
	recorded := result != RecheckCanceled && m.running && m.entries[name] == e &&
		e.demoted && e.demGen == t.dem && e.rowGen == t.row
	var after []func()
	if recorded {
		now := m.opt.Clock()
		if result != RecheckConnected && result != RecheckFailed {
			result = RecheckInconclusive
		}
		m.opt.Live.Add(1, stats.InterfaceRechecksTotal, "interface", name, "result", result)
		switch result {
		case RecheckConnected:
			m.restoreLocked(e, now, CauseRechecked, id, &after)
		case RecheckFailed:
			e.failed++
			e.interval = min(2*e.interval, m.capLocked())
			fallthrough
		default:
			e.due = now.Add(e.interval)
			m.opt.Logger.Info("interface recheck", "interface", name, "device", e.m.Link.Device,
				"result", result, "reason", reason, "next_in", e.interval.String(), "id", id)
		}
	}
	hook := m.recheckHook
	m.mu.Unlock()
	run(after)
	if hook != nil {
		hook(name, result, recorded)
	}
}

// SetRecheckHook sets a function that EndRecheck calls, after it has
// released the reservation, with the interface's name, the result, and
// whether it was recorded. Tests use it to wait for a recheck's end,
// stale ones included (design 0012 Interfaces).
func (m *Monitor) SetRecheckHook(f func(name, result string, recorded bool)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.recheckHook = f
}

// Attribute names the definition whose interface holds the local address
// of an unbound or pooled connection in the current table, or "other"
// when none or several do (design 0008 D15).
func (m *Monitor) Attribute(local netip.Addr) string {
	local = local.Unmap().WithZone("")
	m.mu.Lock()
	defer m.mu.Unlock()
	owner := ""
	for _, d := range m.defs {
		e := m.entries[d.Name]
		switch e.m.Reason {
		case ReasonAbsent, ReasonAmbiguous, ReasonUnknown, ReasonKindMismatch:
			continue
		}
		if !slices.ContainsFunc(e.m.Link.Addrs, func(a netip.Addr) bool { return a.Unmap().WithZone("") == local }) {
			continue
		}
		if owner != "" {
			return "other"
		}
		owner = d.Name
	}
	if owner == "" {
		return "other"
	}
	return owner
}

// Status is one definition's state for status displays (design 0008 D15,
// 0012 D10).
type Status struct {
	Name     string
	Device   string
	State    string // StateOnline, StateDemoted, or StateOffline
	Reason   string // offline reason; "" otherwise
	Families Families
	Primary  Families
	// Since is the start of the displayed state; for a demoted interface,
	// the start of the demotion.
	Since time.Time
	// RecheckAt is when a demoted, online interface is or was due for a
	// recheck; zero otherwise, also while a demoted interface is offline.
	RecheckAt time.Time
	// RecheckInterval is the current recheck interval and RechecksFailed
	// the failed rechecks of the demotion; zero unless demoted.
	RecheckInterval time.Duration
	RechecksFailed  int
}

// Status returns every definition's state in configuration order.
func (m *Monitor) Status() []Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Status, 0, len(m.defs))
	for _, d := range m.defs {
		e := m.entries[d.Name]
		st := Status{Name: d.Name, State: displayLocked(e), Since: e.since}
		switch e.m.Reason {
		case ReasonAbsent, ReasonAmbiguous, ReasonUnknown:
		default:
			st.Device = e.m.Link.Device
		}
		if e.m.Online {
			st.Families, st.Primary = e.m.Families, e.m.Primary
		} else {
			st.Reason = e.m.Reason
		}
		if e.demoted {
			st.RecheckInterval, st.RechecksFailed = e.interval, e.failed
			if e.m.Online {
				st.Since, st.RecheckAt = e.demotedAt, e.due
			}
		}
		out = append(out, st)
	}
	return out
}
