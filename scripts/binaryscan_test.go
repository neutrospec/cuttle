// Package scripts holds the tests of the shell scripts in this directory.
package scripts

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// scanEnv is the environment of the fixture builds and the scan: the
// test's go first on PATH, the real build and module caches, and a
// temporary HOME, so that no user configuration of git or go is read.
type scanEnv struct {
	t      *testing.T
	root   string // the test's temporary directory
	cwd    string // where the scan runs: a directory without .env
	goBin  string
	script string
	env    []string
}

func newScanEnv(t *testing.T) *scanEnv {
	t.Helper()
	if testing.Short() {
		t.Skip("builds Windows binaries; skipped with -short")
	}
	if runtime.GOOS == "windows" {
		t.Skip("not on Windows: the scan is a POSIX sh script that runs /usr/bin/grep on macOS")
	}
	if _, err := os.Stat("/usr/bin/grep"); err != nil {
		t.Skip("/usr/bin/grep is missing")
	}
	e := &scanEnv{t: t, root: t.TempDir(), goBin: filepath.Join(runtime.GOROOT(), "bin", "go")}
	var err error
	if e.script, err = filepath.Abs("binary-scan"); err != nil {
		t.Fatal(err)
	}
	goenv := func(name string) string {
		out, err := exec.Command(e.goBin, "env", name).Output()
		if err != nil {
			t.Fatalf("go env %s: %v", name, err)
		}
		return strings.TrimSpace(string(out))
	}
	home := filepath.Join(e.root, "home")
	tmp := filepath.Join(e.root, "tmp")
	e.cwd = filepath.Join(e.root, "cwd")
	for _, d := range []string{home, tmp, e.cwd} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	e.env = []string{
		"PATH=" + filepath.Dir(e.goBin) + ":/usr/bin:/bin",
		"HOME=" + home,
		"TMPDIR=" + tmp,
		"GOCACHE=" + goenv("GOCACHE"),
		"GOMODCACHE=" + goenv("GOMODCACHE"),
		"GOPATH=" + goenv("GOPATH"),
		"GOPROXY=off",
		"GOTOOLCHAIN=local",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
	}
	return e
}

func (e *scanEnv) run(dir string, extra []string, name string, args ...string) string {
	e.t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(append([]string(nil), e.env...), extra...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		e.t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
	return string(out)
}

// tree writes a fixture module with cmd/cuttle into a new Git repository
// and commits it; readme is the README's text.
func (e *scanEnv) tree(name, readme string) string {
	e.t.Helper()
	dir := filepath.Join(e.root, name)
	files := map[string]string{
		"go.mod": "module example.com/fixture\n\ngo 1.26\n",
		"go.sum": "",
		"cmd/cuttle/main.go": `package main

import "fmt"

// planted is set with -X, so that its value is in the binary and not in
// the tree. Each planted text ends with a byte outside the pattern, so the
// string that the linker places next to it cannot extend the match.
var planted = "none"

func main() { fmt.Println(planted, "intree-leak-1234!") }
`,
		"README.md": readme,
	}
	for p, c := range files {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			e.t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o600); err != nil {
			e.t.Fatal(err)
		}
	}
	id := []string{"GIT_AUTHOR_NAME=Example", "GIT_AUTHOR_EMAIL=example@example.com",
		"GIT_COMMITTER_NAME=Example", "GIT_COMMITTER_EMAIL=example@example.com"}
	e.run(dir, id, "git", "init", "-q", "-b", "main")
	e.run(dir, id, "git", "add", "-A")
	e.run(dir, id, "git", "commit", "-q", "-m", "fixture")
	return dir
}

// build builds the tree's cmd/cuttle for goos and goarch with the release
// flags of design 0011 D13 and planted as its -X value.
func (e *scanEnv) build(tree, goos, goarch, planted, name string) string {
	e.t.Helper()
	out := filepath.Join(e.root, name)
	e.run(tree, []string{"CGO_ENABLED=0", "GOOS=" + goos, "GOARCH=" + goarch}, e.goBin, "build", "-trimpath",
		"-ldflags=-s -w -X main.planted="+planted, "-o", out, "./cmd/cuttle")
	return out
}

type scanResult struct {
	code           int
	stdout, stderr string
}

// scan runs script, or the real scan when script is "", with the fixture
// pattern and accepted texts.
func (e *scanEnv) scan(script, pattern, accepted string, args ...string) scanResult {
	e.t.Helper()
	return e.scanWith(script, nil, pattern, accepted, args...)
}

// scanWith is scan with extra added to the environment.
func (e *scanEnv) scanWith(script string, extra []string, pattern, accepted string, args ...string) scanResult {
	e.t.Helper()
	if script == "" {
		script = e.script
	}
	cmd := exec.Command("sh", append([]string{script}, args...)...)
	cmd.Dir = e.cwd
	cmd.Env = append(append(append([]string(nil), e.env...),
		"CUTTLE_PUBLISH_SCAN_PATTERNS="+pattern, "CUTTLE_RELEASE_ACCEPTED_TEXTS="+accepted), extra...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		code = ee.ExitCode()
	case err != nil:
		e.t.Fatal(err)
	}
	return scanResult{code, stdout.String(), stderr.String()}
}

// scratch writes a copy of the scan with old replaced by new, beside a
// copy of scripts/go-toolchain, which the scan finds from its own path,
// and fails when old does not occur exactly once.
func (e *scanEnv) scratch(name, old, new string) string {
	e.t.Helper()
	b, err := os.ReadFile(e.script)
	if err != nil {
		e.t.Fatal(err)
	}
	if n := strings.Count(string(b), old); n != 1 {
		e.t.Fatalf("scratch %s: %q occurs %d times", name, old, n)
	}
	tc, err := os.ReadFile(filepath.Join(filepath.Dir(e.script), "go-toolchain"))
	if err != nil {
		e.t.Fatal(err)
	}
	dir := filepath.Join(e.root, "scratch-"+name)
	writeFile(e.t, filepath.Join(dir, "go-toolchain"), tc)
	p := filepath.Join(dir, "binary-scan")
	writeFile(e.t, p, []byte(strings.Replace(string(b), old, new, 1)))
	return p
}

// otherToolchain writes a copy of exe whose Go version, in its build
// information and its runtime, is another of the same length, and
// returns the copy and that version.
func (e *scanEnv) otherToolchain(exe string) (string, string) {
	e.t.Helper()
	v := runtime.Version()
	last := v[len(v)-1]
	if last < '0' || last > '9' {
		e.t.Skipf("the Go version %s does not end with a digit", v)
	}
	o := v[:len(v)-1] + "9"
	if last == '9' {
		o = v[:len(v)-1] + "8"
	}
	b, err := os.ReadFile(exe)
	if err != nil {
		e.t.Fatal(err)
	}
	if !bytes.Contains(b, []byte(v)) {
		e.t.Fatalf("%s does not contain %s", exe, v)
	}
	p := filepath.Join(e.root, "other-toolchain.exe")
	if err := os.WriteFile(p, bytes.ReplaceAll(b, []byte(v), []byte(o)), 0o600); err != nil {
		e.t.Fatal(err)
	}
	out := e.run(e.root, nil, e.goBin, "version", "-m", p)
	if !strings.HasPrefix(out, p+": "+o+"\n") {
		e.t.Fatalf("go version -m of the copy: %s", out)
	}
	return p, o
}

// TestBinaryScan checks scripts/binary-scan, the binary scan of design
// 0011 D13 that M5.1 runs by hand (H20), with fixture patterns, a fixture
// tree, and fixture binaries; it never reads .env. It covers the exit
// statuses that H16 lists for the scan, the baseline, the accepted texts,
// the in-tree check of a bounded pattern (OI-0006 AG-R1), the checked
// normalization (AG-R2), the binary's platform and toolchain (AG-R4,
// AI-R2), and a go.work and a hidden untracked file (AI-R3). The binary's
// toolchain comes from the go on PATH or from scripts/go-toolchain, here
// with the fake go of TestGoToolchain.
func TestBinaryScan(t *testing.T) {
	e := newScanEnv(t)
	tree := e.tree("tree", "A fixture. The word unfixturetokenized merely contains the token.\n")
	exe := e.build(tree, "windows", "amd64", "outside-leak-5678!", "cuttle.exe")
	bounded := e.build(tree, "windows", "amd64", "[fixturetoken]", "bounded.exe")
	const leaks = "(intree|outside)-leak-[0-9]+"
	const token = "(^|[^[:alnum:]])fixturetoken([^[:alnum:]]|$)"

	for _, c := range []struct {
		name, exe, pattern, accepted, tree string
		code                               int
		counts                             string
		show                               []string
	}{
		{"new texts", exe, leaks, "", tree, 1,
			"new 2, accepted 0, unexplained 2, in the tree 1",
			[]string{"unexplained: intree-leak-1234", "unexplained: outside-leak-5678", "in the tree: intree-leak-1234"}},
		{"accepted texts, one in the tree", exe, leaks, "intree-leak-1234;outside-leak-5678", tree, 1,
			"new 2, accepted 2, unexplained 0, in the tree 1", []string{"in the tree: intree-leak-1234"}},
		{"every new text accepted and outside the tree", exe, "outside-leak-[0-9]+", " Outside-Leak-5678 \n", tree, 0,
			"new 1, accepted 1, unexplained 0, in the tree 0", nil},
		{"a new text not accepted", exe, "outside-leak-[0-9]+", "other text", tree, 1,
			"new 1, accepted 0, unexplained 1, in the tree 0", []string{"unexplained: outside-leak-5678"}},
		// The baseline holds the runtime's own texts, so they are not new.
		{"a text the baseline has", exe, "invalid memory address|outside-leak-[0-9]+", "outside-leak-5678", tree, 0,
			"binary 2, baseline 1, new 1, accepted 1", nil},
		// AG-R1: a bounded match trimmed to "fixturetoken" is not in the
		// tree when the tree has the token only inside a word.
		{"a bounded text and a word that contains it", bounded, token, "fixturetoken", tree, 0,
			"new 1, accepted 1, unexplained 0, in the tree 0", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := e.scan("", c.pattern, c.accepted, "--show", c.exe, "amd64", c.tree)
			if r.code != c.code || !strings.Contains(r.stdout, c.counts) ||
				!strings.Contains(r.stdout, "toolchain: "+runtime.Version()+", the go on PATH\n") {
				t.Fatalf("exit %d, want %d; stdout %q; stderr %q", r.code, c.code, r.stdout, r.stderr)
			}
			for _, s := range c.show {
				if !strings.Contains(r.stderr, s+"\n") {
					t.Errorf("stderr %q lacks %q", r.stderr, s)
				}
			}
			if c.show == nil && r.stderr != "" {
				t.Errorf("stderr %q", r.stderr)
			}
			// Without --show the output holds counts only.
			if q := e.scan("", c.pattern, c.accepted, c.exe, "amd64", c.tree); q.code != c.code || q.stderr != "" {
				t.Errorf("without --show: exit %d, stderr %q", q.code, q.stderr)
			}
		})
	}

	// OI-0006 AI-R3: a go.work above the tree does not change the module
	// that go list and the baseline read.
	t.Run("a tree under a go.work", func(t *testing.T) {
		ws := filepath.Join(e.root, "ws")
		for p, c := range map[string]string{"go.work": "go 1.26\n\nuse ./other\n", "other/go.mod": "module example.com/other\n\ngo 1.26\n"} {
			if err := os.MkdirAll(filepath.Dir(filepath.Join(ws, p)), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(ws, p), []byte(c), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		under := e.tree("ws/tree", "A fixture. The word unfixturetokenized merely contains the token.\n")
		r := e.scan("", leaks, "", exe, "amd64", under)
		if r.code != 1 || !strings.Contains(r.stdout, "new 2, accepted 0, unexplained 2, in the tree 1") {
			t.Errorf("exit %d; stdout %q; stderr %q", r.code, r.stdout, r.stderr)
		}
	})

	t.Run("a bounded text that the tree has", func(t *testing.T) {
		other := e.tree("tree-bounded", "The token (fixturetoken) occurs here on its own.\n")
		r := e.scan("", token, "fixturetoken", "--show", bounded, "amd64", other)
		if r.code != 1 || !strings.Contains(r.stdout, "in the tree 1") || !strings.Contains(r.stderr, "in the tree: fixturetoken\n") {
			t.Errorf("exit %d; stdout %q; stderr %q", r.code, r.stdout, r.stderr)
		}
	})

	// Exit status 2, with no counts line, for each usage and setup error.
	empty := filepath.Join(e.root, "empty.exe")
	text := filepath.Join(e.root, "text.exe")
	unreadable := filepath.Join(e.root, "unreadable.exe")
	for p, c := range map[string]string{empty: "", text: "not a Go binary\n", unreadable: "x"} {
		if err := os.WriteFile(p, []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(unreadable, 0); err != nil {
		t.Fatal(err)
	}
	darwin := e.build(tree, "darwin", "arm64", "outside-leak-5678!", "cuttle-darwin")
	arm := e.build(tree, "windows", "arm64", "outside-leak-5678!", "cuttle-arm64.exe")
	notCheckout := filepath.Join(e.root, "cwd")
	unclean := e.tree("tree-unclean", "A fixture.\n")
	if err := os.WriteFile(filepath.Join(unclean, "untracked.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	// OI-0006 AI-R3: untracked files count whatever
	// status.showUntrackedFiles says.
	hidden := e.tree("tree-hidden", "A fixture.\n")
	if err := os.WriteFile(filepath.Join(hidden, "untracked.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.run(hidden, nil, "git", "config", "status.showUntrackedFiles", "no")
	// OI-0006 AI-R2: a binary of another toolchain, made by changing the
	// Go version that its build information and runtime carry.
	other, otherGo := e.otherToolchain(exe)

	// The binary's toolchain: fetched when the go on PATH is another, and
	// exit 2 when it cannot be fetched or the fetch would go unverified.
	t.Run("the binary's toolchain, fetched", func(t *testing.T) {
		real := releaseGo(t)
		f := newFakeGo(t, t.TempDir(), "go0.0.1")
		r := e.scanWith("", f.env, leaks, "", exe, "amd64", tree)
		if r.code != 1 || !strings.Contains(r.stdout, "toolchain: "+real+", fetched by the go command (go on PATH: go0.0.1)\n") ||
			!strings.Contains(r.stdout, "new 2, accepted 0, unexplained 2, in the tree 1") {
			t.Errorf("exit %d; stdout %q; stderr %q", r.code, r.stdout, r.stderr)
		}
		if got := f.fetches(t); strings.Join(got, "\n") != real+" env GOROOT" {
			t.Errorf("fetches %q", got)
		}
	})
	t.Run("another toolchain that cannot be fetched", func(t *testing.T) {
		real := releaseGo(t)
		f := newFakeGo(t, t.TempDir(), real)
		r := e.scanWith("", f.env, leaks, "", other, "amd64", tree)
		if r.code != 2 || strings.Contains(r.stdout, "distinct texts") || !strings.Contains(r.stderr, "toolchain not available\n") ||
			!strings.Contains(r.stderr, "binary-scan: "+other+" was built with "+otherGo+", which go ("+real+") cannot provide\n") {
			t.Errorf("exit %d; stdout %q; stderr %q", r.code, r.stdout, r.stderr)
		}
		if got := f.fetches(t); strings.Join(got, "\n") != otherGo+" env GOROOT" {
			t.Errorf("fetches %q", got)
		}
	})
	t.Run("a fetch without checksum verification", func(t *testing.T) {
		f := newFakeGo(t, t.TempDir(), "go0.0.1")
		r := e.scanWith("", append(f.env, "GOSUMDB=off"), leaks, "", exe, "amd64", tree)
		if r.code != 2 || strings.Contains(r.stdout, "distinct texts") || !strings.Contains(r.stderr, "GOSUMDB is off\n") {
			t.Errorf("exit %d; stdout %q; stderr %q", r.code, r.stdout, r.stderr)
		}
		if got := f.fetches(t); len(got) != 0 {
			t.Errorf("fetches %q", got)
		}
	})

	type failure struct {
		name, script, pattern string
		args                  []string
		want                  string
	}
	failures := []failure{
		{"no arguments", "", leaks, nil, "usage:"},
		{"unknown architecture", "", leaks, []string{exe, "386", tree}, "unknown architecture"},
		{"missing binary", "", leaks, []string{filepath.Join(e.root, "absent.exe"), "amd64", tree}, "not a readable, non-empty file"},
		{"empty binary", "", leaks, []string{empty, "amd64", tree}, "not a readable, non-empty file"},
		{"not a Go binary", "", leaks, []string{text, "amd64", tree}, "go version cannot read"},
		{"not a checkout", "", leaks, []string{exe, "amd64", notCheckout}, "is not a cuttle checkout"},
		{"unclean tree", "", leaks, []string{exe, "amd64", unclean}, "is not clean"},
		{"untracked files that git status hides", "", leaks, []string{exe, "amd64", hidden}, "is not clean"},
		{"empty pattern", "", "", []string{exe, "amd64", tree}, "CUTTLE_PUBLISH_SCAN_PATTERNS is empty or unset"},
		{"invalid pattern", "", "(unclosed", []string{exe, "amd64", tree}, "does not compile"},
		// AG-R4: the binary's platform must be the one given.
		{"another architecture", "", leaks, []string{exe, "arm64", tree}, "is built for GOARCH amd64, not arm64"},
		{"arm64 binary given as amd64", "", leaks, []string{arm, "amd64", tree}, "is built for GOARCH arm64, not amd64"},
		{"a darwin binary", "", leaks, []string{darwin, "arm64", tree}, "is built for GOOS darwin, not windows"},
		{"a failing baseline build", e.scratch("baseline", "\tgo build -trimpath", "\tfalse && go build -trimpath"),
			leaks, []string{exe, "amd64", tree}, "the baseline build failed"},
		{"a failing go list", e.scratch("list", "GOFLAGS=-mod=readonly go list", "GOFLAGS=-mod=readonly false"),
			leaks, []string{exe, "amd64", tree}, "go list failed"},
		{"a first-pass grep that exits 2", e.scratch("pass1", `"$grep" -a -i -E -e "$p" "$1" >"$d/lines"`, `sh -c 'exit 2' >"$d/lines"`),
			leaks, []string{exe, "amd64", tree}, "grep failed on"},
		{"an -o grep that exits 2", e.scratch("pass2", `"$grep" -a -i -o -E -e "$p" "$d/lines" >"$d/raw"`, `sh -c 'exit 2' >"$d/raw"`),
			leaks, []string{exe, "amd64", tree}, "grep -o failed on"},
		// AG-R2: a failing stage of the normalization stops the scan.
		{"a failing tr in norm", e.scratch("norm-tr", `tr 'A-Z' 'a-z' <"$1"`, `sh -c 'exit 2' <"$1"`),
			leaks, []string{exe, "amd64", tree}, "tr failed"},
		{"a failing sed in norm", e.scratch("norm-sed", "\t\t\"$d/norm.lower\" >\"$d/norm.trimmed\"", "\t\t/nonexistent >\"$d/norm.trimmed\""),
			leaks, []string{exe, "amd64", tree}, "sed failed"},
		{"a failing git cat-file", e.scratch("cat-file", `git -C "$tree" cat-file blob "$oid"`, `git -C "$tree" cat-file blob nonexistent`),
			leaks, []string{exe, "amd64", tree}, "git cat-file failed"},
	}
	if os.Geteuid() != 0 {
		failures = append(failures, failure{"unreadable binary", "", leaks, []string{unreadable, "amd64", tree}, "not a readable, non-empty file"})
	}
	for _, c := range failures {
		t.Run(c.name, func(t *testing.T) {
			r := e.scan(c.script, c.pattern, "", c.args...)
			if r.code != 2 || !strings.Contains(r.stderr, c.want) || strings.Contains(r.stdout, "distinct texts") {
				t.Errorf("exit %d, want 2 with %q; stdout %q; stderr %q", r.code, c.want, r.stdout, r.stderr)
			}
		})
	}

	// The scan leaves nothing in its temporary directory.
	if left, err := os.ReadDir(filepath.Join(e.root, "tmp")); err != nil || len(left) != 0 {
		t.Errorf("left in TMPDIR: %v %v", left, err)
	}
}
