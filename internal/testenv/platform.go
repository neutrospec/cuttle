package testenv

import (
	"runtime"
	"testing"
)

// skipOnWindows skips the calling test on Windows with the reason, as
// design 0011 D2 asks of the helpers that need macOS paths, descriptors
// beyond the standard three, or POSIX process groups and signals. The
// Windows CI job of design 0011 D14 lists these skips.
func skipOnWindows(t testing.TB, reason string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("not on Windows: " + reason)
	}
}
