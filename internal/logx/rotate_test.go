package logx

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/neutrospec/cuttle/internal/sysx"
)

func TestWriterRotatesBeforeLimit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state", "cuttle", "cuttle.log")
	w, err := Open(path, 1000, 5)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	line := []byte(strings.Repeat("x", 99) + "\n")
	for range 100 {
		if _, err := w.Write(line); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"cuttle.log", "cuttle.log.1", "cuttle.log.5"} {
		fi, err := os.Stat(filepath.Join(filepath.Dir(path), name))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Size() > 1000 || !private(t, filepath.Join(filepath.Dir(path), name), fi, sysx.OwnerOnly, 0o600) {
			t.Errorf("%s: size %d mode %v", name, fi.Size(), fi.Mode())
		}
	}
	if _, err := os.Stat(path + ".6"); err == nil {
		t.Errorf(".6 exists")
	}
	fi, _ := os.Stat(filepath.Dir(path))
	if !private(t, filepath.Dir(path), fi, sysx.PrivateDir, 0o700) {
		t.Errorf("dir mode %v", fi.Mode())
	}
}

// private reports whether the file at path, whose status is fi, is
// private to the user: with mode perm on darwin, and on Windows, which has
// no modes, with the rule that replaces it (design 0011 D5).
func private(t *testing.T, path string, fi fs.FileInfo, rule sysx.Rule, perm fs.FileMode) bool {
	t.Helper()
	if runtime.GOOS != "windows" {
		return fi.Mode().Perm() == perm
	}
	pr, err := sysx.CheckPath(path, rule)
	if err != nil || !pr.OK() {
		t.Logf("%s: %v %v", path, pr, err)
		return false
	}
	return true
}

func TestLoggerFormat(t *testing.T) {
	var buf bytes.Buffer
	NewLogger(&buf, slog.LevelInfo).Info("decision", "id", "4f2a")
	s := buf.String()
	if !strings.HasPrefix(s, "time=") || !strings.Contains(s, "Z level=INFO msg=decision id=4f2a") {
		t.Errorf("line %q", s)
	}
}

func countLines(t *testing.T, dir string) int {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		n += strings.Count(string(data), "\n")
	}
	return n
}

// TestWriterSurvivesRotationFailure injects one failed rename: logging
// continues in the current file, the failure is reported once to Errors and
// counted, and rotation succeeds on a later attempt without losing a line.
func TestWriterSurvivesRotationFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cuttle.log")
	w, err := Open(path, 1000, 5)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	var errs bytes.Buffer
	w.Errors = &errs
	failed := false
	w.rename = func(oldpath, newpath string) error {
		if newpath == path+".1" && !failed {
			failed = true
			return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: os.ErrPermission}
		}
		return os.Rename(oldpath, newpath)
	}
	line := []byte(strings.Repeat("x", 99) + "\n")
	for i := range 30 {
		if _, err := w.Write(line); err != nil {
			t.Fatalf("write %d: %v", i, err)
		}
	}
	if !failed || w.Failures() != 1 || strings.Count(errs.String(), "\n") != 1 || !strings.Contains(errs.String(), "logging continues") {
		t.Fatalf("failed=%v failures=%d errors=%q", failed, w.Failures(), errs.String())
	}
	if got := countLines(t, dir); got != 30 {
		t.Errorf("lines kept %d, want 30", got)
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Errorf("rotation never succeeded: %v", err)
	}
}

// TestWriterReopensAfterOpenFailure injects one failed reopen during
// rotation: only that write is lost, and the next write opens the file.
func TestWriterReopensAfterOpenFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cuttle.log")
	w, err := Open(path, 1000, 5)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	var errs bytes.Buffer
	w.Errors = &errs
	failed := false
	w.openFile = func(name string, flag int, perm os.FileMode) (file, error) {
		if !failed {
			failed = true
			return nil, &os.PathError{Op: "open", Path: name, Err: os.ErrPermission}
		}
		return openPrivate(name, flag, perm)
	}
	line := []byte(strings.Repeat("y", 99) + "\n")
	lost := 0
	for range 30 {
		if _, err := w.Write(line); err != nil {
			lost++
		}
	}
	if lost != 1 || w.Failures() != 1 || strings.Count(errs.String(), "\n") != 1 {
		t.Fatalf("lost=%d failures=%d errors=%q", lost, w.Failures(), errs.String())
	}
	if got := countLines(t, dir); got != 29 {
		t.Errorf("lines kept %d, want 29", got)
	}
}

// TestWriterRecreatesDeletedLog checks that a log file deleted by someone
// else is recreated at the next rotation instead of growing unseen: the
// missing current file counts as already rotated away.
func TestWriterRecreatesDeletedLog(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cuttle.log")
	w, err := Open(path, 1000, 5)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	var errs bytes.Buffer
	w.Errors = &errs
	line := func(i int) []byte { return []byte(fmt.Sprintf("line-%03d %s\n", i, strings.Repeat("z", 89))) }
	for i := range 5 {
		w.Write(line(i))
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	// Past MaxBytes: the writer rotates, finds no current file, and opens a
	// new one.
	for i := 5; i < 25; i++ {
		if _, err := w.Write(line(i)); err != nil {
			t.Fatalf("write %d: %v", i, err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("log not recreated: %v", err)
	}
	if !strings.Contains(string(data), "line-024 ") {
		t.Errorf("recreated log lacks the newest line:\n%s", data)
	}
	if w.Failures() != 0 || errs.Len() != 0 {
		t.Errorf("failures %d, errors %q", w.Failures(), errs.String())
	}
}

// TestWriterRenameNotExist covers the race in which the current file
// vanishes between the existence check and the rename: ErrNotExist from that
// rename counts as rotated away, not as a failure.
func TestWriterRenameNotExist(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cuttle.log")
	w, err := Open(path, 1000, 5)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	var errs bytes.Buffer
	w.Errors = &errs
	raced := false
	w.rename = func(oldpath, newpath string) error {
		if oldpath == path && !raced {
			raced = true
			if err := os.Remove(path); err != nil {
				return err
			}
			return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: fs.ErrNotExist}
		}
		return os.Rename(oldpath, newpath)
	}
	for i := range 15 {
		if _, err := w.Write([]byte(fmt.Sprintf("line-%03d %s\n", i, strings.Repeat("r", 89)))); err != nil {
			t.Fatalf("write %d: %v", i, err)
		}
	}
	data, err := os.ReadFile(path)
	if !raced || err != nil || !strings.Contains(string(data), "line-014 ") {
		t.Fatalf("raced=%v err=%v data=%q", raced, err, data)
	}
	if w.Failures() != 0 || errs.Len() != 0 {
		t.Errorf("failures %d, errors %q", w.Failures(), errs.String())
	}
}

// winFS imitates Windows for the writer: a file that a handle holds open
// can be neither renamed nor replaced, and the rename fails with
// ERROR_SHARING_VIOLATION (design 0011 D6). held counts the handles per
// path, the writer's own and a viewer's.
type winFS struct {
	mu      sync.Mutex
	held    map[string]int
	refused int
}

// errSharingViolation stands for ERROR_SHARING_VIOLATION, which Windows
// returns for a rename of a file that a handle holds open.
var errSharingViolation = errors.New("the file is being used by another process (sharing violation)")

// heldFile is a file that winFS counts as open until it is closed.
type heldFile struct {
	*os.File
	fs     *winFS
	name   string
	closed bool
}

func (h *heldFile) Close() error {
	if !h.closed {
		h.closed = true
		h.fs.release(h.name)
	}
	return h.File.Close()
}

func (fs *winFS) hold(name string) {
	fs.mu.Lock()
	fs.held[name]++
	fs.mu.Unlock()
}

func (fs *winFS) release(name string) {
	fs.mu.Lock()
	fs.held[name]--
	fs.mu.Unlock()
}

func (fs *winFS) openFile(name string, flag int, perm os.FileMode) (file, error) {
	f, err := os.OpenFile(name, flag, perm)
	if err != nil {
		return nil, err
	}
	fs.hold(name)
	return &heldFile{File: f, fs: fs, name: name}, nil
}

func (fs *winFS) rename(oldpath, newpath string) error {
	fs.mu.Lock()
	open := fs.held[oldpath] > 0 || fs.held[newpath] > 0
	if open {
		fs.refused++
	}
	fs.mu.Unlock()
	if open {
		return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: errSharingViolation}
	}
	return os.Rename(oldpath, newpath)
}

// numberedLines returns the line numbers found in the log files from the
// oldest rotated file to the current one, and fails on a file over max.
func numberedLines(t *testing.T, path string, keep int, max int64) []int {
	t.Helper()
	var nums []int
	for i := keep; i >= 0; i-- {
		name := path
		if i > 0 {
			name += "." + strconv.Itoa(i)
		}
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("%s: %v", filepath.Base(name), err)
		}
		if int64(len(data)) > max && i > 0 {
			t.Errorf("%s has %d bytes", filepath.Base(name), len(data))
		}
		for _, l := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
			n, err := strconv.Atoi(strings.Fields(l)[0][len("line-"):])
			if err != nil {
				t.Fatalf("%s: line %q", filepath.Base(name), l)
			}
			nums = append(nums, n)
		}
	}
	return nums
}

// TestRotateClosesFirst checks rotation against a rename that, as on
// Windows, refuses a file that a handle holds open (design 0011 D6, H7):
// at a 64 KiB threshold the writer keeps exactly five rotated files of
// whole lines and loses no line of those it keeps, and its own handle
// never blocks a rename. A viewer that holds the current file makes one
// rotation fail: the writer keeps appending to the same file with one
// counted failure, and rotates again once the viewer closes it, after a
// further 64 KiB.
func TestRotateClosesFirst(t *testing.T) {
	const max = 64 << 10
	line := func(i int) []byte { return []byte(fmt.Sprintf("line-%06d %s\n", i, strings.Repeat("w", 88))) }
	perFile := max / len(line(0))

	t.Run("own handle", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "cuttle.log")
		fs := &winFS{held: map[string]int{}}
		w, err := openWith(path, max, DefaultKeep, fs.rename, fs.openFile)
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		var errs bytes.Buffer
		w.Errors = &errs
		total := 9*perFile + 17 // nine rotations, and 17 lines in the current file
		for i := range total {
			if _, err := w.Write(line(i)); err != nil {
				t.Fatalf("write %d: %v", i, err)
			}
		}
		if fs.refused != 0 || w.Failures() != 0 || errs.Len() != 0 {
			t.Fatalf("refused %d renames, failures %d, errors %q", fs.refused, w.Failures(), errs.String())
		}
		if _, err := os.Stat(path + ".6"); err == nil {
			t.Error(".6 exists")
		}
		nums := numberedLines(t, path, DefaultKeep, max)
		if want := DefaultKeep*perFile + 17; len(nums) != want {
			t.Errorf("%d lines kept, want %d", len(nums), want)
		}
		for i, n := range nums {
			if n != total-len(nums)+i {
				t.Fatalf("line %d of the kept lines is %d: a line was lost or reordered", i, n)
			}
		}
	})

	t.Run("held by a viewer", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "cuttle.log")
		fs := &winFS{held: map[string]int{}}
		w, err := openWith(path, max, DefaultKeep, fs.rename, fs.openFile)
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		var errs bytes.Buffer
		w.Errors = &errs
		fs.hold(path) // the viewer
		i := 0
		for ; i < perFile+10; i++ {
			if _, err := w.Write(line(i)); err != nil {
				t.Fatalf("write %d: %v", i, err)
			}
		}
		if fs.refused != 1 || w.Failures() != 1 || strings.Count(errs.String(), "\n") != 1 {
			t.Fatalf("refused %d, failures %d, errors %q", fs.refused, w.Failures(), errs.String())
		}
		if _, err := os.Stat(path + ".1"); err == nil {
			t.Fatal("rotated past the viewer")
		}
		if fi, err := os.Stat(path); err != nil || fi.Size() != int64((perFile+10)*len(line(0))) {
			t.Fatalf("current file after the refused rename: %v, %v", fi, err)
		}
		fs.release(path)
		// The next attempt comes after a further 64 KiB, and succeeds.
		for ; i < 2*perFile+20; i++ {
			if _, err := w.Write(line(i)); err != nil {
				t.Fatalf("write %d: %v", i, err)
			}
		}
		if w.Failures() != 1 || fs.refused != 1 {
			t.Errorf("failures %d, refused %d after the viewer closed", w.Failures(), fs.refused)
		}
		old, err := os.ReadFile(path + ".1")
		if err != nil {
			t.Fatalf("no rotation after the viewer closed: %v", err)
		}
		// The retry waits until the file holds a further 64 KiB beyond its
		// size at the refusal, perFile lines.
		L := len(line(0))
		if got, want := strings.Count(string(old), "\n"), perFile+(max+L-1)/L; got != want {
			t.Errorf(".1 holds %d lines, want %d", got, want)
		}
		cur, _ := os.ReadFile(path)
		if n := strings.Count(string(old), "\n") + strings.Count(string(cur), "\n"); n != i {
			t.Errorf("%d lines in the files, want %d", n, i)
		}
	})
}
