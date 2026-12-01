// Package control serves cuttle's control socket and is its client (design
// 0006 D4): an HTTP/1.1 server on a Unix stream socket with mode 0600 in a
// directory that the user owns with mode 0700, or on Windows an AF_UNIX
// socket in a directory with the private DACL of design 0011 D5, whose
// inheritable entries the socket file takes (D7). File-system permissions
// are the access control; there is no password.
package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/neutrospec/cuttle/internal/paths"
	"github.com/neutrospec/cuttle/internal/sysx"
)

// Errors from Listen.
var (
	// ErrRunning means another cuttle instance accepts connections on the
	// socket; cuttle serve then exits with status 1.
	ErrRunning = errors.New("another cuttle instance is running")
	// ErrInsecureDir means the socket directory fails the PrivateDir
	// check: on darwin, not a directory that the user owns with mode 0700;
	// cuttle then runs without the socket (design 0006 D2, 0011 D7).
	ErrInsecureDir = errors.New("control socket directory is not private")
)

// Listen prepares the socket at path and listens on it (design 0006 D2,
// D4; 0011 D7). A missing directory is created private to the user, with
// mode 0700 or the directory DACL. A socket that accepts a connection
// belongs to a running instance and gives ErrRunning; an entry that refuses
// connections and passes staleSocket is removed, on Windows with an info
// line to log, which may be nil. On darwin the new socket gets mode 0600;
// on Windows it keeps the DACL it inherits from the directory.
func Listen(path string, log *slog.Logger) (net.Listener, error) {
	p := sysx.Host()
	dir := filepath.Dir(path)
	if err := sysx.MkdirAllPrivate(dir); err != nil {
		return nil, err
	}
	if err := CheckDir(dir); err != nil {
		return nil, err
	}
	if fi, err := os.Lstat(path); err == nil {
		if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
			c.Close()
			return nil, fmt.Errorf("%w: %s accepts connections", ErrRunning, path)
		}
		if !staleSocket(p, fi.Mode()) {
			return nil, fmt.Errorf("%s exists and is not a socket", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, fmt.Errorf("remove stale socket: %w", err)
		}
		if p == sysx.Windows && log != nil {
			log.Info("removed stale control socket", "path", path)
		}
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if p != sysx.Windows {
		if err := os.Chmod(path, 0o600); err != nil {
			l.Close()
			return nil, err
		}
	}
	return l, nil
}

// staleSocket reports whether an entry at the socket path that refuses
// connections may be removed as a stale socket, from its Lstat mode (design
// 0011 D7). On darwin only a socket is. On Windows a regular file is too,
// because some Windows 10 builds do not mark socket files as reparse
// points, and stale sockets are common after a logoff; only trusted
// principals can create files in the private directory. A directory, a
// symbolic link, and a junction or other reparse point, which Go reports
// as ModeIrregular, never are.
func staleSocket(p sysx.Platform, mode fs.FileMode) bool {
	switch t := mode.Type(); {
	case t == fs.ModeSocket:
		return true
	case p == sysx.Windows:
		return t == 0
	}
	return false
}

// CheckDir checks that the socket directory is a directory, not a symbolic
// link, that passes the PrivateDir check: on darwin, owned by the user with
// mode 0700 (design 0006 D2); on Windows, not a reparse point, owned by a
// trusted principal, and with no entry, inheritable ones included, that
// lets another account read or change it (design 0011 D5, D7). The server
// checks it before it listens, and the client before it dials, so another
// user's directory can neither serve a status nor receive a reload. A
// missing directory gives an error that wraps fs.ErrNotExist.
func CheckDir(dir string) error { return checkDir(dir, sysx.Host()) }

// checkDir is CheckDir with platform p's decision.
func checkDir(dir string, p sysx.Platform) error {
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("%w: %s is not a directory", ErrInsecureDir, dir)
	}
	// The Lstat above refused a link; the check reads the directory again,
	// which only an account that may rename entries in its parent could
	// swap in between. On Windows the check reads the entry itself and
	// refuses a reparse point, so a link swapped in fails there too.
	pr, err := sysx.CheckPathFor(p, dir, sysx.PrivateDir)
	if err != nil {
		return err
	}
	switch pr.Kind {
	case sysx.NoProblem:
		return nil
	case sysx.ForeignOwner:
		return fmt.Errorf("%w: %s is owned by another user (uid %d)", ErrInsecureDir, dir, pr.UID)
	case sysx.WrongMode:
		return fmt.Errorf("%w: %s has mode %04o, not 0700", ErrInsecureDir, dir, pr.Mode)
	}
	return fmt.Errorf("%w: %s: %s", ErrInsecureDir, dir, pr.String())
}

// Status is the response of GET /v1/status (design 0006 D4).
type Status struct {
	Version   string      `json:"version"`
	Name      string      `json:"name"`
	PID       int         `json:"pid"`
	StartedAt time.Time   `json:"started_at"`
	Paths     paths.Paths `json:"paths"`
	Listeners []Listener  `json:"listeners"`
	// Admin is the admin listener's state (design 0005 D5, OI-0006 P-R2).
	Admin     Admin      `json:"admin"`
	Upstreams []Upstream `json:"upstreams"`
	// Interfaces lists the [[interface]] definitions in configuration
	// order with their state; it is empty without definitions and never
	// holds a MAC address (design 0008 D15).
	Interfaces []Interface `json:"interfaces"`
	// Forwards lists the forward listeners the instance started with
	// (design 0013 D13).
	Forwards []Forward `json:"forwards"`
	// RDGateway is the RD Gateway's state (design 0013 D13).
	RDGateway RDGateway `json:"rd_gateway"`
	Config    Config    `json:"config"`
	// Counters holds every live counter by key, such as
	// bytes_total{action="direct",direction="up"} (design 0002 D7).
	Counters map[string]int64 `json:"counters"`
	// Tunnels lists up to 500 active tunnels and upgraded connections.
	Tunnels []Tunnel `json:"tunnels"`
	// Stats is the statistics state: enabled, or unavailable with the
	// reason in StatsErr (design 0005 D4).
	Stats    string `json:"stats"`
	StatsErr string `json:"stats_error,omitempty"`
	// StatsWriteError is the last failed statistics flush since start and
	// StatsWriteErrorAt its time; both are empty while no flush has failed
	// (design 0005 D4, OI-0006 Q-R5).
	StatsWriteError   string     `json:"stats_last_write_error,omitempty"`
	StatsWriteErrorAt *time.Time `json:"stats_last_write_error_at,omitempty"`
	Log               Log        `json:"log"`
	RlimitNofile      uint64     `json:"rlimit_nofile"`
}

// Admin listener states (design 0005 D5).
const (
	AdminListening   = "listening"
	AdminUnavailable = "unavailable"
	AdminDisabled    = "disabled"
)

// Admin is the admin listener: listening on Address, unavailable with the
// bind error, or disabled by admin.listen = "". It reflects the address
// the instance started with; a changed admin.listen needs a restart.
type Admin struct {
	Address string    `json:"address"`
	State   string    `json:"state"`
	Error   string    `json:"error,omitempty"`
	Since   time.Time `json:"since"`
}

// Listener is one proxy listener (design 0003 D9).
type Listener struct {
	Address string    `json:"address"`
	State   string    `json:"state"` // bound or retrying
	Error   string    `json:"error,omitempty"`
	Since   time.Time `json:"since"`
}

// Forward is one forward listener (design 0013 D13): the name and target
// of the entry in effect for its address, and the listener's state.
type Forward struct {
	Name   string `json:"name"`
	Listen string `json:"listen"`
	Target string `json:"target"`
	// State is bound, retrying, or removed for a listener whose entry a
	// reload removed, which closes new connections until the next start.
	State  string    `json:"state"`
	Error  string    `json:"error,omitempty"`
	Since  time.Time `json:"since"`
	Active int64     `json:"active"`
}

// RD Gateway states (design 0013 D13).
const (
	RDGatewayOff         = "off"
	RDGatewayServing     = "serving"
	RDGatewayUnavailable = "unavailable"
)

// RDGateway is the RD Gateway (design 0013 D13): off without
// [rd_gateway], serving, or unavailable with the reason; its listener,
// whose state is that of a proxy listener or none; the names it serves;
// the certificate in use; and the open sessions. It never holds a user,
// domain, workstation, or machine name that a client sent (D15).
type RDGateway struct {
	State          string                `json:"state"`
	Error          string                `json:"error"`
	Listener       RDGatewayListener     `json:"listener"`
	Names          []string              `json:"names"`
	Certificate    *RDGatewayCertificate `json:"certificate"`
	SessionsActive int                   `json:"sessions_active"`
}

// RDGatewayListener is the RD Gateway's own listener.
type RDGatewayListener struct {
	Address string    `json:"address"`
	State   string    `json:"state"` // bound, retrying, or none
	Error   string    `json:"error,omitempty"`
	Since   time.Time `json:"since,omitzero"`
}

// RDGatewayCertificate is the certificate in use (design 0013 D7, D13).
type RDGatewayCertificate struct {
	SHA256      string    `json:"sha256"`
	Names       []string  `json:"names"`
	NotBefore   time.Time `json:"not_before"`
	NotAfter    time.Time `json:"not_after"`
	CoversNames bool      `json:"covers_names"`
	// Uncovered are the names that the certificate does not cover.
	Uncovered []string `json:"uncovered,omitempty"`
}

// Upstream is one upstream's reachability (design 0003 D8).
type Upstream struct {
	Name    string    `json:"name"`
	Address string    `json:"address"`
	State   string    `json:"state"` // up, down, or probing
	Since   time.Time `json:"since"`
	// DownS is the time in seconds since the first failure of the current
	// outage while the state is down or probing, and 0 when up.
	DownS float64 `json:"down_s"`
	// FailedFast counts the requests answered at once during the current or
	// last outage.
	FailedFast int64  `json:"failed_fast"`
	LastError  string `json:"last_error"`
}

// Interface is one interface definition's state (design 0008 D15).
type Interface struct {
	Name   string `json:"name"`
	Device string `json:"device"`
	State  string `json:"state"`  // online, demoted, or offline
	Reason string `json:"reason"` // offline reason; "" otherwise
	// Families and Primary list ipv4 and ipv6.
	Families []string `json:"families"`
	Primary  []string `json:"primary"`
	// Since is the start of the state; for a demoted interface, the start
	// of the demotion.
	Since time.Time `json:"since"`
	// RecheckAt is when a demoted, online interface is or was due for a
	// recheck, in RFC 3339 form with fractional seconds, or "" (design
	// 0012 D10).
	RecheckAt string `json:"recheck_at"`
	// RecheckInterval is the current recheck interval of a demoted
	// interface as a Go duration, such as "4m0s", or "".
	RecheckInterval string `json:"recheck_interval"`
	// RechecksFailed counts the failed rechecks of the demotion; 0
	// unless demoted.
	RechecksFailed int `json:"rechecks_failed"`
}

// Config is the state of the configuration (design 0004 D6).
type Config struct {
	Path            string    `json:"path"`
	SHA256          string    `json:"sha256"`
	LoadedAt        time.Time `json:"loaded_at"`
	RestartRequired []string  `json:"restart_required"`
	LastReloadError string    `json:"last_reload_error"`
}

// Tunnel is one active tunnel or upgraded connection (design 0002 D7).
type Tunnel struct {
	Target string `json:"target"`
	// Kind is connect, forward or channel (design 0013 D13), or upgrade
	// after a 101.
	Kind string `json:"kind"`
	// Forward is the forward's name for kind forward.
	Forward string `json:"forward,omitempty"`
	// Session is the gateway session of kind channel (design 0013 D13).
	Session  string `json:"session,omitempty"`
	Action   string `json:"action"`
	Upstream string `json:"upstream,omitempty"`
	Source   string `json:"source"`
	// Interface is the decision-log value of design 0008 D15: a configured
	// interface name, other, or empty.
	Interface string `json:"interface"`
	AgeS      int64  `json:"age_s"`
	Up        int64  `json:"up"`
	Down      int64  `json:"down"`
}

// Log is the state of the log writer (design 0006 D7).
type Log struct {
	Path string `json:"path"`
	// RotationFailures counts failed rotations and reopens since start.
	RotationFailures int64 `json:"rotation_failures"`
}

// ReloadResult is the response of POST /v1/reload: 200 with the
// restart-only keys that differ and the warnings, or 422 with the errors
// (design 0006 D4).
type ReloadResult struct {
	RestartRequired []string `json:"restart_required"`
	Warnings        []string `json:"warnings"`
	Errors          []string `json:"errors,omitempty"`
}

// StopResult is the response of POST /v1/stop: 202 with the instance's
// PID (design 0011 D8).
type StopResult struct {
	PID      int  `json:"pid"`
	Stopping bool `json:"stopping"`
}

// Service is what the control socket exposes.
type Service interface {
	Status() Status
	// Reload reloads the configuration; ok is false when it was refused.
	Reload() (res ReloadResult, ok bool)
	// Stop starts the shutdown of design 0006 D6 with the full budget and
	// returns at once (design 0011 D8). The server calls it at most once,
	// after it has written the 202 of the first POST /v1/stop.
	Stop()
}

// Serve serves svc on l until the returned server is closed.
func Serve(l net.Listener, svc Service, log *slog.Logger) *http.Server {
	srv := &http.Server{
		Handler:           handler(svc),
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	go srv.Serve(l)
	return srv
}

// handler routes the control requests of design 0006 D4 and 0011 D8 to
// svc; another method on a known path gets 405.
func handler(svc Service) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, svc.Status())
	})
	mux.HandleFunc("POST /v1/reload", func(w http.ResponseWriter, r *http.Request) {
		res, ok := svc.Reload()
		code := http.StatusOK
		if !ok {
			code = http.StatusUnprocessableEntity
		}
		writeJSON(w, code, res)
	})
	// The stop request writes its whole response, with its length, and
	// flushes it before the shutdown starts, which closes this server's
	// connections; later requests answer the same and change nothing.
	var stopping atomic.Bool
	mux.HandleFunc("POST /v1/stop", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusAccepted, StopResult{PID: os.Getpid(), Stopping: true})
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		if stopping.CompareAndSwap(false, true) {
			svc.Stop()
		}
	})
	return mux
}

// writeJSON writes v with its Content-Length, so that a client reads the
// whole response even when the server closes the connection after it.
func writeJSON(w http.ResponseWriter, code int, v any) {
	body, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	body = append(body, '\n')
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(code)
	w.Write(body)
}

// Client talks to a running instance over its socket.
type Client struct {
	path string
	hc   *http.Client
}

// NewClient returns a client for the socket at path.
func NewClient(path string) *Client {
	tr := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", path)
		},
		DisableKeepAlives: true,
	}
	return &Client{path: path, hc: &http.Client{Transport: tr, Timeout: 30 * time.Second}}
}

// Status fetches the running instance's status.
func (c *Client) Status(ctx context.Context) (*Status, error) {
	var st Status
	if _, err := c.do(ctx, http.MethodGet, "/v1/status", &st, http.StatusOK); err != nil {
		return nil, err
	}
	return &st, nil
}

// Reload asks the running instance to reload; ok is false when it refused
// the configuration.
func (c *Client) Reload(ctx context.Context) (res *ReloadResult, ok bool, err error) {
	var r ReloadResult
	code, err := c.do(ctx, http.MethodPost, "/v1/reload", &r, http.StatusOK, http.StatusUnprocessableEntity)
	if err != nil {
		return nil, false, err
	}
	return &r, code == http.StatusOK, nil
}

// Stop sends the stop request and returns the PID that the instance
// answered with (design 0011 D8). The instance's shutdown has started when
// it returns without an error.
func (c *Client) Stop(ctx context.Context) (pid int, err error) {
	var r StopResult
	if _, err := c.do(ctx, http.MethodPost, "/v1/stop", &r, http.StatusAccepted); err != nil {
		return 0, err
	}
	if !r.Stopping || r.PID <= 0 {
		return 0, fmt.Errorf("POST /v1/stop: unexpected answer %+v", r)
	}
	return r.PID, nil
}

// do sends a request and decodes the response into v; a status other than
// those in codes is an error. It checks the socket directory before it
// dials (design 0006 D2, 0011 D7).
func (c *Client) do(ctx context.Context, method, path string, v any, codes ...int) (int, error) {
	if err := CheckDir(filepath.Dir(c.path)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, fmt.Errorf("cannot reach the running service at %s: %w", c.path, err)
		}
		return 0, fmt.Errorf("refusing the control socket at %s: %w", c.path, err)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://cuttle"+path, nil)
	if err != nil {
		return 0, err
	}
	res, err := c.hc.Do(req)
	if err != nil {
		return 0, fmt.Errorf("cannot reach the running service at %s: %w", c.path, err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return 0, err
	}
	if !slices.Contains(codes, res.StatusCode) {
		return 0, fmt.Errorf("%s %s: %s", method, path, res.Status)
	}
	if err := json.Unmarshal(body, v); err != nil {
		return 0, fmt.Errorf("%s %s: %w", method, path, err)
	}
	return res.StatusCode, nil
}
