package scripts

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// fakeGo is the test seam of scripts/go-toolchain: a go command that
// claims to be $FAKE_GO_VERSION and passes every other command to the real
// go of $FAKE_GO_ROOT, so that the tests never reach the network. It logs
// each call as "<GOTOOLCHAIN> <arguments>" to $FAKE_GO_LOG. The fetch,
// GOTOOLCHAIN=goX.Y.Z go env GOROOT, fails as the go command does unless
// goX.Y.Z is the real go's version; then it links the real GOROOT where
// the go command unpacks a toolchain in the module cache and prints that
// directory, or with FAKE_GO_FROM_PATH=1 prints the real GOROOT, as the go
// command does for a goX.Y.Z command on PATH.
const fakeGo = `#!/bin/sh
set -eu
real=$FAKE_GO_ROOT/bin/go
printf '%s %s\n' "${GOTOOLCHAIN-}" "$*" >>"$FAKE_GO_LOG"
case ${GOTOOLCHAIN-} in
go[0-9]*)
	want=$GOTOOLCHAIN
	export GOTOOLCHAIN=local
	[ "$*" = "env GOROOT" ] || { echo "fake go: unexpected go $*" >&2; exit 3; }
	have=$("$real" env GOVERSION)
	goos=$("$real" env GOHOSTOS)
	goarch=$("$real" env GOHOSTARCH)
	if [ "$want" != "$have" ]; then
		echo "go: download $want for $goos/$goarch: toolchain not available" >&2
		exit 1
	fi
	if [ "${FAKE_GO_FROM_PATH-}" = 1 ]; then
		exec "$real" env GOROOT
	fi
	dir=$("$real" env GOMODCACHE)/golang.org/toolchain@v0.0.1-$want.$goos-$goarch
	mkdir -p "${dir%/*}"
	[ -e "$dir" ] || ln -s "$FAKE_GO_ROOT" "$dir"
	printf '%s\n' "$dir"
	;;
*)
	if [ "$*" = "env GOVERSION" ]; then
		printf '%s\n' "$FAKE_GO_VERSION"
		exit 0
	fi
	exec "$real" "$@"
	;;
esac
`

// fakeGoEnv is a fake go that claims to be version, in a directory of
// root, with its own module cache and call log.
type fakeGoEnv struct {
	dir, modcache, log string
	env                []string // PATH with the fake first, and its settings
}

func newFakeGo(t *testing.T, root, version string) *fakeGoEnv {
	t.Helper()
	f := &fakeGoEnv{dir: filepath.Join(root, "fakego"), modcache: filepath.Join(root, "fakego-modcache"),
		log: filepath.Join(root, "fakego.log")}
	writeFile(t, filepath.Join(f.dir, "go"), []byte(fakeGo))
	writeFile(t, f.log, nil)
	f.env = []string{
		"PATH=" + f.dir + ":/usr/bin:/bin",
		"GOMODCACHE=" + f.modcache,
		"FAKE_GO_ROOT=" + runtime.GOROOT(),
		"FAKE_GO_VERSION=" + version,
		"FAKE_GO_LOG=" + f.log,
	}
	return f
}

// fetches returns the toolchains that the fake go was asked to fetch.
func (f *fakeGoEnv) fetches(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(f.log)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if v, args, _ := strings.Cut(l, " "); strings.HasPrefix(v, "go") {
			out = append(out, v+" "+args)
		}
	}
	return out
}

// fetchedBin is where the fake go puts version's toolchain.
func (f *fakeGoEnv) fetchedBin(version string) string {
	return filepath.Join(f.modcache, "golang.org", "toolchain@v0.0.1-"+version+"."+runtime.GOOS+"-"+runtime.GOARCH, "bin")
}

// releaseGo is runtime.Version() when it has the form of a pin, goX.Y.Z.
func releaseGo(t *testing.T) string {
	t.Helper()
	v := runtime.Version()
	if !regexp.MustCompile(`^go[0-9]+\.[0-9]+\.[0-9]+$`).MatchString(v) {
		t.Skipf("the Go version %s is not a release goX.Y.Z", v)
	}
	return v
}

// TestGoToolchain checks scripts/go-toolchain (design 0011 D13,
// Toolchain) with the fake go above: it uses the go on PATH when that is
// the version asked for, has the go command fetch the version otherwise
// and prints the fetched toolchain's bin directory, and refuses to fetch
// when GOSUMDB, GOPRIVATE, GONOSUMDB, or GOINSECURE, from the environment
// or the go env file, would skip the checksum database or HTTPS for
// golang.org/toolchain, or when the go command took a goX.Y.Z command from
// PATH.
func TestGoToolchain(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("not on Windows: the script is a POSIX sh script")
	}
	real := releaseGo(t)
	script, err := filepath.Abs("go-toolchain")
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		code           int
		stdout, stderr string
		fetches        []string
	}
	runIt := func(t *testing.T, version string, extra []string, args ...string) result {
		t.Helper()
		root := t.TempDir()
		f := newFakeGo(t, root, version)
		// Telemetry off: otherwise each go command starts a telemetry
		// child that writes into HOME's configuration directory after
		// the script exits, which races the removal of a quick case's
		// directory.
		home := filepath.Join(root, "home")
		for _, cfg := range []string{filepath.Join(home, "Library", "Application Support"), filepath.Join(home, ".config")} {
			writeFile(t, filepath.Join(cfg, "go", "telemetry", "mode"), []byte("off\n"))
		}
		cmd := exec.Command("sh", append([]string{script}, args...)...)
		cmd.Dir = root
		// No go env file unless a case names one, and no network.
		cmd.Env = append(append([]string{"HOME=" + home, "GOENV=off", "GOPROXY=off",
			"GOCACHE=" + filepath.Join(root, "gocache")}, f.env...), extra...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		code := 0
		var ee *exec.ExitError
		switch {
		case errors.As(err, &ee):
			code = ee.ExitCode()
		case err != nil:
			t.Fatal(err)
		}
		r := result{code, stdout.String(), stderr.String(), f.fetches(t)}
		if code == 0 {
			want := filepath.Join(runtime.GOROOT(), "bin")
			if version != real {
				want = f.fetchedBin(real)
			}
			got, err1 := filepath.EvalSymlinks(strings.TrimSuffix(r.stdout, "\n"))
			exp, err2 := filepath.EvalSymlinks(want)
			if err1 != nil || err2 != nil || got != exp || strings.Count(r.stdout, "\n") != 1 {
				t.Errorf("stdout %q, want %s (%v %v)", r.stdout, want, err1, err2)
			}
			if version != real && r.stdout != want+"\n" {
				t.Errorf("stdout %q, want the module cache's %s", r.stdout, want)
			}
		}
		return r
	}

	t.Run("the go on PATH is the version", func(t *testing.T) {
		r := runIt(t, real, nil, real)
		if r.code != 0 || r.stderr != "" || len(r.fetches) != 0 {
			t.Errorf("exit %d, stderr %q, fetches %q", r.code, r.stderr, r.fetches)
		}
	})
	t.Run("another go on PATH", func(t *testing.T) {
		r := runIt(t, "go0.0.1", nil, real)
		if r.code != 0 || r.stderr != "" || strings.Join(r.fetches, "\n") != real+" env GOROOT" {
			t.Errorf("exit %d, stderr %q, fetches %q", r.code, r.stderr, r.fetches)
		}
	})
	// Patterns that do not cover golang.org/toolchain: another host, a
	// longer path, and one with more elements than the path.
	t.Run("patterns beside golang.org/toolchain", func(t *testing.T) {
		r := runIt(t, "go0.0.1", []string{"GOPRIVATE=*.example.com,example.org/*", "GONOSUMDB=golang.org/x,,golang.org/toolchain/sub",
			"GOINSECURE=golang.org/toolchainx", "GOSUMDB=sum.golang.org"}, real)
		if r.code != 0 || len(r.fetches) != 1 {
			t.Errorf("exit %d, stderr %q, fetches %q", r.code, r.stderr, r.fetches)
		}
	})

	envFile := filepath.Join(t.TempDir(), "go-env")
	writeFile(t, envFile, []byte("GOSUMDB=off\n"))
	unverified := "; refusing to fetch " + real + " without checksum verification: "
	for _, c := range []struct {
		name  string
		extra []string
		want  string
	}{
		{"GOSUMDB=off", []string{"GOSUMDB=off"}, unverified + "GOSUMDB is off"},
		{"GOSUMDB=off in the go env file", []string{"GOENV=" + envFile}, unverified + "GOSUMDB is off"},
		{"GOPRIVATE covering the host", []string{"GOPRIVATE=example.com,golang.org"}, unverified + "GOPRIVATE covers golang.org/toolchain"},
		{"GOPRIVATE with a wildcard", []string{"GOPRIVATE=golang.org/*"}, unverified + "GOPRIVATE covers golang.org/toolchain"},
		{"GONOSUMDB with a trailing slash", []string{"GONOSUMDB=golang.org/toolchain/"}, unverified + "GONOSUMDB covers golang.org/toolchain"},
		{"GONOSUMDB of every module", []string{"GONOSUMDB=*"}, unverified + "GONOSUMDB covers golang.org/toolchain"},
		{"GONOSUMDB with a bracket", []string{"GONOSUMDB=golang.org/[s-u]oolchain"}, unverified + "GONOSUMDB covers golang.org/toolchain"},
		{"GOINSECURE", []string{"GOINSECURE=*.org"}, "; refusing to fetch " + real + " without HTTPS: GOINSECURE covers golang.org/toolchain"},
	} {
		t.Run("refused: "+c.name, func(t *testing.T) {
			r := runIt(t, "go0.0.1", c.extra, real)
			if r.code != 2 || r.stdout != "" || !strings.Contains(r.stderr, "go-toolchain: go is go0.0.1"+c.want+"\n") || len(r.fetches) != 0 {
				t.Errorf("exit %d, stdout %q, stderr %q, fetches %q", r.code, r.stdout, r.stderr, r.fetches)
			}
		})
	}
	// The go on PATH needs no fetch, so its settings do not matter.
	t.Run("GOSUMDB=off with the go on PATH", func(t *testing.T) {
		if r := runIt(t, real, []string{"GOSUMDB=off"}, real); r.code != 0 || len(r.fetches) != 0 {
			t.Errorf("exit %d, stderr %q, fetches %q", r.code, r.stderr, r.fetches)
		}
	})

	for _, c := range []struct {
		name, version string
		extra, args   []string
		want          string
	}{
		{"no argument", real, nil, nil, "usage: sh scripts/go-toolchain goX.Y.Z"},
		{"two arguments", real, nil, []string{real, real}, "usage:"},
		{"a version without go", real, nil, []string{strings.TrimPrefix(real, "go")}, "not a Go release goX.Y.Z"},
		{"a language version", real, nil, []string{"go1.27"}, "not a Go release goX.Y.Z"},
		{"a release candidate", real, nil, []string{"go1.27rc1"}, "not a Go release goX.Y.Z"},
		{"a toolchain that cannot be fetched", "go0.0.1", nil, []string{"go0.0.2"},
			"toolchain not available\ngo-toolchain: go is go0.0.1, and the go command could not fetch go0.0.2\n"},
		{"a goX.Y.Z command from PATH", "go0.0.1", []string{"FAKE_GO_FROM_PATH=1"}, []string{real},
			"go-toolchain: GOTOOLCHAIN=" + real + " ran a " + real + " command from PATH, not a toolchain fetched into the module cache\n"},
		{"a go command that fails", "go0.0.1", []string{"FAKE_GO_ROOT=" + filepath.Join(t.TempDir(), "absent")}, []string{real},
			"go-toolchain: go env GOSUMDB failed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := runIt(t, c.version, c.extra, c.args...)
			if r.code != 2 || r.stdout != "" || !strings.Contains(r.stderr, c.want) {
				t.Errorf("exit %d, want 2 with %q; stdout %q, stderr %q", r.code, c.want, r.stdout, r.stderr)
			}
		})
	}
}
