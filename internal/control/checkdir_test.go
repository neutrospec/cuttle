package control

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/neutrospec/cuttle/internal/sysx"
)

// TestCheckDirWindows checks the socket directory check with the Windows
// decision: its refusal is ErrInsecureDir with the directory and the
// check's text, and never says chmod or a mode; on a host other than
// Windows the check cannot read the descriptor and refuses every
// directory (sysx.WindowsOnly), so cuttle runs without the control socket
// and its commands exit 1 (design 0011 D7).
func TestCheckDirWindows(t *testing.T) {
	if sysx.Host() == sysx.Windows {
		t.Skip("reads real descriptors on Windows; TestListenWindows covers it")
	}
	dir := filepath.Join(t.TempDir(), "cuttle")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := checkDir(dir, sysx.Darwin); err != nil {
		t.Fatalf("darwin: %v", err)
	}
	err := checkDir(dir, sysx.Windows)
	if !errors.Is(err, ErrInsecureDir) || err.Error() != "control socket directory is not private: "+dir+": "+sysx.WindowsOnly {
		t.Errorf("Windows: %v", err)
	}
	if strings.Contains(err.Error(), "chmod") || strings.Contains(err.Error(), "0700") {
		t.Errorf("Windows wording: %v", err)
	}
	if err := checkDir(filepath.Join(dir, "absent"), sysx.Windows); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing directory: %v", err)
	}
}

// TestStaleSocketRule checks which entries at the socket path that refuse
// connections Listen removes as stale (design 0011 D7, H11): on Windows a
// socket and a regular file, which some Windows 10 builds report for a
// socket file, but not a directory, a symbolic link, or a junction, which
// Go reports as ModeIrregular; on darwin only a socket.
func TestStaleSocketRule(t *testing.T) {
	for _, c := range []struct {
		name            string
		mode            fs.FileMode
		windows, darwin bool
	}{
		{"socket", fs.ModeSocket | 0o666, true, true},
		{"regular file", 0o666, true, false},
		{"read-only regular file", 0o444, true, false},
		{"directory", fs.ModeDir | 0o777, false, false},
		{"symbolic link", fs.ModeSymlink | 0o666, false, false},
		{"junction", fs.ModeIrregular | 0o666, false, false},
		{"named pipe", fs.ModeNamedPipe | 0o666, false, false},
		{"device", fs.ModeDevice | fs.ModeCharDevice | 0o666, false, false},
	} {
		if got := staleSocket(sysx.Windows, c.mode); got != c.windows {
			t.Errorf("Windows, %s: %v", c.name, got)
		}
		if got := staleSocket(sysx.Darwin, c.mode); got != c.darwin {
			t.Errorf("darwin, %s: %v", c.name, got)
		}
	}
}
