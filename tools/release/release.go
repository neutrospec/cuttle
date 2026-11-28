package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ghRelease and ghAsset are the fields of the GitHub releases API that
// the asset check reads.
type ghRelease struct {
	ID         int64     `json:"id"`
	TagName    string    `json:"tag_name"`
	Name       string    `json:"name"`
	Body       string    `json:"body"`
	Draft      bool      `json:"draft"`
	Prerelease bool      `json:"prerelease"`
	Immutable  *bool     `json:"immutable"`
	Assets     []ghAsset `json:"assets"`
}

type ghAsset struct {
	ID     int64   `json:"id"`
	Name   string  `json:"name"`
	State  string  `json:"state"`
	Digest *string `json:"digest"`
}

// readReleases reads the output of gh api --paginate for the releases
// listing: one JSON array, or one per page.
func readReleases(r io.Reader) ([]ghRelease, error) {
	dec := json.NewDecoder(r)
	var all []ghRelease
	pages := 0
	for {
		var page []ghRelease
		err := dec.Decode(&page)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("the releases listing is not a JSON array of releases: %v", err)
		}
		pages++
		all = append(all, page...)
	}
	if pages == 0 {
		return nil, errors.New("the releases listing is empty")
	}
	return all, nil
}

// selectRelease finds the one release for tag in the listing and checks
// it (design 0011 D13, asset check step 1): a draft, or published and
// immutable when draft is false (Q4); not a prerelease; titled
// "cuttle X.Y.Z"; with exactly the two zips and SHA256SUMS, each
// uploaded. A published release whose listing has no immutable field is
// an error rather than a finding: the check cannot tell.
func selectRelease(all []ghRelease, tag string, draft bool) (ghRelease, error) {
	var match []ghRelease
	for _, r := range all {
		if r.TagName == tag {
			match = append(match, r)
		}
	}
	state := "published"
	if draft {
		state = "draft"
	}
	if len(match) != 1 {
		return ghRelease{}, findingf("%d releases for %s among %d, want exactly one %s", len(match), tag, len(all), state)
	}
	r := match[0]
	switch {
	case r.Draft != draft && r.Draft:
		return r, findingf("the release %d for %s is a draft, not published", r.ID, tag)
	case r.Draft != draft:
		return r, findingf("the release %d for %s is published, not a draft", r.ID, tag)
	case r.Prerelease:
		return r, findingf("the release %d for %s is a prerelease", r.ID, tag)
	case !draft && r.Immutable == nil:
		return r, fmt.Errorf("the listing of the published release %d for %s has no immutable field", r.ID, tag)
	case !draft && !*r.Immutable:
		return r, findingf("the published release %d for %s is not immutable: immutable releases must be enabled before publication (design 0011 Q4)", r.ID, tag)
	}
	version := tag[1:]
	if want := "cuttle " + version; r.Name != want {
		return r, findingf("the release %d for %s is titled %q, not %q", r.ID, tag, r.Name, want)
	}
	var names []string
	for _, a := range r.Assets {
		names = append(names, a.Name)
		if a.State != "uploaded" {
			return r, findingf("the asset %q of release %d is %q, not uploaded", a.Name, r.ID, a.State)
		}
	}
	if missing, extra := diff(assetNames(version), names); len(missing) > 0 || len(extra) > 0 || len(names) != 3 {
		return r, findingf("the release %d for %s has %d assets: missing %q, unexpected %q", r.ID, tag, len(names), missing, extra)
	}
	return r, nil
}

func cmdRelease(args []string, stdout io.Writer) error {
	fs := newFlags("release")
	tag := fs.String("tag", "", "the release tag vX.Y.Z")
	state := fs.String("state", "", "draft or published")
	dir := fs.String("dir", "", "a new directory for title, body, and assets")
	if err := parseFlags(fs, args, 1); err != nil {
		return err
	}
	if !tagRE.MatchString(*tag) {
		return usagef("-tag must be vX.Y.Z, not %q", *tag)
	}
	if *state != "draft" && *state != "published" {
		return usagef("-state must be draft or published, not %q", *state)
	}
	if *dir == "" {
		return usagef("release needs -dir")
	}
	f, err := os.Open(fs.Arg(0))
	if err != nil {
		return err
	}
	defer f.Close()
	all, err := readReleases(f)
	if err != nil {
		return err
	}
	r, err := selectRelease(all, *tag, *state == "draft")
	if err != nil {
		return err
	}
	if err := os.Mkdir(*dir, 0o700); err != nil {
		return err
	}
	var lines strings.Builder
	for _, a := range r.Assets {
		d := "-"
		if a.Digest != nil && *a.Digest != "" {
			d = *a.Digest
		}
		fmt.Fprintf(&lines, "%d %s %s\n", a.ID, a.Name, d)
	}
	for name, content := range map[string]string{"title": r.Name + "\n", "body": r.Body + "\n", "assets": lines.String()} {
		if err := os.WriteFile(filepath.Join(*dir, name), []byte(content), 0o600); err != nil {
			return err
		}
	}
	immutable := "unknown"
	if r.Immutable != nil {
		immutable = fmt.Sprint(*r.Immutable)
	}
	fmt.Fprintf(stdout, "release %d for %s: %s, immutable %s, assets %s\n", r.ID, *tag, *state, immutable,
		strings.Join(assetNames((*tag)[1:]), ", "))
	return nil
}
