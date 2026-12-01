// Package config holds the configuration schema, its validation, the
// starter file, and the atomic write procedure (design 0004).
package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/neutrospec/cuttle/internal/iface"
	"github.com/neutrospec/cuttle/internal/policy"
	"github.com/neutrospec/cuttle/internal/sysx"
)

// MaxFileSize is the largest configuration file cuttle reads.
const MaxFileSize = 256 << 10

// Config is a validated configuration with defaults applied.
type Config struct {
	Name      string
	Proxy     Proxy
	Upstreams []Upstream
	Rules     []policy.Rule
	Admin     Admin
	Stats     Stats
	Log       Log
	// Interfaces are the [[interface]] definitions in file order (design
	// 0008 D2).
	Interfaces []Interface
	// Forwards are the [[forward]] entries in file order (design 0013
	// D2, D12).
	Forwards []Forward
	// RDGateway is the [rd_gateway] table; nil without it, when the RD
	// Gateway is off (design 0013 D4, D12).
	RDGateway *RDGateway

	// SHA256 is the hex digest of the file content.
	SHA256 string
}

// Proxy is the [proxy] table.
type Proxy struct {
	Listen          []netip.AddrPort
	Default         policy.Route
	ConnectTimeout  time.Duration
	ResponseTimeout time.Duration
	IdleTimeout     time.Duration
	MaxConnections  int
	Remote          Remote
	// Interfaces is the default interface list of direct routes; empty
	// follows system routing (design 0008 D6).
	Interfaces []string
	// InterfaceAttemptTimeout is the connect time each interface group but
	// the last gets (design 0008 D8).
	InterfaceAttemptTimeout time.Duration
	// InterfaceDemotion is the first recheck interval of a demoted
	// interface, which stays behind the others until a recheck or a
	// connection through it succeeds; 0 disables demotion (design 0008 D9,
	// 0012 D7, D9).
	InterfaceDemotion time.Duration
	// InterfaceRecheckMax is the longest interval between rechecks of a
	// demoted interface; the effective cap is the larger of it and
	// InterfaceDemotion (design 0012 D9).
	InterfaceRecheckMax time.Duration
}

// Remote is the [proxy.remote] table.
type Remote struct {
	Sources                 []netip.Prefix
	Ports                   []uint16
	Default                 policy.Route
	AllowDirect             bool
	MaxConnectionsPerSource int
}

// Disclosure modes of an upstream (design 0003 D1).
const (
	DisclosureVia  = "via"
	DisclosureNone = "none"
)

// Upstream is one [[upstream]] entry.
type Upstream struct {
	Name            string
	Address         string // host:port
	Disclosure      string // DisclosureVia or DisclosureNone
	ConnectTimeout  time.Duration
	ResponseTimeout time.Duration
	UnreachableHold time.Duration
	// Interfaces is the upstream's own interface list; nil follows system
	// routing (design 0008 D11).
	Interfaces []string
	// BindPrivate places the upstream's private addresses by their route,
	// binding those that only a default route covers, or no route does,
	// to Interfaces (design 0012 D2).
	BindPrivate bool
	// FailoverPrivate, with BindPrivate, binds a private address whose
	// specific route goes through a listed interface to that interface
	// first, with failover to the rest of the list (design 0012 D3).
	FailoverPrivate bool
}

// Equal reports whether two upstream entries have the same settings.
func (u Upstream) Equal(o Upstream) bool {
	return u.Name == o.Name && u.Address == o.Address && u.Disclosure == o.Disclosure &&
		u.ConnectTimeout == o.ConnectTimeout && u.ResponseTimeout == o.ResponseTimeout &&
		u.UnreachableHold == o.UnreachableHold && slices.Equal(u.Interfaces, o.Interfaces) &&
		(u.Interfaces == nil) == (o.Interfaces == nil) &&
		u.BindPrivate == o.BindPrivate && u.FailoverPrivate == o.FailoverPrivate
}

// Interface is one [[interface]] definition (design 0008 D2).
type Interface struct {
	Name   string
	MAC    net.HardwareAddr // nil when unset
	Device string           // "" when unset
	Kind   string           // wired, wifi, cellular, or "" when unset
}

// Forward is one [[forward]] entry (design 0013 D2, D12): a listener
// whose every accepted connection becomes one byte stream to Target,
// routed as a CONNECT to it would be.
type Forward struct {
	Name string
	// Note is the optional note, which changes no behavior (design 0009
	// D6).
	Note string
	// Listen is the listener's address; it applies at the next start.
	Listen netip.AddrPort
	// Target is the destination as a normalized authority, host:port
	// (design 0002 D3).
	Target string
}

// RDGateway is the [rd_gateway] table (design 0013 D4, D12).
type RDGateway struct {
	// Names are the DNS names clients use for the gateway, normalized:
	// the certificate's subject alternative names (design 0013 D7).
	Names []string
	// Listen is the RD Gateway's own listener; the zero value means none.
	// It applies at the next start.
	Listen netip.AddrPort
	// Ports are the target ports of remote sessions' channels; empty
	// refuses every remote channel (design 0013 D10).
	Ports []uint16
	// Keepalive is the server keepalive interval in the data state; 0
	// turns server keepalives off (design 0013 D9).
	Keepalive time.Duration
}

// Class returns the source class of the forward's listener: local for a
// loopback listener and remote otherwise. It is the class that
// `cuttle explain --forward` and the validator's block warning assume;
// the proxy classifies each accepted connection by its peer (design 0013
// D2, D12, D13).
func (f Forward) Class() policy.SourceClass {
	if f.Listen.Addr().IsLoopback() {
		return policy.SourceLocal
	}
	return policy.SourceRemote
}

// Forward returns the named forward.
func (c *Config) Forward(name string) (Forward, bool) {
	for _, f := range c.Forwards {
		if f.Name == name {
			return f, true
		}
	}
	return Forward{}, false
}

// ForwardAt returns the forward whose listener is at addr. A forward's
// listener keeps its address until the next start, so a reload finds the
// entry that serves it by that address; its name and target apply to the
// next connection (design 0013 D12).
func (c *Config) ForwardAt(addr netip.AddrPort) (Forward, bool) {
	for _, f := range c.Forwards {
		if f.Listen == addr {
			return f, true
		}
	}
	return Forward{}, false
}

// Def returns the definition for the interface monitor.
func (i Interface) Def() iface.Def {
	k, _ := iface.ParseKind(i.Kind)
	return iface.Def{Name: i.Name, MAC: i.MAC, Device: i.Device, Kind: k}
}

// Defs returns every definition for the interface monitor.
func (c *Config) Defs() []iface.Def {
	out := make([]iface.Def, len(c.Interfaces))
	for i, d := range c.Interfaces {
		out[i] = d.Def()
	}
	return out
}

// Interface returns the named definition.
func (c *Config) Interface(name string) (Interface, bool) {
	for _, d := range c.Interfaces {
		if d.Name == name {
			return d, true
		}
	}
	return Interface{}, false
}

// Admin is the [admin] table. An empty Listen disables the admin UI.
type Admin struct {
	Listen netip.AddrPort
}

// Stats is the [stats] table.
type Stats struct {
	RetentionDays   int
	MaxHostsPerHour int
}

// Log is the [log] table.
type Log struct {
	Level string
}

// PolicySettings returns the routing settings for policy.New.
func (c *Config) PolicySettings() policy.Settings {
	return policy.Settings{
		Rules:             c.Rules,
		Default:           c.Proxy.Default,
		RemoteDefault:     c.Proxy.Remote.Default,
		RemotePorts:       c.Proxy.Remote.Ports,
		RemoteAllowDirect: c.Proxy.Remote.AllowDirect,
		Interfaces:        c.Proxy.Interfaces,
		ChannelPorts:      c.channelPorts(),
	}
}

// channelPorts returns rd_gateway.ports, or none without [rd_gateway].
func (c *Config) channelPorts() []uint16 {
	if c.RDGateway == nil {
		return nil
	}
	return c.RDGateway.Ports
}

// RDGatewayListen returns rd_gateway.listen, or the zero value without a
// listener or without [rd_gateway].
func (c *Config) RDGatewayListen() netip.AddrPort {
	if c.RDGateway == nil {
		return netip.AddrPort{}
	}
	return c.RDGateway.Listen
}

// RestartRequired lists the restart-only keys whose values in next differ
// from the running ones (design 0004 D3, D6 step 5): proxy.listen,
// admin.listen, forward when the set of forward listeners differs, and
// rd_gateway.listen, a removed [rd_gateway] with a listener included
// (design 0013 D12).
func RestartRequired(running, next *Config) []string {
	out := []string{}
	if !slices.Equal(running.Proxy.Listen, next.Proxy.Listen) {
		out = append(out, "proxy.listen")
	}
	if running.Admin.Listen != next.Admin.Listen {
		out = append(out, "admin.listen")
	}
	if !slices.Equal(forwardListens(running), forwardListens(next)) {
		out = append(out, "forward")
	}
	if running.RDGatewayListen() != next.RDGatewayListen() {
		out = append(out, "rd_gateway.listen")
	}
	return out
}

// forwardListens returns the set of forward listener addresses, sorted.
func forwardListens(c *Config) []netip.AddrPort {
	out := make([]netip.AddrPort, len(c.Forwards))
	for i, f := range c.Forwards {
		out[i] = f.Listen
	}
	slices.SortFunc(out, func(a, b netip.AddrPort) int { return a.Compare(b) })
	return slices.Compact(out)
}

// Upstream returns the named upstream.
func (c *Config) Upstream(name string) (Upstream, bool) {
	for _, u := range c.Upstreams {
		if u.Name == name {
			return u, true
		}
	}
	return Upstream{}, false
}

// Issue is one validation error or warning.
type Issue struct {
	File string
	Line int    // 0 when unknown
	Key  string // key path such as "rule[2].action"; empty for the file
	Msg  string
}

func (i Issue) String() string {
	var b strings.Builder
	if i.File != "" {
		b.WriteString(i.File)
		if i.Line > 0 {
			fmt.Fprintf(&b, ":%d", i.Line)
		}
		b.WriteString(": ")
	} else if i.Line > 0 {
		fmt.Fprintf(&b, "line %d: ", i.Line)
	}
	if i.Key != "" {
		b.WriteString(i.Key)
		b.WriteString(": ")
	}
	b.WriteString(i.Msg)
	return b.String()
}

// Report holds the issues found in one configuration.
type Report struct {
	Errors   []Issue
	Warnings []Issue
}

// Err returns an error listing every validation error, or nil.
func (r *Report) Err() error {
	if len(r.Errors) == 0 {
		return nil
	}
	msgs := make([]string, len(r.Errors))
	for i, e := range r.Errors {
		msgs[i] = e.String()
	}
	return &ValidationError{Issues: r.Errors, msg: strings.Join(msgs, "\n")}
}

// ValidationError is returned by Load when the file has errors.
type ValidationError struct {
	Issues []Issue
	msg    string
}

func (e *ValidationError) Error() string { return e.msg }

// Load reads and validates the file at path for the platform cuttle runs
// on. It returns the report even when the configuration is invalid; the
// Config is nil then.
func Load(path string) (*Config, *Report, error) { return LoadFor(path, sysx.Host()) }

// LoadFor is Load with platform p's validation, as ParseFor.
func LoadFor(path string, p sysx.Platform) (*Config, *Report, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxFileSize+1))
	if err != nil {
		return nil, nil, err
	}
	if len(data) > MaxFileSize {
		r := &Report{Errors: []Issue{{File: path, Msg: fmt.Sprintf("file is larger than %d KiB", MaxFileSize>>10)}}}
		return nil, r, r.Err()
	}
	cfg, r := ParseFor(data, path, p)
	return cfg, r, r.Err()
}

// Digest returns the hex SHA-256 of data.
func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ErrInsecureFile is returned by CheckFileSecurity.
var ErrInsecureFile = errors.New("insecure configuration file")

// CheckFileSecurity refuses a configuration file that another user could
// change (design 0006 D2): on darwin, writable by group or others, or owned
// by another user; on Windows, owned by an account outside the trusted
// principals, without a DACL, or with an entry that lets another account
// change it, worded with the account, its SID, and an icacls fix (design
// 0011 D5).
func CheckFileSecurity(path string) error { return checkFileSecurity(path, sysx.Host()) }

// checkFileSecurity is CheckFileSecurity with platform p's decision.
func checkFileSecurity(path string, p sysx.Platform) error {
	pr, err := sysx.CheckPathFor(p, path, sysx.NoForeignWrite)
	if err != nil {
		return err
	}
	switch pr.Kind {
	case sysx.NoProblem:
		return nil
	case sysx.Writable:
		return fmt.Errorf("%w: %s is writable by group or others (mode %04o); run chmod 600 %s", ErrInsecureFile, path, pr.Mode, path)
	case sysx.ForeignOwner:
		return fmt.Errorf("%w: %s is owned by another user (uid %d)", ErrInsecureFile, path, pr.UID)
	}
	return fmt.Errorf("%w: %s: %s", ErrInsecureFile, path, pr.String())
}
