package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"strings"
)

// windowsNotes follows the changelog section in the release body (design
// 0011 D13, release notes).
const windowsNotes = "## Windows\n" +
	"\n" +
	"Windows builds for x64 (amd64) and Arm64 are attached:\n" +
	"`cuttle-X.Y.Z-windows-amd64.zip` and `cuttle-X.Y.Z-windows-arm64.zip`.\n" +
	"They need Windows 10 22H2 or Windows 11. Install, start at logon, and\n" +
	"the limits on Windows are in the\n" +
	"[Windows guide](" + repoURL + "/blob/vX.Y.Z/docs/WINDOWS.md).\n" +
	"Interface selection works only on macOS.\n" +
	"\n" +
	"The builds are not code-signed. SmartScreen may warn when a downloaded\n" +
	"file is opened from Explorer, and Windows blocks cuttle where Smart App\n" +
	"Control is on. Check a download with `Get-FileHash -Algorithm SHA256`\n" +
	"against `SHA256SUMS`, or with\n" +
	"`gh attestation verify <zip> --repo neutrospec/cuttle\n" +
	"--signer-workflow neutrospec/cuttle/.github/workflows/windows-release.yml\n" +
	"--deny-self-hosted-runners`, which also checks that the release workflow\n" +
	"built it on GitHub's runners.\n" +
	"\n" +
	"On macOS, `brew upgrade cuttle` installs this version once the tap has\n" +
	"published its bottles.\n"

var (
	// inlineLinkRE matches the destination of an inline link or image,
	// [text](dest) or [text](dest "title").
	inlineLinkRE = regexp.MustCompile(`\]\(([^)\s]+)((?:\s+"[^"]*")?)\)`)
	// refDefRE matches a link reference definition, [label]: dest.
	refDefRE = regexp.MustCompile(`^( {0,3}\[[^\]]+\]:[ \t]*)(\S+)(.*)$`)
	// versionRefRE matches the changelog's own version links at its end.
	versionRefRE = regexp.MustCompile(`^ {0,3}\[(Unreleased|[0-9]+\.[0-9]+\.[0-9]+)\]:`)
	schemeRE     = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)
)

// releaseNotes returns the release body for version from the changelog:
// its "## [version]" section without the heading, with relative links
// rewritten to the tag, followed by the Windows paragraph.
func releaseNotes(changelog []byte, version string) ([]byte, error) {
	if !versionRE.MatchString(version) {
		return nil, fmt.Errorf("version %q is not X.Y.Z", version)
	}
	lines := strings.Split(strings.ReplaceAll(string(changelog), "\r\n", "\n"), "\n")
	head := "## [" + version + "]"
	start := -1
	for i, l := range lines {
		if l == head || strings.HasPrefix(l, head+" ") {
			if start >= 0 {
				return nil, fmt.Errorf("CHANGELOG.md has two sections for %s", version)
			}
			start = i
		}
	}
	if start < 0 {
		return nil, fmt.Errorf("CHANGELOG.md has no section %s", head)
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if strings.HasPrefix(lines[i], "## ") {
			end = i
			break
		}
	}
	body := lines[start+1 : end]
	// The last section runs into the version links at the file's end.
	for len(body) > 0 {
		l := body[len(body)-1]
		if strings.TrimSpace(l) != "" && !versionRefRE.MatchString(l) {
			break
		}
		body = body[:len(body)-1]
	}
	for len(body) > 0 && strings.TrimSpace(body[0]) == "" {
		body = body[1:]
	}
	if len(body) == 0 {
		return nil, fmt.Errorf("the CHANGELOG.md section %s is empty", head)
	}
	tag := "v" + version
	for i, l := range body {
		var err error
		if body[i], err = rewriteLinks(l, tag); err != nil {
			return nil, err
		}
	}
	var b bytes.Buffer
	b.WriteString(strings.Join(body, "\n"))
	b.WriteString("\n\n")
	b.WriteString(strings.ReplaceAll(windowsNotes, "X.Y.Z", version))
	return b.Bytes(), nil
}

// rewriteLinks points the relative links of one changelog line at the
// tag's files on GitHub.
func rewriteLinks(line, tag string) (string, error) {
	var err error
	if m := refDefRE.FindStringSubmatch(line); m != nil {
		dest, e := absolute(m[2], tag)
		if e != nil {
			return "", e
		}
		return m[1] + dest + m[3], nil
	}
	out := inlineLinkRE.ReplaceAllStringFunc(line, func(s string) string {
		m := inlineLinkRE.FindStringSubmatch(s)
		dest, e := absolute(m[1], tag)
		if e != nil && err == nil {
			err = e
		}
		return "](" + dest + m[2] + ")"
	})
	return out, err
}

// absolute rewrites a destination relative to CHANGELOG.md at the
// repository root; absolute URLs stay as they are.
func absolute(dest, tag string) (string, error) {
	base := repoURL + "/blob/" + tag + "/"
	switch {
	case schemeRE.MatchString(dest), strings.HasPrefix(dest, "//"):
		return dest, nil
	case strings.HasPrefix(dest, "#"):
		return base + "CHANGELOG.md" + dest, nil
	}
	p, frag, _ := strings.Cut(dest, "#")
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", fmt.Errorf("the link %q leaves the repository root", dest)
		}
	}
	out := base + strings.TrimPrefix(path.Clean("/"+p), "/")
	if frag != "" {
		out += "#" + frag
	}
	return out, nil
}

func cmdNotes(args []string, stdout io.Writer) error {
	if len(args) != 1 {
		return usagef("notes takes the version X.Y.Z")
	}
	if !versionRE.MatchString(args[0]) {
		return usagef("notes: %q is not X.Y.Z", args[0])
	}
	cl, err := os.ReadFile("CHANGELOG.md")
	if err != nil {
		return err
	}
	notes, err := releaseNotes(cl, args[0])
	if err != nil {
		return err
	}
	_, err = stdout.Write(notes)
	return err
}
