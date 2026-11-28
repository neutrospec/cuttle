package sysx

import (
	"strings"
	"testing"
)

// Fixture SIDs: well-known ones, and clearly fake account SIDs.
const (
	testUser    = "S-1-5-21-1111111111-2222222222-3333333333-1001"
	testOther   = "S-1-5-21-1111111111-2222222222-3333333333-1002"
	sidEveryone = "S-1-1-0"
	sidAuthUser = "S-1-5-11"
	sidUsers    = "S-1-5-32-545"
	// CREATOR GROUP stands for the primary group, not the owner, and is
	// not trusted (OI-0006 AK-R1).
	sidCreatorGroup = "S-1-3-1"
)

// Access masks as icacls shows them.
const (
	maskFull        = 0x1F01FF // F
	maskModify      = 0x1301BF // M
	maskReadExecute = 0x1200A9 // RX
	maskWrite       = 0x120116 // W
)

// testName resolves the fixture SIDs as LookupAccountSid would; the other
// account does not resolve.
func testName(sid string) string {
	return map[string]string{
		testUser:          `EXAMPLE-PC\user`,
		sidEveryone:       "Everyone",
		sidAuthUser:       `NT AUTHORITY\Authenticated Users`,
		sidUsers:          `BUILTIN\Users`,
		sidSystem:         `NT AUTHORITY\SYSTEM`,
		sidAdministrators: `BUILTIN\Administrators`,
	}[sid]
}

// private returns the entries of the D5 private DACL with flags.
func private(flags uint8) []ACE {
	return []ACE{
		{aceAllowed, flags, maskFull, testUser},
		{aceAllowed, flags, maskFull, sidSystem},
		{aceAllowed, flags, maskFull, sidAdministrators},
	}
}

// with returns the private DACL followed by extra entries.
func with(extra ...ACE) []ACE { return append(private(0), extra...) }

// TestCheckSecurity checks the Windows decision of each rule (design 0011
// D5, H4) on injected descriptors: what passes, what is refused with the
// SID and an icacls fix, and the order of checks.
func TestCheckSecurity(t *testing.T) {
	file := func(owner string, dacl []ACE) SecurityInfo { return SecurityInfo{Owner: owner, DACL: dacl} }
	dir := func(owner string, dacl []ACE) SecurityInfo { return SecurityInfo{Owner: owner, DACL: dacl, Dir: true} }
	allowEveryone := func(mask uint32) ACE { return ACE{aceAllowed, 0, mask, sidEveryone} }
	for _, c := range []struct {
		name string
		rule Rule
		si   SecurityInfo
		want findingKind
		sid  string // the SID that the text must name, for refusals
	}{
		// Passes.
		{"protected private DACL", NoForeignWrite, file(testUser, private(0)), passes, ""},
		{"protected private DACL, password", OwnerOnly, file(testUser, private(0)), passes, ""},
		{"inherited private DACL", NoForeignWrite, file(testUser, private(aceInherited)), passes, ""},
		{"inherited private DACL, password", OwnerOnly, file(testUser, private(aceInherited)), passes, ""},
		{"private directory", PrivateDir, dir(testUser, private(aceObjectInherit|aceContainerInherit)), passes, ""},
		{"inherited private directory", PrivateDir, dir(testUser, private(aceInherited|aceObjectInherit|aceContainerInherit)), passes, ""},
		{"empty DACL", NoForeignWrite, file(testUser, []ACE{}), passes, ""},
		{"empty DACL, password", OwnerOnly, file(testUser, nil), passes, ""},
		{"empty DACL, directory", PrivateDir, dir(testUser, nil), passes, ""},
		{"owner Administrators", NoForeignWrite, file(sidAdministrators, private(0)), passes, ""},
		{"owner SYSTEM", OwnerOnly, file(sidSystem, private(0)), passes, ""},
		{"owner Administrators, directory", PrivateDir, dir(sidAdministrators, private(0)), passes, ""},
		{"deny entry for Everyone", OwnerOnly, file(testUser, with(ACE{aceDenied, 0, maskFull, sidEveryone})), passes, ""},
		{"deny entry for Everyone, directory", PrivateDir, dir(testUser, with(ACE{aceDenied, aceObjectInherit | aceContainerInherit, maskFull, sidEveryone})), passes, ""},
		{"read attributes for Everyone", OwnerOnly, file(testUser, with(allowEveryone(fileReadAttributes))), passes, ""},
		{"read control for Everyone", OwnerOnly, file(testUser, with(allowEveryone(readControl))), passes, ""},
		{"synchronize for Everyone", OwnerOnly, file(testUser, with(allowEveryone(synchronize))), passes, ""},
		{"read attributes, control, and synchronize for Everyone", OwnerOnly, file(testUser, with(allowEveryone(fileReadAttributes|readControl|synchronize))), passes, ""},
		{"CREATOR OWNER and OWNER RIGHTS", OwnerOnly, file(testUser, with(ACE{aceAllowed, 0, maskFull, sidCreatorOwner}, ACE{aceAllowed, 0, maskFull, sidOwnerRights})), passes, ""},
		{"read and execute for Users, configuration", NoForeignWrite, file(testUser, with(ACE{aceAllowed, 0, maskReadExecute, sidUsers})), passes, ""},
		{"inherit-only write for Everyone on a file", NoForeignWrite, file(testUser, with(ACE{aceAllowed, aceInheritOnly | aceObjectInherit, maskWrite, sidEveryone})), passes, ""},
		{"inherit-only write for Everyone on a file, password", OwnerOnly, file(testUser, with(ACE{aceAllowed, aceInheritOnly | aceObjectInherit, maskFull, sidEveryone})), passes, ""},

		// Write-class rights under NoForeignWrite.
		{"write for Everyone", NoForeignWrite, file(testUser, with(allowEveryone(maskWrite))), foreignWrite, sidEveryone},
		{"modify for Authenticated Users", NoForeignWrite, file(testUser, with(ACE{aceAllowed, 0, maskModify, sidAuthUser})), foreignWrite, sidAuthUser},
		{"GENERIC_ALL", NoForeignWrite, file(testUser, with(allowEveryone(genericAll))), foreignWrite, sidEveryone},
		{"GENERIC_WRITE", NoForeignWrite, file(testUser, with(ACE{aceAllowed, 0, genericWrite, sidUsers})), foreignWrite, sidUsers},
		{"WRITE_DAC alone", NoForeignWrite, file(testUser, with(allowEveryone(writeDAC))), foreignWrite, sidEveryone},
		{"DELETE alone", NoForeignWrite, file(testUser, with(allowEveryone(accessDelete))), foreignWrite, sidEveryone},
		{"WRITE_OWNER alone", NoForeignWrite, file(testUser, with(allowEveryone(writeOwner))), foreignWrite, sidEveryone},
		{"append alone", NoForeignWrite, file(testUser, with(allowEveryone(fileAppendData))), foreignWrite, sidEveryone},
		{"inherited write for Users", NoForeignWrite, file(testUser, with(ACE{aceAllowed, aceInherited, maskWrite, sidUsers})), foreignWrite, sidUsers},
		{"write for another user", NoForeignWrite, file(testUser, with(ACE{aceAllowed, 0, maskModify, testOther})), foreignWrite, testOther},
		{"write for an unreadable SID", NoForeignWrite, file(testUser, with(ACE{aceAllowed, 0, maskWrite, ""})), foreignWrite, ""},

		// Read-class rights under OwnerOnly and PrivateDir.
		{"read and execute for Users, password", OwnerOnly, file(testUser, with(ACE{aceAllowed, 0, maskReadExecute, sidUsers})), foreignRead, sidUsers},
		{"GENERIC_READ for Everyone, password", OwnerOnly, file(testUser, with(allowEveryone(genericRead))), foreignRead, sidEveryone},
		{"read EA for Everyone, password", OwnerOnly, file(testUser, with(allowEveryone(fileReadEA))), foreignRead, sidEveryone},
		{"write for Everyone, password", OwnerOnly, file(testUser, with(allowEveryone(maskWrite))), foreignWrite, sidEveryone},
		{"listing for Users, directory", PrivateDir, dir(testUser, with(ACE{aceAllowed, aceObjectInherit | aceContainerInherit, maskReadExecute, sidUsers})), foreignRead, sidUsers},
		{"inherit-only write for Everyone on a directory", PrivateDir, dir(testUser, with(ACE{aceAllowed, aceInheritOnly | aceObjectInherit, maskWrite, sidEveryone})), foreignWrite, sidEveryone},
		{"inherit-only read for Users on a directory", PrivateDir, dir(testUser, with(ACE{aceAllowed, aceInheritOnly | aceObjectInherit | aceContainerInherit, genericRead, sidUsers})), foreignRead, sidUsers},

		// No DACL, the owner, unknown entries, and the directory checks.
		{"null DACL", NoForeignWrite, SecurityInfo{Owner: testUser, NullDACL: true}, nullDACL, ""},
		{"null DACL, password", OwnerOnly, SecurityInfo{Owner: testUser, NullDACL: true}, nullDACL, ""},
		{"null DACL, directory", PrivateDir, SecurityInfo{Owner: testUser, NullDACL: true, Dir: true}, nullDACL, ""},
		{"another user as owner", NoForeignWrite, file(testOther, private(0)), untrustedOwner, testOther},
		{"another user as owner, password", OwnerOnly, file(testOther, private(0)), untrustedOwner, testOther},
		{"another user as owner, directory", PrivateDir, dir(testOther, private(0)), untrustedOwner, testOther},
		{"Everyone as owner", NoForeignWrite, file(sidEveryone, private(0)), untrustedOwner, sidEveryone},
		{"no owner", NoForeignWrite, file("", private(0)), noOwner, ""},
		{"another owner before a null DACL", NoForeignWrite, SecurityInfo{Owner: testOther, NullDACL: true}, untrustedOwner, testOther},
		{"unknown entry type", NoForeignWrite, file(testUser, with(ACE{Type: 5, Mask: fileReadData})), unknownEntry, ""},
		{"unknown entry type, password", OwnerOnly, file(testUser, with(ACE{Type: 2, Mask: maskFull})), unknownEntry, ""},
		{"unknown inherit-only entry type on a file", NoForeignWrite, file(testUser, with(ACE{Type: 9, Flags: aceInheritOnly})), unknownEntry, ""},
		{"unknown entry type, directory", PrivateDir, dir(testUser, with(ACE{Type: 11, Flags: aceInherited})), unknownEntry, ""},
		{"first failing entry", NoForeignWrite, file(testUser, with(ACE{aceAllowed, 0, maskWrite, sidUsers}, allowEveryone(maskWrite))), foreignWrite, sidUsers},
		// A deny entry is skipped, not the end of the scan (OI-0006 AK-R1).
		{"deny entry before a foreign allow entry", NoForeignWrite, file(testUser, with(ACE{aceDenied, 0, maskFull, sidEveryone}, ACE{aceAllowed, 0, maskWrite, sidUsers})), foreignWrite, sidUsers},
		{"deny entry before a foreign read entry, password", OwnerOnly, file(testUser, with(ACE{aceDenied, 0, maskWrite, sidUsers}, ACE{aceAllowed, 0, maskReadExecute, sidUsers})), foreignRead, sidUsers},
		{"write for CREATOR GROUP", NoForeignWrite, file(testUser, with(ACE{aceAllowed, 0, maskWrite, sidCreatorGroup})), foreignWrite, sidCreatorGroup},
		{"read for CREATOR GROUP, directory", PrivateDir, dir(testUser, with(ACE{aceAllowed, aceInheritOnly | aceObjectInherit, genericRead, sidCreatorGroup})), foreignRead, sidCreatorGroup},
		{"CREATOR GROUP as owner", TrustedOwner, file(sidCreatorGroup, private(0)), untrustedOwner, sidCreatorGroup},
		{"reparse point", PrivateDir, SecurityInfo{Owner: testUser, DACL: private(0), Dir: true, Reparse: true}, reparsePoint, ""},
		{"reparse point of a file", PrivateDir, SecurityInfo{Owner: testUser, DACL: private(0), Reparse: true}, reparsePoint, ""},
		{"reparse point before the owner", PrivateDir, SecurityInfo{Owner: testOther, NullDACL: true, Dir: true, Reparse: true}, reparsePoint, ""},
		{"file as directory", PrivateDir, file(testUser, private(0)), notDirectory, ""},
		{"file as directory before the owner", PrivateDir, file(testOther, private(0)), notDirectory, ""},
		{"unknown rule", Rule(99), file(testUser, private(0)), unknownRule, ""},

		// TrustedOwner reads only the owner.
		{"trusted owner: the user", TrustedOwner, file(testUser, with(allowEveryone(maskFull))), passes, ""},
		{"trusted owner: Administrators", TrustedOwner, file(sidAdministrators, nil), passes, ""},
		{"trusted owner: SYSTEM", TrustedOwner, SecurityInfo{Owner: sidSystem, NullDACL: true}, passes, ""},
		{"trusted owner: another account", TrustedOwner, file(testOther, private(0)), untrustedOwner, testOther},
		{"trusted owner: Users", TrustedOwner, file(sidUsers, private(0)), untrustedOwner, sidUsers},
		{"trusted owner: none", TrustedOwner, file("", private(0)), noOwner, ""},
	} {
		got := checkSecurity(c.si, testUser, c.rule)
		if got.kind != c.want {
			t.Errorf("%s: finding %+v, want kind %d", c.name, got, c.want)
			continue
		}
		pr := got.problem(`C:\Users\user\AppData\Local\cuttle\x`, testUser, c.si.Dir, testName)
		if pr.OK() != (c.want == passes) {
			t.Errorf("%s: problem %+v", c.name, pr)
		}
		if c.sid != "" && !strings.Contains(pr.String(), c.sid) {
			t.Errorf("%s: %q does not name %s", c.name, pr.String(), c.sid)
		}
		switch c.want {
		case foreignWrite, foreignRead, nullDACL:
			if !strings.Contains(pr.String(), `; run icacls "C:\Users\user\AppData\Local\cuttle\x" /`) || strings.Contains(pr.String(), "chmod") {
				t.Errorf("%s: %q has no icacls fix", c.name, pr.String())
			}
		}
	}
	// An unknown user trusts nobody but the fixed principals.
	if got := checkSecurity(SecurityInfo{Owner: "", DACL: private(0)}, "", NoForeignWrite); got.kind != noOwner {
		t.Errorf("unknown user and no owner: %+v", got)
	}
	if got := checkSecurity(SecurityInfo{Owner: sidSystem, DACL: []ACE{{aceAllowed, 0, maskWrite, ""}}}, "", NoForeignWrite); got.kind != foreignWrite {
		t.Errorf("unknown user and an entry without SID: %+v", got)
	}
}

// TestSecurityMasks checks the write-class and read-class masks of design
// 0011 D5.
func TestSecurityMasks(t *testing.T) {
	if writeRights != 0x500D0156 {
		t.Errorf("writeRights = %#x", writeRights)
	}
	if readRights != 0x90000009 {
		t.Errorf("readRights = %#x", readRights)
	}
	if (fileReadAttributes|readControl|synchronize)&(readRights|writeRights) != 0 {
		t.Error("read attributes, read control, or synchronize is counted")
	}
	if maskReadExecute&writeRights != 0 || maskReadExecute&readRights == 0 {
		t.Error("read and execute")
	}
}

// TestSecurityProblemText checks the wording of each finding (design 0011
// D5, "Messages"): the account and SID, an icacls fix that removes an
// explicit entry or resets an inherited one, the *SID form for a SID
// without a name, the inheritable grant for a directory, and no chmod.
func TestSecurityProblemText(t *testing.T) {
	const cfg = `C:\Users\user\AppData\Local\cuttle\config.toml`
	const sock = `C:\Users\user\AppData\Local\cuttle`
	reset := `; run icacls "` + cfg + `" /inheritance:r /grant:r "EXAMPLE-PC\user:F"`
	for _, c := range []struct {
		f    finding
		path string
		dir  bool
		want Problem
	}{
		{finding{}, cfg, false, Problem{}},
		{finding{kind: notDirectory}, cfg, false, Problem{Kind: NotDirectory}},
		{finding{kind: noOwner}, cfg, false, Problem{Kind: UnknownOwner}},
		{finding{kind: reparsePoint}, sock, true, Problem{Kind: PlatformProblem, Text: "a symbolic link or junction, not a directory"}},
		{finding{kind: untrustedOwner, owner: testOther}, cfg, false, Problem{Kind: PlatformProblem,
			Text: "owned by " + testOther + ", not by this user, SYSTEM, or Administrators"}},
		{finding{kind: untrustedOwner, owner: sidUsers}, cfg, false, Problem{Kind: PlatformProblem,
			Text: `owned by BUILTIN\Users (S-1-5-32-545), not by this user, SYSTEM, or Administrators`}},
		{finding{kind: nullDACL}, cfg, false, Problem{Kind: PlatformProblem, Text: "no DACL, so every account has full access" + reset}},
		{finding{kind: foreignWrite, ace: ACE{aceAllowed, 0, maskWrite, sidEveryone}}, cfg, false, Problem{Kind: PlatformProblem,
			Text: `Everyone (S-1-1-0) can change it; run icacls "` + cfg + `" /remove:g "Everyone"`}},
		{finding{kind: foreignWrite, ace: ACE{aceAllowed, aceInherited, maskModify, sidAuthUser}}, cfg, false, Problem{Kind: PlatformProblem,
			Text: `NT AUTHORITY\Authenticated Users (S-1-5-11) can change it through an inherited entry` + reset}},
		{finding{kind: foreignRead, ace: ACE{aceAllowed, 0, maskReadExecute, sidUsers}}, cfg, false, Problem{Kind: PlatformProblem,
			Text: `BUILTIN\Users (S-1-5-32-545) can read it; run icacls "` + cfg + `" /remove:g "BUILTIN\Users"`}},
		{finding{kind: foreignWrite, ace: ACE{aceAllowed, 0, maskModify, testOther}}, cfg, false, Problem{Kind: PlatformProblem,
			Text: testOther + ` can change it; run icacls "` + cfg + `" /remove:g "*` + testOther + `"`}},
		{finding{kind: foreignRead, ace: ACE{aceAllowed, aceInherited | aceObjectInherit | aceContainerInherit, maskReadExecute, sidUsers}}, sock, true, Problem{Kind: PlatformProblem,
			Text: `BUILTIN\Users (S-1-5-32-545) can read it through an inherited entry; run icacls "` + sock + `" /inheritance:r /grant:r "EXAMPLE-PC\user:(OI)(CI)F"`}},
		{finding{kind: unknownEntry, ace: ACE{Type: 5}}, cfg, false, Problem{Kind: PlatformProblem,
			Text: "an access control entry of type 5 that cuttle cannot check"}},
		{finding{kind: unknownEntry, ace: ACE{Type: 11, Flags: aceInherited}}, cfg, false, Problem{Kind: PlatformProblem,
			Text: "an access control entry of type 11 that cuttle cannot check" + reset}},
		{finding{kind: unknownRule}, cfg, false, Problem{Kind: PlatformProblem, Text: "unknown file check (finding 1)"}},
	} {
		got := c.f.problem(c.path, testUser, c.dir, testName)
		if got != c.want {
			t.Errorf("%+v:\n got %+v\nwant %+v", c.f, got, c.want)
		}
		if strings.Contains(got.String(), "chmod") {
			t.Errorf("%+v: %q says chmod", c.f, got.String())
		}
	}
	// A user whose name does not resolve is granted by SID.
	got := finding{kind: nullDACL}.problem(cfg, testOther, false, testName)
	if want := `no DACL, so every account has full access; run icacls "` + cfg + `" /inheritance:r /grant:r "*` + testOther + `:F"`; got.Text != want {
		t.Errorf("unresolved user: %q", got.Text)
	}
}

// TestPrivateSDDL checks the two descriptors of design 0011 D5.
func TestPrivateSDDL(t *testing.T) {
	if got, want := privateSDDL(testUser, false), "D:P(A;;FA;;;"+testUser+")(A;;FA;;;SY)(A;;FA;;;BA)"; got != want {
		t.Errorf("file: %s, want %s", got, want)
	}
	if got, want := privateSDDL(testUser, true), "D:P(A;OICI;FA;;;"+testUser+")(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"; got != want {
		t.Errorf("directory: %s, want %s", got, want)
	}
}

// TestFollowLinks checks that only PrivateDir reads a path without
// following links (OI-0006 AI-R4).
func TestFollowLinks(t *testing.T) {
	for rule, want := range map[Rule]bool{NoForeignWrite: true, OwnerOnly: true, TrustedOwner: true, PrivateDir: false} {
		if followLinks(rule) != want {
			t.Errorf("followLinks(%d) = %v", rule, !want)
		}
	}
}
