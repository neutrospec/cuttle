package control

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/neutrospec/cuttle/internal/sysx"
)

// TestCheckDirWindows checks that the Windows decision of M5.1 refuses a
// private socket directory, so a Windows build runs without the control
// socket and its commands exit 1 (design 0011 D2).
func TestCheckDirWindows(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cuttle")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := checkDir(dir, sysx.Darwin); sysx.Host() == sysx.Darwin && err != nil {
		t.Fatalf("darwin: %v", err)
	}
	err := checkDir(dir, sysx.Windows)
	if !errors.Is(err, ErrInsecureDir) || err.Error() != "control socket directory is not private: "+dir+": "+sysx.NotImplementedOnWindows {
		t.Errorf("Windows: %v", err)
	}
}
