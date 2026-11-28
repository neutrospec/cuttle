package sysx

import (
	"fmt"
	"strings"
)

// Windows access rights, entry types and flags, and SIDs of design 0011 D5.
// They are literals in an untagged file, so that every platform compiles
// and tests the Windows decision (D2); TestWindowsLiterals checks each
// against golang.org/x/sys/windows on Windows.
const (
	fileReadData        = 0x1
	fileWriteData       = 0x2
	fileAppendData      = 0x4
	fileReadEA          = 0x8
	fileWriteEA         = 0x10
	fileDeleteChild     = 0x40
	fileReadAttributes  = 0x80
	fileWriteAttributes = 0x100
	accessDelete        = 0x10000
	readControl         = 0x20000
	writeDAC            = 0x40000
	writeOwner          = 0x80000
	synchronize         = 0x100000
	genericAll          = 0x10000000
	genericWrite        = 0x40000000
	genericRead         = 0x80000000

	// writeRights are the write-class rights of D5, mask 0x500D0156. On a
	// directory the same bits mean adding files and subdirectories and
	// deleting children.
	writeRights = fileWriteData | fileAppendData | fileWriteEA | fileWriteAttributes |
		fileDeleteChild | accessDelete | writeDAC | writeOwner | genericWrite | genericAll
	// readRights are the read-class rights of D5, mask 0x90000009:
	// FILE_READ_ATTRIBUTES, READ_CONTROL, and SYNCHRONIZE reveal no content
	// and are not counted.
	readRights = fileReadData | fileReadEA | genericRead | genericAll

	// Entry types: ACCESS_ALLOWED_ACE_TYPE and ACCESS_DENIED_ACE_TYPE.
	aceAllowed = 0
	aceDenied  = 1

	// Entry flags.
	aceObjectInherit    = 0x1
	aceContainerInherit = 0x2
	aceInheritOnly      = 0x8
	aceInherited        = 0x10
)

// The trusted principals of design 0011 D5 besides the user: SYSTEM and
// Administrators can take any file anyway, and CREATOR OWNER and OWNER
// RIGHTS stand for the owner.
const (
	sidSystem         = "S-1-5-18"
	sidAdministrators = "S-1-5-32-544"
	sidCreatorOwner   = "S-1-3-0"
	sidOwnerRights    = "S-1-3-4"
)

// ACE is one access control entry in portable form. SID is empty for an
// entry type whose layout cuttle does not read.
type ACE struct {
	Type, Flags uint8
	Mask        uint32
	SID         string // "S-1-5-…"
}

// SecurityInfo is what the Windows OS layer reads from a file or directory:
// its owner, its DACL, and its kind (design 0011 D5). The OS layer decides
// nothing; checkSecurity does.
type SecurityInfo struct {
	// Owner is the owner's SID, or empty when the descriptor has none.
	Owner string
	// DACL holds the entries in order.
	DACL []ACE
	// NullDACL is true when the descriptor has no DACL, which grants every
	// account full access. An empty DACL is a DACL without entries.
	NullDACL bool
	// Dir and Reparse are the FILE_ATTRIBUTE_DIRECTORY and
	// FILE_ATTRIBUTE_REPARSE_POINT attributes of the entry read.
	Dir, Reparse bool
}

// trusted reports whether sid is one of the trusted principals T of design
// 0011 D5 for the user with SID user. An empty SID is never trusted, so an
// unknown user trusts nobody but the fixed principals.
func trusted(sid, user string) bool {
	switch {
	case sid == "":
		return false
	case sid == user, sid == sidSystem, sid == sidAdministrators, sid == sidCreatorOwner, sid == sidOwnerRights:
		return true
	}
	return false
}

// findingKind is what checkSecurity found.
type findingKind int

const (
	passes findingKind = iota
	unknownRule
	reparsePoint
	notDirectory
	noOwner
	untrustedOwner
	nullDACL
	unknownEntry
	foreignWrite
	foreignRead
)

// finding is the result of checkSecurity: the kind, and the owner or the
// entry that fails the rule.
type finding struct {
	kind  findingKind
	owner string
	ace   ACE
}

// checkSecurity is the Windows decision of design 0011 D5 for rule on the
// facts si, for the user with SID user:
//
//   - PrivateDir refuses a reparse point, which is never followed, and an
//     entry that is not a directory, before it reads the owner;
//   - every rule refuses an owner outside T, and TrustedOwner checks
//     nothing more;
//   - the other rules refuse a null DACL and check the entries in order:
//     a deny entry is skipped, because it only removes access; an entry of
//     any other type than allow or deny fails as unsupported; an
//     inherit-only entry is skipped except under PrivateDir, where it
//     becomes the DACL of the socket file created in the directory; and an
//     allow entry for a SID outside T fails when it grants a write-class
//     right, or under OwnerOnly and PrivateDir a read-class right.
func checkSecurity(si SecurityInfo, user string, rule Rule) finding {
	switch rule {
	case NoForeignWrite, OwnerOnly, TrustedOwner:
	case PrivateDir:
		if si.Reparse {
			return finding{kind: reparsePoint}
		}
		if !si.Dir {
			return finding{kind: notDirectory}
		}
	default:
		return finding{kind: unknownRule}
	}
	switch {
	case si.Owner == "":
		return finding{kind: noOwner}
	case !trusted(si.Owner, user):
		return finding{kind: untrustedOwner, owner: si.Owner}
	case rule == TrustedOwner:
		return finding{}
	case si.NullDACL:
		return finding{kind: nullDACL}
	}
	for _, e := range si.DACL {
		switch {
		case e.Type == aceDenied:
		case e.Type != aceAllowed:
			return finding{kind: unknownEntry, ace: e}
		case e.Flags&aceInheritOnly != 0 && rule != PrivateDir:
		case trusted(e.SID, user):
		case e.Mask&writeRights != 0:
			return finding{kind: foreignWrite, ace: e}
		case rule != NoForeignWrite && e.Mask&readRights != 0:
			return finding{kind: foreignRead, ace: e}
		}
	}
	return finding{}
}

// problem words the finding for the file at path (design 0011 D5,
// "Messages"): the account and SID that holds the access, with the account
// name from name when it resolves, and a fix in icacls form, never chmod.
// The text follows the caller's subject, as in "<path>: <text>". dir
// selects the inheritable grant of the fix for a directory.
func (f finding) problem(path, user string, dir bool, name func(sid string) string) Problem {
	who := func(sid string) string {
		if n := name(sid); n != "" {
			return n + " (" + sid + ")"
		}
		return sid
	}
	// account is the icacls form of a SID: its account name, or *SID.
	account := func(sid string) string {
		if n := name(sid); n != "" {
			return n
		}
		return "*" + sid
	}
	grant := account(user) + ":F"
	if dir {
		grant = account(user) + ":(OI)(CI)F"
	}
	reset := fmt.Sprintf(`; run icacls "%s" /inheritance:r /grant:r "%s"`, path, grant)
	text := func(s string) Problem { return Problem{Kind: PlatformProblem, Text: s} }
	switch f.kind {
	case passes:
		return Problem{}
	case notDirectory:
		return Problem{Kind: NotDirectory}
	case noOwner:
		return Problem{Kind: UnknownOwner}
	case reparsePoint:
		return text("a symbolic link or junction, not a directory")
	case untrustedOwner:
		return text("owned by " + who(f.owner) + ", not by this user, SYSTEM, or Administrators")
	case nullDACL:
		return text("no DACL, so every account has full access" + reset)
	case unknownEntry:
		s := fmt.Sprintf("an access control entry of type %d that cuttle cannot check", f.ace.Type)
		if f.ace.Flags&aceInherited != 0 {
			s += reset
		}
		return text(s)
	case foreignWrite, foreignRead:
		s := who(f.ace.SID) + " can change it"
		if f.kind == foreignRead {
			s = who(f.ace.SID) + " can read it"
		}
		if f.ace.Flags&aceInherited != 0 {
			return text(s + " through an inherited entry" + reset)
		}
		return text(s + fmt.Sprintf(`; run icacls "%s" /remove:g "%s"`, path, account(f.ace.SID)))
	}
	return text(fmt.Sprintf("unknown file check (finding %d)", int(f.kind)))
}

// privateSDDL is the protected DACL of design 0011 D5 for what cuttle
// creates, in SDDL: full access for the user, SYSTEM, and Administrators,
// no entry inherited from the parent, and for a directory entries that new
// files and subdirectories inherit.
func privateSDDL(user string, dir bool) string {
	inherit := ""
	if dir {
		inherit = "OICI"
	}
	var b strings.Builder
	b.WriteString("D:P")
	for _, sid := range []string{user, "SY", "BA"} {
		fmt.Fprintf(&b, "(A;%s;FA;;;%s)", inherit, sid)
	}
	return b.String()
}

// followLinks reports whether a check of a path under rule reads the target
// of a symbolic link or junction, as os.Stat does. PrivateDir reads the
// entry itself and refuses a reparse point (design 0011 D5, OI-0006 AI-R4).
func followLinks(rule Rule) bool { return rule != PrivateDir }
