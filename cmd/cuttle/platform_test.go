package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/config"
	"github.com/neutrospec/cuttle/internal/control"
	"github.com/neutrospec/cuttle/internal/iface"
	"github.com/neutrospec/cuttle/internal/sysx"
	"github.com/neutrospec/cuttle/internal/testenv"
)

// runCLIFor is runCLI with platform p's decisions.
func runCLIFor(p sysx.Platform, lookup env, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := runFor(p, args, lookup, &out, &errb)
	return code, out.String(), errb.String()
}

// runCLIWithin is runCLIFor that fails the test instead of waiting more
// than 10 s, so that a --watch that never returns ends the test with its
// own message.
func runCLIWithin(t *testing.T, p sysx.Platform, lookup env, args ...string) (int, string, string) {
	t.Helper()
	type result struct {
		code     int
		out, err string
	}
	ch := make(chan result, 1)
	go func() {
		code, out, errOut := runCLIFor(p, lookup, args...)
		ch <- result{code, out, errOut}
	}()
	select {
	case r := <-ch:
		return r.code, r.out, r.err
	case <-time.After(10 * time.Second):
		t.Errorf("%v did not return within 10 s", args)
		return -1, "", ""
	}
}

// countingSource is an interface table that counts its reads and watches.
type countingSource struct {
	mu            sync.Mutex
	reads, watchs int
}

func (c *countingSource) Read() ([]iface.Link, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reads++
	return nil, nil
}

func (c *countingSource) Watch(ctx context.Context) <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.watchs++
	ch := make(chan struct{})
	go func() { <-ctx.Done(); close(ch) }()
	return ch
}

// windowsConfig names an [[interface]] and a list, which Windows refuses.
const windowsConfig = `name = "cuttle-test"

[proxy]
default = "direct"
interfaces = ["eth-a"]

[[interface]]
name = "eth-a"
mac = "00:00:5e:00:53:0a"
`

// TestInterfacesUnavailable checks the Windows forms of cuttle interfaces
// and cuttle explain (design 0011 D9, H13): with no flag, --json, --all,
// and --watch, cuttle interfaces prints the D9 message to stderr and
// nothing to stdout, reads no interface table, and exits 1, while usage
// errors still exit 2; cuttle explain prints system routing for a file
// without interface keys and refuses one with them, naming the key.
func TestInterfacesUnavailable(t *testing.T) {
	src := &countingSource{}
	saved := interfaceSource
	interfaceSource = src
	t.Cleanup(func() { interfaceSource = saved })
	none := func(string) (string, bool) { return "", false }
	want := "cuttle: interface selection is not available on Windows; cuttle interfaces works only on macOS\n"
	for _, args := range [][]string{{"interfaces"}, {"interfaces", "--json"}, {"interfaces", "--all"}, {"interfaces", "--watch"},
		{"interfaces", "--all", "--config", "/nonexistent/config.toml"}} {
		code, out, errOut := runCLIWithin(t, sysx.Windows, none, args...)
		if code != exitFailure || out != "" || errOut != want {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", args, code, out, errOut)
		}
	}
	for _, args := range [][]string{{"interfaces", "--bogus"}, {"interfaces", "extra"}, {"interfaces", "--json", "--watch"}} {
		if code, out, errOut := runCLIWithin(t, sysx.Windows, none, args...); code != exitUsage || out != "" || strings.Contains(errOut, "not available") {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", args, code, out, errOut)
		}
	}
	src.mu.Lock()
	reads, watchs := src.reads, src.watchs
	src.mu.Unlock()
	if reads != 0 || watchs != 0 {
		t.Errorf("the Windows form read the table %d times and watched it %d times", reads, watchs)
	}
	// The same source on darwin is read.
	if code, out, _ := runCLIFor(sysx.Darwin, none, "interfaces", "--json"); code != exitOK || strings.TrimSpace(out) != "[]" || src.reads != 1 {
		t.Errorf("darwin: exit %d, stdout %q, reads %d", code, out, src.reads)
	}

	dir := t.TempDir()
	plain := filepath.Join(dir, "plain.toml")
	os.WriteFile(plain, []byte("name = \"cuttle-test\"\n[proxy]\ndefault = \"direct\"\n"), 0o600)
	code, out, errOut := runCLIFor(sysx.Windows, none, "explain", "--config", plain, "www.example.com:443")
	if code != exitOK || !strings.Contains(out, "\ninterfaces  system routing\n") {
		t.Errorf("explain on Windows: exit %d\n%s%s", code, out, errOut)
	}
	listed := filepath.Join(dir, "listed.toml")
	os.WriteFile(listed, []byte(windowsConfig), 0o600)
	code, out, errOut = runCLIFor(sysx.Windows, none, "explain", "--config", listed, "www.example.com:443")
	if code != exitFailure || out != "" || !strings.Contains(errOut, ":5: proxy.interfaces: "+config.InterfacesUnavailable) ||
		!strings.Contains(errOut, ":7: interface[1]: "+config.InterfacesUnavailable) {
		t.Errorf("explain on Windows with interface keys: exit %d\n%s%s", code, out, errOut)
	}
	if code, out, errOut := runCLIFor(sysx.Darwin, none, "explain", "--config", listed, "www.example.com:443"); code != exitOK ||
		!strings.Contains(out, "\ninterfaces  eth-a (proxy.interfaces)") {
		t.Errorf("explain on darwin: exit %d\n%s%s", code, out, errOut)
	}
}

// TestStatusTextWindows checks the status text of an instance without an
// open-file limit and without interfaces, as on Windows (design 0011 D2,
// D9, H13): open files reads n/a and no interface section shows; a limit
// prints as a number.
func TestStatusTextWindows(t *testing.T) {
	st := &control.Status{Name: "cuttle-test", Interfaces: []control.Interface{}, Counters: map[string]int64{}}
	var b bytes.Buffer
	printStatus(&b, st, time.Now())
	if !strings.Contains(b.String(), "\nopen files  n/a\n") || strings.Contains(b.String(), "\ninterfaces\n") {
		t.Errorf("status text without a limit:\n%s", b.String())
	}
	st.RlimitNofile = 256
	b.Reset()
	printStatus(&b, st, time.Now())
	if !strings.Contains(b.String(), "\nopen files  256\n") {
		t.Errorf("status text with a limit:\n%s", b.String())
	}
}

// TestInterfaceSourceFor checks the source that serve gives the proxy
// (design 0011 D9): none on Windows, the system's on darwin, and an
// injected one on either.
func TestInterfaceSourceFor(t *testing.T) {
	if src := interfaceSourceFor(sysx.Windows, nil, nil); src != nil {
		t.Errorf("Windows: %#v", src)
	}
	if _, ok := interfaceSourceFor(sysx.Darwin, nil, nil).(iface.System); !ok {
		t.Error("darwin: not the system source")
	}
	injected := &countingSource{}
	for _, p := range []sysx.Platform{sysx.Darwin, sysx.Windows} {
		if src := interfaceSourceFor(p, injected, nil); src != injected {
			t.Errorf("%s: injected source replaced by %#v", p.GOOS, src)
		}
	}
}

// TestServeWindowsPlatform runs cuttle init, check, serve, and reload with
// the Windows platform (design 0011 D9, H12): the starter file says this
// PC and passes cuttle check; a file with interface keys fails check and
// serve with the D9 errors; a running instance refuses a reload to such a
// file and keeps its configuration; its status has no interfaces; and its
// admin UI uses the Windows wording.
func TestServeWindowsPlatform(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test; skipped with -short")
	}
	lookup, vars := tempEnv(t)
	path := filepath.Join(vars["XDG_CONFIG_HOME"], "cuttle", "config.toml")
	if code, out, errOut := runCLIFor(sysx.Windows, lookup, "init"); code != exitOK || strings.TrimSpace(out) != path {
		t.Fatalf("init: exit %d %q %q", code, out, errOut)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "this PC's own address") || strings.Contains(string(data), "this Mac") {
		t.Errorf("starter file:\n%s", data)
	}
	if code, out, errOut := runCLIFor(sysx.Windows, lookup, "check"); code != exitOK || out != path+": ok, 0 warning(s)\n" {
		t.Errorf("check of the starter file: exit %d %q %q", code, out, errOut)
	}
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(windowsConfig)
	code, out, _ := runCLIFor(sysx.Windows, lookup, "check")
	if code != exitFailure || !strings.Contains(out, "error: "+path+":5: proxy.interfaces: "+config.InterfacesUnavailable+"\n") ||
		!strings.Contains(out, ": 2 error(s), 0 warning(s)\n") {
		t.Errorf("check with interface keys: exit %d\n%s", code, out)
	}
	if code, out, _ := runCLIFor(sysx.Darwin, lookup, "check"); code != exitOK {
		t.Errorf("darwin check: exit %d\n%s", code, out)
	}
	if _, err := prepareServeFor(sysx.Windows, lookup, "", io.Discard); err == nil || !strings.Contains(err.Error(), "interface[1]: "+config.InterfacesUnavailable) {
		t.Errorf("serve with interface keys: %v", err)
	}

	write("name = \"cuttle-test\"\n[proxy]\ndefault = \"block\"\n[admin]\nlisten = \"127.0.0.1:3129\"\n")
	s, err := prepareServeFor(sysx.Windows, lookup, "", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	s.network, s.selfAddrs = testenv.NewNet(), testenv.SelfAddrs
	var mu sync.Mutex
	bound := map[string]string{}
	listen := func(network, address string) (net.Listener, error) {
		ln, err := net.Listen(network, "127.0.0.1:0")
		if err == nil {
			mu.Lock()
			bound[address] = ln.Addr().String()
			mu.Unlock()
		}
		return ln, err
	}
	signals := make(chan os.Signal, 1)
	done := make(chan int, 1)
	var stderr lockedBuffer
	go func() { done <- s.run(&stderr, listen, signals) }()
	defer func() {
		signals <- os.Interrupt
		<-done
	}()
	waitControl(t, lookup)
	before := s.Status().Config.SHA256

	write(windowsConfig)
	res, ok := s.Reload()
	if ok || len(res.Errors) != 2 || !strings.Contains(res.Errors[1], "proxy.interfaces: "+config.InterfacesUnavailable) {
		t.Errorf("reload to interface keys: ok %v, errors %q", ok, res.Errors)
	}
	if st := s.Status(); st.Config.SHA256 != before || len(st.Interfaces) != 0 || !strings.Contains(st.Config.LastReloadError, config.InterfacesUnavailable) {
		t.Errorf("after the refused reload: %+v", st.Config)
	}

	mu.Lock()
	addr := bound["127.0.0.1:3129"]
	mu.Unlock()
	resp, err := http.Get("http://" + addr + "/login")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "The admin UI of this PC's cuttle instance.") {
		t.Errorf("admin login page: %d\n%s", resp.StatusCode, body)
	}
}

// TestUsagePlatform checks the usage texts of design 0011 D9 (OI-0006
// AN-R1): on darwin the command list is usage itself, and cuttle
// interfaces names lo0 and utun; on Windows the command list marks
// interfaces macOS only and status lists no interfaces, every other line
// staying the same, and the usage of cuttle interfaces says macOS only and
// names no BSD interface.
func TestUsagePlatform(t *testing.T) {
	none := func(string) (string, bool) { return "", false }
	for i := 0; i < len(usageNoInterfaces); i += 2 {
		if n := strings.Count(usage, usageNoInterfaces[i]); n != 1 {
			t.Errorf("usage has %d copies of\n%s", n, usageNoInterfaces[i])
		}
	}
	if code, out, _ := runCLIFor(sysx.Darwin, none, "help"); code != exitOK || out != usage {
		t.Errorf("darwin help: exit %d\n%s", code, out)
	}
	code, out, _ := runCLIFor(sysx.Windows, none, "help")
	want := "  interfaces [--json] [--all] [--watch] [--config PATH]\n" +
		"                                            macOS only: list the system interfaces\n" +
		"                                            and how they match the [[interface]]\n" +
		"                                            definitions\n"
	status := "  status [--json]                           show the running service's listeners,\n" +
		"                                            upstreams, counters, and tunnels\n"
	if code != exitOK || !strings.Contains(out, want) || !strings.Contains(out, status) || strings.Contains(out, "upstreams, interfaces") {
		t.Errorf("Windows help: exit %d\n%s", code, out)
	}
	// Only those two entries differ.
	if got := strings.Replace(strings.Replace(out, want, "", 1), status, "", 1); got != strings.NewReplacer(usageNoInterfaces[0], "", usageNoInterfaces[2], "").Replace(usage) {
		t.Errorf("Windows help differs elsewhere:\n%s", out)
	}
	for _, args := range [][]string{{}, {"nosuch"}, {"version", "extra"}} {
		_, _, errOut := runCLIFor(sysx.Windows, none, args...)
		if !strings.Contains(errOut, want) {
			t.Errorf("Windows %v: stderr\n%s", args, errOut)
		}
	}

	for _, c := range []struct {
		p          sysx.Platform
		head, all  string
		otherHead  string
		otherWords string
	}{
		{sysx.Darwin, "Usage of cuttle interfaces:\n", "list every interface, lo0 and utun included", "macOS only", "loopback and tunnels"},
		{sysx.Windows, "Usage of cuttle interfaces (macOS only):\n", "list every interface, loopback and tunnels included", "Usage of cuttle interfaces:\n", "lo0"},
	} {
		for _, args := range [][]string{{"interfaces", "-h"}, {"interfaces", "--bogus"}} {
			code, out, errOut := runCLIWithin(t, c.p, none, args...)
			if code != exitUsage || out != "" || !strings.Contains(errOut, c.head) || !strings.Contains(errOut, c.all) ||
				strings.Contains(errOut, c.otherHead) || strings.Contains(errOut, c.otherWords) {
				t.Errorf("%s %v: exit %d, stdout %q, stderr\n%s", c.p.GOOS, args, code, out, errOut)
			}
		}
	}
}
