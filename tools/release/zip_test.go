package main

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var testTime = time.Date(2026, 1, 2, 3, 4, 6, 0, time.UTC)

func testEntries(arch string) []entry {
	return []entry{
		{"cuttle.exe", []byte("MZ fixture binary " + arch + strings.Repeat("x", 4096))},
		{"LICENSE", []byte("MIT License\n\nfixture\n")},
		{"README.txt", readme("1.2.3", arch, "v1.2.3")},
	}
}

// TestReleaseZip checks the zips of design 0011 D13 (H15): entries
// exactly cuttle.exe, LICENSE, and README.txt in that order, deflated,
// with the commit time in UTC and no extra field but the extended
// timestamp; identical bytes for identical inputs; and SHA256SUMS sorted
// with LF endings.
func TestReleaseZip(t *testing.T) {
	var a, b bytes.Buffer
	local := testTime.In(time.FixedZone("elsewhere", 5*3600))
	if err := writeZip(&a, testEntries("amd64"), testTime); err != nil {
		t.Fatal(err)
	}
	if err := writeZip(&b, testEntries("amd64"), local); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Fatal("two runs on the same inputs, one with the time in another zone, differ")
	}
	zr, err := zip.NewReader(bytes.NewReader(a.Bytes()), int64(a.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if zr.Comment != "" {
		t.Errorf("comment %q", zr.Comment)
	}
	want := testEntries("amd64")
	if len(zr.File) != len(want) {
		t.Fatalf("%d entries, want %d", len(zr.File), len(want))
	}
	for i, f := range zr.File {
		if f.Name != want[i].name {
			t.Errorf("entry %d is %q, want %q", i, f.Name, want[i].name)
		}
		if f.Method != zip.Deflate {
			t.Errorf("%s: method %d, want deflate", f.Name, f.Method)
		}
		if !f.Modified.Equal(testTime) {
			t.Errorf("%s: modified %v, want %v", f.Name, f.Modified, testTime)
		}
		// The MS-DOS fields hold the UTC wall time.
		if dos := msDosTime(f.ModifiedDate, f.ModifiedTime); !dos.Equal(testTime) {
			t.Errorf("%s: MS-DOS time %v, want %v", f.Name, dos, testTime)
		}
		// Only the extended timestamp: ID 0x5455, 5 bytes, flag 1, the time.
		if len(f.Extra) != 9 || binary.LittleEndian.Uint16(f.Extra) != 0x5455 ||
			binary.LittleEndian.Uint16(f.Extra[2:]) != 5 || f.Extra[4] != 1 ||
			int64(binary.LittleEndian.Uint32(f.Extra[5:])) != testTime.Unix() {
			t.Errorf("%s: extra field %x", f.Name, f.Extra)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		var got bytes.Buffer
		if _, err := got.ReadFrom(rc); err != nil {
			t.Fatal(err)
		}
		rc.Close()
		if !bytes.Equal(got.Bytes(), want[i].data) {
			t.Errorf("%s: content differs", f.Name)
		}
	}

	s := sums(map[string]string{zipName("1.2.3", "arm64"): strings.Repeat("b", 64), zipName("1.2.3", "amd64"): strings.Repeat("a", 64)})
	wantSums := strings.Repeat("a", 64) + "  cuttle-1.2.3-windows-amd64.zip\n" + strings.Repeat("b", 64) + "  cuttle-1.2.3-windows-arm64.zip\n"
	if string(s) != wantSums {
		t.Errorf("SHA256SUMS\n%s\nwant\n%s", s, wantSums)
	}

	r := string(readme("1.2.3", "arm64", "v1.2.3"))
	for _, w := range []string{"cuttle 1.2.3 for Windows (arm64)\n", "https://github.com/neutrospec/cuttle/blob/v1.2.3/docs/WINDOWS.md\n", "LICENSE holds the MIT licence.\n"} {
		if !strings.Contains(r, w) {
			t.Errorf("README.txt lacks %q:\n%s", w, r)
		}
	}
}

// msDosTime decodes the MS-DOS date and time of a zip header.
func msDosTime(d, t uint16) time.Time {
	return time.Date(int(d>>9)+1980, time.Month(d>>5&0xf), int(d&0x1f), int(t>>11), int(t>>5&0x3f), int(t&0x1f)*2, 0, time.UTC)
}

// writeAssets writes the assets of version 1.2.3 into a new directory as
// build does, with notes.md, and returns it; mutate may change the zip
// entries of an architecture first.
func writeAssets(t *testing.T, mutate func(arch string, e []entry) []entry) string {
	t.Helper()
	dir := t.TempDir()
	digests := map[string]string{}
	for _, arch := range arches {
		e := testEntries(arch)
		if mutate != nil {
			e = mutate(arch, e)
		}
		var z bytes.Buffer
		if err := writeZip(&z, e, testTime); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, zipName("1.2.3", arch))
		if err := os.WriteFile(p, z.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		h, err := fileSHA256(p)
		if err != nil {
			t.Fatal(err)
		}
		digests[zipName("1.2.3", arch)] = h
	}
	if err := os.WriteFile(filepath.Join(dir, "SHA256SUMS"), sums(digests), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.md"), []byte("notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestCheckAssets checks step 2 of the asset check (H16): it passes on
// assets as build writes them and extracts them, and finds an extra or a
// missing asset, a wrong SHA256SUMS line, a wrong format of SHA256SUMS,
// an extra, missing, or reordered zip entry, a stored entry, and a digest
// that the release lists wrongly.
func TestCheckAssets(t *testing.T) {
	dir := writeAssets(t, nil)
	out := filepath.Join(t.TempDir(), "x")
	if err := checkAssets(dir, "1.2.3", true, nil, out); err != nil {
		t.Fatal(err)
	}
	for _, arch := range arches {
		for _, e := range testEntries(arch) {
			got, err := os.ReadFile(filepath.Join(out, arch, e.name))
			if err != nil || !bytes.Equal(got, e.data) {
				t.Errorf("%s/%s: extracted %d bytes, %v", arch, e.name, len(got), err)
			}
		}
	}
	h, err := fileSHA256(filepath.Join(dir, zipName("1.2.3", "amd64")))
	if err != nil {
		t.Fatal(err)
	}

	edit := func(name string, f func([]byte) []byte) func(string) {
		return func(dir string) {
			p := filepath.Join(dir, name)
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, f(b), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, c := range []struct {
		name    string
		mutate  func(arch string, e []entry) []entry
		change  func(dir string)
		notes   bool
		digests map[string]string
		want    string
	}{
		{name: "an extra asset", notes: true, change: func(dir string) {
			os.WriteFile(filepath.Join(dir, "extra.txt"), []byte("x"), 0o644)
		}, want: `unexpected ["extra.txt"]`},
		{name: "notes.md where none is expected", want: `unexpected ["notes.md"]`},
		{name: "a missing zip", notes: true, change: func(dir string) {
			os.Remove(filepath.Join(dir, zipName("1.2.3", "arm64")))
		}, want: `missing ["cuttle-1.2.3-windows-arm64.zip"]`},
		{name: "a wrong SHA256SUMS line", notes: true, change: edit("SHA256SUMS", func(b []byte) []byte {
			return bytes.Replace(b, []byte(h[:8]), []byte("00000000"), 1)
		}), want: "SHA256SUMS does not list the zips: line 1"},
		{name: "SHA256SUMS with CRLF", notes: true, change: edit("SHA256SUMS", func(b []byte) []byte {
			return bytes.ReplaceAll(b, []byte("\n"), []byte("\r\n"))
		}), want: "SHA256SUMS does not list the zips: line 1"},
		{name: "SHA256SUMS unsorted", notes: true, change: edit("SHA256SUMS", func(b []byte) []byte {
			l := strings.SplitAfter(string(b), "\n")
			return []byte(l[1] + l[0])
		}), want: "SHA256SUMS does not list the zips: line 1"},
		{name: "an extra zip entry", notes: true, mutate: func(arch string, e []entry) []entry {
			return append(e, entry{"extra.txt", []byte("x")})
		}, want: `has the entries ["cuttle.exe" "LICENSE" "README.txt" "extra.txt"]`},
		{name: "a missing zip entry", notes: true, mutate: func(arch string, e []entry) []entry {
			return e[:2]
		}, want: `has the entries ["cuttle.exe" "LICENSE"]`},
		{name: "reordered zip entries", notes: true, mutate: func(arch string, e []entry) []entry {
			return []entry{e[1], e[0], e[2]}
		}, want: `has the entries ["LICENSE" "cuttle.exe" "README.txt"]`},
		{name: "a digest the release lists wrongly", notes: true,
			digests: map[string]string{"SHA256SUMS": "sha256:" + strings.Repeat("0", 64)},
			want:    "SHA256SUMS has SHA-256"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := writeAssets(t, c.mutate)
			if c.change != nil {
				c.change(dir)
			}
			err := checkAssets(dir, "1.2.3", c.notes, c.digests, filepath.Join(t.TempDir(), "x"))
			var f *finding
			if !errors.As(err, &f) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v, want a finding with %q", err, c.want)
			}
		})
	}

	t.Run("a stored entry", func(t *testing.T) {
		dir := writeAssets(t, nil)
		var z bytes.Buffer
		zw := zip.NewWriter(&z)
		for _, e := range testEntries("amd64") {
			w, err := zw.CreateHeader(&zip.FileHeader{Name: e.name, Method: zip.Store, Modified: testTime})
			if err != nil {
				t.Fatal(err)
			}
			w.Write(e.data)
		}
		zw.Close()
		p := filepath.Join(dir, zipName("1.2.3", "amd64"))
		os.WriteFile(p, z.Bytes(), 0o644)
		h1, _ := fileSHA256(p)
		h2, _ := fileSHA256(filepath.Join(dir, zipName("1.2.3", "arm64")))
		os.WriteFile(filepath.Join(dir, "SHA256SUMS"), sums(map[string]string{zipName("1.2.3", "amd64"): h1, zipName("1.2.3", "arm64"): h2}), 0o644)
		err := checkAssets(dir, "1.2.3", true, nil, filepath.Join(t.TempDir(), "x"))
		if err == nil || !strings.Contains(err.Error(), "cuttle.exe is not a deflated file") {
			t.Errorf("got %v", err)
		}
	})
}
