package admin

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/config"
	"github.com/neutrospec/cuttle/internal/control"
	"github.com/neutrospec/cuttle/internal/iface"
	"github.com/neutrospec/cuttle/internal/stats"
	"github.com/neutrospec/cuttle/internal/sysx"
	"github.com/neutrospec/cuttle/internal/testenv"
)

// fakeConfig is a valid configuration for the fake backend.
const fakeConfig = `name = "cuttle-test"

[proxy]
listen = ["127.0.0.1:41728"]
default = "direct"

[admin]
listen = "127.0.0.1:41729"

[[upstream]]
name = "gateway"
address = "192.0.2.6:3128"
disclosure = "via"

[[rule]]
name = "restricted"
domains = ["internal.example"]
action = "upstream:gateway"
`

// fakeBackend is a running instance for the admin tests: a configuration
// file that Reload loads as cuttle serve does, a status, and optional
// statistics.
type fakeBackend struct {
	t    *testing.T
	path string

	mu  sync.Mutex
	cfg *config.Config
	// start is the configuration the instance started with, which the
	// reload compares for restart_required as cuttle serve does.
	start    *config.Config
	st       *stats.Stats
	status   control.Status
	reloads  int
	loadedAt time.Time
	lastErr  string
	// restart is the status's restart_required list.
	restart []string
	// refuse, when set, makes Reload refuse the file with this error.
	refuse string
	// links is the injected interface table and linksErr its read error
	// (design 0009 W20).
	links    []iface.Link
	linksErr error
	// linkReads counts the reads of the interface table.
	linkReads int
	// net is the instance's Network, which answers Lookup and records
	// each lookup (design 0010 D9).
	net *testenv.Net
	// onReload, when set, runs with mu held after a reload that applied
	// the file, as the RD Gateway loads its certificate pair at every
	// reload (design 0013 D7).
	onReload func(b *fakeBackend)
}

func newFakeBackend(t *testing.T) *fakeBackend {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "config", "cuttle")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	b := &fakeBackend{t: t, path: filepath.Join(dir, "config.toml"), net: testenv.NewNet()}
	if err := os.WriteFile(b.path, []byte(fakeConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := config.LoadFor(b.path, sysx.Darwin)
	if err != nil {
		t.Fatal(err)
	}
	b.cfg, b.start = cfg, cfg
	b.loadedAt = time.Date(2026, 11, 25, 11, 0, 0, 0, time.UTC)
	b.status = control.Status{Name: "cuttle-test", Version: "test", Stats: "unavailable", StatsErr: "test backend",
		Counters: map[string]int64{}, Admin: control.Admin{Address: testListen, State: control.AdminListening}}
	return b
}

func (b *fakeBackend) Status() control.Status {
	b.mu.Lock()
	defer b.mu.Unlock()
	st := b.status
	st.Config = control.Config{Path: b.path, SHA256: b.cfg.SHA256, LoadedAt: b.loadedAt, RestartRequired: append([]string{}, b.restart...), LastReloadError: b.lastErr}
	if b.st != nil {
		st.Stats, st.StatsErr = "enabled", ""
	}
	return st
}

func (b *fakeBackend) Config() *config.Config {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

func (b *fakeBackend) StartConfig() *config.Config {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.start
}

func (b *fakeBackend) ConfigPath() string { return b.path }

func (b *fakeBackend) Stats() *stats.Stats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.st
}

// Reload loads the file as cuttle serve does and keeps the result. It
// validates as darwin does on every host, as newFixtureAt's pages do
// (OI-0006 AN-R4).
func (b *fakeBackend) Reload() (control.ReloadResult, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reloads++
	res := control.ReloadResult{RestartRequired: []string{}, Warnings: []string{}}
	if b.refuse != "" {
		res.Errors = []string{b.refuse}
		b.lastErr = b.refuse
		return res, false
	}
	if err := config.CheckFileSecurity(b.path); err != nil {
		res.Errors = []string{err.Error()}
		b.lastErr = err.Error()
		return res, false
	}
	cfg, r, err := config.LoadFor(b.path, sysx.Darwin)
	if err != nil {
		for _, e := range r.Errors {
			res.Errors = append(res.Errors, e.String())
		}
		b.lastErr = strings.Join(res.Errors, "\n")
		return res, false
	}
	for _, w := range r.Warnings {
		res.Warnings = append(res.Warnings, w.String())
	}
	res.RestartRequired = config.RestartRequired(b.start, cfg)
	b.cfg, b.loadedAt, b.lastErr, b.restart = cfg, time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC), "", res.RestartRequired
	if b.onReload != nil {
		b.onReload(b)
	}
	return res, true
}

func (b *fakeBackend) reloadCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.reloads
}

// Lookup resolves through the instance's test network.
func (b *fakeBackend) Lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	return b.net.LookupNetIP(ctx, host)
}

// Interfaces returns the injected interface table.
func (b *fakeBackend) Interfaces() ([]iface.Link, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.linkReads++
	return b.links, b.linksErr
}
