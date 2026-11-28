package sysx

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestPlatform(t *testing.T) {
	if Darwin != (Platform{GOOS: "darwin", InterfaceSelection: true, HostNoun: "this Mac"}) {
		t.Errorf("Darwin = %+v", Darwin)
	}
	if Windows != (Platform{GOOS: "windows", InterfaceSelection: false, HostNoun: "this PC"}) {
		t.Errorf("Windows = %+v", Windows)
	}
	if hostFor("windows") != Windows || hostFor("darwin") != Darwin {
		t.Error("hostFor does not map darwin and windows to their platforms")
	}
	if Host() != hostFor(runtime.GOOS) {
		t.Errorf("Host() = %+v on %s", Host(), runtime.GOOS)
	}
	// OrHost reads only the zero Platform as the host's (OI-0006 AN-R2).
	if (Platform{}).OrHost() != Host() || Darwin.OrHost() != Darwin || Windows.OrHost() != Windows {
		t.Errorf("OrHost: zero %+v, Darwin %+v, Windows %+v", (Platform{}).OrHost(), Darwin.OrHost(), Windows.OrHost())
	}
}

// fakeInfo is a file's status with a chosen mode.
type fakeInfo struct{ mode fs.FileMode }

func (f fakeInfo) Name() string       { return "f" }
func (f fakeInfo) Size() int64        { return 0 }
func (f fakeInfo) Mode() fs.FileMode  { return f.mode }
func (f fakeInfo) ModTime() time.Time { return time.Time{} }
func (f fakeInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fakeInfo) Sys() any           { return nil }

// TestCheckMode checks the darwin decision of each rule (design 0006 D2),
// in the order of checks of the code it replaced: the mode first for
// files, the owner first for directories, and an unknown owner refused.
func TestCheckMode(t *testing.T) {
	const uid, other = 501, 502
	for _, c := range []struct {
		name  string
		rule  Rule
		mode  fs.FileMode
		owner int
		known bool
		want  Problem
	}{
		{"config 0600", NoForeignWrite, 0o600, uid, true, Problem{}},
		{"config 0644", NoForeignWrite, 0o644, uid, true, Problem{}},
		{"config 0400", NoForeignWrite, 0o400, uid, true, Problem{}},
		{"config group-writable", NoForeignWrite, 0o620, uid, true, Problem{Kind: Writable, Mode: 0o620}},
		{"config other-writable", NoForeignWrite, 0o602, uid, true, Problem{Kind: Writable, Mode: 0o602}},
		{"config another owner", NoForeignWrite, 0o600, other, true, Problem{Kind: ForeignOwner, UID: other}},
		{"config writable and another owner", NoForeignWrite, 0o666, other, true, Problem{Kind: Writable, Mode: 0o666}},
		{"config unknown owner", NoForeignWrite, 0o600, 0, false, Problem{Kind: UnknownOwner}},
		{"password 0600", OwnerOnly, 0o600, uid, true, Problem{}},
		{"password 0640", OwnerOnly, 0o640, uid, true, Problem{Kind: WrongMode, Mode: 0o640}},
		{"password 0400", OwnerOnly, 0o400, uid, true, Problem{Kind: WrongMode, Mode: 0o400}},
		{"password another owner", OwnerOnly, 0o600, other, true, Problem{Kind: ForeignOwner, UID: other}},
		{"password mode and another owner", OwnerOnly, 0o644, other, true, Problem{Kind: WrongMode, Mode: 0o644}},
		{"password unknown owner", OwnerOnly, 0o600, 0, false, Problem{Kind: UnknownOwner}},
		{"directory 0700", PrivateDir, fs.ModeDir | 0o700, uid, true, Problem{}},
		{"directory 0755", PrivateDir, fs.ModeDir | 0o755, uid, true, Problem{Kind: WrongMode, Mode: 0o755}},
		{"directory another owner", PrivateDir, fs.ModeDir | 0o700, other, true, Problem{Kind: ForeignOwner, UID: other}},
		{"directory mode and another owner", PrivateDir, fs.ModeDir | 0o777, other, true, Problem{Kind: ForeignOwner, UID: other}},
		{"directory unknown owner", PrivateDir, fs.ModeDir | 0o700, 0, false, Problem{Kind: UnknownOwner}},
		{"directory check of a file", PrivateDir, 0o700, uid, true, Problem{Kind: NotDirectory}},
		{"directory check of a link", PrivateDir, fs.ModeSymlink | 0o777, uid, true, Problem{Kind: NotDirectory}},
		{"trusted owner", TrustedOwner, 0o666, uid, true, Problem{}},
		{"trusted owner, another owner", TrustedOwner, 0o600, other, true, Problem{Kind: ForeignOwner, UID: other}},
		{"trusted owner unknown", TrustedOwner, 0o600, 0, false, Problem{Kind: UnknownOwner}},
	} {
		got := checkMode(fakeInfo{c.mode}, c.owner, c.known, uid, c.rule)
		if got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
		if got.OK() != (c.want.Kind == NoProblem) {
			t.Errorf("%s: OK() = %v", c.name, got.OK())
		}
	}
	if got := checkMode(fakeInfo{0o600}, uid, true, uid, Rule(99)); got.OK() {
		t.Errorf("an unknown rule passed: %+v", got)
	}
}

// TestCheckWindowsOtherHost checks the Windows decision on a host other
// than Windows: no descriptor can be read there, so CheckFileFor and
// CheckPathFor refuse every file and directory under every rule with
// WindowsOnly, and a missing path is still its own error (design 0011 D2).
func TestCheckWindowsOtherHost(t *testing.T) {
	if Host() == Windows {
		t.Skip("reads real descriptors on Windows; TestPrivateFilesWindows covers it")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, rule := range []Rule{NoForeignWrite, OwnerOnly, PrivateDir, TrustedOwner} {
		for _, path := range []string{file, dir} {
			got, err := CheckPathFor(Windows, path, rule)
			if err != nil || got != (Problem{Kind: PlatformProblem, Text: WindowsOnly}) {
				t.Errorf("CheckPathFor(Windows, %s, %d) = %+v, %v", path, rule, got, err)
			}
		}
		if got, err := CheckFileFor(Windows, f, rule); err != nil || got.Text != WindowsOnly || got.OK() {
			t.Errorf("CheckFileFor(Windows, %d) = %+v, %v", rule, got, err)
		}
		if _, err := CheckPathFor(Windows, filepath.Join(dir, "absent"), rule); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("missing path, rule %d: %v", rule, err)
		}
	}
	if WindowsOnly != "Windows file security can be read only on Windows" {
		t.Errorf("WindowsOnly = %q", WindowsOnly)
	}
}

func TestProblemString(t *testing.T) {
	for _, c := range []struct {
		p    Problem
		want string
	}{
		{Problem{}, ""},
		{Problem{Kind: NotDirectory}, "not a directory"},
		{Problem{Kind: Writable, Mode: 0o620}, "writable by group or others (mode 0620)"},
		{Problem{Kind: WrongMode, Mode: 0o755}, "mode 0755"},
		{Problem{Kind: ForeignOwner, UID: 502}, "owned by another user (uid 502)"},
		{Problem{Kind: UnknownOwner}, "owner unknown"},
		{Problem{Kind: PlatformProblem, Text: "x"}, "x"},
		{Problem{Kind: ProblemKind(42)}, "refused (problem 42)"},
	} {
		if got := c.p.String(); got != c.want {
			t.Errorf("%+v: %q, want %q", c.p, got, c.want)
		}
	}
}
