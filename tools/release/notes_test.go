package main

import (
	"os"
	"strings"
	"testing"
)

const sampleChangelog = `# Changelog

Notable changes.

## [Unreleased]

### Added

- Something unreleased.

## [1.2.30] - 2026-02-01

- Not this one.

## [1.2.3] - 2026-01-02

The release, with [design 0011](docs/design/0011-windows-platform.md),
[the guide](./docs/WINDOWS.md#install "Install"), a [section](#upgrading),
an [external page](https://example.com/page), an ![image](docs/a.png), and a
[reference][ref].

### Upgrading

- Run ` + "`cuttle check`" + `.

[ref]: docs/README.md

## [1.2.2] - 2025-12-01

- The last section.

[1.2.3]: https://github.com/neutrospec/cuttle/compare/v1.2.2...v1.2.3
[1.2.2]: https://github.com/neutrospec/cuttle/releases/tag/v1.2.2
`

// TestReleaseNotes checks tools/release notes (H15): the section of the
// version without its heading, relative links rewritten to the tag,
// absolute ones kept, the Windows paragraph appended, the changelog's own
// version links left out of the last section, and a failure for a
// missing version, an empty section, and a link that leaves the
// repository.
func TestReleaseNotes(t *testing.T) {
	got, err := releaseNotes([]byte(sampleChangelog), "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	blob := "https://github.com/neutrospec/cuttle/blob/v1.2.3/"
	want := "The release, with [design 0011](" + blob + "docs/design/0011-windows-platform.md),\n" +
		"[the guide](" + blob + `docs/WINDOWS.md#install "Install"), a [section](` + blob + "CHANGELOG.md#upgrading),\n" +
		"an [external page](https://example.com/page), an ![image](" + blob + "docs/a.png), and a\n" +
		"[reference][ref].\n" +
		"\n" +
		"### Upgrading\n" +
		"\n" +
		"- Run `cuttle check`.\n" +
		"\n" +
		"[ref]: " + blob + "docs/README.md\n" +
		"\n" +
		strings.ReplaceAll(windowsNotes, "X.Y.Z", "1.2.3")
	if string(got) != want {
		t.Errorf("notes:\n%s\nwant:\n%s", got, want)
	}
	for _, w := range []string{
		"## Windows\n",
		"`cuttle-1.2.3-windows-amd64.zip` and `cuttle-1.2.3-windows-arm64.zip`.\n",
		"[Windows guide](https://github.com/neutrospec/cuttle/blob/v1.2.3/docs/WINDOWS.md).\n",
		"`gh attestation verify <zip> --repo neutrospec/cuttle\n--signer-workflow neutrospec/cuttle/.github/workflows/windows-release.yml\n--deny-self-hosted-runners`",
	} {
		if !strings.Contains(string(got), w) {
			t.Errorf("notes lack %q", w)
		}
	}
	if strings.Contains(string(got), "X.Y.Z") {
		t.Error("notes keep the placeholder X.Y.Z")
	}

	last, err := releaseNotes([]byte(sampleChangelog), "1.2.2")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(last), "- The last section.\n\n## Windows\n") {
		t.Errorf("the last section:\n%s", last)
	}

	for _, c := range []struct{ name, changelog, version, want string }{
		{"a missing version", sampleChangelog, "1.2.4", "no section ## [1.2.4]"},
		{"a version prefix only", sampleChangelog, "1.2.0", "no section ## [1.2.0]"},
		{"an empty section", "## [1.0.0] - 2026-01-01\n\n## [0.9.0]\n- x\n", "1.0.0", "is empty"},
		{"two sections", "## [1.0.0]\n- a\n## [1.0.0]\n- b\n", "1.0.0", "two sections"},
		{"a link out of the repository", "## [1.0.0]\n- [x](../other/file.md)\n", "1.0.0", "leaves the repository"},
		{"not a version", sampleChangelog, "v1.2.3", "is not X.Y.Z"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := releaseNotes([]byte(c.changelog), c.version)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v, want an error with %q", err, c.want)
			}
		})
	}
}

// TestRepositoryChangelog checks that the repository's own changelog
// yields notes for every released version.
func TestRepositoryChangelog(t *testing.T) {
	cl, err := os.ReadFile("../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"0.1.0", "0.2.0", "0.3.0", "0.4.0", "0.5.0"} {
		n, err := releaseNotes(cl, v)
		if err != nil {
			t.Errorf("%s: %v", v, err)
			continue
		}
		if strings.Contains(string(n), "](docs/") || strings.Contains(string(n), "["+v+"]:") {
			t.Errorf("%s: a relative link or a version link is left:\n%s", v, n)
		}
	}
}
