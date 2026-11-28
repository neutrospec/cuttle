package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/neutrospec/cuttle/internal/sysx"
)

// TestCheckFileSecurityWindows checks the configuration check with the
// Windows decision: its refusal is ErrInsecureFile with the path and the
// check's text, and never says chmod; on a host other than Windows the
// check cannot read the descriptor and refuses every file (sysx.WindowsOnly).
// A missing file is still its own error.
func TestCheckFileSecurityWindows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := checkFileSecurity(path, sysx.Darwin); sysx.Host() == sysx.Darwin && err != nil {
		t.Fatalf("darwin: %v", err)
	}
	err := checkFileSecurity(path, sysx.Windows)
	switch {
	case sysx.Host() == sysx.Windows:
		// A file that os.WriteFile created inherits the temporary
		// directory's DACL, which TestPrivateFilesWindows checks.
	case !errors.Is(err, ErrInsecureFile) || err.Error() != "insecure configuration file: "+path+": "+sysx.WindowsOnly:
		t.Errorf("Windows: %v", err)
	}
	if err != nil && strings.Contains(err.Error(), "chmod") {
		t.Errorf("Windows wording says chmod: %v", err)
	}
	err = checkFileSecurity(filepath.Join(filepath.Dir(path), "absent.toml"), sysx.Windows)
	if !errors.Is(err, os.ErrNotExist) || errors.Is(err, ErrInsecureFile) {
		t.Errorf("Windows, missing file: %v", err)
	}
}
