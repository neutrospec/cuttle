package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/neutrospec/cuttle/internal/sysx"
)

// TestCheckFileSecurityWindows checks that the Windows decision of M5.1
// refuses a private configuration file, so a Windows build refuses every
// configuration rather than accept one unchecked (design 0011 D2), and
// that a missing file is still its own error.
func TestCheckFileSecurityWindows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := checkFileSecurity(path, sysx.Darwin); sysx.Host() == sysx.Darwin && err != nil {
		t.Fatalf("darwin: %v", err)
	}
	err := checkFileSecurity(path, sysx.Windows)
	if !errors.Is(err, ErrInsecureFile) || err.Error() != "insecure configuration file: "+path+": "+sysx.NotImplementedOnWindows {
		t.Errorf("Windows: %v", err)
	}
	err = checkFileSecurity(filepath.Join(filepath.Dir(path), "absent.toml"), sysx.Windows)
	if !errors.Is(err, os.ErrNotExist) || errors.Is(err, ErrInsecureFile) || strings.Contains(err.Error(), sysx.NotImplementedOnWindows) {
		t.Errorf("Windows, missing file: %v", err)
	}
}
