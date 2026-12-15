package scripts

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// releasePattern matches only the texts that the cases plant.
const releasePattern = "fixture-secret-[0-9]+"

// gitIdentity makes the fixture's commits and tags reproducible.
var gitIdentity = []string{
	"GIT_AUTHOR_NAME=Example", "GIT_AUTHOR_EMAIL=example@example.com",
	"GIT_COMMITTER_NAME=Example", "GIT_COMMITTER_EMAIL=example@example.com",
	"GIT_AUTHOR_DATE=2026-01-02T03:04:05Z", "GIT_COMMITTER_DATE=2026-01-02T03:04:05Z",
}

// releaseEnv is the fixture of TestReleaseAssetCheck: a Git repository
// with a fixture cuttle module and a copy of tools/release that pins the
// test's own Go, an origin, the tags v1.2.3 and v1.2.4 on main, v1.2.5
// beside main, v1.2.6, which origin has at another commit, and v1.2.7 on
// main, whose tools/release pins no Go release.
type releaseEnv struct {
	*scanEnv
	repoRoot     string // this checkout
	tree, origin string
	commits      map[string]string // tag to commit
	goVersion    string            // the fixture's pin, runtime.Version()
	pinLine      string            // the pinnedGo line of this checkout's tools/release
}

// pinRE finds the pin of tools/release/main.go.
var pinRE = regexp.MustCompile(`pinnedGo\s*=\s*"go[0-9.]+"`)

func newReleaseEnv(t *testing.T) *releaseEnv {
	t.Helper()
	e := newScanEnv(t)
	// The fixture's tools/release pins this Go, so that the test runs with
	// any local Go; the asset check reads the pin from the tag.
	goVersion := releaseGo(t)
	src, err := os.ReadFile("../tools/release/main.go")
	if err != nil {
		t.Fatal(err)
	}
	pins := pinRE.FindAll(src, -1)
	if len(pins) != 1 {
		t.Fatalf("tools/release/main.go has %d pinnedGo lines", len(pins))
	}
	// With GOPROXY=off, which the tests use, go reuses the version that it
	// stamped for a commit in GOMODCACHE, and the fixture's commits have
	// fixed hashes, so the fixture gets its own module cache; the fixture
	// module needs no module.
	e.env = append(e.env, "GOMODCACHE="+filepath.Join(e.root, "modcache"))
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	r := &releaseEnv{scanEnv: e, repoRoot: root, tree: filepath.Join(e.root, "rtree"),
		origin: filepath.Join(e.root, "origin.git"), commits: map[string]string{},
		goVersion: goVersion, pinLine: string(pins[0])}

	files := map[string]string{
		"go.mod":             "module github.com/neutrospec/cuttle\n\ngo 1.26\n",
		"go.sum":             "",
		"cmd/cuttle/main.go": "package main\n\nimport \"fmt\"\n\nvar version = \"dev\"\n\nfunc main() { fmt.Println(\"cuttle\", version) }\n",
		"LICENSE":            "MIT License\n\nfixture\n",
		"CHANGELOG.md": "# Changelog\n\n## [1.2.6] - 2026-01-05\n\n- Moved.\n\n## [1.2.5] - 2026-01-04\n\n- Beside main.\n\n" +
			"## [1.2.4] - 2026-01-03\n\n- A planted text.\n\n## [1.2.3] - 2026-01-02\n\n- The [guide](docs/WINDOWS.md).\n",
	}
	for name, content := range releaseSources(t, root) {
		files["tools/release/"+name] = content
	}
	files["tools/release/main.go"] = strings.Replace(files["tools/release/main.go"], r.pinLine, `pinnedGo = "`+goVersion+`"`, 1)
	for p, c := range files {
		r.write(p, c)
	}
	r.git("init", "-q", "-b", "main")
	r.commit("v1.2.3")
	// v1.2.4 plants a text that the pattern matches in the binary but not
	// in the tree, where its halves stand apart.
	r.write("cmd/cuttle/main.go", "package main\n\nimport \"fmt\"\n\nvar version = \"dev\"\n\n"+
		"func main() { fmt.Println(\"cuttle\", version, \"fixture-\"+\"secret-5678!\") }\n")
	r.commit("v1.2.4")
	r.write("tools/release/main.go", strings.Replace(files["tools/release/main.go"], `pinnedGo = "`+goVersion+`"`, `pinnedGo = "go1.27"`, 1))
	r.commit("v1.2.7")
	r.git("checkout", "-q", "-b", "side", r.commits["v1.2.3"])
	r.write("SIDE", "beside main\n")
	r.commit("v1.2.5")
	r.git("checkout", "-q", "main")
	r.git("tag", "-a", "-m", "v1.2.6", "v1.2.6", r.commits["v1.2.3"])
	r.run(r.root, nil, "git", "init", "-q", "--bare", "-b", "main", r.origin)
	r.git("remote", "add", "origin", r.origin)
	r.git("push", "-q", "origin", "main", "v1.2.3", "v1.2.4", "v1.2.5", "v1.2.6", "v1.2.7")
	// Moved to a commit without another release tag: go stamps the
	// highest of the tags at HEAD.
	r.git("tag", "-f", "-a", "-m", "v1.2.6", "v1.2.6", r.commits["v1.2.5"])
	return r
}

// releaseSources returns the files of tools/release without its tests.
func releaseSources(t *testing.T, root string) map[string]string {
	t.Helper()
	dir := filepath.Join(root, "tools", "release")
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range ents {
		if strings.HasSuffix(f.Name(), ".go") && !strings.HasSuffix(f.Name(), "_test.go") {
			b, err := os.ReadFile(filepath.Join(dir, f.Name()))
			if err != nil {
				t.Fatal(err)
			}
			out[f.Name()] = string(b)
		}
	}
	return out
}

func (r *releaseEnv) write(p, c string) {
	r.t.Helper()
	full := filepath.Join(r.tree, filepath.FromSlash(p))
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(c), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func (r *releaseEnv) git(args ...string) string {
	r.t.Helper()
	return strings.TrimSpace(r.run(r.tree, gitIdentity, "git", args...))
}

func (r *releaseEnv) commit(tag string) {
	r.t.Helper()
	r.git("add", "-A")
	r.git("commit", "-q", "-m", tag)
	r.git("tag", "-a", "-m", tag, tag)
	r.commits[tag] = r.git("rev-parse", "HEAD")
}

// build runs the fixture's tools/release build at ref in tree into a new
// directory, as the workflow does, and returns the directory.
func (r *releaseEnv) build(tree, ref, name string, extra []string) string {
	r.t.Helper()
	out := filepath.Join(r.root, name)
	r.run(tree, extra, r.goBin, "run", "./tools/release", "build", "-ref", ref, "-out", out)
	return out
}

// check runs script, or the real asset check when script is "", in dir
// with the fixture pattern, no accepted text, and extra.
func (r *releaseEnv) check(script, dir string, extra []string, args ...string) scanResult {
	r.t.Helper()
	if script == "" {
		script = filepath.Join(r.repoRoot, "scripts", "release-asset-check")
	}
	cmd := exec.Command("sh", append([]string{script}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(append(append([]string(nil), r.env...),
		"CUTTLE_PUBLISH_SCAN_PATTERNS="+releasePattern, "CUTTLE_RELEASE_ACCEPTED_TEXTS="), extra...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		code = ee.ExitCode()
	case err != nil:
		r.t.Fatal(err)
	}
	return scanResult{code, stdout.String(), stderr.String()}
}

// scratch writes a checkout-shaped copy of the asset check with old
// replaced by new (scratchWith).
func (r *releaseEnv) scratch(name, old, new string) string {
	r.t.Helper()
	return r.scratchWith(name, map[string][2]string{"scripts/release-asset-check": {old, new}})
}

// scratchWith writes a checkout-shaped copy of the asset check beside
// copies of go.mod, go.sum, tools/release, scripts/binary-scan, and
// scripts/go-toolchain, which the script finds from its own path, with
// the old text of each edited file replaced by the new one, and returns
// the copy of the script; it fails when an old text does not occur
// exactly once.
func (r *releaseEnv) scratchWith(name string, edits map[string][2]string) string {
	r.t.Helper()
	dir := filepath.Join(r.root, "scratch-"+name)
	copies := []string{"go.mod", "go.sum", "scripts/binary-scan", "scripts/go-toolchain", "scripts/release-asset-check"}
	for p := range releaseSources(r.t, r.repoRoot) {
		copies = append(copies, "tools/release/"+p)
	}
	for _, p := range copies {
		b, err := os.ReadFile(filepath.Join(r.repoRoot, filepath.FromSlash(p)))
		if err != nil {
			r.t.Fatal(err)
		}
		if e, ok := edits[p]; ok {
			if n := strings.Count(string(b), e[0]); n != 1 {
				r.t.Fatalf("scratch %s: %q occurs %d times in %s", name, e[0], n, p)
			}
			b = []byte(strings.Replace(string(b), e[0], e[1], 1))
			delete(edits, p)
		}
		writeFile(r.t, filepath.Join(dir, filepath.FromSlash(p)), b)
	}
	if len(edits) != 0 {
		r.t.Fatalf("scratch %s: no copy of %v", name, edits)
	}
	return filepath.Join(dir, "scripts", "release-asset-check")
}

func writeFile(t *testing.T, p string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o700); err != nil {
		t.Fatal(err)
	}
}

func copyDir(t *testing.T, src, dst string) string {
	t.Helper()
	ents, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		b, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(dst, e.Name()), b)
	}
	return dst
}

type zipEntry struct {
	name string
	data []byte
}

func readZip(t *testing.T, p string) []zipEntry {
	t.Helper()
	zr, err := zip.OpenReader(p)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	var out []zipEntry
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, zipEntry{f.Name, b})
	}
	return out
}

// rezip rewrites the zip at p with its entries changed by mutate.
func rezip(t *testing.T, p string, mutate func([]zipEntry) []zipEntry) {
	t.Helper()
	entries := mutate(readZip(t, p))
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, e := range entries {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: e.name, Method: zip.Deflate, Modified: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)})
		if err != nil {
			t.Fatal(err)
		}
		w.Write(e.data)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	writeFile(t, p, b.Bytes())
}

func sha(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// resum rewrites SHA256SUMS in dir for the two zips of version.
func resum(t *testing.T, dir, version string) {
	t.Helper()
	var b strings.Builder
	for _, arch := range []string{"amd64", "arm64"} {
		z := "cuttle-" + version + "-windows-" + arch + ".zip"
		fmt.Fprintf(&b, "%s  %s\n", sha(t, filepath.Join(dir, z)), z)
	}
	writeFile(t, filepath.Join(dir, "SHA256SUMS"), []byte(b.String()))
}

// ghDir writes the files that the fake gh serves: the releases listing,
// each asset, and the status of gh attestation verify.
func (r *releaseEnv) ghDir(name string, releases []map[string]any, assets string, attest int) string {
	r.t.Helper()
	dir := filepath.Join(r.root, "gh-"+name)
	if releases != nil {
		b, err := json.Marshal(releases)
		if err != nil {
			r.t.Fatal(err)
		}
		writeFile(r.t, filepath.Join(dir, "releases.json"), b)
	}
	for i, n := range assetNames("1.2.3") {
		b, err := os.ReadFile(filepath.Join(assets, n))
		if err != nil {
			r.t.Fatal(err)
		}
		writeFile(r.t, filepath.Join(dir, fmt.Sprintf("asset-%d", 91+i)), b)
	}
	writeFile(r.t, filepath.Join(dir, "attest-status"), []byte(fmt.Sprintf("%d\n", attest)))
	return dir
}

func assetNames(version string) []string {
	return []string{"cuttle-" + version + "-windows-amd64.zip", "cuttle-" + version + "-windows-arm64.zip", "SHA256SUMS"}
}

// draft is the releases API object of a draft of v1.2.3 with the assets
// in dir.
func (r *releaseEnv) draft(dir string) map[string]any {
	r.t.Helper()
	notes, err := os.ReadFile(filepath.Join(dir, "notes.md"))
	if err != nil {
		r.t.Fatal(err)
	}
	var assets []any
	for i, n := range assetNames("1.2.3") {
		assets = append(assets, map[string]any{"id": 91 + i, "name": n, "state": "uploaded", "digest": "sha256:" + sha(r.t, filepath.Join(dir, n))})
	}
	return map[string]any{"id": 9, "tag_name": "v1.2.3", "name": "cuttle 1.2.3", "body": string(notes),
		"draft": true, "prerelease": false, "assets": assets}
}

const fakeGH = `#!/bin/sh
# A fake gh for TestReleaseAssetCheck that serves the files of $FAKE_GH_DIR.
set -eu
printf '%s\n' "$*" >>"$FAKE_GH_DIR/calls"
if [ "$#" -eq 3 ] && [ "$1 $2 $3" = "api --paginate repos/neutrospec/cuttle/releases" ]; then
	exec cat "$FAKE_GH_DIR/releases.json"
fi
if [ "$#" -eq 4 ] && [ "$1 $2 $3" = "api -H Accept: application/octet-stream" ]; then
	case $4 in
	repos/neutrospec/cuttle/releases/assets/*) exec cat "$FAKE_GH_DIR/asset-${4##*/}" ;;
	esac
fi
if [ "$1 $2" = "attestation verify" ]; then
	exit "$(cat "$FAKE_GH_DIR/attest-status")"
fi
echo "fake gh: unexpected arguments: $*" >&2
exit 3
`

// TestReleaseAssetCheck checks scripts/release-asset-check (H16) with a
// fixture repository, assets that tools/release built, fixture patterns,
// and a fake gh; it never reads .env. The check passes on the assets of a
// clean tag, offline and for a draft and a published release, with the
// toolchain that the tag pins, from the go on PATH or fetched (with the
// fake go of TestGoToolchain), and finds
// a planted match in README.txt and in the body, an extra asset, a wrong
// SHA256SUMS line, an extra zip entry, a LICENSE other than the tag's, a
// binary built before the tag, a binary with a planted text that the
// baseline lacks, a tag beside main or moved after its push, a published
// release where a draft is expected, two releases, a wrong digest, a
// published SHA256SUMS other than the kept one, and a failing
// attestation. Every setup error exits 2 without the pass line, among
// them a tag without a pin and a fetch without checksum verification.
func TestReleaseAssetCheck(t *testing.T) {
	r := newReleaseEnv(t)
	r.git("checkout", "-q", "--detach", "v1.2.3")
	a123 := r.build(r.tree, "v1.2.3", "assets-v1.2.3", nil)
	r.git("checkout", "-q", "--detach", "v1.2.4")
	a124 := r.build(r.tree, "v1.2.4", "assets-v1.2.4", nil)
	r.git("checkout", "-q", "main")
	pass := "release asset check: pass\n"

	t.Run("the assets of a clean tag", func(t *testing.T) {
		res := r.check("", r.cwd, nil, "--show", "--dir", a123, "v1.2.3", r.tree)
		if res.code != 0 || !strings.HasSuffix(res.stdout, pass) || res.stderr != "" {
			t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", res.code, res.stdout, res.stderr)
		}
		for _, w := range []string{
			"tag: v1.2.3 is " + r.commits["v1.2.3"] + ", on origin and an ancestor of origin's main\n",
			"toolchain: " + r.goVersion + ", pinned at v1.2.3, the go on PATH\n",
			", windows/arm64, " + r.goVersion + ", no local path\n",
			"text scan: 0 matching lines in 10 inputs\n",
			"binary scan (amd64): distinct texts: binary 0, baseline 0, new 0",
			"binary scan (arm64): distinct texts:",
			"reproduce (amd64): cuttle.exe identical, zip identical\n",
			"reproduce (arm64): cuttle.exe identical, zip identical\n",
		} {
			if !strings.Contains(res.stdout, w) {
				t.Errorf("stdout lacks %q:\n%s", w, res.stdout)
			}
		}
		if strings.Contains(res.stdout, "attestation") {
			t.Error("the offline check ran gh attestation verify")
		}
		if q := r.check("", r.cwd, nil, "--dir", a123, "v1.2.3", r.tree); q.code != 0 || q.stderr != "" {
			t.Errorf("without --show: exit %d, stderr %q", q.code, q.stderr)
		}
	})

	type finding struct {
		name   string
		dir    func(t *testing.T) string
		tag    string
		extra  []string
		stdout string // in stdout, or "" for none
		stderr string // in stderr
	}
	edit := func(src string, f func(t *testing.T, dir string)) func(t *testing.T) string {
		return func(t *testing.T) string {
			dir := copyDir(t, src, filepath.Join(t.TempDir(), "assets"))
			f(t, dir)
			return dir
		}
	}
	zip123 := func(arch string) string { return "cuttle-1.2.3-windows-" + arch + ".zip" }
	findings := []finding{
		{name: "a planted text in README.txt", tag: "v1.2.3", dir: edit(a123, func(t *testing.T, dir string) {
			rezip(t, filepath.Join(dir, zip123("amd64")), func(e []zipEntry) []zipEntry {
				e[2].data = append(e[2].data, "fixture-secret-1234\n"...)
				return e
			})
			resum(t, dir, "1.2.3")
		}), stdout: "text scan: README.txt (amd64): 1\n", stderr: "step 5, the text scan found 1 matching lines"},
		{name: "a planted text in the body", tag: "v1.2.3", dir: edit(a123, func(t *testing.T, dir string) {
			b, _ := os.ReadFile(filepath.Join(dir, "notes.md"))
			writeFile(t, filepath.Join(dir, "notes.md"), append(b, "See fixture-secret-99.\n"...))
		}), stdout: "text scan: body: 1\n", stderr: "step 5, the text scan found 1 matching lines"},
		{name: "an extra asset", tag: "v1.2.3", dir: edit(a123, func(t *testing.T, dir string) {
			writeFile(t, filepath.Join(dir, "cuttle.exe"), []byte("x"))
		}), stderr: `unexpected ["cuttle.exe"]`},
		{name: "a wrong SHA256SUMS line", tag: "v1.2.3", dir: edit(a123, func(t *testing.T, dir string) {
			p := filepath.Join(dir, "SHA256SUMS")
			b, _ := os.ReadFile(p)
			h := sha(t, filepath.Join(dir, zip123("arm64")))
			writeFile(t, p, bytes.Replace(b, []byte(h), []byte(strings.Repeat("0", 64)), 1))
		}), stderr: "SHA256SUMS does not list the zips: line 2"},
		{name: "an extra zip entry", tag: "v1.2.3", dir: edit(a123, func(t *testing.T, dir string) {
			rezip(t, filepath.Join(dir, zip123("arm64")), func(e []zipEntry) []zipEntry { return append(e, zipEntry{"extra.txt", []byte("x")}) })
			resum(t, dir, "1.2.3")
		}), stderr: `has the entries ["cuttle.exe" "LICENSE" "README.txt" "extra.txt"]`},
		{name: "a LICENSE other than the tag's", tag: "v1.2.3", dir: edit(a123, func(t *testing.T, dir string) {
			rezip(t, filepath.Join(dir, zip123("amd64")), func(e []zipEntry) []zipEntry { e[1].data = []byte("Other licence\n"); return e })
			resum(t, dir, "1.2.3")
		}), stderr: "LICENSE in the amd64 zip is not the one at v1.2.3"},
		{name: "a binary built before the tag", tag: "v1.2.3", dir: func(t *testing.T) string {
			// A clone without tags: Main.Version is a pseudo-version.
			clone := filepath.Join(t.TempDir(), "notag")
			r.run(r.root, nil, "git", "clone", "-q", "--no-tags", r.tree, clone)
			r.run(clone, nil, "git", "checkout", "-q", "--detach", r.commits["v1.2.3"])
			snap := r.build(clone, "main", "snapshot", []string{"GOMODCACHE=" + filepath.Join(t.TempDir(), "modcache")})
			dir := filepath.Join(t.TempDir(), "assets")
			v := "snapshot-" + r.commits["v1.2.3"][:12]
			for _, arch := range []string{"amd64", "arm64"} {
				b, _ := os.ReadFile(filepath.Join(snap, "cuttle-"+v+"-windows-"+arch+".zip"))
				writeFile(t, filepath.Join(dir, zip123(arch)), b)
			}
			b, _ := os.ReadFile(filepath.Join(a123, "notes.md"))
			writeFile(t, filepath.Join(dir, "notes.md"), b)
			resum(t, dir, "1.2.3")
			return dir
		}, stderr: "Main.Version v0.0.0-20260102030405-" + r.commits["v1.2.3"][:12] + ", not the tag v1.2.3"},
		{name: "a binary with a planted text that the baseline lacks", tag: "v1.2.4", dir: func(*testing.T) string { return a124 },
			stdout: "binary scan (amd64): distinct texts: binary 1, baseline 0, new 1, accepted 0, unexplained 1, in the tree 0\n",
			stderr: "step 6, the binary scan of the amd64 binary has a finding"},
		{name: "a tag beside main", tag: "v1.2.5", dir: func(*testing.T) string { return a123 },
			stderr: "v1.2.5 (" + r.commits["v1.2.5"] + ") is not an ancestor of origin's main"},
		{name: "a tag moved after its push", tag: "v1.2.6", dir: func(*testing.T) string { return a123 },
			stderr: "origin's v1.2.6 is " + r.commits["v1.2.3"] + ", not " + r.commits["v1.2.5"] + " as here"},
	}
	for _, c := range findings {
		t.Run(c.name, func(t *testing.T) {
			res := r.check("", r.cwd, c.extra, "--dir", c.dir(t), c.tag, r.tree)
			if res.code != 1 || !strings.Contains(res.stderr, c.stderr) || !strings.Contains(res.stdout, c.stdout) || strings.Contains(res.stdout, pass) {
				t.Errorf("exit %d, want 1 with %q and %q\nstdout:\n%s\nstderr:\n%s", res.code, c.stdout, c.stderr, res.stdout, res.stderr)
			}
		})
	}

	t.Run("an accepted planted text outside the tree", func(t *testing.T) {
		res := r.check("", r.cwd, []string{"CUTTLE_RELEASE_ACCEPTED_TEXTS=Fixture-Secret-5678"}, "--dir", a124, "v1.2.4", r.tree)
		if res.code != 0 || !strings.Contains(res.stdout, "new 1, accepted 1, unexplained 0, in the tree 0") || !strings.HasSuffix(res.stdout, pass) {
			t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", res.code, res.stdout, res.stderr)
		}
	})

	// The toolchain is the one that the tag pins, not the one that the
	// script's own tools/release pins.
	t.Run("the toolchain pinned at the tag", func(t *testing.T) {
		s := r.scratchWith("own-pin", map[string][2]string{"tools/release/main.go": {r.pinLine, `pinnedGo = "go0.0.1"`}})
		res := r.check(s, r.cwd, nil, "--dir", a123, "v1.2.3", r.tree)
		if res.code != 0 || !strings.HasSuffix(res.stdout, pass) ||
			!strings.Contains(res.stdout, "toolchain: "+r.goVersion+", pinned at v1.2.3, the go on PATH\n") ||
			!strings.Contains(res.stdout, ", windows/amd64, "+r.goVersion+", no local path\n") {
			t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", res.code, res.stdout, res.stderr)
		}
	})
	t.Run("another go on PATH", func(t *testing.T) {
		f := newFakeGo(t, t.TempDir(), "go0.0.1")
		res := r.check("", r.cwd, f.env, "--dir", a123, "v1.2.3", r.tree)
		if res.code != 0 || !strings.HasSuffix(res.stdout, pass) {
			t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", res.code, res.stdout, res.stderr)
		}
		for _, w := range []string{
			"toolchain: " + r.goVersion + ", pinned at v1.2.3, fetched by the go command (go on PATH: go0.0.1)\n",
			"binary scan (arm64): toolchain: " + r.goVersion + ", the go on PATH\n",
			"reproduce (amd64): cuttle.exe identical, zip identical\n",
		} {
			if !strings.Contains(res.stdout, w) {
				t.Errorf("stdout lacks %q:\n%s", w, res.stdout)
			}
		}
		if got := f.fetches(t); strings.Join(got, "\n") != r.goVersion+" env GOROOT" {
			t.Errorf("fetches %q", got)
		}
	})

	t.Run("--show prints the planted text", func(t *testing.T) {
		dir := findings[0].dir(t)
		res := r.check("", r.cwd, nil, "--show", "--dir", dir, "v1.2.3", r.tree)
		if res.code != 1 || !strings.Contains(res.stderr, "README.txt (amd64): fixture-secret-1234\n") {
			t.Errorf("exit %d, stderr %q", res.code, res.stderr)
		}
		if q := r.check("", r.cwd, nil, "--dir", dir, "v1.2.3", r.tree); strings.Contains(q.stderr, "fixture-secret") || strings.Contains(q.stdout, "fixture-secret") {
			t.Errorf("without --show the output names the text: %q %q", q.stdout, q.stderr)
		}
	})

	// The draft and published modes run in the fixture repository with a
	// fake gh.
	ghBin := filepath.Join(r.root, "fakegh", "gh")
	writeFile(t, ghBin, []byte(fakeGH))
	gh := func(dir string) []string { return []string{"CUTTLE_GH=" + ghBin, "FAKE_GH_DIR=" + dir} }
	sums123, err := os.ReadFile(filepath.Join(a123, "SHA256SUMS"))
	if err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(r.root, "kept-SHA256SUMS")
	writeFile(t, kept, sums123)
	other := filepath.Join(r.root, "other-SHA256SUMS")
	writeFile(t, other, bytes.Replace(sums123, sums123[:8], []byte("00000000"), 1))
	published := r.draft(a123)
	published["draft"] = false
	published["immutable"] = true

	t.Run("a draft", func(t *testing.T) {
		dir := r.ghDir("draft", []map[string]any{r.draft(a123)}, a123, 0)
		res := r.check("", r.tree, gh(dir), "v1.2.3")
		if res.code != 0 || !strings.HasSuffix(res.stdout, "SHA256SUMS of the draft, to keep:\n"+string(sums123)+pass) || res.stderr != "" {
			t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", res.code, res.stdout, res.stderr)
		}
		source := "refs/tags/v1.2.3 at " + r.commits["v1.2.3"]
		for _, w := range []string{"release 9 for v1.2.3: draft, immutable unknown",
			"attestation: cuttle-1.2.3-windows-arm64.zip verified, built from " + source + "\n",
			"reproduce (arm64): cuttle.exe identical, zip identical\n"} {
			if !strings.Contains(res.stdout, w) {
				t.Errorf("stdout lacks %q", w)
			}
		}
		// The attestation must name the workflow, a GitHub-hosted runner,
		// and the tag at its commit.
		calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
		for _, z := range []string{zip123("amd64"), zip123("arm64")} {
			w := "/assets/" + z + " --repo neutrospec/cuttle --signer-workflow neutrospec/cuttle/.github/workflows/windows-release.yml" +
				" --deny-self-hosted-runners --source-ref refs/tags/v1.2.3 --source-digest " + r.commits["v1.2.3"] + "\n"
			if !strings.Contains(string(calls), "attestation verify ") || !strings.Contains(string(calls), w) {
				t.Errorf("gh calls lack %q:\n%s", w, calls)
			}
		}
	})
	t.Run("a draft that a dispatch on main made", func(t *testing.T) {
		dir := r.ghDir("dispatched", []map[string]any{r.draft(a123)}, a123, 0)
		res := r.check("", r.tree, gh(dir), "--dispatched", "v1.2.3")
		if res.code != 0 || !strings.HasSuffix(res.stdout, pass) ||
			!strings.Contains(res.stdout, "attestation: cuttle-1.2.3-windows-amd64.zip verified, built from a dispatch on main\n") {
			t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", res.code, res.stdout, res.stderr)
		}
		calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
		if !strings.Contains(string(calls), " --deny-self-hosted-runners --source-ref refs/heads/main\n") || strings.Contains(string(calls), "--source-digest") {
			t.Errorf("gh calls:\n%s", calls)
		}
	})
	t.Run("a published release with the kept SHA256SUMS", func(t *testing.T) {
		dir := r.ghDir("published", []map[string]any{published}, a123, 0)
		res := r.check("", r.tree, gh(dir), "--published", "v1.2.3", kept)
		if res.code != 0 || !strings.HasSuffix(res.stdout, pass) || !strings.Contains(res.stdout, "SHA256SUMS: equal to "+kept+"\n") ||
			!strings.Contains(res.stdout, "published, immutable true") {
			t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", res.code, res.stdout, res.stderr)
		}
	})

	twoReleases := r.draft(a123)
	twoReleases["id"] = 10
	mutable := r.draft(a123)
	mutable["draft"] = false
	mutable["immutable"] = false
	unknown := r.draft(a123)
	unknown["draft"] = false
	wrongDigest := r.draft(a123)
	wrongDigest["assets"].([]any)[2].(map[string]any)["digest"] = "sha256:" + strings.Repeat("0", 64)
	for _, c := range []struct {
		name     string
		releases []map[string]any
		attest   int
		args     []string
		stderr   string
	}{
		{"a published release where a draft is expected", []map[string]any{published}, 0, []string{"v1.2.3"}, "the release 9 for v1.2.3 is published, not a draft"},
		{"a draft where a published release is expected", []map[string]any{r.draft(a123)}, 0, []string{"--published", "v1.2.3", kept}, "is a draft, not published"},
		{"two releases for the tag", []map[string]any{r.draft(a123), twoReleases}, 0, []string{"v1.2.3"}, "2 releases for v1.2.3 among 2"},
		{"a digest that the release lists wrongly", []map[string]any{wrongDigest}, 0, []string{"v1.2.3"}, "SHA256SUMS has SHA-256"},
		{"a published SHA256SUMS other than the kept one", []map[string]any{published}, 0, []string{"--published", "v1.2.3", other}, "the published SHA256SUMS differs from " + other},
		{"a failing attestation", []map[string]any{r.draft(a123)}, 1, []string{"v1.2.3"}, "step 8, the attestation of cuttle-1.2.3-windows-amd64.zip does not verify for refs/tags/v1.2.3 at " + r.commits["v1.2.3"]},
		{"a published release that is not immutable", []map[string]any{mutable}, 0, []string{"--published", "v1.2.3", kept}, "the published release 9 for v1.2.3 is not immutable"},
	} {
		t.Run(c.name, func(t *testing.T) {
			res := r.check("", r.tree, gh(r.ghDir(strings.ReplaceAll(c.name, " ", "-"), c.releases, a123, c.attest)), c.args...)
			if res.code != 1 || !strings.Contains(res.stderr, c.stderr) || strings.Contains(res.stdout, pass) {
				t.Errorf("exit %d, want 1 with %q\nstdout:\n%s\nstderr:\n%s", res.code, c.stderr, res.stdout, res.stderr)
			}
		})
	}

	// Exit status 2, without the pass line, for each usage and setup error.
	noRelease := r.ghDir("no-listing", nil, a123, 0)
	noField := r.ghDir("no-immutable-field", []map[string]any{unknown}, a123, 0)
	for _, c := range []struct {
		name, script, dir string
		extra             []string
		args              []string
		want              string
	}{
		{"no arguments", "", r.cwd, nil, nil, "usage:"},
		{"--dispatched offline", "", r.cwd, nil, []string{"--dispatched", "--dir", a123, "v1.2.3", r.tree}, "usage:"},
		{"a published release without the immutable field", "", r.tree, gh(noField), []string{"--published", "v1.2.3", kept},
			"has no immutable field"},
		{"not a tag", "", r.cwd, nil, []string{"--dir", a123, "1.2.3", r.tree}, "not a release tag vX.Y.Z"},
		{"a tag with a suffix", "", r.cwd, nil, []string{"--dir", a123, "v1.2.3-rc1", r.tree}, "not a release tag vX.Y.Z"},
		{"an empty pattern", "", r.cwd, []string{"CUTTLE_PUBLISH_SCAN_PATTERNS="}, []string{"--dir", a123, "v1.2.3", r.tree}, "CUTTLE_PUBLISH_SCAN_PATTERNS is empty or unset"},
		{"an invalid pattern", "", r.cwd, []string{"CUTTLE_PUBLISH_SCAN_PATTERNS=(unclosed"}, []string{"--dir", a123, "v1.2.3", r.tree}, "does not compile"},
		{"a missing directory", "", r.cwd, nil, []string{"--dir", filepath.Join(r.root, "absent"), "v1.2.3", r.tree}, "is not a directory"},
		{"a tree that is not a checkout", "", r.cwd, nil, []string{"--dir", a123, "v1.2.3", r.cwd}, "is not a git checkout"},
		{"a tag that is missing here", "", r.cwd, nil, []string{"--dir", a123, "v9.9.9", r.tree}, "no tag v9.9.9"},
		{"a tag whose tools/release pins no Go release", "", r.cwd, nil, []string{"--dir", a123, "v1.2.7", r.tree},
			"tools/release/main.go at v1.2.7 has no pinnedGo goX.Y.Z"},
		{"a fetch without checksum verification", "", r.cwd, append(newFakeGo(t, t.TempDir(), "go0.0.1").env, "GOSUMDB=off"),
			[]string{"--dir", a123, "v1.2.3", r.tree}, "GOSUMDB is off\nrelease-asset-check: cannot get " + r.goVersion + ", the toolchain pinned at v1.2.3\n"},
		{"a missing kept SHA256SUMS", "", r.tree, gh(noRelease), []string{"--published", "v1.2.3", filepath.Join(r.root, "absent")}, "is not a readable, non-empty file"},
		{"an empty kept SHA256SUMS", "", r.tree, gh(noRelease), []string{"--published", "v1.2.3", filepath.Join(r.root, "fakegh", "empty")}, "is not a readable, non-empty file"},
		{"no gh", "", r.tree, []string{"CUTTLE_GH=" + filepath.Join(r.root, "absent-gh")}, []string{"v1.2.3"}, "absent-gh on PATH"},
		{"a failing gh", "", r.tree, gh(noRelease), []string{"v1.2.3"}, "gh api failed for the releases"},
		{"a text-scan grep that exits 2", r.scratch("scan", `"$grep" -a -i -E -e "$p" "$2" >"$d/hits"`, `sh -c 'exit 2' >"$d/hits"`),
			r.cwd, nil, []string{"--dir", a123, "v1.2.3", r.tree}, "grep failed on README.txt (amd64)"},
		{"a binary scan that exits 2", r.scratch("binary-scan", `sh "$root/scripts/binary-scan" $show`, `sh -c 'exit 2' $show`),
			r.cwd, nil, []string{"--dir", a123, "v1.2.3", r.tree}, "the binary scan of the amd64 binary failed"},
		{"a tools/release call that exits 2", r.scratch("verify", `verify -ref "$tag"`, `verify -bogus -ref "$tag"`),
			r.cwd, nil, []string{"--dir", a123, "v1.2.3", r.tree}, "tools/release verify failed in step 3, build info"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.name == "an empty kept SHA256SUMS" {
				writeFile(t, filepath.Join(r.root, "fakegh", "empty"), nil)
			}
			res := r.check(c.script, c.dir, c.extra, c.args...)
			if res.code != 2 || !strings.Contains(res.stderr, c.want) || strings.Contains(res.stdout, pass) {
				t.Errorf("exit %d, want 2 with %q\nstdout:\n%s\nstderr:\n%s", res.code, c.want, res.stdout, res.stderr)
			}
		})
	}

	// The check leaves no temporary directory and no worktree.
	if left, err := os.ReadDir(filepath.Join(r.root, "tmp")); err != nil || len(left) != 0 {
		t.Errorf("left in TMPDIR: %v %v", left, err)
	}
	if wt := r.git("worktree", "list", "--porcelain"); strings.Count(wt, "worktree ") != 1 {
		t.Errorf("worktrees left:\n%s", wt)
	}
}
