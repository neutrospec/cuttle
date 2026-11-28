package testenv

import (
	"os"
	"os/exec"
)

// setProcessGroup does nothing: the helpers that need a process group
// skip on Windows (skipOnWindows).
func setProcessGroup(*exec.Cmd) {}

// killProcessGroup kills the process alone.
func killProcessGroup(pid int) {
	if p, err := os.FindProcess(pid); err == nil {
		p.Kill()
	}
}
