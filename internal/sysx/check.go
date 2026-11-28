package sysx

import (
	"fmt"
	"io/fs"
	"os"
)

// Rule is one of the file checks of design 0011 D5. On darwin each is the
// mode and owner check of design 0006 D2 that it replaces.
type Rule int

const (
	// NoForeignWrite: no other user can change the file. darwin: no group
	// or other write bit, and owned by the user. For the configuration file
	// and the .bak offered for restore.
	NoForeignWrite Rule = iota
	// OwnerOnly: no other user can read or change the file. darwin: mode
	// 0600, and owned by the user. For the password file.
	OwnerOnly
	// PrivateDir: a directory that no other user can reach. darwin: a
	// directory owned by the user with mode 0700. For the control socket
	// directory and XDG_RUNTIME_DIR. Whether a symbolic link may name it
	// stays the caller's decision on darwin.
	PrivateDir
	// TrustedOwner: owned by the user. For the existing statistics, log,
	// and crash files that design 0011 D5 checks on Windows.
	TrustedOwner
)

// ProblemKind is what a check found.
type ProblemKind int

const (
	// NoProblem: the file passes its rule.
	NoProblem ProblemKind = iota
	// NotDirectory: PrivateDir found something other than a directory.
	NotDirectory
	// Writable: NoForeignWrite found a group or other write bit; Mode
	// holds the permission bits.
	Writable
	// WrongMode: OwnerOnly found a mode other than 0600, or PrivateDir one
	// other than 0700; Mode holds the permission bits.
	WrongMode
	// ForeignOwner: another user owns the file; UID holds the owner.
	ForeignOwner
	// UnknownOwner: the owner could not be read.
	UnknownOwner
	// PlatformProblem: the platform's own finding, worded in Text. On
	// Windows, M5.1 refuses every file this way (design 0011 D2).
	PlatformProblem
)

// Problem says why a file fails its rule. The zero value passes. Callers
// word the darwin kinds as they did before the seam (design 0011 D5,
// "Messages") and must refuse every kind but NoProblem, the ones they do
// not word included, so that a new kind never lets a file through.
type Problem struct {
	Kind ProblemKind
	Mode fs.FileMode // the permission bits, for Writable and WrongMode
	UID  int         // the owner, for ForeignOwner
	Text string      // the wording, for PlatformProblem
}

// OK reports whether the file passes its rule.
func (p Problem) OK() bool { return p.Kind == NoProblem }

// String words the problem without a subject, as a fallback for callers
// that have no wording of their own for its kind.
func (p Problem) String() string {
	switch p.Kind {
	case NoProblem:
		return ""
	case NotDirectory:
		return "not a directory"
	case Writable:
		return fmt.Sprintf("writable by group or others (mode %04o)", p.Mode)
	case WrongMode:
		return fmt.Sprintf("mode %04o", p.Mode)
	case ForeignOwner:
		return fmt.Sprintf("owned by another user (uid %d)", p.UID)
	case UnknownOwner:
		return "owner unknown"
	case PlatformProblem:
		return p.Text
	}
	return fmt.Sprintf("refused (problem %d)", int(p.Kind))
}

// NotImplementedOnWindows is the finding of every check on Windows until
// design 0011 M5.2 replaces the stub with the owner and DACL rules of D5.
const NotImplementedOnWindows = "file security checks are not implemented on Windows yet"

// CheckFile applies rule to an open file, read with Fstat, so that the
// check and the content belong to the same version of the file.
func CheckFile(f *os.File, rule Rule) (Problem, error) { return CheckFileFor(Host(), f, rule) }

// CheckPath applies rule to the file that path names, following symbolic
// links as os.Stat does. A missing file is an error that wraps
// fs.ErrNotExist.
func CheckPath(path string, rule Rule) (Problem, error) { return CheckPathFor(Host(), path, rule) }

// CheckFileFor is CheckFile with platform p's decision. The file is always
// read on the running system, so another platform's decision is for tests
// of the callers' wording and refusals.
func CheckFileFor(p Platform, f *os.File, rule Rule) (Problem, error) {
	fi, err := f.Stat()
	if err != nil {
		return Problem{}, err
	}
	return check(p, fi, rule), nil
}

// CheckPathFor is CheckPath with platform p's decision, as CheckFileFor.
func CheckPathFor(p Platform, path string, rule Rule) (Problem, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return Problem{}, err
	}
	return check(p, fi, rule), nil
}

// check decides on the platform's data. On Windows, until M5.2, it refuses
// every file, so that a Windows build refuses every configuration rather
// than accept one unchecked (design 0011 D2).
func check(p Platform, fi fs.FileInfo, rule Rule) Problem {
	if p.GOOS == Windows.GOOS {
		return Problem{Kind: PlatformProblem, Text: NotImplementedOnWindows}
	}
	owner, known := fileOwner(fi)
	return checkMode(fi, owner, known, os.Getuid(), rule)
}

// checkMode is the darwin decision of design 0006 D2 for each rule, with
// the order of checks of the code it replaces: the mode before the owner
// for files, and the owner before the mode for directories. owner is the
// file's user ID when known is true, and uid the user's own.
func checkMode(fi fs.FileInfo, owner int, known bool, uid int, rule Rule) Problem {
	perm := fi.Mode().Perm()
	ownerProblem := func() (Problem, bool) {
		switch {
		case !known:
			return Problem{Kind: UnknownOwner}, true
		case owner != uid:
			return Problem{Kind: ForeignOwner, UID: owner}, true
		}
		return Problem{}, false
	}
	switch rule {
	case NoForeignWrite:
		if perm&0o022 != 0 {
			return Problem{Kind: Writable, Mode: perm}
		}
	case OwnerOnly:
		if perm != 0o600 {
			return Problem{Kind: WrongMode, Mode: perm}
		}
	case PrivateDir:
		if !fi.IsDir() {
			return Problem{Kind: NotDirectory}
		}
		if pr, bad := ownerProblem(); bad {
			return pr
		}
		if perm != 0o700 {
			return Problem{Kind: WrongMode, Mode: perm}
		}
		return Problem{}
	case TrustedOwner:
	default:
		return Problem{Kind: PlatformProblem, Text: fmt.Sprintf("unknown file check %d", int(rule))}
	}
	if pr, bad := ownerProblem(); bad {
		return pr
	}
	return Problem{}
}
