package stats

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/neutrospec/cuttle/internal/sysx"
)

// TestDirWarning checks the warning about the statistics directory (design
// 0011 D5): on Windows a directory that fails PrivateDir, or cannot be
// checked, gives the reason; a private one gives none; on darwin there is
// no check and no warning.
func TestDirWarning(t *testing.T) {
	const path = `C:\Users\user\AppData\Local\cuttle\stats.db`
	var checked []string
	check := func(pr sysx.Problem, err error) func(string, sysx.Rule) (sysx.Problem, error) {
		return func(dir string, rule sysx.Rule) (sysx.Problem, error) {
			if rule != sysx.PrivateDir {
				t.Errorf("rule %d", rule)
			}
			checked = append(checked, dir)
			return pr, err
		}
	}
	readable := sysx.Problem{Kind: sysx.PlatformProblem, Text: `BUILTIN\Users (S-1-5-32-545) can read it`}
	if got := dirWarningFor(sysx.Windows, path, check(readable, nil)); got != readable.Text {
		t.Errorf("readable directory: %q", got)
	}
	if got := dirWarningFor(sysx.Windows, path, check(sysx.Problem{}, nil)); got != "" {
		t.Errorf("private directory: %q", got)
	}
	if got := dirWarningFor(sysx.Windows, path, check(sysx.Problem{}, errors.New("access denied"))); got != "access denied" {
		t.Errorf("unreadable directory: %q", got)
	}
	// The directory is the path's parent as filepath.Dir reads it on the
	// running system.
	if len(checked) != 3 || checked[0] != filepath.Dir(path) {
		t.Errorf("checked %v", checked)
	}
	checked = nil
	if got := dirWarningFor(sysx.Darwin, path, check(readable, nil)); got != "" || len(checked) != 0 {
		t.Errorf("darwin: %q, checked %v", got, checked)
	}
	if sysx.Host() == sysx.Darwin && DirWarning(t.TempDir()+"/stats.db") != "" {
		t.Error("DirWarning on darwin")
	}
}
