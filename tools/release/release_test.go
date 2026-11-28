package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const releasePages = `[
 {"id": 7, "tag_name": "v1.2.2", "name": "cuttle 1.2.2", "draft": false, "assets": []}
][
 {"id": 9, "tag_name": "v1.2.3", "name": "cuttle 1.2.3", "body": "the notes", "draft": true, "prerelease": false,
  "assets": [
   {"id": 91, "name": "cuttle-1.2.3-windows-amd64.zip", "state": "uploaded", "digest": "sha256:aa"},
   {"id": 92, "name": "cuttle-1.2.3-windows-arm64.zip", "state": "uploaded", "digest": null},
   {"id": 93, "name": "SHA256SUMS", "state": "uploaded"}
  ]}
]`

// TestReleaseSelect checks how the asset check reads the releases
// listing (design 0011 D13, step 1): paginated output, exactly one
// release for the tag, its draft state, title, and exactly the three
// uploaded assets, with the digests that the release lists.
func TestReleaseSelect(t *testing.T) {
	all, err := readReleases(strings.NewReader(releasePages))
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Fatalf("%d releases from two pages", len(all))
	}
	if _, err := selectRelease(all, "v1.2.3", true); err != nil {
		t.Fatal(err)
	}

	p := filepath.Join(t.TempDir(), "releases.json")
	os.WriteFile(p, []byte(releasePages), 0o600)
	dir := filepath.Join(t.TempDir(), "rel")
	var out strings.Builder
	if err := cmdRelease([]string{"-tag", "v1.2.3", "-state", "draft", "-dir", dir, p}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "release 9 for v1.2.3: draft, immutable unknown") {
		t.Errorf("output %q", out.String())
	}
	for name, want := range map[string]string{
		"title":  "cuttle 1.2.3\n",
		"body":   "the notes\n",
		"assets": "91 cuttle-1.2.3-windows-amd64.zip sha256:aa\n92 cuttle-1.2.3-windows-arm64.zip -\n93 SHA256SUMS -\n",
	} {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != want {
			t.Errorf("%s: %q, %v; want %q", name, got, err, want)
		}
	}

	edit := func(old, new string) []ghRelease {
		t.Helper()
		if !strings.Contains(releasePages, old) {
			t.Fatalf("%q is not in the fixture", old)
		}
		all, err := readReleases(strings.NewReader(strings.Replace(releasePages, old, new, 1)))
		if err != nil {
			t.Fatal(err)
		}
		return all
	}
	for _, c := range []struct {
		name  string
		all   []ghRelease
		tag   string
		draft bool
		want  string
	}{
		{"no release", all, "v1.2.4", true, "0 releases for v1.2.4 among 2, want exactly one draft"},
		{"two releases", edit(`"id": 7, "tag_name": "v1.2.2"`, `"id": 7, "tag_name": "v1.2.3"`), "v1.2.3", true, "2 releases for v1.2.3"},
		{"published where a draft is expected", edit(`"draft": true`, `"draft": false`), "v1.2.3", true, "is published, not a draft"},
		{"a draft where a published release is expected", all, "v1.2.3", false, "is a draft, not published"},
		{"a prerelease", edit(`"prerelease": false`, `"prerelease": true`), "v1.2.3", true, "is a prerelease"},
		{"another title", edit(`"name": "cuttle 1.2.3"`, `"name": "cuttle"`), "v1.2.3", true, `titled "cuttle"`},
		{"an extra asset", edit(`{"id": 93,`, `{"id": 94, "name": "extra", "state": "uploaded"}, {"id": 93,`), "v1.2.3", true, `unexpected ["extra"]`},
		{"a missing asset", edit(`{"id": 93, "name": "SHA256SUMS", "state": "uploaded"}`, `{"id": 93, "name": "cuttle-1.2.3-windows-arm64.zip", "state": "uploaded"}`), "v1.2.3", true, `missing ["SHA256SUMS"]`},
		{"an asset not uploaded", edit(`"name": "SHA256SUMS", "state": "uploaded"`, `"name": "SHA256SUMS", "state": "starter"`), "v1.2.3", true, `is "starter", not uploaded`},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := selectRelease(c.all, c.tag, c.draft)
			var f *finding
			if !errors.As(err, &f) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v, want a finding with %q", err, c.want)
			}
		})
	}

	// Design 0011 Q4: a published release must be immutable, and a listing
	// without the field is an error, not a pass.
	if _, err := selectRelease(edit(`"draft": true`, `"draft": false, "immutable": true`), "v1.2.3", false); err != nil {
		t.Errorf("an immutable published release: %v", err)
	}
	_, err = selectRelease(edit(`"draft": true`, `"draft": false, "immutable": false`), "v1.2.3", false)
	var f *finding
	if !errors.As(err, &f) || !strings.Contains(err.Error(), "the published release 9 for v1.2.3 is not immutable") {
		t.Errorf("a published release that is not immutable: %v", err)
	}
	_, err = selectRelease(edit(`"draft": true`, `"draft": false`), "v1.2.3", false)
	if err == nil || errors.As(err, &f) || !strings.Contains(err.Error(), "has no immutable field") {
		t.Errorf("a published release without the immutable field: %v, want an error that is not a finding", err)
	}
	if _, err := selectRelease(edit(`"draft": true`, `"draft": true, "immutable": false`), "v1.2.3", true); err != nil {
		t.Errorf("a draft that is not immutable: %v", err)
	}

	for _, bad := range []string{"", "{}", "[1]", "not json"} {
		if _, err := readReleases(strings.NewReader(bad)); err == nil {
			t.Errorf("readReleases(%q) succeeded", bad)
		}
	}
	if all, err := readReleases(strings.NewReader("[]")); err != nil || len(all) != 0 {
		t.Errorf("an empty listing: %v %v", all, err)
	}
}
