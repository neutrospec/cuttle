// Package sysx holds the platform calls that several packages share, and
// the description of the platform cuttle runs on (design 0011 D2). Each
// operating-system call is small and lives in a _darwin.go or _windows.go
// file; what cuttle decides from its result is portable code that takes the
// platform's data as a parameter, so tests on macOS run the Windows
// decisions too.
package sysx

import "runtime"

// Platform describes the target where cuttle's behavior differs (design
// 0011 D2). Validation, the CLI, the admin UI, path resolution, and error
// classification take a Platform wherever they differ; tests pass Darwin or
// Windows. Every function that takes a Platform reads the zero Platform as
// Host() (OrHost; OI-0006 AN-R2, AO-R2).
type Platform struct {
	// GOOS is "darwin" or "windows".
	GOOS string
	// InterfaceSelection reports whether [[interface]] definitions and
	// interface lists can be used: true on darwin, false on windows
	// (design 0011 D9).
	InterfaceSelection bool
	// HostNoun names the machine in user-facing text: "this Mac" or
	// "this PC".
	HostNoun string
}

// The fixed platform values that tests pass.
var (
	Darwin  = Platform{GOOS: "darwin", InterfaceSelection: true, HostNoun: "this Mac"}
	Windows = Platform{GOOS: "windows", InterfaceSelection: false, HostNoun: "this PC"}
)

// Host returns the platform cuttle runs on.
func Host() Platform { return hostFor(runtime.GOOS) }

// OrHost returns p, or Host() for the zero Platform, which every function
// that takes a Platform reads as the platform cuttle runs on (OI-0006
// AN-R2, AO-R2).
func (p Platform) OrHost() Platform {
	if p == (Platform{}) {
		return Host()
	}
	return p
}

// hostFor maps a GOOS to its platform. cuttle builds only for darwin and
// windows, so every other value is darwin's.
func hostFor(goos string) Platform {
	if goos == Windows.GOOS {
		return Windows
	}
	return Darwin
}
