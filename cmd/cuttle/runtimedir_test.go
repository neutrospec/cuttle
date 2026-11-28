package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/control"
	"github.com/neutrospec/cuttle/internal/paths"
	"github.com/neutrospec/cuttle/internal/sysx"
	"github.com/neutrospec/cuttle/internal/testenv"
)

// countingListener counts the connections it accepts.
type countingListener struct {
	net.Listener
	n atomic.Int64
}

func (l *countingListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err == nil {
		l.n.Add(1)
	}
	return c, err
}

// fakeInstance stands in for another cuttle instance on a control socket:
// a control service in the test process that answers with the test
// process's PID and records its requests in f, while conns counts every
// connection, even one that sends no request.
type fakeInstance struct {
	f     *stopFake
	conns *countingListener
}

// startFakeInstance serves a fakeInstance on the socket at sock, whose
// directory control.Listen creates private.
func startFakeInstance(t *testing.T, sock string) *fakeInstance {
	t.Helper()
	l, err := control.Listen(sock, nil)
	if err != nil {
		t.Fatal(err)
	}
	cl := &countingListener{Listener: l}
	f := &stopFake{pid: os.Getpid(), calls: &callLog{}}
	srv := control.Serve(cl, f, slog.New(slog.DiscardHandler))
	t.Cleanup(func() { srv.Close() })
	return &fakeInstance{f: f, conns: cl}
}

// socketIn is the control socket path under dir.
func socketIn(dir string) string { return filepath.Join(dir, "cuttle", "control.sock") }

// longRuntimeDir makes a 0700 directory under short whose control socket
// path is 104 bytes, one more than the darwin limit.
func longRuntimeDir(t *testing.T, short string) string {
	t.Helper()
	long := filepath.Join(short, strings.Repeat("r", paths.MaxSocketPath+1-len(short)-len("/cuttle/control.sock")-1))
	if err := os.Mkdir(long, 0o700); err != nil {
		t.Fatal(err)
	}
	if n := len(socketIn(long)); n != paths.MaxSocketPath+1 {
		t.Fatalf("long socket path has %d bytes", n)
	}
	return long
}

// runtimeCase is one value of XDG_RUNTIME_DIR for the tests below, made in
// a short private directory with TMPDIR at short/t.
type runtimeCase struct {
	name string
	set  bool
	// dir makes the value inside short.
	dir func(t *testing.T, short string) string
	// source is the control source cuttle paths shows; the path is the
	// default socket under TMPDIR when fallback is set, and otherwise the
	// socket under the value.
	source   string
	fallback bool
	// reason is the RuntimeDirError's reason, or "" when the commands
	// use a socket.
	reason string
}

// runtimeCases are the D1 cases: unset, empty, and relative fall back to
// TMPDIR; a usable directory holds the socket; a set directory that is too
// long, missing, not a directory, or not 0700 leaves no control socket.
var runtimeCases = []runtimeCase{
	{name: "unset", source: "TMPDIR", fallback: true},
	{name: "empty", set: true, dir: func(*testing.T, string) string { return "" }, source: "TMPDIR", fallback: true},
	{name: "relative", set: true, dir: func(*testing.T, string) string { return "run" },
		source: "TMPDIR; XDG_RUNTIME_DIR not absolute", fallback: true},
	{name: "usable", set: true, dir: func(t *testing.T, short string) string {
		d := filepath.Join(short, "run")
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
		return d
	}, source: "XDG_RUNTIME_DIR"},
	{name: "too long", set: true, dir: longRuntimeDir,
		source: "XDG_RUNTIME_DIR path too long (104 bytes, limit 103); no control socket", reason: "path too long (104 bytes, limit 103)"},
	{name: "missing", set: true, dir: func(_ *testing.T, short string) string { return filepath.Join(short, "absent") },
		source: "XDG_RUNTIME_DIR missing; no control socket", reason: "missing"},
	{name: "not a directory", set: true, dir: func(t *testing.T, short string) string {
		f := filepath.Join(short, "file")
		if err := os.WriteFile(f, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		return f
	}, source: "XDG_RUNTIME_DIR not a directory; no control socket", reason: "not a directory"},
	{name: "not 0700", set: true, dir: func(t *testing.T, short string) string {
		d := filepath.Join(short, "loose")
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(d, 0o755); err != nil {
			t.Fatal(err)
		}
		return d
	}, source: "XDG_RUNTIME_DIR not 0700; no control socket", reason: "not 0700"},
}

// apply sets XDG_RUNTIME_DIR in vars for case c, with TMPDIR at short/t,
// and returns the value and the control path that cuttle paths shows.
func (c runtimeCase) apply(t *testing.T, vars map[string]string, short string) (value, path string) {
	t.Helper()
	vars["TMPDIR"] = filepath.Join(short, "t")
	delete(vars, "XDG_RUNTIME_DIR")
	if c.set {
		value = c.dir(t, short)
		vars["XDG_RUNTIME_DIR"] = value
	}
	if c.fallback {
		return value, socketIn(vars["TMPDIR"])
	}
	return value, socketIn(value)
}

// TestUnusableRuntimeDir checks design 0006 D1 through the commands, with
// one fake instance on the default socket under TMPDIR and, for a usable
// XDG_RUNTIME_DIR, one on its socket: unset, empty, or relative, cuttle
// status, reload, and stop reach the default socket's instance and cuttle
// paths shows that socket, byte for byte as before; usable, they reach the
// instance under XDG_RUNTIME_DIR; set but too long, missing, not a
// directory, or not 0700, cuttle paths shows the socket under the variable
// with the reason and no control socket, and the three commands exit 1
// with the refusal before they dial, so that no instance sees a
// connection. The watch of cuttle stop is injected.
func TestUnusableRuntimeDir(t *testing.T) {
	if testing.Short() {
		t.Skip("opens sockets")
	}
	testenv.SkipOnWindows(t, "the cases use TMPDIR and darwin modes; TestPathsWindows checks the Windows rules with the same cases")
	orig := watchProcess
	t.Cleanup(func() { watchProcess = orig })
	watchProcess = func(int) (sysx.ProcessWatch, error) {
		return fakeWatch{waited: new(time.Duration), closed: new(int)}, nil
	}
	for _, c := range runtimeCases {
		t.Run(c.name, func(t *testing.T) {
			lookup, vars := tempEnv(t)
			short := testenv.RuntimeDir(t)
			value, path := c.apply(t, vars, short)
			other := startFakeInstance(t, socketIn(vars["TMPDIR"]))
			var own *fakeInstance
			if c.name == "usable" {
				own = startFakeInstance(t, socketIn(value))
			}

			code, out, errOut := runCLI(lookup, "paths", "--json")
			var p paths.Paths
			if err := json.Unmarshal([]byte(out), &p); code != exitOK || err != nil || errOut != "" || p.Control != (paths.Item{Path: path, Source: c.source}) {
				t.Errorf("paths --json: exit %d, %v, control %+v, want %q from %q", code, err, p.Control, path, c.source)
			}
			line := regexp.MustCompile(`(?m)^control +` + regexp.QuoteMeta(path) + ` +` + regexp.QuoteMeta(c.source) + `$`)
			if code, out, _ := runCLI(lookup, "paths"); code != exitOK || !line.MatchString(out) {
				t.Errorf("paths: exit %d, want the line %s in\n%s", code, line, out)
			}

			for _, args := range [][]string{{"status", "--json"}, {"reload"}, {"stop", "--timeout", "3s"}} {
				code, out, errOut := runCLI(lookup, args...)
				if c.reason != "" {
					want := "cuttle: " + (&paths.RuntimeDirError{Dir: value, Reason: c.reason}).Error() + "\n"
					if code != exitFailure || out != "" || errOut != want {
						t.Errorf("%v: exit %d, %q, %q; want exit 1 with %q", args, code, out, errOut, want)
					}
				} else if code != exitOK || strings.Contains(errOut, "cannot hold the control socket") {
					t.Errorf("%v: exit %d, %q, %q", args, code, out, errOut)
				}
			}
			// status, reload, and stop's status and stop requests each take
			// one connection.
			wantOther, wantOwn := int64(0), int64(0)
			switch {
			case c.fallback:
				wantOther = 4
			case own != nil:
				wantOwn = 4
			}
			if n := other.conns.n.Load(); n != wantOther {
				t.Errorf("the instance on the default socket got %d connections, want %d; requests %v", n, wantOther, other.f.calls.get())
			}
			if own != nil && own.conns.n.Load() != wantOwn {
				t.Errorf("the instance under XDG_RUNTIME_DIR got %d connections, want %d", own.conns.n.Load(), wantOwn)
			}
		})
	}
}

// TestServeUnusableRuntimeDir checks cuttle serve against design 0006 D1,
// in the test process with a short TMPDIR, so that the default socket would
// be usable: with XDG_RUNTIME_DIR unset, empty, or relative it listens on
// the default socket, and with a usable one on its own; set but too long,
// missing, not a directory, or not 0700, it serves without a control
// socket, logs one warning with the refusal and no error, creates nothing
// under TMPDIR or the variable's directory, and its status shows the
// socket as unavailable.
func TestServeUnusableRuntimeDir(t *testing.T) {
	if testing.Short() {
		t.Skip("serves")
	}
	testenv.SkipOnWindows(t, "the cases use TMPDIR and darwin modes; TestPathsWindows checks the Windows rules with the same cases")
	const warn = `level=WARN msg="control socket unavailable; running without it"`
	for _, c := range runtimeCases {
		t.Run(c.name, func(t *testing.T) {
			lookup, vars := tempEnv(t)
			short := testenv.RuntimeDir(t)
			value, path := c.apply(t, vars, short)
			dir := filepath.Join(vars["XDG_CONFIG_HOME"], "cuttle")
			os.MkdirAll(dir, 0o700)
			os.WriteFile(filepath.Join(dir, "config.toml"), []byte(serveConfig([]string{"127.0.0.1:18080"}, "")), 0o600)

			s, addr, stop := serveInProcess(t, lookup)
			if code := getStatus(t, proxyClient(t, addr), "http://blocked.cuttle.test/"); code != http.StatusForbidden {
				t.Errorf("proxy answered %d", code)
			}
			if got := s.Status().Paths.Control; got != (paths.Item{Path: path, Source: c.source}) {
				t.Errorf("status control %+v, want %q from %q", got, path, c.source)
			}
			if c.reason == "" {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				if st, err := control.NewClient(path).Status(ctx); err != nil || st.PID != os.Getpid() {
					t.Errorf("status over %s: %+v %v", path, st, err)
				}
			} else {
				if _, err := os.Lstat(vars["TMPDIR"]); err == nil {
					t.Errorf("serve created %s", vars["TMPDIR"])
				}
				if _, err := os.Lstat(filepath.Join(value, "cuttle")); err == nil {
					t.Errorf("serve created %s", filepath.Join(value, "cuttle"))
				}
			}
			if code := stop(); code != exitOK {
				t.Errorf("exit %d", code)
			}
			data, _ := os.ReadFile(s.paths.Log.Path)
			log := string(data)
			wantWarn := 0
			if c.reason != "" {
				wantWarn = 1
				msg := (&paths.RuntimeDirError{Dir: value, Reason: c.reason}).Error()
				if !strings.Contains(log, warn+" path="+path+` error="`+msg+`"`) {
					t.Errorf("log lacks the warning with %q:\n%s", msg, log)
				}
			}
			if n := strings.Count(log, warn); n != wantWarn || strings.Contains(log, "level=ERROR") {
				t.Errorf("%d control socket warnings, want %d, or an error:\n%s", n, wantWarn, log)
			}
		})
	}
}

// TestStopUnusableRuntimeDir is the regression test of the incident in
// the TASK-0040 rehearsal: with XDG_RUNTIME_DIR set to a directory whose
// socket path is too long, and another instance on the default socket
// under TMPDIR, the built cuttle stop exits 1 with the refusal and never
// connects to that instance, and cuttle status and reload refuse the same
// way. Every path lies inside the sandbox's short directory under /tmp,
// as cuttle paths confirms. With XDG_RUNTIME_DIR naming that instance's
// directory, cuttle status reaches it, so the instance was reachable.
func TestStopUnusableRuntimeDir(t *testing.T) {
	if testing.Short() {
		t.Skip("binary test")
	}
	sb := testenv.NewSandbox(t, testenv.BuildCuttle(t))
	short := sb.RuntimeDir
	tmp := filepath.Join(short, "t")
	other := startFakeInstance(t, socketIn(tmp))
	long := longRuntimeDir(t, short)
	over := map[string]string{"TMPDIR": tmp, "XDG_RUNTIME_DIR": long}

	r := sb.RunEnv(10*time.Second, over, "paths", "--json")
	var p paths.Paths
	if err := json.Unmarshal([]byte(r.Stdout), &p); r.Code != exitOK || err != nil {
		t.Fatalf("paths --json: exit %d, %v, %q", r.Code, err, r.Stderr)
	}
	// Any socket the commands could dial lies inside short; otherwise
	// they do not run.
	if !strings.HasPrefix(p.Control.Path, short+string(filepath.Separator)) {
		t.Fatalf("paths --json control %+v lies outside %s", p.Control, short)
	}
	if want := (paths.Item{Path: socketIn(long), Source: "XDG_RUNTIME_DIR path too long (104 bytes, limit 103); no control socket"}); p.Control != want {
		t.Errorf("paths --json control %+v, want %+v", p.Control, want)
	}

	want := "cuttle: " + (&paths.RuntimeDirError{Dir: long, Reason: "path too long (104 bytes, limit 103)"}).Error() + "\n"
	for _, args := range [][]string{{"stop", "--timeout", "3s"}, {"status"}, {"reload"}} {
		r := sb.RunEnv(15*time.Second, over, args...)
		if r.Code != exitFailure || r.Stdout != "" || r.Stderr != want {
			t.Errorf("%v: exit %d, %q, %q; want exit 1 with %q", args, r.Code, r.Stdout, r.Stderr, want)
		}
	}
	if n := other.conns.n.Load(); n != 0 {
		t.Fatalf("cuttle reached the instance on the default socket: %d connections, requests %v", n, other.f.calls.get())
	}

	r = sb.RunEnv(10*time.Second, map[string]string{"TMPDIR": tmp, "XDG_RUNTIME_DIR": tmp}, "status", "--json")
	var st control.Status
	if err := json.Unmarshal([]byte(r.Stdout), &st); r.Code != exitOK || err != nil || st.PID != os.Getpid() || other.conns.n.Load() != 1 {
		t.Errorf("status of the instance: exit %d, %v, pid %d, %d connections, %q", r.Code, err, st.PID, other.conns.n.Load(), r.Stderr)
	}
}
