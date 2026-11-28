package main

import (
	"bytes"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// dropped are environment variables that build and verify never pass on:
// those that point git at another repository (as scripts/publish-scan
// drops them), and the go settings that the release build sets itself or
// that would change the binary.
var dropped = []string{
	"GIT_DIR", "GIT_WORK_TREE", "GIT_IMPLICIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE",
	"GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_GRAFT_FILE",
	"GIT_REPLACE_REF_BASE", "GIT_NO_REPLACE_OBJECTS", "GIT_SHALLOW_FILE", "GIT_NAMESPACE",
	"GIT_PREFIX", "GIT_CONFIG", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT",
	"GIT_CEILING_DIRECTORIES", "GIT_DISCOVERY_ACROSS_FILESYSTEM",
	"CGO_ENABLED", "GOOS", "GOARCH", "GOAMD64", "GOARM64", "GOFLAGS", "GOTOOLCHAIN", "GOWORK",
	"GOEXPERIMENT", "GOFIPS140",
}

// goTool runs git and the go on PATH with a cleaned environment.
type goTool struct {
	goBin string
	env   []string // without dropped, plus GOTOOLCHAIN=local and GOWORK=off
}

func newGoTool(environ []string) (*goTool, error) {
	g := &goTool{env: []string{"GOTOOLCHAIN=local", "GOWORK=off"}}
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		keep := true
		for _, d := range dropped {
			if strings.EqualFold(k, d) {
				keep = false
			}
		}
		if keep {
			g.env = append(g.env, kv)
		}
	}
	path, _ := g.lookup("PATH")
	for _, dir := range filepath.SplitList(path) {
		for _, name := range []string{"go", "go.exe"} {
			p := filepath.Join(dir, name)
			if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
				g.goBin = p
				return g, nil
			}
		}
	}
	return nil, errors.New("no go on PATH")
}

func (g *goTool) lookup(key string) (string, bool) {
	for i := len(g.env) - 1; i >= 0; i-- {
		if k, v, ok := strings.Cut(g.env[i], "="); ok && strings.EqualFold(k, key) {
			return v, true
		}
	}
	return "", false
}

// command runs name in dir with the tool's environment plus extra, and
// returns its standard output.
func (g *goTool) command(dir string, extra []string, name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(append([]string(nil), g.env...), extra...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%s %s: %v\n%s", filepath.Base(name), strings.Join(args, " "), err, bytes.TrimSpace(stderr.Bytes()))
	}
	return stdout.Bytes(), nil
}

func (g *goTool) git(dir string, args ...string) (string, error) {
	out, err := g.command(dir, nil, "git", args...)
	return strings.TrimSpace(string(out)), err
}

// goEnv returns the values of go env for keys.
func (g *goTool) goEnv(keys ...string) (map[string]string, error) {
	out, err := g.command("", nil, g.goBin, append([]string{"env", "-json"}, keys...)...)
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	if err := json.Unmarshal(out, &m); err != nil {
		return nil, fmt.Errorf("go env -json: %v", err)
	}
	return m, nil
}

// buildOpts are the inputs of build.
type buildOpts struct {
	repo      string // the checkout's top level
	tag       string // vX.Y.Z, or "" for a snapshot of HEAD
	out       string
	goVersion string // the toolchain that go must be
	tool      *goTool
	log       io.Writer
}

// build makes the release assets of design 0011 D13 in o.out: the two
// zips, SHA256SUMS, and for a tag notes.md, from a clean checkout whose
// HEAD is the tag, with the pinned toolchain, and checks its own output.
func build(o buildOpts) error {
	g := o.tool
	vals, err := g.goEnv("GOVERSION")
	if err != nil {
		return err
	}
	if vals["GOVERSION"] != o.goVersion {
		return fmt.Errorf("go is %s, but release builds use %s", vals["GOVERSION"], o.goVersion)
	}
	repo, err := filepath.EvalSymlinks(o.repo)
	if err != nil {
		return err
	}
	out, err := filepath.Abs(o.out)
	if err != nil {
		return err
	}
	if inside, err := within(out, repo); err != nil {
		return err
	} else if inside {
		return fmt.Errorf("refusing the output directory %s inside the checkout %s: it would make the tree dirty", out, repo)
	}
	if ents, err := os.ReadDir(out); err == nil && len(ents) > 0 {
		return fmt.Errorf("the output directory %s is not empty", out)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := clean(g, repo); err != nil {
		return err
	}
	commit, err := g.git(repo, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return err
	}
	if o.tag != "" {
		tc, err := g.git(repo, "rev-parse", "--verify", "--quiet", "refs/tags/"+o.tag+"^{commit}")
		if err != nil {
			return fmt.Errorf("no tag %s in %s", o.tag, repo)
		}
		if tc != commit {
			return fmt.Errorf("HEAD is %s, but %s is %s", commit, o.tag, tc)
		}
	}
	ct, err := g.git(repo, "log", "-1", "--format=%ct", commit)
	if err != nil {
		return err
	}
	secs, err := strconv.ParseInt(ct, 10, 64)
	if err != nil {
		return fmt.Errorf("commit time %q: %v", ct, err)
	}
	mtime := time.Unix(secs, 0).UTC()
	version := versionOf(o.tag, commit)
	linkRef := o.tag
	if linkRef == "" {
		linkRef = commit
	}
	license, err := os.ReadFile(filepath.Join(repo, "LICENSE"))
	if err != nil {
		return err
	}
	var notes []byte
	if o.tag != "" {
		cl, err := os.ReadFile(filepath.Join(repo, "CHANGELOG.md"))
		if err != nil {
			return err
		}
		if notes, err = releaseNotes(cl, version); err != nil {
			return err
		}
	}

	tmp, err := os.MkdirTemp("", "cuttle-release-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	paths, err := localPaths(g, map[string]string{"the checkout": repo, "the output directory": out, "the build directory": tmp})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	digests := map[string]string{}
	for _, arch := range arches {
		exe := filepath.Join(tmp, arch, "cuttle.exe")
		lv := archLevel[arch]
		_, err := g.command(repo, []string{
			"CGO_ENABLED=0", "GOOS=windows", "GOARCH=" + arch, lv[0] + "=" + lv[1], "GOFLAGS=-mod=readonly",
		}, g.goBin, "build", "-trimpath", "-buildvcs=true", "-ldflags=-s -w -X main.version="+version, "-o", exe, "./cmd/cuttle")
		if err != nil {
			return err
		}
		e := expect{tag: o.tag, commit: commit, arch: arch, goVersion: o.goVersion, paths: paths}
		if err := verifyBinary(exe, e); err != nil {
			return staleVersionHint(err, exe, o.tag, commit)
		}
		bin, err := os.ReadFile(exe)
		if err != nil {
			return err
		}
		var z bytes.Buffer
		if err := writeZip(&z, []entry{{"cuttle.exe", bin}, {"LICENSE", license}, {"README.txt", readme(version, arch, linkRef)}}, mtime); err != nil {
			return err
		}
		name := zipName(version, arch)
		if err := os.WriteFile(filepath.Join(out, name), z.Bytes(), 0o644); err != nil {
			return err
		}
		h, err := fileSHA256(filepath.Join(out, name))
		if err != nil {
			return err
		}
		digests[name] = h
	}
	if err := os.WriteFile(filepath.Join(out, "SHA256SUMS"), sums(digests), 0o644); err != nil {
		return err
	}
	if notes != nil {
		if err := os.WriteFile(filepath.Join(out, "notes.md"), notes, 0o644); err != nil {
			return err
		}
	}
	if err := clean(g, repo); err != nil {
		return fmt.Errorf("after the build: %w", err)
	}
	// The output as the asset check reads it.
	x := filepath.Join(tmp, "check")
	if err := checkAssets(out, version, notes != nil, nil, x); err != nil {
		return fmt.Errorf("the output fails its check: %w", err)
	}
	for _, arch := range arches {
		e := expect{tag: o.tag, commit: commit, arch: arch, goVersion: o.goVersion, paths: paths}
		if err := verifyBinary(filepath.Join(x, arch, "cuttle.exe"), e); err != nil {
			return fmt.Errorf("the output fails its check: %w", err)
		}
	}
	names := make([]string, 0, len(digests))
	for n := range digests {
		names = append(names, n)
	}
	sort.Strings(names)
	fmt.Fprintf(o.log, "built %s of %s at %s with %s\n", version, refName(o.tag), commit, o.goVersion)
	for _, n := range names {
		fmt.Fprintf(o.log, "%s  %s\n", digests[n], n)
	}
	return nil
}

// staleVersionHint adds the likely cause when a build at a tag carries a
// pseudo-version of the tagged commit: go keeps the version of each
// commit that it stamped in GOMODCACHE/cache/download/<module>/@v, and
// with GOPROXY=off it finds that file by the commit hash instead of
// reading the tags (Go 1.27.4 cmd/go/internal/modfetch/cache.go:480), so
// a build made before the tag leaves a version that a later build at the
// tag repeats.
func staleVersionHint(err error, exe, tag, commit string) error {
	bi, rerr := buildinfo.ReadFile(exe)
	if rerr != nil || tag == "" {
		return err
	}
	if m := pseudoRE.FindStringSubmatch(bi.Main.Version); m != nil && m[2] == commit[:12] {
		return fmt.Errorf("%w\n  go reused the pseudo-version %s of %s from GOMODCACHE/cache/download/%s/@v, left by a build before the tag, which go reads by hash with GOPROXY=off; build with another GOPROXY or an empty GOMODCACHE",
			err, bi.Main.Version, tag, module)
	}
	return err
}

// clean requires git status to list nothing, untracked files included
// whatever status.showUntrackedFiles says (OI-0006 AI-R3).
func clean(g *goTool, repo string) error {
	st, err := g.git(repo, "status", "--porcelain", "--untracked-files=normal", "--ignore-submodules=none")
	if err != nil {
		return err
	}
	if st != "" {
		return fmt.Errorf("the checkout %s is not clean:\n%s", repo, st)
	}
	return nil
}

// within reports whether path, which need not exist, lies in or at dir,
// both resolved through symbolic links as far as they exist.
func within(path, dir string) (bool, error) {
	p, rest := filepath.Clean(path), ""
	for {
		r, err := filepath.EvalSymlinks(p)
		if err == nil {
			p = filepath.Join(r, rest)
			break
		}
		if !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
		parent := filepath.Dir(p)
		if parent == p {
			break
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
	rel, err := filepath.Rel(dir, p)
	if err != nil {
		return false, nil
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))), nil
}

func cmdBuild(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("build")
	ref := fs.String("ref", "", "the tag vX.Y.Z at HEAD, or main for a snapshot of HEAD")
	out := fs.String("out", "", "the output directory, outside the checkout")
	if err := parseFlags(fs, args, 0); err != nil {
		return err
	}
	tag, err := parseRef(*ref)
	if err != nil {
		return err
	}
	if *out == "" {
		return usagef("build needs -out")
	}
	g, err := newGoTool(os.Environ())
	if err != nil {
		return err
	}
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	repo, err := g.git(wd, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	return build(buildOpts{repo: repo, tag: tag, out: *out, goVersion: pinnedGo, tool: g, log: stdout})
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
