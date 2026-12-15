package main

import (
	"bytes"
	"debug/buildinfo"
	"fmt"
	"io"
	"os"
	"regexp"
	"runtime/debug"
	"strings"
	"time"
)

// expect is what verify requires of a binary (design 0011 D13).
type expect struct {
	tag       string // vX.Y.Z, or "" for a snapshot of commit
	commit    string // 40 hex digits
	arch      string
	goVersion string
	// paths are local paths that must not occur in the binary as text,
	// by the name verify reports, such as "HOME".
	paths map[string]string
}

// archLevel is the GOAMD64 or GOARM64 setting of a release build.
var archLevel = map[string][2]string{
	"amd64": {"GOAMD64", "v1"},
	"arm64": {"GOARM64", "v8.0"},
}

// absent are build settings that a release build never records: flags
// and experiments that change the code, and -ldflags, which -trimpath
// already leaves out (go.dev/issue/52372).
var absent = []string{
	"-asan", "-asmflags", "-cover", "-gccgoflags", "-gcflags", "-ldflags", "-msan", "-race", "-tags",
	"GOEXPERIMENT", "GOFIPS140",
}

// pseudoRE matches a Go pseudo-version and captures its UTC time and its
// 12 hex digits of the commit (go.dev/ref/mod#pseudo-versions).
var pseudoRE = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+-(?:(?:[0-9A-Za-z-]+\.)*0\.)?([0-9]{14})-([0-9a-f]{12})$`)

// checkInfo returns every way in which bi differs from a release build of
// e: Main.Version the tag, or for a snapshot a pseudo-version of the
// commit or the release version of a tag at it; vcs.revision the commit; vcs.modified false; -trimpath;
// CGO_ENABLED=0; GOOS=windows; the architecture and its level; the pinned
// Go version; cuttle's own main package; and no setting of absent.
func checkInfo(bi *debug.BuildInfo, e expect) []string {
	var p []string
	add := func(format string, args ...any) { p = append(p, fmt.Sprintf(format, args...)) }
	if bi.GoVersion != e.goVersion {
		add("built with %s, not %s", bi.GoVersion, e.goVersion)
	}
	if bi.Path != module+"/cmd/cuttle" || bi.Main.Path != module {
		add("main package %s of module %s, not %s/cmd/cuttle", bi.Path, bi.Main.Path, module)
	}
	set := map[string]string{}
	for _, s := range bi.Settings {
		set[s.Key] = s.Value
	}
	want := func(key, value string) {
		if v, ok := set[key]; !ok {
			add("no %s setting, want %s", key, value)
		} else if v != value {
			add("%s=%s, want %s", key, v, value)
		}
	}
	want("-buildmode", "exe")
	want("-compiler", "gc")
	want("-trimpath", "true")
	want("CGO_ENABLED", "0")
	want("GOOS", "windows")
	want("GOARCH", e.arch)
	if lv, ok := archLevel[e.arch]; ok {
		want(lv[0], lv[1])
	}
	want("vcs", "git")
	want("vcs.revision", e.commit)
	want("vcs.modified", "false")
	for _, k := range absent {
		if v, ok := set[k]; ok {
			add("has the setting %s=%s", k, v)
		}
	}
	switch {
	case e.tag != "":
		if bi.Main.Version != e.tag {
			add("Main.Version %s, not the tag %s", bi.Main.Version, e.tag)
		}
	case tagRE.MatchString(bi.Main.Version):
		// A snapshot of a commit that a release tag points at: Go stamps
		// that tag, and vcs.revision and vcs.modified show the commit.
	default:
		m := pseudoRE.FindStringSubmatch(bi.Main.Version)
		vt, err := time.Parse(time.RFC3339, set["vcs.time"])
		switch {
		case m == nil:
			add("Main.Version %s, not a pseudo-version", bi.Main.Version)
		case len(e.commit) < 12 || m[2] != e.commit[:12]:
			add("Main.Version %s, not a pseudo-version of %s", bi.Main.Version, e.commit)
		case err != nil || m[1] != vt.UTC().Format("20060102150405"):
			add("Main.Version %s does not carry vcs.time %s", bi.Main.Version, set["vcs.time"])
		}
	}
	return p
}

// verifyBinary checks the binary at path against e and that it contains
// none of e.paths as text.
func verifyBinary(path string, e expect) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	bi, err := buildinfo.Read(bytes.NewReader(data))
	if err != nil {
		return findingf("%s has no Go build information: %v", path, err)
	}
	p := checkInfo(bi, e)
	for _, name := range sortedKeys(e.paths) {
		if bytes.Contains(data, []byte(e.paths[name])) {
			p = append(p, "contains the path of "+name)
		}
	}
	if len(p) > 0 {
		return findingf("%s is not a release build of %s:\n  %s", path, refName(e.tag), strings.Join(p, "\n  "))
	}
	return nil
}

func refName(tag string) string {
	if tag == "" {
		return "a snapshot"
	}
	return tag
}

// localPaths are the paths of this machine that a binary built here must
// not contain: the working directory and the checkout, HOME, and Go's
// GOROOT, GOPATH entries, GOMODCACHE, and GOCACHE. A value that is empty
// or the root is skipped.
func localPaths(g *goTool, dirs map[string]string) (map[string]string, error) {
	out := map[string]string{}
	for k, v := range dirs {
		out[k] = v
	}
	if h, ok := g.lookup("HOME"); ok {
		out["HOME"] = h
	}
	vals, err := g.goEnv("GOROOT", "GOPATH", "GOMODCACHE", "GOCACHE")
	if err != nil {
		return nil, err
	}
	for k, v := range vals {
		if k == "GOPATH" {
			for i, p := range strings.Split(v, string(os.PathListSeparator)) {
				out[fmt.Sprintf("GOPATH entry %d", i+1)] = p
			}
			continue
		}
		out[k] = v
	}
	for k, v := range out {
		if v == "" || v == "/" || v == `\` {
			delete(out, k)
		}
	}
	return out, nil
}

func cmdVerify(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("verify")
	ref := fs.String("ref", "", "the tag vX.Y.Z, or main for a snapshot")
	commit := fs.String("commit", "", "the commit the binary was built from, 40 hex digits")
	arch := fs.String("arch", "", "amd64 or arm64")
	goVersion := fs.String("go", pinnedGo, "the toolchain goX.Y.Z that the tag pins, which built the binary")
	if err := parseFlags(fs, args, 1); err != nil {
		return err
	}
	if !goVersionRE.MatchString(*goVersion) {
		return usagef("-go must be a Go release goX.Y.Z, not %q", *goVersion)
	}
	tag, err := parseRef(*ref)
	if err != nil {
		return err
	}
	if !commitRE.MatchString(*commit) {
		return usagef("-commit must be 40 hex digits, not %q", *commit)
	}
	if _, ok := archLevel[*arch]; !ok {
		return usagef("-arch must be amd64 or arm64, not %q", *arch)
	}
	g, err := newGoTool(os.Environ())
	if err != nil {
		return err
	}
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	paths, err := localPaths(g, map[string]string{"the working directory": wd})
	if err != nil {
		return err
	}
	e := expect{tag: tag, commit: *commit, arch: *arch, goVersion: *goVersion, paths: paths}
	if err := verifyBinary(fs.Arg(0), e); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "verified %s: %s, %s, windows/%s, %s, no local path\n",
		fs.Arg(0), refName(tag), *commit, *arch, *goVersion)
	return nil
}
