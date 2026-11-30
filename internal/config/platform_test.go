package config

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/neutrospec/cuttle/internal/sysx"
)

// unavailableSample sets every key that selects interfaces, in the forms
// the refusal must cover: definitions with valid and invalid MACs and
// devices, the three lists, bind_private true, false, and of the wrong
// type, and the two interface timings, which stay valid.
const unavailableSample = `name = "cuttle-test"

[proxy]
default = "direct"
interfaces = ["eth-a"]
interface_attempt_timeout = "2s"
interface_demotion = "1m"

[[interface]]
name = "eth-a"
mac = "00:00:5e:00:53:0a"

[[interface]]
name = "lo"
mac = "zz:zz"
device = "lo0"

[[upstream]]
name = "gateway"
address = "192.0.2.6:3128"
disclosure = "via"
interfaces = ["eth-a", "eth-b"]

[[rule]]
name = "a"
domains = ["a.example"]
action = "direct"
interfaces = ["eth-a"]
bind_private = true

[[rule]]
name = "b"
domains = ["b.example"]
action = "upstream:gateway"
bind_private = false

[[rule]]
name = "c"
domains = ["c.example"]
action = "direct"
bind_private = "yes"
`

// lineOf returns the 1-based line of the n-th line of src that starts
// with prefix.
func lineOf(t *testing.T, src, prefix string, n int) int {
	t.Helper()
	for i, l := range strings.Split(src, "\n") {
		if strings.HasPrefix(l, prefix) {
			if n--; n == 0 {
				return i + 1
			}
		}
	}
	t.Fatalf("no line %d starting with %q", n, prefix)
	return 0
}

// interfacePaths returns the key paths that select interfaces in a decoded
// file, as the validator names them: interface[N] for each [[interface]]
// element (interface for an empty array or another type),
// proxy.interfaces, upstream[N].interfaces, rule[N].interfaces, and
// bind_private and failover_private of rules and upstreams (design 0012
// D14).
func interfacePaths(raw map[string]any) []string {
	var out []string
	elems := func(x any) []any {
		switch a := x.(type) {
		case []map[string]any:
			out := make([]any, len(a))
			for i, m := range a {
				out[i] = m
			}
			return out
		case []any:
			return a
		}
		return nil
	}
	if x, ok := raw["interface"]; ok {
		if e := elems(x); len(e) > 0 {
			for i := range e {
				out = append(out, elem("interface", i))
			}
		} else {
			out = append(out, "interface")
		}
	}
	if pm, ok := raw["proxy"].(map[string]any); ok {
		if _, ok := pm["interfaces"]; ok {
			out = append(out, "proxy.interfaces")
		}
	}
	for _, kind := range []string{"upstream", "rule"} {
		for i, e := range elems(raw[kind]) {
			m, ok := e.(map[string]any)
			if !ok {
				continue
			}
			keys := []string{"interfaces", "bind_private", "failover_private"}
			for _, k := range keys {
				if _, ok := m[k]; ok {
					out = append(out, sub(elem(kind, i), k))
				}
			}
		}
	}
	return out
}

// under reports whether key is path or one of its keys or elements.
func under(key, path string) bool {
	return key == path || strings.HasPrefix(key, path+".") || strings.HasPrefix(key, path+"[")
}

// TestConfigInterfacesUnavailable checks the refusal of design 0011 D9
// (H12): with the Windows platform, every [[interface]] table,
// proxy.interfaces, a rule's and an upstream's interfaces, and
// bind_private, whatever its value, fails with the one D9 message at its
// key path and line, and no other message is about those keys, so none
// is about a MAC or a device; interface_attempt_timeout and
// interface_demotion pass and take effect; the starter file passes; and
// every sample of the validator tests gives, without those keys, the same
// report on both platforms, and with them the D9 errors in place of the
// darwin errors at those keys.
func TestConfigInterfacesUnavailable(t *testing.T) {
	cfg, r := ParseFor([]byte(unavailableSample), "u.toml", sysx.Windows)
	if cfg != nil {
		t.Error("the sample is accepted on Windows")
	}
	src := unavailableSample
	want := []Issue{
		{File: "u.toml", Line: lineOf(t, src, "interfaces", 1), Key: "proxy.interfaces"},
		{File: "u.toml", Line: lineOf(t, src, "[[interface]]", 1), Key: "interface[1]"},
		{File: "u.toml", Line: lineOf(t, src, "[[interface]]", 2), Key: "interface[2]"},
		{File: "u.toml", Line: lineOf(t, src, "interfaces", 2), Key: "upstream[1].interfaces"},
		{File: "u.toml", Line: lineOf(t, src, "interfaces", 3), Key: "rule[1].interfaces"},
		{File: "u.toml", Line: lineOf(t, src, "bind_private", 1), Key: "rule[1].bind_private"},
		{File: "u.toml", Line: lineOf(t, src, "bind_private", 2), Key: "rule[2].bind_private"},
		{File: "u.toml", Line: lineOf(t, src, "bind_private", 3), Key: "rule[3].bind_private"},
	}
	for i := range want {
		want[i].Msg = InterfacesUnavailable
	}
	sortIssues := func(l []Issue) {
		slices.SortFunc(l, func(a, b Issue) int { return a.Line - b.Line })
	}
	got := slices.Clone(r.Errors)
	sortIssues(got)
	sortIssues(want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Windows errors:\n got %v\nwant %v", got, want)
	}
	if len(r.Warnings) != 0 {
		t.Errorf("Windows warnings: %v", r.Warnings)
	}
	if want := "u.toml:5: proxy.interfaces: is not available on Windows: interface selection works only on macOS"; !strings.Contains(r.Err().Error(), want) {
		t.Errorf("error text %q lacks %q", r.Err(), want)
	}
	// The same file on darwin has the MAC, device, and type errors that
	// the refusal replaces.
	if _, dr := ParseFor([]byte(unavailableSample), "u.toml", sysx.Darwin); !slices.ContainsFunc(dr.Errors, func(is Issue) bool {
		return is.Key == "interface[2].mac"
	}) || slices.ContainsFunc(dr.Errors, func(is Issue) bool { return is.Msg == InterfacesUnavailable }) {
		t.Errorf("darwin errors: %v", dr.Errors)
	}

	// An empty array or another type under interface gets the error at
	// interface, whatever darwin says of it.
	for _, v := range []string{"[]", "5", `"eth-a"`} {
		_, r := ParseFor([]byte("name = \"cuttle-test\"\ninterface = "+v+"\n[proxy]\ndefault = \"direct\"\n"), "e.toml", sysx.Windows)
		if want := []Issue{{File: "e.toml", Line: 2, Key: "interface", Msg: InterfacesUnavailable}}; !reflect.DeepEqual(r.Errors, want) {
			t.Errorf("interface = %s on Windows: %v", v, r.Errors)
		}
	}

	// The interface timings stay valid and take effect, on both platforms
	// alike.
	timings := "name = \"cuttle-test\"\n[proxy]\ndefault = \"direct\"\ninterface_attempt_timeout = \"2s\"\ninterface_demotion = \"1m\"\n"
	wc, wr := ParseFor([]byte(timings), "t.toml", sysx.Windows)
	dc, dr := ParseFor([]byte(timings), "t.toml", sysx.Darwin)
	if wc == nil || len(wr.Errors)+len(wr.Warnings) != 0 || wc.Proxy.InterfaceAttemptTimeout != 2*time.Second || wc.Proxy.InterfaceDemotion != time.Minute {
		t.Errorf("timings on Windows: %v %v", wr.Errors, wr.Warnings)
	}
	if dc == nil || !reflect.DeepEqual(wr, dr) {
		t.Errorf("timings: Windows %+v, darwin %+v", wr, dr)
	}

	// The starter file passes on Windows, says this PC, and marks its
	// interface comments as macOS only.
	starter, err := StarterFor(sysx.Windows)
	if err != nil {
		t.Fatal(err)
	}
	if c, sr := ParseFor(starter, "starter", sysx.Windows); c == nil || len(sr.Errors)+len(sr.Warnings) != 0 {
		t.Errorf("starter on Windows: %v %v", sr.Errors, sr.Warnings)
	}
	s := string(starter)
	if strings.Contains(s, "this Mac") || strings.Count(s, "this PC") != 2 || strings.Count(s, "(macOS only)") != 3 {
		t.Errorf("Windows starter wording:\n%s", s)
	}
	if d := StarterTemplateFor(sysx.Darwin); strings.Contains(d, "this PC") || strings.Count(d, "this Mac") != 2 ||
		strings.Replace(StarterTemplateFor(sysx.Windows), "this PC", "this Mac", -1) != d {
		t.Errorf("darwin starter wording:\n%s", d)
	}

	// Every sample of the validator tests.
	var files []string
	filepath.WalkDir("testdata", func(path string, e os.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(path, ".toml") {
			files = append(files, path)
		}
		return err
	})
	if len(files) < 100 {
		t.Fatalf("only %d samples", len(files))
	}
	withKeys := 0
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		_, wr := ParseFor(data, path, sysx.Windows)
		_, dr := ParseFor(data, path, sysx.Darwin)
		var raw map[string]any
		toml.Decode(string(data), &raw)
		paths := interfacePaths(raw)
		if len(paths) == 0 {
			if !reflect.DeepEqual(wr, dr) {
				t.Errorf("%s: Windows %+v, darwin %+v", path, wr, dr)
			}
			continue
		}
		withKeys++
		lines := strings.Split(string(data), "\n")
		var d9 []string
		for _, is := range wr.Errors {
			if is.Msg != InterfacesUnavailable {
				continue
			}
			d9 = append(d9, is.Key)
			// The line holds the key or the table header.
			key := is.Key[strings.LastIndexByte(is.Key, '.')+1:]
			if strings.HasPrefix(is.Key, "interface") {
				key = "interface"
			}
			if is.Line < 1 || is.Line > len(lines) || !strings.Contains(lines[is.Line-1], key) {
				t.Errorf("%s: %s at line %d", path, is.Key, is.Line)
			}
		}
		slices.Sort(d9)
		slices.Sort(paths)
		if !slices.Equal(d9, paths) {
			t.Errorf("%s: D9 errors at %q, want %q", path, d9, paths)
		}
		// Every other Windows error is a darwin error outside those keys,
		// and the reverse.
		var others, outside []string
		for _, is := range wr.Errors {
			if is.Msg != InterfacesUnavailable {
				others = append(others, is.String())
			}
		}
		for _, is := range dr.Errors {
			if !slices.ContainsFunc(paths, func(p string) bool { return under(is.Key, p) }) {
				outside = append(outside, is.String())
			}
		}
		if !slices.Equal(others, outside) {
			t.Errorf("%s: other Windows errors\n %q\ndarwin errors outside the interface keys\n %q", path, others, outside)
		}
		for _, is := range wr.Warnings {
			if !slices.Contains(dr.Warnings, is) {
				t.Errorf("%s: Windows warning not on darwin: %s", path, is)
			}
			if slices.ContainsFunc(paths, func(p string) bool { return under(is.Key, p) }) {
				t.Errorf("%s: warning at a refused key: %s", path, is)
			}
		}
	}
	if withKeys < 35 {
		t.Errorf("only %d samples set interface keys", withKeys)
	}
	t.Logf("%d samples, %d with interface keys", len(files), withKeys)
}

// TestConfigInterfacesUnavailableHost checks that Parse, Load, and DocOf
// use the platform cuttle runs on, and that ParseFor, LoadFor, DocOfFor,
// and StarterTemplateFor read the zero Platform as that platform, as
// admin.Options does (OI-0006 AN-R2).
func TestConfigInterfacesUnavailableHost(t *testing.T) {
	path := filepath.Join(t.TempDir(), "u.toml")
	if err := os.WriteFile(path, []byte(unavailableSample), 0o600); err != nil {
		t.Fatal(err)
	}
	_, want := ParseFor([]byte(unavailableSample), path, sysx.Host())
	_, r := Parse([]byte(unavailableSample), path)
	_, lr, _ := Load(path)
	_, _, dr := DocOf([]byte(unavailableSample), path)
	_, zr := ParseFor([]byte(unavailableSample), path, sysx.Platform{})
	_, zlr, _ := LoadFor(path, sysx.Platform{})
	_, _, zdr := DocOfFor([]byte(unavailableSample), path, sysx.Platform{})
	if got, want := StarterTemplateFor(sysx.Platform{}), StarterTemplateFor(sysx.Host()); got != want {
		t.Errorf("StarterTemplateFor of the zero Platform:\n%s\nwant\n%s", got, want)
	}
	for i, got := range []*Report{r, lr, dr, zr, zlr, zdr} {
		if !reflect.DeepEqual(got, want) {
			t.Errorf("entry point %s: %+v, want %+v", strconv.Itoa(i), got, want)
		}
	}
	_, _, wr := DocOfFor([]byte(unavailableSample), path, sysx.Windows)
	_, lwr, _ := LoadFor(path, sysx.Windows)
	if !reflect.DeepEqual(wr, lwr) || !slices.ContainsFunc(wr.Errors, func(is Issue) bool { return is.Msg == InterfacesUnavailable }) {
		t.Errorf("DocOfFor %+v, LoadFor %+v", wr, lwr)
	}
}
