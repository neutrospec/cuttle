// Command release builds and checks the Windows release assets of design
// 0011 D13.
//
//	go run ./tools/release build -ref vX.Y.Z|main -out DIR
//	go run ./tools/release verify -ref vX.Y.Z|main -commit SHA [-go goX.Y.Z] -arch amd64|arm64 CUTTLE.EXE
//	go run ./tools/release notes X.Y.Z
//	go run ./tools/release check-assets -version VERSION [-notes] [-digests FILE] -dir DIR -out DIR
//	go run ./tools/release release -tag vX.Y.Z -state draft|published -dir DIR RELEASES.json
//
// build makes, outside the checkout, the two zips, SHA256SUMS, and for a
// tag the release notes, and checks its own output. verify reads a
// binary's build information; -go names the toolchain that the binary's
// tag pins, by default this one's pinnedGo. notes prints the release body.
// check-assets and release are the parts of scripts/release-asset-check
// that read zip files and JSON.
//
// Exit status: 0 success, 1 a finding, 2 a usage or setup error.
//
// The package uses only the standard library, so that the asset check's
// tests can build it inside a fixture module.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
)

// Fixed names of the release (design 0011 D13).
const (
	// pinnedGo is the toolchain of every release build. The workflows
	// and scripts/release-asset-check read it from this line, so it is
	// the only pin. Before each release tag it moves to the latest patch
	// release of its minor version (design 0011 D13, Toolchain).
	pinnedGo = "go1.27.5"
	module   = "github.com/neutrospec/cuttle"
	repoURL  = "https://github.com/neutrospec/cuttle"
)

var arches = []string{"amd64", "arm64"}

var (
	tagRE     = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)
	versionRE = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	// goVersionRE is a Go release, the form of pinnedGo that the
	// workflows read.
	goVersionRE = regexp.MustCompile(`^go[0-9]+\.[0-9]+\.[0-9]+$`)
	commitRE    = regexp.MustCompile(`^[0-9a-f]{40}$`)
	snapshotRE  = regexp.MustCompile(`^snapshot-[0-9a-f]{12}$`)
)

// finding is an error that means the checked thing is wrong (exit 1),
// rather than that the check could not run (exit 2).
type finding struct{ msg string }

func (f *finding) Error() string { return f.msg }

func findingf(format string, args ...any) error {
	return &finding{fmt.Sprintf(format, args...)}
}

// usageError is a wrong command line (exit 2).
type usageError struct{ msg string }

func (u *usageError) Error() string { return u.msg }

func usagef(format string, args ...any) error {
	return &usageError{fmt.Sprintf(format, args...)}
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

const usage = `usage:
  release build -ref vX.Y.Z|main -out DIR
  release verify -ref vX.Y.Z|main -commit SHA [-go goX.Y.Z] -arch amd64|arm64 CUTTLE.EXE
  release notes X.Y.Z
  release check-assets -version VERSION [-notes] [-digests FILE] -dir DIR -out DIR
  release release -tag vX.Y.Z -state draft|published -dir DIR RELEASES.json`

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	var err error
	switch args[0] {
	case "build":
		err = cmdBuild(args[1:], stdout, stderr)
	case "verify":
		err = cmdVerify(args[1:], stdout, stderr)
	case "notes":
		err = cmdNotes(args[1:], stdout)
	case "check-assets":
		err = cmdCheckAssets(args[1:], stdout)
	case "release":
		err = cmdRelease(args[1:], stdout)
	default:
		err = usagef("unknown command %q", args[0])
	}
	var f *finding
	var u *usageError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &f):
		fmt.Fprintf(stderr, "release %s: %v\n", args[0], err)
		return 1
	case errors.As(err, &u), errors.Is(err, flag.ErrHelp):
		fmt.Fprintf(stderr, "release: %v\n%s\n", err, usage)
		return 2
	default:
		fmt.Fprintf(stderr, "release %s: %v\n", args[0], err)
		return 2
	}
}

// newFlags returns a flag set that reports errors to the caller only.
func newFlags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func parseFlags(fs *flag.FlagSet, args []string, positional int) error {
	if err := fs.Parse(args); err != nil {
		return usagef("%s: %v", fs.Name(), err)
	}
	if fs.NArg() != positional {
		return usagef("%s takes %d argument(s) after its flags, not %d", fs.Name(), positional, fs.NArg())
	}
	return nil
}

// parseRef reads -ref: a release tag, or "main" for a snapshot of HEAD
// (tag "").
func parseRef(s string) (tag string, err error) {
	switch {
	case s == "main":
		return "", nil
	case tagRE.MatchString(s):
		return s, nil
	}
	return "", usagef("-ref must be a tag vX.Y.Z or main, not %q", s)
}

// versionOf is the version in the asset names and cuttle version: X.Y.Z
// for a tag, snapshot-<12 hex digits> for a snapshot (design 0011 D13).
func versionOf(tag, commit string) string {
	if tag != "" {
		return tag[1:]
	}
	return "snapshot-" + commit[:12]
}

func zipName(version, arch string) string {
	return "cuttle-" + version + "-windows-" + arch + ".zip"
}

// readme is the zip's README.txt; linkRef is the tag, or the commit of a
// snapshot, whose guide it links.
func readme(version, arch, linkRef string) []byte {
	return []byte(`cuttle ` + version + ` for Windows (` + arch + `)

cuttle is an explicit HTTP and HTTPS forward proxy with rule-based
routing. Run "cuttle help" for its commands.

Install, start at logon, upgrade, and remove:
` + repoURL + `/blob/` + linkRef + `/docs/WINDOWS.md

This build is not code-signed. Where Smart App Control is on, Windows
blocks it. Check the download against SHA256SUMS on the release page.

LICENSE holds the MIT licence.
`)
}
