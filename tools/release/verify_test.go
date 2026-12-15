package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
)

const testCommit = "0123456789abcdef0123456789abcdef01234567"

// releaseInfo is the build information of a release build of v1.2.3 for
// arch at testCommit.
func releaseInfo(arch string) *debug.BuildInfo {
	lv := archLevel[arch]
	return &debug.BuildInfo{
		GoVersion: pinnedGo,
		Path:      module + "/cmd/cuttle",
		Main:      debug.Module{Path: module, Version: "v1.2.3"},
		Settings: []debug.BuildSetting{
			{Key: "-buildmode", Value: "exe"},
			{Key: "-compiler", Value: "gc"},
			{Key: "-trimpath", Value: "true"},
			{Key: "DefaultGODEBUG", Value: "x=0"},
			{Key: "CGO_ENABLED", Value: "0"},
			{Key: "GOARCH", Value: arch},
			{Key: "GOOS", Value: "windows"},
			{Key: lv[0], Value: lv[1]},
			{Key: "vcs", Value: "git"},
			{Key: "vcs.revision", Value: testCommit},
			{Key: "vcs.time", Value: "2026-01-02T03:04:05Z"},
			{Key: "vcs.modified", Value: "false"},
		},
	}
}

// setting returns bi with key set to value, or removed when value is "".
func setting(bi *debug.BuildInfo, key, value string) *debug.BuildInfo {
	var out []debug.BuildSetting
	found := false
	for _, s := range bi.Settings {
		if s.Key == key {
			found = true
			if value == "" {
				continue
			}
			s.Value = value
		}
		out = append(out, s)
	}
	if !found && value != "" {
		out = append(out, debug.BuildSetting{Key: key, Value: value})
	}
	bi.Settings = out
	return bi
}

// TestPinnedGo checks that pinnedGo has the form goX.Y.Z, which the
// workflows and scripts/release-asset-check read from its line
// (TestWorkflowsReadThePin reads it as they do).
func TestPinnedGo(t *testing.T) {
	if !goVersionRE.MatchString(pinnedGo) {
		t.Errorf("pinnedGo %q is not a Go release goX.Y.Z", pinnedGo)
	}
}

// TestCheckBuildInfo checks each build setting that verify requires
// (design 0011 D13, H16) on build information written by hand.
func TestCheckBuildInfo(t *testing.T) {
	release := expect{tag: "v1.2.3", commit: testCommit, arch: "amd64", goVersion: pinnedGo}
	snapshot := expect{commit: testCommit, arch: "amd64", goVersion: pinnedGo}
	if p := checkInfo(releaseInfo("amd64"), release); len(p) != 0 {
		t.Fatalf("a release build: %q", p)
	}
	if p := checkInfo(releaseInfo("arm64"), expect{tag: "v1.2.3", commit: testCommit, arch: "arm64", goVersion: pinnedGo}); len(p) != 0 {
		t.Fatalf("an arm64 release build: %q", p)
	}
	main := func(v string) *debug.BuildInfo { bi := releaseInfo("amd64"); bi.Main.Version = v; return bi }
	for _, c := range []struct {
		name string
		bi   *debug.BuildInfo
		e    expect
		want string // "" for no problem
	}{
		{"a snapshot", main("v1.2.4-0.20260102030405-0123456789ab"), snapshot, ""},
		{"a snapshot without an earlier tag", main("v0.0.0-20260102030405-0123456789ab"), snapshot, ""},
		{"a snapshot after a prerelease", main("v1.2.4-rc.1.0.20260102030405-0123456789ab"), snapshot, ""},
		{"a snapshot of a tagged commit", main("v1.2.3"), snapshot, ""},
		{"a snapshot of another commit", main("v1.2.4-0.20260102030405-abcdefabcdef"), snapshot, "not a pseudo-version of " + testCommit},
		{"a snapshot with another time", main("v1.2.4-0.20260102030406-0123456789ab"), snapshot, "does not carry vcs.time"},
		{"a dirty snapshot", main("v1.2.4-0.20260102030405-0123456789ab+dirty"), snapshot, "not a pseudo-version"},
		{"a build before the tag", main("v1.2.3-0.20260102030405-0123456789ab"), release, "Main.Version v1.2.3-0.20260102030405-0123456789ab, not the tag v1.2.3"},
		{"a dirty build at the tag", main("v1.2.3+dirty"), release, "Main.Version v1.2.3+dirty, not the tag v1.2.3"},
		{"another Go", func() *debug.BuildInfo { bi := releaseInfo("amd64"); bi.GoVersion = "go1.27.3"; return bi }(), release, "built with go1.27.3, not " + pinnedGo},
		{"another main package", func() *debug.BuildInfo { bi := releaseInfo("amd64"); bi.Path = module + "/tools/release"; return bi }(), release, "main package"},
		{"without -trimpath", setting(releaseInfo("amd64"), "-trimpath", ""), release, "no -trimpath setting"},
		{"with cgo", setting(releaseInfo("amd64"), "CGO_ENABLED", "1"), release, "CGO_ENABLED=1, want 0"},
		{"for linux", setting(releaseInfo("amd64"), "GOOS", "linux"), release, "GOOS=linux, want windows"},
		{"for the other architecture", releaseInfo("arm64"), release, "GOARCH=arm64, want amd64"},
		{"another GOAMD64", setting(releaseInfo("amd64"), "GOAMD64", "v3"), release, "GOAMD64=v3, want v1"},
		{"another commit", setting(releaseInfo("amd64"), "vcs.revision", strings.Repeat("f", 40)), release, "vcs.revision=ffff"},
		{"modified", setting(releaseInfo("amd64"), "vcs.modified", "true"), release, "vcs.modified=true, want false"},
		{"without VCS", setting(releaseInfo("amd64"), "vcs", ""), release, "no vcs setting"},
		{"a c-shared build", setting(releaseInfo("amd64"), "-buildmode", "c-shared"), release, "-buildmode=c-shared, want exe"},
		{"with -race", setting(releaseInfo("amd64"), "-race", "true"), release, "has the setting -race=true"},
		{"with build tags", setting(releaseInfo("amd64"), "-tags", "x"), release, "has the setting -tags=x"},
		{"with an experiment", setting(releaseInfo("amd64"), "GOEXPERIMENT", "x"), release, "has the setting GOEXPERIMENT=x"},
		{"with -ldflags", setting(releaseInfo("amd64"), "-ldflags", "-X a=b"), release, "has the setting -ldflags"},
		{"with FIPS 140", setting(releaseInfo("amd64"), "GOFIPS140", "v1.0.0"), release, "has the setting GOFIPS140"},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := strings.Join(checkInfo(c.bi, c.e), "\n")
			if c.want == "" && p != "" || !strings.Contains(p, c.want) {
				t.Errorf("problems %q, want %q", p, c.want)
			}
		})
	}
}

// fixture is a Git repository with a fixture cuttle module, for the
// tests that build.
type fixture struct {
	t    *testing.T
	root string
	tool *goTool
	env  []string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	if testing.Short() {
		t.Skip("builds Windows binaries; skipped with -short")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	goBin := filepath.Join(runtime.GOROOT(), "bin", "go")
	goenv := func(name string) string {
		out, err := exec.Command(goBin, "env", name).Output()
		if err != nil {
			t.Fatalf("go env %s: %v", name, err)
		}
		return strings.TrimSpace(string(out))
	}
	f := &fixture{t: t, root: t.TempDir()}
	home := filepath.Join(f.root, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	// The fixture's commits have fixed hashes, and with GOPROXY=off go
	// reuses the version it stamped for a commit in GOMODCACHE
	// (staleVersionHint), so each test gets its own module cache; the
	// fixture module needs no module.
	f.env = []string{
		"PATH=" + filepath.Dir(goBin) + string(os.PathListSeparator) + os.Getenv("PATH"),
		"HOME=" + home,
		"GOCACHE=" + goenv("GOCACHE"),
		"GOMODCACHE=" + filepath.Join(f.root, "modcache"),
		"GOPATH=" + goenv("GOPATH"),
		"GOPROXY=off",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_AUTHOR_NAME=Example", "GIT_AUTHOR_EMAIL=example@example.com",
		"GIT_COMMITTER_NAME=Example", "GIT_COMMITTER_EMAIL=example@example.com",
		"GIT_AUTHOR_DATE=2026-01-02T03:04:05Z", "GIT_COMMITTER_DATE=2026-01-02T03:04:05Z",
	}
	var err error
	if f.tool, err = newGoTool(f.env); err != nil {
		t.Fatal(err)
	}
	return f
}

// repo writes the fixture module into a new repository, commits it, and
// tags it v1.2.3.
func (f *fixture) repo(name string) string {
	f.t.Helper()
	dir := filepath.Join(f.root, name)
	files := map[string]string{
		"go.mod":             "module " + module + "\n\ngo 1.26\n",
		"go.sum":             "",
		"cmd/cuttle/main.go": "package main\n\nimport \"fmt\"\n\nvar version = \"dev\"\n\nfunc main() { fmt.Println(\"cuttle\", version) }\n",
		"LICENSE":            "MIT License\n\nfixture\n",
		"CHANGELOG.md":       "# Changelog\n\n## [1.2.3] - 2026-01-02\n\n- The [guide](docs/WINDOWS.md).\n",
	}
	for p, c := range files {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			f.t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o600); err != nil {
			f.t.Fatal(err)
		}
	}
	f.git(dir, "init", "-q", "-b", "main")
	f.git(dir, "add", "-A")
	f.git(dir, "commit", "-q", "-m", "fixture")
	f.git(dir, "tag", "-a", "-m", "v1.2.3", "v1.2.3")
	return dir
}

func (f *fixture) git(dir string, args ...string) string {
	f.t.Helper()
	out, err := f.tool.git(dir, args...)
	if err != nil {
		f.t.Fatal(err)
	}
	return out
}

func (f *fixture) build(repo, tag, out string, goVersion string) error {
	var log bytes.Buffer
	return build(buildOpts{repo: repo, tag: tag, out: out, goVersion: goVersion, tool: f.tool, log: &log})
}

// goBuild builds the fixture's cmd/cuttle into out with the release flags
// of design 0011 D13, changed by env and flags.
func (f *fixture) goBuild(repo, out string, env []string, flags ...string) {
	f.t.Helper()
	args := append([]string{"build", "-buildvcs=true", "-ldflags=-s -w -X main.version=1.2.3", "-o", out}, flags...)
	args = append(args, "./cmd/cuttle")
	base := []string{"CGO_ENABLED=0", "GOOS=windows", "GOARCH=amd64", "GOAMD64=v1", "GOFLAGS=-mod=readonly"}
	if _, err := f.tool.command(repo, append(base, env...), f.tool.goBin, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) paths(repo string) map[string]string {
	f.t.Helper()
	p, err := localPaths(f.tool, map[string]string{"the checkout": repo})
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

// TestReleaseVerify checks tools/release build and verify with real
// builds of a fixture module (H15, H16): build at a clean tagged HEAD
// passes its own verify, gives the same bytes in another checkout, and
// refuses an output directory inside the checkout, a dirty tree, a HEAD
// that is not the tag, a missing changelog section, and another
// toolchain; verify refuses a build made before the tag, a build from a
// dirty tree, one without -trimpath, one with cgo, and one for the other
// architecture.
func TestReleaseVerify(t *testing.T) {
	f := newFixture(t)
	repo := f.repo("repo")
	goVersion := runtime.Version()
	commit := f.git(repo, "rev-parse", "HEAD")

	out := filepath.Join(f.root, "out")
	if err := f.build(repo, "v1.2.3", out, goVersion); err != nil {
		t.Fatal(err)
	}
	names := []string{"SHA256SUMS", "cuttle-1.2.3-windows-amd64.zip", "cuttle-1.2.3-windows-arm64.zip", "notes.md"}
	ents, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	var have []string
	for _, e := range ents {
		have = append(have, e.Name())
	}
	if strings.Join(have, " ") != strings.Join(names, " ") {
		t.Fatalf("build wrote %q, want %q", have, names)
	}
	notes, _ := os.ReadFile(filepath.Join(out, "notes.md"))
	if !strings.HasPrefix(string(notes), "- The [guide](https://github.com/neutrospec/cuttle/blob/v1.2.3/docs/WINDOWS.md).\n\n## Windows\n") {
		t.Errorf("notes.md:\n%s", notes)
	}
	x := filepath.Join(f.root, "x")
	if err := checkAssets(out, "1.2.3", true, nil, x); err != nil {
		t.Fatal(err)
	}
	for _, arch := range arches {
		e := expect{tag: "v1.2.3", commit: commit, arch: arch, goVersion: goVersion, paths: f.paths(repo)}
		if err := verifyBinary(filepath.Join(x, arch, "cuttle.exe"), e); err != nil {
			t.Errorf("%s: %v", arch, err)
		}
		r, _ := os.ReadFile(filepath.Join(x, arch, "README.txt"))
		if !bytes.Equal(r, readme("1.2.3", arch, "v1.2.3")) {
			t.Errorf("%s README.txt:\n%s", arch, r)
		}
	}

	// The same inputs in another checkout give the same bytes.
	clone := filepath.Join(f.root, "clone")
	f.git(f.root, "clone", "-q", repo, clone)
	out2 := filepath.Join(f.root, "out2")
	if err := f.build(clone, "v1.2.3", out2, goVersion); err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		a, _ := os.ReadFile(filepath.Join(out, n))
		b, _ := os.ReadFile(filepath.Join(out2, n))
		if len(a) == 0 || !bytes.Equal(a, b) {
			t.Errorf("%s differs between two checkouts", n)
		}
	}

	// A snapshot of the tagged commit, and of an untagged one.
	snap := filepath.Join(f.root, "snap")
	if err := f.build(repo, "", snap, goVersion); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(snap, "cuttle-snapshot-"+commit[:12]+"-windows-arm64.zip")); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(snap, "notes.md")); err == nil {
		t.Error("a snapshot has notes.md")
	}

	refuse := func(name string, err error, want string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want an error with %q", name, err, want)
		}
	}
	inside := filepath.Join(repo, "dist")
	refuse("an output directory inside the checkout", f.build(repo, "v1.2.3", inside, goVersion), "inside the checkout")
	if _, err := os.Stat(inside); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the refused output directory exists: %v", err)
	}
	link := filepath.Join(f.root, "link")
	if err := os.Symlink(repo, link); err != nil {
		t.Fatal(err)
	}
	refuse("an output directory inside the checkout through a link", f.build(repo, "v1.2.3", filepath.Join(link, "dist"), goVersion), "inside the checkout")
	refuse("a non-empty output directory", f.build(repo, "v1.2.3", out, goVersion), "is not empty")
	refuse("another toolchain", f.build(repo, "v1.2.3", filepath.Join(f.root, "o1"), "go0.0.1"), "release builds use go0.0.1")

	if err := os.WriteFile(filepath.Join(repo, "untracked.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	refuse("a dirty tree", f.build(repo, "v1.2.3", filepath.Join(f.root, "o2"), goVersion), "is not clean")
	// verify refuses a build from that dirty tree.
	dirty := filepath.Join(f.root, "dirty.exe")
	f.goBuild(repo, dirty, nil, "-trimpath")
	refuse("verify of a dirty build", verifyBinary(dirty, expect{tag: "v1.2.3", commit: commit, arch: "amd64", goVersion: goVersion}),
		"Main.Version v1.2.3+dirty, not the tag v1.2.3")
	refuse("verify of a dirty build", verifyBinary(dirty, expect{tag: "v1.2.3", commit: commit, arch: "amd64", goVersion: goVersion}),
		"vcs.modified=true, want false")
	// OI-0006 AI-R3: untracked files count whatever the configuration
	// says, although go build itself then stamps the tree as clean.
	f.git(repo, "config", "status.showUntrackedFiles", "no")
	refuse("a dirty tree with showUntrackedFiles=no", f.build(repo, "v1.2.3", filepath.Join(f.root, "o3"), goVersion), "is not clean")
	os.Remove(filepath.Join(repo, "untracked.txt"))
	f.git(repo, "config", "--unset", "status.showUntrackedFiles")

	e := expect{tag: "v1.2.3", commit: commit, arch: "amd64", goVersion: goVersion, paths: f.paths(clone)}
	plain := filepath.Join(f.root, "plain.exe")
	f.goBuild(clone, plain, nil)
	refuse("verify without -trimpath", verifyBinary(plain, e), "no -trimpath setting, want true")
	refuse("verify without -trimpath", verifyBinary(plain, e), "contains the path of the checkout")
	cgo := filepath.Join(f.root, "cgo.exe")
	f.goBuild(clone, cgo, []string{"CGO_ENABLED=1"}, "-trimpath")
	refuse("verify with cgo", verifyBinary(cgo, e), "CGO_ENABLED=1, want 0")
	amd := filepath.Join(x, "amd64", "cuttle.exe")
	refuse("verify for the other architecture", verifyBinary(amd, expect{tag: "v1.2.3", commit: commit, arch: "arm64", goVersion: goVersion}),
		"GOARCH=amd64, want arm64")
	refuse("verify with another pinned Go", verifyBinary(amd, expect{tag: "v1.2.3", commit: commit, arch: "amd64", goVersion: "go0.0.1"}),
		"not go0.0.1")
	refuse("verify of a file that is not a Go binary", verifyBinary(filepath.Join(x, "amd64", "LICENSE"), e), "has no Go build information")

	// The verify command takes the toolchain that the binary's tag pins
	// with -go, which scripts/release-asset-check reads from the tag.
	for _, c := range []struct {
		goVersion string
		code      int
		out       string // in stdout or stderr
	}{
		{goVersion, 0, "verified " + amd + ": v1.2.3, " + commit + ", windows/amd64, " + goVersion + ", no local path\n"},
		{"go0.0.1", 1, "built with " + goVersion + ", not go0.0.1"},
		{strings.TrimPrefix(goVersion, "go"), 2, "-go must be a Go release goX.Y.Z"},
		{goVersion + "rc1", 2, "-go must be a Go release goX.Y.Z"},
	} {
		var stdout, stderr bytes.Buffer
		code := run([]string{"verify", "-ref", "v1.2.3", "-commit", commit, "-go", c.goVersion, "-arch", "amd64", amd}, &stdout, &stderr)
		if code != c.code || !strings.Contains(stdout.String()+stderr.String(), c.out) {
			t.Errorf("verify -go %s: exit %d, want %d with %q\nstdout: %s\nstderr: %s", c.goVersion, code, c.code, c.out, &stdout, &stderr)
		}
	}

	// A build before the tag carries a pseudo-version.
	f.git(clone, "tag", "-d", "v1.2.3")
	pre := filepath.Join(f.root, "pre.exe")
	f.goBuild(clone, pre, nil, "-trimpath")
	refuse("verify of a build before the tag", verifyBinary(pre, e), "not the tag v1.2.3")
	if err := verifyBinary(pre, expect{commit: commit, arch: "amd64", goVersion: goVersion}); err != nil {
		t.Errorf("the same build as a snapshot: %v", err)
	}
	// go now keeps that pseudo-version for the commit, so with GOPROXY=off
	// a build at the tag made later with the same module cache repeats it;
	// build refuses it and names the cause.
	f.git(clone, "tag", "-a", "-m", "v1.2.3", "v1.2.3")
	refuse("a build at the tag after one before it", f.build(clone, "v1.2.3", filepath.Join(f.root, "o6"), goVersion),
		"go reused the pseudo-version v0.0.0-20260102030405-"+commit[:12]+" of v1.2.3 from GOMODCACHE")
	// With any other GOPROXY, go reads the tags and stamps the tag.
	direct, err := newGoTool(append(append([]string(nil), f.env...), "GOPROXY=direct"))
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	if err := build(buildOpts{repo: clone, tag: "v1.2.3", out: filepath.Join(f.root, "o7"), goVersion: goVersion, tool: direct, log: &log}); err != nil {
		t.Errorf("a build at the tag with GOPROXY=direct after one before it: %v", err)
	}

	// A new commit: v1.2.3 is no longer HEAD, and v1.2.4 has no section.
	if err := os.WriteFile(filepath.Join(repo, "NEWS"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.git(repo, "add", "NEWS")
	f.git(repo, "commit", "-q", "-m", "second")
	refuse("a HEAD that is not the tag", f.build(repo, "v1.2.3", filepath.Join(f.root, "o4"), goVersion), "but v1.2.3 is "+commit)
	f.git(repo, "tag", "v1.2.4")
	refuse("a missing changelog section", f.build(repo, "v1.2.4", filepath.Join(f.root, "o5"), goVersion), "no section ## [1.2.4]")
	f.git(repo, "tag", "-d", "v1.2.4")
	if err := f.build(repo, "", filepath.Join(f.root, "snap2"), goVersion); err != nil {
		t.Errorf("a snapshot of an untagged commit: %v", err)
	}
}
