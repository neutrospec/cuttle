package admin

import (
	"strings"

	"github.com/neutrospec/cuttle/internal/sysx"
)

// wording holds the page texts that differ by platform beyond HostNoun
// (design 0011 D9, OI-0006 AN-R1). wordingFor picks them from the
// server's Platform, so tests on macOS render the Windows forms.
type wording struct {
	// restart says how to restart cuttle so that restart-only keys apply,
	// with code in backticks for rich (design 0009 D2): under brew
	// services on macOS, and with cuttle stop and a new start on Windows,
	// where a console or the logon task runs cuttle (design 0011 D11).
	restart string
	// reviewKey names the shortcut that reviews a settings form; the
	// script takes Command-Enter and Control-Enter on every platform.
	reviewKey string
	// passwordRule is what the password file must have besides its owner:
	// mode 0600, or on Windows the OwnerOnly access list of design 0011 D5.
	passwordRule string
}

var (
	darwinWording = wording{
		restart:      "Restart with `brew services restart cuttle` to use the new values.",
		reviewKey:    "Command-Enter",
		passwordRule: "have mode 0600",
	}
	windowsWording = wording{
		restart:      "Restart cuttle (`cuttle stop`, then start it again) to use the new values.",
		reviewKey:    "Ctrl+Enter",
		passwordRule: "have an owner-only access list",
	}
)

// wordingFor returns platform p's texts; the zero Platform is
// sysx.Host().
func wordingFor(p sysx.Platform) wording {
	if p.OrHost().GOOS == sysx.Windows.GOOS {
		return windowsWording
	}
	return darwinWording
}

// connectTimeoutHint is the hint of proxy.connect_timeout, which counts
// the interfaces of a list; noInterfaceHints maps each field hint that
// names interfaces to its form where the platform has no interface
// selection (design 0011 D9).
const connectTimeoutHint = "Name lookup and connect, all addresses and interfaces together; 100ms to 10m."

var noInterfaceHints = map[string]string{
	connectTimeoutHint: "Name lookup and connect, all addresses together; 100ms to 10m.",
}

// hostText returns a text such as a field's hint in the platform's
// wording: without interface selection, a hint that names interfaces in
// its form without them, and the platform's HostNoun in place of "this
// Mac" (design 0011 D9).
func (s *Server) hostText(text string) string {
	if h, ok := noInterfaceHints[text]; ok && !s.platform.InterfaceSelection {
		text = h
	}
	return strings.ReplaceAll(text, sysx.Darwin.HostNoun, s.platform.HostNoun)
}
