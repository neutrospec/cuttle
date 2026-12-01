package main

import (
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/control"
	"github.com/neutrospec/cuttle/internal/testenv"
)

// explainForwardConfig is the edge instance of design 0013's
// configuration examples, with a forward to a port that no remote CONNECT
// may use.
const explainForwardConfig = `name = "cuttle-edge"

[proxy]
listen = ["127.0.0.1:3128"]
default = "direct"

[proxy.remote]
sources = ["192.0.2.30/32"]

[admin]
listen = ""

[[upstream]]
name = "gateway"
address = "10.8.0.6:3128"
disclosure = "via"

[[forward]]
name = "rdg"
listen = "127.0.0.1:443"
target = "rdg.internal.example:443"

[[forward]]
name = "rdg-lan"
listen = "192.0.2.20:443"
target = "rdg.internal.example:443"

[[forward]]
name = "ssh"
listen = "127.0.0.1:2222"
target = "ssh.example.com:22"

[[rule]]
name = "restricted"
domains = ["internal.example"]
action = "upstream:gateway"
`

// writeTempConfig writes the configuration of a tempEnv lookup.
func writeTempConfig(t *testing.T, vars map[string]string, text string) string {
	t.Helper()
	dir := filepath.Join(vars["XDG_CONFIG_HOME"], "cuttle")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestExplainForward checks the explain part of FW7 of design 0013:
// cuttle explain --forward NAME prints the D13 lines for the forward's
// target as a client of its listener's class, local for a loopback
// listener and remote otherwise, and --remote overrides the class; a
// forward has no port policy, so its remote explanation never gets rule
// port, while a CONNECT to the same target does; otherwise a forward is
// explained as a CONNECT to its target. An unknown name exits 1 with a
// message, and TARGET together with --forward, or neither, is a usage
// error.
func TestExplainForward(t *testing.T) {
	lookup, vars := tempEnv(t)
	path := writeTempConfig(t, vars, explainForwardConfig)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--forward", "rdg"}, `target      rdg.internal.example:443 (forward rdg, local client)
rule        restricted (#1)
action      upstream:gateway -> 10.8.0.6:3128 (disclosure via)
interfaces  system routing
`},
		{[]string{"--forward", "rdg-lan"}, `target      rdg.internal.example:443 (forward rdg-lan, remote client)
rule        restricted (#1)
action      upstream:gateway -> 10.8.0.6:3128 (disclosure via)
interfaces  system routing
`},
		{[]string{"--remote", "--forward", "rdg"}, `target      rdg.internal.example:443 (forward rdg, remote client)
rule        restricted (#1)
action      upstream:gateway -> 10.8.0.6:3128 (disclosure via)
interfaces  system routing
`},
		{[]string{"--remote", "--forward", "ssh"}, `target      ssh.example.com:22 (forward ssh, remote client)
rule        remote-default (proxy.remote.default)
action      block (403)
interfaces  system routing
`},
	} {
		code, out, errOut := runCLI(lookup, append([]string{"explain"}, c.args...)...)
		if code != exitOK || out != c.want {
			t.Errorf("explain %v: exit %d\n%s%s\nwant\n%s", c.args, code, out, errOut, c.want)
		}
	}
	// The same target as a CONNECT from a remote client meets the port
	// policy.
	if code, out, _ := runCLI(lookup, "explain", "--remote", "ssh.example.com:22"); code != exitOK ||
		!strings.Contains(out, "rule        port (port 22 is not in proxy.remote.ports)") {
		t.Errorf("remote CONNECT: exit %d\n%s", code, out)
	}
	// Apart from the target line, a local forward is explained as a CONNECT
	// to its target, address verdict included.
	_, fwd, _ := runCLI(lookup, "explain", "--forward", "ssh")
	_, conn, _ := runCLI(lookup, "explain", "ssh.example.com:22")
	fl, cl := strings.SplitN(fwd, "\n", 2), strings.SplitN(conn, "\n", 2)
	if len(fl) != 2 || len(cl) != 2 || fl[1] != cl[1] || !strings.Contains(fl[1], "address     checked after resolution") ||
		fl[0] != "target      ssh.example.com:22 (forward ssh, local client)" {
		t.Errorf("forward ssh:\n%s\nCONNECT:\n%s", fwd, conn)
	}
	// --address works with --forward as with a target.
	if code, out, errOut := runCLI(lookup, "explain", "--forward", "ssh", "--address", "10.20.0.5"); code != exitOK ||
		!strings.Contains(out, "address     dial 10.20.0.5: refused, private address; 502 destination_ip_prohibited") {
		t.Errorf("--address: exit %d\n%s%s", code, out, errOut)
	}

	code, out, errOut := runCLI(lookup, "explain", "--forward", "nope")
	if code != exitFailure || out != "" || errOut != fmt.Sprintf("cuttle: %s has no forward named %q\n", path, "nope") {
		t.Errorf("unknown forward: exit %d %q %q", code, out, errOut)
	}
	for _, args := range [][]string{{"explain", "--forward", "rdg", "example.com:443"}, {"explain"}, {"explain", "--forward", ""}} {
		if code, _, errOut := runCLI(lookup, args...); code != exitUsage || !strings.Contains(errOut, "--forward NAME") {
			t.Errorf("%v: exit %d %q", args, code, errOut)
		}
	}
}

// TestCheckForward checks the cuttle check part of FW1 of design 0013:
// each forward warning appears in cuttle check, which exits 0, and an
// error sample exits 1 with its key path.
func TestCheckForward(t *testing.T) {
	lookup, vars := tempEnv(t)
	data, err := os.ReadFile("../../internal/config/testdata/forward/warn/blocked.toml")
	if err != nil {
		t.Fatal(err)
	}
	path := writeTempConfig(t, vars, string(data))
	code, out, errOut := runCLI(lookup, "check")
	if code != exitOK || !strings.HasSuffix(out, path+": ok, 4 warning(s)\n") {
		t.Fatalf("check: exit %d\n%s%s", code, out, errOut)
	}
	for i := 1; i <= 4; i++ {
		if !strings.Contains(out, fmt.Sprintf("warning: %s:", path)) || !strings.Contains(out, fmt.Sprintf(": forward[%d].target: ", i)) {
			t.Errorf("check lacks the warning of forward[%d]:\n%s", i, out)
		}
	}
	data, err = os.ReadFile("../../internal/config/testdata/forward/invalid/listen-no-sources.toml")
	if err != nil {
		t.Fatal(err)
	}
	writeTempConfig(t, vars, string(data))
	if code, out, _ := runCLI(lookup, "check"); code != exitFailure || !strings.Contains(out, "forward[1].listen: non-loopback listener") {
		t.Errorf("check of an error sample: exit %d\n%s", code, out)
	}
}

// holdingTarget starts a loopback destination that writes hello on each
// connection and keeps it open until the client's side closes.
func holdingTarget(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				io.WriteString(c, "hello")
				io.Copy(io.Discard, c)
			}()
		}
	}()
	return ln.Addr().String()
}

// TestStatusForwards checks the status part of FW7 of design 0013 in a
// running binary: with one open connection through a loopback forward,
// GET /v1/status, read by cuttle status --json, lists the forward with
// its listener, target, state bound, and one active connection, lists the
// connection as a tunnel of kind forward with the forward's name, and
// counts it in forwards_active; the text form shows the forwards line of
// D13 and the tunnel's kind. Once the connection closes, its decision line
// names the forward and its original client address.
func TestStatusForwards(t *testing.T) {
	if testing.Short() {
		t.Skip("binary test")
	}
	sb := testenv.NewSandbox(t, testenv.BuildCuttle(t))
	local, fwd := testenv.Port(sb.FreePort()), testenv.Port(sb.FreePort())
	target := holdingTarget(t)
	writeConfig(t, sb, serveConfig([]string{local}, fmt.Sprintf("\n[[forward]]\nname = \"fw\"\nlisten = %q\ntarget = %q\n", fwd, target)))
	// Start probes the proxy listener; the forward listener is bound by
	// then.
	proc := sb.Start(local, "serve")

	c, err := net.DialTimeout("tcp", fwd, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	got := make([]byte, 5)
	if _, err := io.ReadFull(c, got); err != nil || string(got) != "hello" {
		t.Fatalf("through the forward: %q %v", got, err)
	}
	st := statusJSON(t, sb)
	if len(st.Forwards) != 1 {
		t.Fatalf("forwards %+v", st.Forwards)
	}
	if f := st.Forwards[0]; f.Name != "fw" || f.Listen != fwd || f.Target != target || f.State != "bound" || f.Active != 1 || f.Error != "" {
		t.Errorf("forward %+v", f)
	}
	i := slices.IndexFunc(st.Tunnels, func(x control.Tunnel) bool { return x.Kind == "forward" })
	if i < 0 {
		t.Fatalf("no forward tunnel in %+v", st.Tunnels)
	}
	if x := st.Tunnels[i]; x.Forward != "fw" || x.Target != target || x.Action != "direct" || x.Source != "local" || x.Down != 5 {
		t.Errorf("tunnel %+v", x)
	}
	if st.Counters["forwards_active"] != 1 {
		t.Errorf("forwards_active %d", st.Counters["forwards_active"])
	}
	r := sb.Run(10*time.Second, "status")
	if !strings.Contains(r.Stdout, "forwards    fw "+fwd+" -> "+target+" bound, 1 active\n") ||
		!strings.Contains(r.Stdout, target+"  forward fw  direct") {
		t.Errorf("text status:\n%s", r.Stdout)
	}
	c.Close()
	waitLog(t, sb, "forward=fw target="+target+" rule=loopback action=direct upstream=\"\" interface=\"\" outcome=ok status=200 up=0 down=5")
	if code := proc.Stop(); code != 0 {
		t.Errorf("exit %d", code)
	}
}

// TestServeForwardBindFails checks the binary part of FW6 of design 0013:
// a forward on 192.0.2.1, absent from the host, is retrying in cuttle
// status and logged with the forward's name while the proxy serves; a
// reload that adds a forward lists forward in restart_required; and a
// loopback forward whose port is taken stops cuttle serve with exit status
// 1.
func TestServeForwardBindFails(t *testing.T) {
	if testing.Short() {
		t.Skip("binary test")
	}
	sb := testenv.NewSandbox(t, testenv.BuildCuttle(t))
	local := testenv.Port(sb.FreePort())
	absent := fmt.Sprintf("192.0.2.1:%d", sb.FreePort())
	forward := func(name, listen string) string {
		return fmt.Sprintf("\n[[forward]]\nname = %q\nlisten = %q\ntarget = \"rdg.internal.example:443\"\n", name, listen)
	}
	base := serveConfig([]string{local}, "\n[proxy.remote]\nsources = [\"10.8.0.1/32\"]\n"+forward("lan", absent))
	writeConfig(t, sb, base)
	proc := sb.Start(local, "serve")
	if code := getStatus(t, proxyClient(t, local), "http://blocked.cuttle.test/"); code != 403 {
		t.Errorf("proxy listener answered %d", code)
	}
	st := statusJSON(t, sb)
	if len(st.Forwards) != 1 || st.Forwards[0].Name != "lan" || st.Forwards[0].Listen != absent || st.Forwards[0].State != "retrying" ||
		!strings.Contains(st.Forwards[0].Error, "assign requested address") {
		t.Errorf("forwards %+v", st.Forwards)
	}
	if r := sb.Run(10*time.Second, "status"); !strings.Contains(r.Stdout, "forwards    lan "+absent+" -> rdg.internal.example:443 retrying (") {
		t.Errorf("text status:\n%s", r.Stdout)
	}
	waitLog(t, sb, `msg="listener retrying" address=`+absent)
	waitLog(t, sb, "forward=lan")

	writeConfig(t, sb, base+forward("more", testenv.Port(sb.FreePort())))
	if r := sb.Run(10*time.Second, "reload"); r.Code != 0 || !strings.Contains(r.Stdout, "restart required: forward\n") {
		t.Errorf("reload: exit %d\n%s%s", r.Code, r.Stdout, r.Stderr)
	}
	if st := statusJSON(t, sb); !slices.Contains(st.Config.RestartRequired, "forward") || len(st.Forwards) != 1 {
		t.Errorf("after reload: restart_required %v, forwards %+v", st.Config.RestartRequired, st.Forwards)
	}
	if code := proc.Stop(); code != 0 {
		t.Errorf("exit %d", code)
	}

	// A loopback forward that cannot bind stops startup.
	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	busy := held.Addr().String()
	sb.MarkChosen(uint16(held.Addr().(*net.TCPAddr).Port))
	writeConfig(t, sb, serveConfig([]string{testenv.Port(sb.FreePort())}, forward("busy", busy)))
	if r := sb.Run(10*time.Second, "serve"); r.Code != 1 || !strings.Contains(r.Stderr, "bind forward busy "+busy) {
		t.Errorf("busy loopback forward: exit %d %q", r.Code, r.Stderr)
	}
}
