package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// entryNames are a zip's entries, flat and in this order (design 0011
// D13).
var entryNames = []string{"cuttle.exe", "LICENSE", "README.txt"}

// maxEntry bounds what check-assets extracts from one entry.
const maxEntry = 256 << 20

type entry struct {
	name string
	data []byte
}

// writeZip writes entries, deflated, each carrying mtime in UTC and no
// extra field besides archive/zip's extended timestamp, so identical
// inputs give identical bytes with the same Go version.
func writeZip(w io.Writer, entries []entry, mtime time.Time) error {
	zw := zip.NewWriter(w)
	for _, e := range entries {
		f, err := zw.CreateHeader(&zip.FileHeader{Name: e.name, Method: zip.Deflate, Modified: mtime.UTC()})
		if err != nil {
			return err
		}
		if _, err := f.Write(e.data); err != nil {
			return err
		}
	}
	return zw.Close()
}

// sums renders SHA256SUMS: one "<64 hex digits>  <name>" line per file,
// sorted by name, with LF line endings.
func sums(digests map[string]string) []byte {
	names := make([]string, 0, len(digests))
	for n := range digests {
		names = append(names, n)
	}
	sort.Strings(names)
	var b bytes.Buffer
	for _, n := range names {
		fmt.Fprintf(&b, "%s  %s\n", digests[n], n)
	}
	return b.Bytes()
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// assetNames are the release assets of version: the two zips and
// SHA256SUMS.
func assetNames(version string) []string {
	return []string{zipName(version, "amd64"), zipName(version, "arm64"), "SHA256SUMS"}
}

// checkAssets checks the assets of version in dir (design 0011 D13, asset
// check step 2): exactly the two zips and SHA256SUMS, plus notes.md when
// notes is set; SHA256SUMS exactly as sums renders it for the zips; each
// digest given in digests (name to "sha256:<hex>") equal to its file's;
// and each zip holding exactly cuttle.exe, LICENSE, and README.txt,
// deflated, in that order. It extracts each zip into out/<arch>.
func checkAssets(dir, version string, notes bool, digests map[string]string, out string) error {
	want := assetNames(version)
	if notes {
		want = append(want, "notes.md")
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var have []string
	for _, e := range ents {
		have = append(have, e.Name())
	}
	if missing, extra := diff(want, have); len(missing) > 0 || len(extra) > 0 {
		return findingf("%s holds %d files: missing %q, unexpected %q", dir, len(have), missing, extra)
	}
	for _, n := range want {
		fi, err := os.Lstat(filepath.Join(dir, n))
		if err != nil {
			return err
		}
		if !fi.Mode().IsRegular() {
			return findingf("%s is not a regular file", n)
		}
		if fi.Size() == 0 {
			return findingf("%s is empty", n)
		}
	}
	got := map[string]string{}
	for _, n := range want {
		h, err := fileSHA256(filepath.Join(dir, n))
		if err != nil {
			return err
		}
		got[n] = h
		if d, ok := digests[n]; ok && d != "sha256:"+h {
			return findingf("%s has SHA-256 %s, but the release lists %s", n, h, d)
		}
	}
	listed, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
	if err != nil {
		return err
	}
	zips := map[string]string{}
	for _, arch := range arches {
		zips[zipName(version, arch)] = got[zipName(version, arch)]
	}
	if expect := sums(zips); !bytes.Equal(listed, expect) {
		return findingf("SHA256SUMS does not list the zips: %s", sumsDiff(listed, expect))
	}
	for _, arch := range arches {
		if err := extract(filepath.Join(dir, zipName(version, arch)), filepath.Join(out, arch)); err != nil {
			return fmt.Errorf("%s: %w", zipName(version, arch), err)
		}
	}
	return nil
}

// diff returns the names of want missing from have, and those of have
// not in want.
func diff(want, have []string) (missing, extra []string) {
	in := func(s string, list []string) bool {
		for _, x := range list {
			if x == s {
				return true
			}
		}
		return false
	}
	for _, w := range want {
		if !in(w, have) {
			missing = append(missing, w)
		}
	}
	for _, h := range have {
		if !in(h, want) {
			extra = append(extra, h)
		}
	}
	return missing, extra
}

// sumsDiff describes the first line where listed differs from expect.
func sumsDiff(listed, expect []byte) string {
	l := strings.SplitAfter(string(listed), "\n")
	e := strings.SplitAfter(string(expect), "\n")
	for i := 0; i < len(l) || i < len(e); i++ {
		var a, b string
		if i < len(l) {
			a = l[i]
		}
		if i < len(e) {
			b = e[i]
		}
		if a != b {
			return fmt.Sprintf("line %d is %q, want %q", i+1, a, b)
		}
	}
	return "no difference"
}

// extract checks the entries of the zip at path and writes them into the
// new directory out.
func extract(path, out string) error {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return findingf("%s is not a readable zip: %v", filepath.Base(path), err)
	}
	defer zr.Close()
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	if strings.Join(names, "\n") != strings.Join(entryNames, "\n") {
		return findingf("%s has the entries %q, want %q", filepath.Base(path), names, entryNames)
	}
	if err := os.MkdirAll(out, 0o700); err != nil {
		return err
	}
	for _, f := range zr.File {
		if f.Method != zip.Deflate || f.Mode().IsDir() {
			return findingf("%s: %s is not a deflated file", filepath.Base(path), f.Name)
		}
		if f.UncompressedSize64 > maxEntry {
			return findingf("%s: %s is larger than %d bytes", filepath.Base(path), f.Name, maxEntry)
		}
		if err := extractOne(f, filepath.Join(out, f.Name)); err != nil {
			return err
		}
	}
	return nil
}

func extractOne(f *zip.File, to string) error {
	rc, err := f.Open()
	if err != nil {
		return findingf("%s: %v", f.Name, err)
	}
	defer rc.Close()
	w, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(w, io.LimitReader(rc, maxEntry+1))
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	switch {
	case err != nil:
		return findingf("%s: %v", f.Name, err)
	case n > maxEntry:
		return findingf("%s is larger than %d bytes", f.Name, maxEntry)
	}
	return nil
}

func cmdCheckAssets(args []string, stdout io.Writer) error {
	fs := newFlags("check-assets")
	version := fs.String("version", "", "the version in the asset names: X.Y.Z or snapshot-<hex>")
	notes := fs.Bool("notes", false, "the directory also holds notes.md")
	digestsFile := fs.String("digests", "", `a file of "id name digest" lines from the release command`)
	dir := fs.String("dir", "", "the directory of the assets")
	out := fs.String("out", "", "a new directory for the extracted zips")
	if err := parseFlags(fs, args, 0); err != nil {
		return err
	}
	if !versionRE.MatchString(*version) && !snapshotRE.MatchString(*version) {
		return usagef("-version must be X.Y.Z or snapshot-<12 hex digits>, not %q", *version)
	}
	if *dir == "" || *out == "" {
		return usagef("check-assets needs -dir and -out")
	}
	digests := map[string]string{}
	if *digestsFile != "" {
		f, err := os.Open(*digestsFile)
		if err != nil {
			return err
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			if len(fields) != 3 {
				return fmt.Errorf("%s: malformed line %q", *digestsFile, sc.Text())
			}
			if fields[2] != "-" {
				digests[fields[1]] = fields[2]
			}
		}
		if err := sc.Err(); err != nil {
			return err
		}
	}
	if err := checkAssets(*dir, *version, *notes, digests, *out); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "assets: %s; SHA256SUMS lists both zips; each zip holds %s\n",
		strings.Join(assetNames(*version), ", "), strings.Join(entryNames, ", "))
	return nil
}
