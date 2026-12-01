package paths

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/neutrospec/cuttle/internal/sysx"
)

func envMap(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

// TestPaths checks each XDG variable unset, empty, relative, and absolute
// against design 0006 D1, and the runtime directory: an unset, empty, or
// relative XDG_RUNTIME_DIR falls back to $TMPDIR, and a set one that cannot
// hold the socket gives no control socket (P1). It uses only temporary
// directories and never the real home.
func TestPaths(t *testing.T) {
	if sysx.Host() == sysx.Windows {
		t.Skip("not on Windows: the darwin rules on real directories need HOME, /tmp, and mode bits; TestPathsWindows covers the Windows rules")
	}
	root := t.TempDir()
	home := filepath.Join(root, "home")
	tmpdir := filepath.Join(root, "tmp")
	abs := filepath.Join(root, "xdg")

	defaults := map[string]string{
		"XDG_CONFIG_HOME": filepath.Join(home, ".config"),
		"XDG_DATA_HOME":   filepath.Join(home, ".local", "share"),
		"XDG_STATE_HOME":  filepath.Join(home, ".local", "state"),
	}
	type variant struct {
		name   string
		set    bool
		value  string
		useAbs bool
		source string
	}
	variants := []variant{
		{"unset", false, "", false, " unset"},
		{"empty", true, "", false, " empty"},
		{"relative", true, "rel/dir", false, " not absolute"},
		{"absolute", true, abs, true, ""},
	}
	files := map[string]func(Paths) []Item{
		"XDG_CONFIG_HOME": func(p Paths) []Item { return []Item{p.Config} },
		"XDG_DATA_HOME":   func(p Paths) []Item { return []Item{p.Password, p.RDGateway} },
		"XDG_STATE_HOME":  func(p Paths) []Item { return []Item{p.Stats, p.Log} },
	}
	names := map[string][]string{
		"XDG_CONFIG_HOME": {"cuttle/config.toml"},
		"XDG_DATA_HOME":   {"cuttle/admin-password", "cuttle/rd-gateway"},
		"XDG_STATE_HOME":  {"cuttle/stats.db", "cuttle/cuttle.log"},
	}
	for v, def := range defaults {
		for _, va := range variants {
			env := map[string]string{"HOME": home, "TMPDIR": tmpdir}
			if va.set {
				env[v] = va.value
			}
			p, err := Resolve(envMap(env))
			if err != nil {
				t.Fatalf("%s %s: %v", v, va.name, err)
			}
			base := def
			if va.useAbs {
				base = abs
			}
			for i, it := range files[v](p) {
				want := filepath.Join(base, filepath.FromSlash(names[v][i]))
				if it.Path != want {
					t.Errorf("%s %s: path %q, want %q", v, va.name, it.Path, want)
				}
				if it.Source != v+va.source {
					t.Errorf("%s %s: source %q, want %q", v, va.name, it.Source, v+va.source)
				}
			}
			// The other variables stay at their defaults.
			if v != "XDG_CONFIG_HOME" && p.Config.Path != filepath.Join(defaults["XDG_CONFIG_HOME"], "cuttle", "config.toml") {
				t.Errorf("%s %s changed the config path: %q", v, va.name, p.Config.Path)
			}
		}
	}

	// The runtime directory: used only when absolute, owned, and 0700, and
	// when the socket path fits MaxSocketPath. Unset, empty, or relative, it
	// falls back to $TMPDIR; set and absolute but unusable, there is no
	// control socket and no fallback. The directories live under a short
	// /tmp root, so only the long ones exceed the limit.
	short, err := os.MkdirTemp("/tmp", "cuttle-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(short) })
	good := filepath.Join(short, "run-good")
	loose := filepath.Join(short, "run-loose")
	file := filepath.Join(short, "run-file")
	// long is 0700 and owned, but its socket path is 104 bytes, one too many.
	long := filepath.Join(short, strings.Repeat("r", MaxSocketPath+1-len(short)-len("/cuttle/control.sock")-1))
	for _, d := range []string{good, loose, long} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(loose, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if n := len(filepath.Join(long, "cuttle", "control.sock")); n != MaxSocketPath+1 {
		t.Fatalf("long socket path has %d bytes", n)
	}
	// atLimit is the longest runtime directory that still fits.
	atLimit := long[:len(long)-1]
	if err := os.Mkdir(atLimit, 0o700); err != nil {
		t.Fatal(err)
	}
	absent := filepath.Join(root, "absent")
	sock := func(dir string) string { return filepath.Join(dir, "cuttle", "control.sock") }
	fallback := sock(tmpdir)
	for _, c := range []struct {
		name   string
		set    bool
		value  string
		want   string
		source string
		reason string // the RuntimeDirError's reason, or "" for no error
	}{
		{"unset", false, "", fallback, "TMPDIR", ""},
		{"empty", true, "", fallback, "TMPDIR", ""},
		{"relative", true, "run", fallback, "TMPDIR; XDG_RUNTIME_DIR not absolute", ""},
		{"good", true, good, sock(good), "XDG_RUNTIME_DIR", ""},
		{"at the limit", true, atLimit, sock(atLimit), "XDG_RUNTIME_DIR", ""},
		{"missing", true, absent, sock(absent), "XDG_RUNTIME_DIR missing; no control socket", "missing"},
		{"not a directory", true, file, sock(file), "XDG_RUNTIME_DIR not a directory; no control socket", "not a directory"},
		{"not 0700", true, loose, sock(loose), "XDG_RUNTIME_DIR not 0700; no control socket", "not 0700"},
		{"too long", true, long, sock(long), "XDG_RUNTIME_DIR path too long (104 bytes, limit 103); no control socket", "path too long (104 bytes, limit 103)"},
	} {
		env := map[string]string{"HOME": home, "TMPDIR": tmpdir}
		if c.set {
			env["XDG_RUNTIME_DIR"] = c.value
		}
		p, err := Resolve(envMap(env))
		if err != nil {
			t.Fatal(err)
		}
		if p.Control.Path != c.want || p.Control.Source != c.source {
			t.Errorf("runtime %s: %+v, want %q from %q", c.name, p.Control, c.want, c.source)
		}
		checkRuntimeDirError(t, "runtime "+c.name, p, c.value, c.reason)
	}

	// The exact refusal: it names the variable, its value, and the reason.
	p, err := Resolve(envMap(map[string]string{"HOME": home, "TMPDIR": tmpdir, "XDG_RUNTIME_DIR": loose}))
	if err != nil {
		t.Fatal(err)
	}
	if want := "XDG_RUNTIME_DIR=" + loose + " cannot hold the control socket: not 0700; " +
		"while XDG_RUNTIME_DIR is set, cuttle uses no other socket, so point it at a short private directory or unset it"; p.ControlError() == nil ||
		p.ControlError().Error() != want {
		t.Errorf("ControlError: %v\nwant %s", p.ControlError(), want)
	}

	// A fallback socket path that is too long: the source and ControlError
	// name the cause, and the error is not a RuntimeDirError. With
	// XDG_RUNTIME_DIR too long as well, its refusal comes first and TMPDIR
	// is not used.
	longTmp := filepath.Join(root, strings.Repeat("t", 100))
	wantPath := sock(longTmp)
	for _, c := range []struct {
		name, runtime, source string
	}{
		{"unset", "", fmt.Sprintf("TMPDIR; too long (%d bytes, limit 103): no control socket", len(wantPath))},
		{"relative", "run", fmt.Sprintf("TMPDIR; XDG_RUNTIME_DIR not absolute; too long (%d bytes, limit 103): no control socket", len(wantPath))},
	} {
		env := map[string]string{"HOME": home, "TMPDIR": longTmp}
		if c.runtime != "" {
			env["XDG_RUNTIME_DIR"] = c.runtime
		}
		p, err := Resolve(envMap(env))
		if err != nil {
			t.Fatal(err)
		}
		if p.Control.Path != wantPath || p.Control.Source != c.source {
			t.Errorf("long TMPDIR, XDG_RUNTIME_DIR %s: %+v, want %q from %q", c.name, p.Control, wantPath, c.source)
		}
		var rd *RuntimeDirError
		if err := p.ControlError(); err == nil || !strings.Contains(err.Error(), "longer than the 103-byte limit") || errors.As(err, &rd) {
			t.Errorf("long TMPDIR, XDG_RUNTIME_DIR %s: ControlError %v", c.name, err)
		}
	}
	p, err = Resolve(envMap(map[string]string{"HOME": home, "TMPDIR": longTmp, "XDG_RUNTIME_DIR": long}))
	if err != nil {
		t.Fatal(err)
	}
	if want := (Item{sock(long), "XDG_RUNTIME_DIR path too long (104 bytes, limit 103); no control socket"}); p.Control != want {
		t.Errorf("both too long: %+v, want %+v", p.Control, want)
	}
	checkRuntimeDirError(t, "both too long", p, long, "path too long (104 bytes, limit 103)")

	// HOME is required and absolute.
	if _, err := Resolve(envMap(map[string]string{})); err == nil {
		t.Error("missing HOME accepted")
	}
	if _, err := Resolve(envMap(map[string]string{"HOME": "relative"})); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Errorf("relative HOME: %v", err)
	}
	// Without TMPDIR the socket falls back to /tmp.
	p, err = Resolve(envMap(map[string]string{"HOME": home}))
	if err != nil || p.Control.Path != "/tmp/cuttle/control.sock" {
		t.Errorf("no TMPDIR: %+v %v", p.Control, err)
	}
}

// checkRuntimeDirError checks p.ControlError: nil when reason is "", and
// otherwise a *RuntimeDirError for dir with that reason.
func checkRuntimeDirError(t *testing.T, name string, p Paths, dir, reason string) {
	t.Helper()
	err := p.ControlError()
	if reason == "" {
		if err != nil {
			t.Errorf("%s: ControlError %v", name, err)
		}
		return
	}
	var rd *RuntimeDirError
	if !errors.As(err, &rd) || *rd != (RuntimeDirError{Dir: dir, Reason: reason}) {
		t.Errorf("%s: ControlError %#v, want a RuntimeDirError for %q with reason %q", name, err, dir, reason)
		return
	}
	if msg := err.Error(); !strings.HasPrefix(msg, "XDG_RUNTIME_DIR="+dir+" cannot hold the control socket: "+reason+"; ") {
		t.Errorf("%s: ControlError %q", name, msg)
	}
}

// TestPathsWindows checks the Windows rules of design 0011 D4 (H3) with
// Windows-style values on any platform: LOCALAPPDATA is the default of
// every base, absolute XDG values win, HOME and TMPDIR are ignored, the
// socket path limit is 107 bytes, and an unset, empty, or relative
// XDG_RUNTIME_DIR falls back to LOCALAPPDATA, while a set one that is too
// long, missing, or fails the PrivateDir check (injected) gives no control
// socket.
func TestPathsWindows(t *testing.T) {
	const local = `C:\Users\user\AppData\Local`
	pass := func(string) string { return "" }
	resolveWin := func(env map[string]string, check func(string) string) Paths {
		t.Helper()
		p, err := resolve(envMap(env), windowsFlavor, check)
		if err != nil {
			t.Fatalf("%v: %v", env, err)
		}
		return p
	}

	// LOCALAPPDATA alone gives the five paths; HOME and TMPDIR are not read.
	p := resolveWin(map[string]string{"LOCALAPPDATA": local, "HOME": "/Users/user", "TMPDIR": "/tmp/t"}, pass)
	for _, c := range []struct {
		got  Item
		want Item
	}{
		{p.Config, Item{local + `\cuttle\config.toml`, "LOCALAPPDATA; XDG_CONFIG_HOME unset"}},
		{p.Password, Item{local + `\cuttle\admin-password`, "LOCALAPPDATA; XDG_DATA_HOME unset"}},
		{p.Stats, Item{local + `\cuttle\stats.db`, "LOCALAPPDATA; XDG_STATE_HOME unset"}},
		{p.Log, Item{local + `\cuttle\cuttle.log`, "LOCALAPPDATA; XDG_STATE_HOME unset"}},
		{p.Control, Item{local + `\cuttle\control.sock`, "LOCALAPPDATA; XDG_RUNTIME_DIR unset"}},
		{p.RDGateway, Item{local + `\cuttle\rd-gateway`, "LOCALAPPDATA; XDG_DATA_HOME unset"}},
	} {
		if c.got != c.want {
			t.Errorf("got %+v, want %+v", c.got, c.want)
		}
	}
	if err := p.ControlError(); err != nil {
		t.Errorf("ControlError: %v", err)
	}

	// Each XDG variable: absolute values are used, others fall back with
	// their source.
	files := map[string]func(Paths) []Item{
		"XDG_CONFIG_HOME": func(p Paths) []Item { return []Item{p.Config} },
		"XDG_DATA_HOME":   func(p Paths) []Item { return []Item{p.Password, p.RDGateway} },
		"XDG_STATE_HOME":  func(p Paths) []Item { return []Item{p.Stats, p.Log} },
	}
	names := map[string][]string{
		"XDG_CONFIG_HOME": {`cuttle\config.toml`},
		"XDG_DATA_HOME":   {`cuttle\admin-password`, `cuttle\rd-gateway`},
		"XDG_STATE_HOME":  {`cuttle\stats.db`, `cuttle\cuttle.log`},
	}
	for v := range files {
		for _, c := range []struct {
			name, value, base, source string
		}{
			{"empty", "", local, "LOCALAPPDATA; " + v + " empty"},
			{"relative", `xdg\dir`, local, "LOCALAPPDATA; " + v + " not absolute"},
			{"rooted without a drive", `\xdg`, local, "LOCALAPPDATA; " + v + " not absolute"},
			{"drive-relative", `D:xdg`, local, "LOCALAPPDATA; " + v + " not absolute"},
			{"POSIX", "/xdg", local, "LOCALAPPDATA; " + v + " not absolute"},
			{"drive", `D:\xdg`, `D:\xdg`, v},
			{"drive with slashes and a trailing one", `D:/xdg/`, `D:\xdg`, v},
			{"UNC", `\\server\share\xdg`, `\\server\share\xdg`, v},
		} {
			p := resolveWin(map[string]string{"LOCALAPPDATA": local, v: c.value}, pass)
			for i, it := range files[v](p) {
				if want := c.base + `\` + names[v][i]; it.Path != want || it.Source != c.source {
					t.Errorf("%s %s: %+v, want %q from %q", v, c.name, it, want, c.source)
				}
			}
			if v != "XDG_CONFIG_HOME" && p.Config.Path != local+`\cuttle\config.toml` {
				t.Errorf("%s %s changed the config path: %q", v, c.name, p.Config.Path)
			}
		}
	}

	// LOCALAPPDATA is required and absolute.
	for _, c := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"HOME": "/Users/user"}, "LOCALAPPDATA is not set"},
		{map[string]string{"LOCALAPPDATA": ""}, "LOCALAPPDATA is not set"},
		{map[string]string{"LOCALAPPDATA": `AppData\Local`}, `LOCALAPPDATA is not an absolute path: "AppData\\Local"`},
		{map[string]string{"LOCALAPPDATA": `\\server`}, `LOCALAPPDATA is not an absolute path: "\\\\server"`},
		{map[string]string{"LOCALAPPDATA": "/Users/user"}, `LOCALAPPDATA is not an absolute path: "/Users/user"`},
	} {
		if _, err := resolve(envMap(c.env), windowsFlavor, pass); err == nil || err.Error() != c.want {
			t.Errorf("%v: %v, want %q", c.env, err, c.want)
		}
	}
	if _, err := ResolveFor(envMap(map[string]string{"HOME": "/Users/user"}), sysx.Windows); err == nil ||
		err.Error() != "LOCALAPPDATA is not set" {
		t.Errorf("ResolveFor without LOCALAPPDATA: %v", err)
	}

	// The runtime directory: used when it passes the check and its socket
	// path fits 107 bytes; otherwise the socket stays under LOCALAPPDATA.
	suffix := `\cuttle\control.sock`
	atLimit := `R:\` + strings.Repeat("r", MaxSocketPathWindows-len(`R:\`)-len(suffix))
	long := atLimit + "r"
	if n := len(atLimit + suffix); n != 107 {
		t.Fatalf("at-limit socket path has %d bytes", n)
	}
	refuse := func(string) string {
		return "XDG_RUNTIME_DIR not private: a symbolic link or junction, not a directory"
	}
	missing := func(string) string { return "XDG_RUNTIME_DIR missing" }
	fallback := local + suffix
	for _, c := range []struct {
		name, value string
		set         bool
		check       func(string) string
		want        Item
		reason      string // the RuntimeDirError's reason, or "" for no error
	}{
		{"unset", "", false, pass, Item{fallback, "LOCALAPPDATA; XDG_RUNTIME_DIR unset"}, ""},
		{"empty", "", true, pass, Item{fallback, "LOCALAPPDATA; XDG_RUNTIME_DIR unset"}, ""},
		{"relative", `run`, true, pass, Item{fallback, "LOCALAPPDATA; XDG_RUNTIME_DIR not absolute"}, ""},
		{"POSIX", "/run", true, pass, Item{fallback, "LOCALAPPDATA; XDG_RUNTIME_DIR not absolute"}, ""},
		{"good", `R:\run`, true, pass, Item{`R:\run` + suffix, "XDG_RUNTIME_DIR"}, ""},
		{"at the limit", atLimit, true, pass, Item{atLimit + suffix, "XDG_RUNTIME_DIR"}, ""},
		{"too long", long, true, pass, Item{long + suffix, "XDG_RUNTIME_DIR path too long (108 bytes, limit 107); no control socket"}, "path too long (108 bytes, limit 107)"},
		{"missing", `R:\run`, true, missing, Item{`R:\run` + suffix, "XDG_RUNTIME_DIR missing; no control socket"}, "missing"},
		{"not private", `R:\run`, true, refuse, Item{`R:\run` + suffix, "XDG_RUNTIME_DIR not private: a symbolic link or junction, not a directory; no control socket"},
			"not private: a symbolic link or junction, not a directory"},
	} {
		env := map[string]string{"LOCALAPPDATA": local}
		if c.set {
			env["XDG_RUNTIME_DIR"] = c.value
		}
		p := resolveWin(env, c.check)
		if p.Control != c.want {
			t.Errorf("runtime %s: %+v, want %+v", c.name, p.Control, c.want)
		}
		checkRuntimeDirError(t, "runtime "+c.name, p, c.value, c.reason)
	}
	// The real check runs on this system, where the Windows path is
	// missing, so there is no control socket.
	p, err := ResolveFor(envMap(map[string]string{"LOCALAPPDATA": local, "XDG_RUNTIME_DIR": `R:\run`}), sysx.Windows)
	if err != nil || p.Control != (Item{`R:\run` + suffix, "XDG_RUNTIME_DIR missing; no control socket"}) {
		t.Errorf("ResolveFor with a missing runtime directory: %+v %v", p.Control, err)
	}
	checkRuntimeDirError(t, "ResolveFor with a missing runtime directory", p, `R:\run`, "missing")

	// A LOCALAPPDATA whose own socket path is too long: no control socket,
	// and ControlError names the 107-byte limit and XDG_RUNTIME_DIR alone.
	longLocal := `C:\` + strings.Repeat("l", MaxSocketPathWindows+1-len(`C:\`)-len(suffix))
	p = resolveWin(map[string]string{"LOCALAPPDATA": longLocal}, pass)
	wantSource := "LOCALAPPDATA; XDG_RUNTIME_DIR unset; too long (108 bytes, limit 107): no control socket"
	if p.Control.Path != longLocal+suffix || p.Control.Source != wantSource {
		t.Errorf("long LOCALAPPDATA: %+v, want source %q", p.Control, wantSource)
	}
	err = p.ControlError()
	if err == nil || !strings.Contains(err.Error(), "longer than the 107-byte limit") ||
		!strings.Contains(err.Error(), "set XDG_RUNTIME_DIR to a shorter directory") {
		t.Errorf("ControlError: %v", err)
	}
	// With XDG_RUNTIME_DIR too long as well, its refusal comes first and
	// LOCALAPPDATA is not used.
	p = resolveWin(map[string]string{"LOCALAPPDATA": longLocal, "XDG_RUNTIME_DIR": long}, pass)
	if want := (Item{long + suffix, "XDG_RUNTIME_DIR path too long (108 bytes, limit 107); no control socket"}); p.Control != want {
		t.Errorf("long LOCALAPPDATA and XDG_RUNTIME_DIR: %+v, want %+v", p.Control, want)
	}
	checkRuntimeDirError(t, "long LOCALAPPDATA and XDG_RUNTIME_DIR", p, long, "path too long (108 bytes, limit 107)")
}

// TestPathsDarwinFlavor checks that the darwin rules are the ones Resolve
// applies on darwin, and that a drive path is not absolute there.
func TestPathsDarwinFlavor(t *testing.T) {
	if sysx.Host() != sysx.Darwin {
		t.Skip("Resolve applies the Windows rules here")
	}
	env := envMap(map[string]string{"HOME": "/home/user", "TMPDIR": "/tmp/t", "XDG_CONFIG_HOME": `C:\xdg`})
	a, errA := Resolve(env)
	b, errB := ResolveFor(env, sysx.Darwin)
	if errA != nil || errB != nil || a != b {
		t.Errorf("Resolve %+v %v, ResolveFor darwin %+v %v", a, errA, b, errB)
	}
	if a.Config != (Item{"/home/user/.config/cuttle/config.toml", "XDG_CONFIG_HOME not absolute"}) {
		t.Errorf("config %+v", a.Config)
	}
}

// TestRuntimeDirWindows checks the runtime directory check with the
// Windows decision: a Windows refusal falls back with the check's text
// (design 0011 D4, D5); on a host other than Windows no descriptor can be
// read, so every directory is refused (sysx.WindowsOnly).
func TestRuntimeDirWindows(t *testing.T) {
	if sysx.Host() == sysx.Windows {
		t.Skip("reads real descriptors on Windows; sysx.TestPrivateFilesWindows covers PrivateDir")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if why := checkRuntimeDirFor(dir, sysx.Darwin); why != "" {
		t.Fatalf("darwin: %q", why)
	}
	if why := checkRuntimeDirFor(dir, sysx.Windows); why != "XDG_RUNTIME_DIR not private: "+sysx.WindowsOnly {
		t.Errorf("Windows: %q", why)
	}
}
