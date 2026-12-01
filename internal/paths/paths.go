// Package paths resolves cuttle's files from the XDG Base Directory
// variables (design 0006 D1). cuttle resolves each variable itself and never
// calls os.UserConfigDir or os.UserCacheDir, which return ~/Library paths on
// darwin. On Windows the same variables apply, and every base defaults to
// %LOCALAPPDATA% (design 0011 D4).
package paths

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"

	"github.com/neutrospec/cuttle/internal/sysx"
)

// Item is one resolved path and where it came from.
type Item struct {
	Path   string `json:"path"`
	Source string `json:"source"`
}

// MaxSocketPath is the longest usable control socket path in bytes on
// darwin: the sun_path of a darwin sockaddr_un has 104 bytes, the
// terminating NUL included (design 0006 D1).
const MaxSocketPath = 103

// MaxSocketPathWindows is the same limit on Windows: UNIX_PATH_MAX is 108
// bytes of UTF-8 with the terminating NUL (design 0011 D4).
const MaxSocketPathWindows = 107

// Paths are cuttle's resolved files.
type Paths struct {
	Config   Item `json:"config"`
	Password Item `json:"password"`
	Stats    Item `json:"stats"`
	Log      Item `json:"log"`
	Control  Item `json:"control"`
	// RDGateway is the RD Gateway's certificate directory, which holds
	// cert.pem and key.pem (design 0013 D7).
	RDGateway Item `json:"rd_gateway"`

	// windows records the rules the paths were resolved with, for
	// ControlError.
	windows bool
	// runtimeDir and runtimeWhy are XDG_RUNTIME_DIR and why it cannot hold
	// the control socket, when it is set and absolute but unusable; the
	// control socket is then unavailable, for ControlError.
	runtimeDir, runtimeWhy string
}

// RuntimeDirError is the ControlError of an XDG_RUNTIME_DIR that is set and
// absolute but cannot hold the control socket (design 0006 D1, 0011 D4).
// cuttle then has no control socket: the default socket under $TMPDIR or
// %LOCALAPPDATA% can belong to another instance, such as the installed
// service, so no command falls back to it.
type RuntimeDirError struct {
	// Dir is the value of XDG_RUNTIME_DIR.
	Dir string
	// Reason is why it is unusable, such as "missing", "not 0700", or
	// "path too long (120 bytes, limit 103)".
	Reason string
}

func (e *RuntimeDirError) Error() string {
	return fmt.Sprintf("XDG_RUNTIME_DIR=%s cannot hold the control socket: %s; "+
		"while XDG_RUNTIME_DIR is set, cuttle uses no other socket, so point it at a short private directory or unset it",
		e.Dir, e.Reason)
}

// Resolve computes the paths from the environment with the running
// platform's rules. lookupEnv is usually os.LookupEnv.
func Resolve(lookupEnv func(string) (string, bool)) (Paths, error) {
	return ResolveFor(lookupEnv, sysx.Host())
}

// ResolveFor computes the paths with platform p's rules: on darwin HOME
// must be set and absolute (design 0006 D1), and on Windows LOCALAPPDATA
// (design 0011 D4). The runtime directory is always checked on the running
// system.
func ResolveFor(lookupEnv func(string) (string, bool), p sysx.Platform) (Paths, error) {
	return resolve(lookupEnv, flavorFor(p), checkRuntimeDir)
}

// flavor holds one platform's path rules, so that the Windows rules run
// on macOS with Windows-style values.
type flavor struct {
	windows   bool
	isAbs     func(string) bool
	join      func(base string, elem ...string) string
	maxSocket int
}

var (
	darwinFlavor = flavor{
		isAbs:     path.IsAbs,
		join:      func(base string, elem ...string) string { return path.Join(append([]string{base}, elem...)...) },
		maxSocket: MaxSocketPath,
	}
	windowsFlavor = flavor{windows: true, isAbs: isAbsWindows, join: joinWindows, maxSocket: MaxSocketPathWindows}
)

func flavorFor(p sysx.Platform) flavor {
	if p.OrHost().GOOS == sysx.Windows.GOOS {
		return windowsFlavor
	}
	return darwinFlavor
}

// resolve applies flavor f; checkDir returns "" when the runtime directory
// may hold the control socket, and otherwise why not.
func resolve(lookupEnv func(string) (string, bool), f flavor, checkDir func(string) string) (Paths, error) {
	getenv := func(k string) string { v, _ := lookupEnv(k); return v }
	baseVar := "HOME"
	if f.windows {
		baseVar = "LOCALAPPDATA"
	}
	base := getenv(baseVar)
	if base == "" {
		return Paths{}, errors.New(baseVar + " is not set")
	}
	if !f.isAbs(base) {
		return Paths{}, fmt.Errorf("%s is not an absolute path: %q", baseVar, base)
	}
	cfgDef, dataDef, stateDef, prefix := f.join(base, ".config"), f.join(base, ".local", "share"), f.join(base, ".local", "state"), ""
	if f.windows {
		cfgDef, dataDef, stateDef, prefix = base, base, base, "LOCALAPPDATA; "
	}
	cfg, cfgSrc := xdgDir(lookupEnv, f, "XDG_CONFIG_HOME", cfgDef, prefix)
	data, dataSrc := xdgDir(lookupEnv, f, "XDG_DATA_HOME", dataDef, prefix)
	state, stateSrc := xdgDir(lookupEnv, f, "XDG_STATE_HOME", stateDef, prefix)

	p := Paths{windows: f.windows}
	p.Config = Item{f.join(cfg, "cuttle", "config.toml"), cfgSrc}
	p.Password = Item{f.join(data, "cuttle", "admin-password"), dataSrc}
	p.Stats = Item{f.join(state, "cuttle", "stats.db"), stateSrc}
	p.Log = Item{f.join(state, "cuttle", "cuttle.log"), stateSrc}
	p.RDGateway = Item{f.join(data, "cuttle", "rd-gateway"), dataSrc}

	// Only an unset, empty, or relative XDG_RUNTIME_DIR falls back, as the
	// XDG specification says. A set, absolute one that cannot hold the
	// socket leaves cuttle without one: the default socket can belong to
	// another instance (design 0006 D1, 0011 D4).
	runtime, why := getenv("XDG_RUNTIME_DIR"), ""
	switch {
	case runtime == "":
		why = "XDG_RUNTIME_DIR unset"
	case !f.isAbs(runtime):
		why = "XDG_RUNTIME_DIR not absolute"
	default:
		sock := f.join(runtime, "cuttle", "control.sock")
		unusable := checkDir(runtime)
		if n := len(sock); unusable == "" && n > f.maxSocket {
			unusable = fmt.Sprintf("XDG_RUNTIME_DIR path too long (%d bytes, limit %d)", n, f.maxSocket)
		}
		if unusable == "" {
			p.Control = Item{sock, "XDG_RUNTIME_DIR"}
		} else {
			p.Control = Item{sock, unusable + "; no control socket"}
			p.runtimeDir, p.runtimeWhy = runtime, strings.TrimPrefix(unusable, "XDG_RUNTIME_DIR ")
		}
	}
	if why != "" {
		if f.windows {
			// Never %TEMP%, which Storage Sense may clean while cuttle
			// runs (design 0011 D4).
			p.Control = Item{f.join(base, "cuttle", "control.sock"), prefix + why}
		} else {
			tmp, src := getenv("TMPDIR"), "TMPDIR"
			if tmp == "" || !f.isAbs(tmp) {
				tmp, src = "/tmp", "/tmp (TMPDIR unset or not absolute)"
			}
			p.Control = Item{f.join(tmp, "cuttle", "control.sock"), src + "; " + why}
			if why == "XDG_RUNTIME_DIR unset" {
				p.Control.Source = src
			}
		}
		if n := len(p.Control.Path); n > f.maxSocket {
			p.Control.Source += fmt.Sprintf("; too long (%d bytes, limit %d): no control socket", n, f.maxSocket)
		}
	}
	return p, nil
}

// ControlError reports why the control socket path cannot be used, or nil:
// a *RuntimeDirError when XDG_RUNTIME_DIR is set but unusable, and
// otherwise an error when the fallback path is longer than the platform's
// limit, since such a path can be neither bound nor dialed. cuttle serve
// then runs without the socket, and the commands that dial it refuse
// (design 0006 D1).
func (p Paths) ControlError() error {
	if p.runtimeWhy != "" {
		return &RuntimeDirError{Dir: p.runtimeDir, Reason: p.runtimeWhy}
	}
	limit, dirs := MaxSocketPath, "XDG_RUNTIME_DIR or TMPDIR"
	if p.windows {
		limit, dirs = MaxSocketPathWindows, "XDG_RUNTIME_DIR"
	}
	if n := len(p.Control.Path); n > limit {
		return fmt.Errorf("control socket path %s is %d bytes, longer than the %d-byte limit of a Unix socket path; "+
			"set %s to a shorter directory", p.Control.Path, n, limit, dirs)
	}
	return nil
}

// WithPresence returns p with "; missing" added to the password source when
// the password file does not exist, as cuttle paths and cuttle status show
// it (design 0006 D1).
func (p Paths) WithPresence() Paths {
	if _, err := os.Stat(p.Password.Path); errors.Is(err, fs.ErrNotExist) {
		p.Password.Source += "; missing"
	}
	return p
}

// Items returns the paths with their names, in the order cuttle paths
// prints them.
func (p Paths) Items() []NamedItem {
	return []NamedItem{{"config", p.Config}, {"password", p.Password}, {"stats", p.Stats}, {"log", p.Log}, {"control", p.Control},
		{"rd-gateway", p.RDGateway}}
}

// NamedItem is one path with its name.
type NamedItem struct {
	Name string
	Item
}

// xdgDir uses the variable when it is non-empty and absolute, and the
// default otherwise; prefix names the default's own source.
func xdgDir(lookupEnv func(string) (string, bool), f flavor, name, def, prefix string) (string, string) {
	v, set := lookupEnv(name)
	switch {
	case !set:
		return def, prefix + name + " unset"
	case v == "":
		return def, prefix + name + " empty"
	case !f.isAbs(v):
		return def, prefix + name + " not absolute"
	}
	return v, name
}

// checkRuntimeDir returns "" when dir is a directory that passes the
// PrivateDir check, on darwin owned by the user with mode 0700, and
// otherwise the reason it is not used. On darwin a symbolic link to such a
// directory passes, as os.Stat follows it; on Windows the PrivateDir rule
// reads the entry itself and refuses a symbolic link or junction (design
// 0011 D5, OI-0006 AI-R4).
func checkRuntimeDir(dir string) string { return checkRuntimeDirFor(dir, sysx.Host()) }

// checkRuntimeDirFor is checkRuntimeDir with platform p's decision.
func checkRuntimeDirFor(dir string, p sysx.Platform) string {
	fi, err := os.Stat(dir)
	if err != nil {
		return "XDG_RUNTIME_DIR missing"
	}
	if !fi.IsDir() {
		return "XDG_RUNTIME_DIR not a directory"
	}
	pr, err := sysx.CheckPathFor(p, dir, sysx.PrivateDir)
	switch {
	case err != nil:
		return "XDG_RUNTIME_DIR not checked: " + err.Error()
	case pr.OK():
		return ""
	case pr.Kind == sysx.ForeignOwner:
		return "XDG_RUNTIME_DIR not owned by the user"
	case pr.Kind == sysx.WrongMode:
		return "XDG_RUNTIME_DIR not 0700"
	}
	return "XDG_RUNTIME_DIR not private: " + pr.String()
}

// isAbsWindows reports a Windows absolute path: a drive letter with a
// separator, or a UNC path with a server and a share (design 0011 D4).
func isAbsWindows(p string) bool {
	sep := func(c byte) bool { return c == '\\' || c == '/' }
	if len(p) >= 3 && ('A' <= p[0] && p[0] <= 'Z' || 'a' <= p[0] && p[0] <= 'z') && p[1] == ':' && sep(p[2]) {
		return true
	}
	if len(p) >= 2 && sep(p[0]) && sep(p[1]) {
		rest := p[2:]
		i := strings.IndexAny(rest, `\/`)
		return i > 0 && i < len(rest)-1
	}
	return false
}

// joinWindows joins path elements with backslashes, as filepath.Join does
// on Windows for the clean values cuttle joins: separators become
// backslashes, and the base loses its trailing ones.
func joinWindows(base string, elem ...string) string {
	b := strings.TrimRight(strings.ReplaceAll(base, "/", `\`), `\`)
	for _, e := range elem {
		b += `\` + e
	}
	return b
}

// MkdirAll creates missing directories private to the user: mode 0700, or
// the directory DACL of design 0011 D5 on Windows. Existing directories
// keep their modes and DACLs, as the XDG specification requires.
func MkdirAll(dir string) error {
	return sysx.MkdirAllPrivate(dir)
}
